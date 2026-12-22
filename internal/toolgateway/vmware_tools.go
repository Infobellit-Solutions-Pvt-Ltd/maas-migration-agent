package toolgateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery/rvtools"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery/vmware"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

// VCenterResolver maps account_ref to a vCenter endpoint. Credentials never enter agent graphs.
type VCenterResolver func(ctx context.Context, accountRef string) (vmware.Endpoint, error)

// Failure categories returned to the Discovery agent for vSphere collection.
const (
	VMwareFailureAccess    = "credentials_rejected"
	VMwareFailureTransient = "provider_unavailable"
	VMwareFailureTimeout   = "provider_timeout"
)

func classifyVMwareError(err error) string {
	switch {
	case errors.Is(err, vmware.ErrLoginFailed), errors.Is(err, vmware.ErrCredentialsMissing), errors.Is(err, vmware.ErrCertificateMismatch):
		return VMwareFailureAccess
	case errors.Is(err, context.DeadlineExceeded):
		return VMwareFailureTimeout
	case errors.Is(err, vmware.ErrUnreachable):
		return VMwareFailureTransient
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return VMwareFailureTimeout
		}
		return VMwareFailureTransient
	}
	return "collection_failed"
}

// vmwareError carries a stable category without credential details.
type vmwareError struct {
	category string
	msg      string
}

func (e *vmwareError) Error() string { return e.category + ": " + e.msg }

func newVMwareError(err error) error {
	category := classifyVMwareError(err)
	msg := "vSphere request failed"
	switch category {
	case VMwareFailureAccess:
		msg = "vCenter rejected the credentials, certificate, or account reference"
	case VMwareFailureTransient:
		msg = "vCenter could not be reached"
	case VMwareFailureTimeout:
		msg = "vCenter request timed out"
	}
	return &vmwareError{category: category, msg: msg}
}

// VMwareFailureCategory extracts the category from an error returned by a VMware tool.
func VMwareFailureCategory(err error) string {
	if err == nil {
		return ""
	}
	var ve *vmwareError
	if errors.As(err, &ve) {
		return ve.category
	}
	text := err.Error()
	for _, c := range []string{VMwareFailureAccess, VMwareFailureTransient, VMwareFailureTimeout} {
		if len(text) >= len(c) && (text == c || bytes.HasPrefix([]byte(text), []byte(c+":"))) {
			return c
		}
	}
	return "collection_failed"
}

func resolveVCenter(ctx context.Context, deps DiscoveryDeps, accountRef string) (vmware.Endpoint, error) {
	if accountRef == "" {
		return vmware.Endpoint{}, ErrInvalidArgs
	}
	resolve := deps.ResolveVCenter
	if resolve == nil {
		resolve = func(_ context.Context, ref string) (vmware.Endpoint, error) { return vmware.EndpointFromEnv(ref) }
	}
	ep, err := resolve(ctx, accountRef)
	if err != nil {
		return vmware.Endpoint{}, newVMwareError(err)
	}
	return ep, nil
}

func loginWithRetry(ctx context.Context, ep vmware.Endpoint) (*vmware.Session, error) {
	var last error
	for attempt := 1; attempt <= 3; attempt++ {
		session, err := vmware.Login(ctx, ep)
		if err == nil {
			return session, nil
		}
		last = err
		if classifyVMwareError(err) == VMwareFailureAccess || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
		}
	}
	return nil, newVMwareError(last)
}

func (g *Gateway) loadProjectArtifact(ctx context.Context, req Request, id, kind string) (store.Artifact, error) {
	if id == "" || g.store == nil {
		return store.Artifact{}, ErrInvalidArgs
	}
	a, err := g.store.GetArtifact(ctx, req.TenantID, id)
	if err != nil {
		return store.Artifact{}, err
	}
	if a.ProjectID != req.ProjectID || (kind != "" && a.Kind != kind) {
		return store.Artifact{}, ErrRejected
	}
	return a, nil
}

func artifactBytes(a store.Artifact) []byte {
	if len(a.PayloadBytes) > 0 {
		return a.PayloadBytes
	}
	return a.PayloadJSON
}

func (g *Gateway) writeArtifact(ctx context.Context, req Request, kind, schema, contentType, origin string, payloadJSON json.RawMessage, payloadBytes []byte, parent string) (stageagent.ArtifactRef, error) {
	digest := payloadBytes
	if len(digest) == 0 {
		digest = payloadJSON
		payloadBytes = append([]byte(nil), payloadJSON...)
	}
	sum := sha256.Sum256(digest)
	ver, err := g.store.NextArtifactVersion(ctx, req.ProjectID, kind)
	if err != nil {
		return stageagent.ArtifactRef{}, err
	}
	a := store.Artifact{
		ID: uuid.NewString(), TenantID: req.TenantID, ProjectID: req.ProjectID,
		Kind: kind, Version: ver, ContentType: contentType, SHA256: hex.EncodeToString(sum[:]),
		SchemaName: schema, PayloadJSON: payloadJSON, PayloadBytes: payloadBytes,
		Sensitivity: "restricted", Origin: origin, ParentArtifactID: parent,
		CreatedByExecutionID: req.ExecutionID,
	}
	if err := g.store.CreateArtifact(ctx, a); err != nil {
		return stageagent.ArtifactRef{}, err
	}
	return stageagent.ArtifactRef{ArtifactID: a.ID, Version: ver, SHA256: a.SHA256}, nil
}

func registerVMwareTools(g *Gateway, deps DiscoveryDeps) {
	agents := []string{stageagent.AgentDiscovery}
	ro := []string{stageagent.ProfileDiscoveryReadonly}

	g.Register(ToolSpec{
		Name: "vmware.validate_account", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: time.Minute,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				AccountRef string `json:"account_ref"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			ep, err := resolveVCenter(ctx, deps, args.AccountRef)
			if err != nil {
				return nil, err
			}
			session, err := loginWithRetry(ctx, ep)
			if err != nil {
				return nil, err
			}
			defer session.Logout(context.WithoutCancel(ctx))
			vms, hosts, err := session.Counts(ctx)
			if err != nil {
				return nil, newVMwareError(err)
			}
			return map[string]any{
				"about": session.About, "vcenter": session.About.IsVCenter(),
				"visible_vms": vms, "visible_hosts": hosts,
			}, nil
		},
	})

	g.Register(ToolSpec{
		Name: "vmware.collect_inventory", SideEffect: SideEffectDBWriteScoped,
		Profiles: ro, Agents: agents, MaxRuntime: 10 * time.Minute, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				AccountRef string `json:"account_ref"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			ep, err := resolveVCenter(ctx, deps, args.AccountRef)
			if err != nil {
				return nil, err
			}
			session, err := loginWithRetry(ctx, ep)
			if err != nil {
				return nil, err
			}
			defer session.Logout(context.WithoutCancel(ctx))
			inv, err := session.Collect(ctx)
			if err != nil {
				return nil, newVMwareError(err)
			}
			if inv.Method == "" {
				inv.Method = vmware.MethodVSphereAPI
			}
			payload, err := json.Marshal(inv)
			if err != nil {
				return nil, err
			}
			ref, err := g.writeArtifact(ctx, req, stageagent.KindVMwareRawInventory, stageagent.SchemaVMwareRawInventory, "application/json", store.OriginAgent, payload, nil, "")
			if err != nil {
				return nil, err
			}
			return map[string]any{"inventory": inv, "raw_evidence_ref": ref, "collected_at": time.Now().UTC()}, nil
		},
	})

	g.Register(ToolSpec{
		Name: "vmware.normalize_inventory", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 2 * time.Minute, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Inventory      vmware.Inventory        `json:"inventory"`
				RawEvidenceRef *stageagent.ArtifactRef `json:"raw_evidence_ref"`
				CollectedAt    time.Time               `json:"collected_at"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			if args.CollectedAt.IsZero() {
				args.CollectedAt = time.Now().UTC()
			}
			src := inventory.SourceProvenance{SourceKind: inventory.SourceVCenter, Endpoint: args.Inventory.About.Name, Reference: "vSphere API"}
			if args.RawEvidenceRef != nil {
				src.Reference = args.RawEvidenceRef.ArtifactID
				src.SHA256 = args.RawEvidenceRef.SHA256
			}
			canon := inventory.FromVMware(args.Inventory, inventory.SourceVCenter, src, args.CollectedAt)
			hash, err := inventory.Hash(canon)
			if err != nil {
				return nil, err
			}
			return map[string]any{"canonical_inventory": canon, "canonical_inventory_hash": hash}, nil
		},
	})

	g.Register(ToolSpec{
		Name: "rvtools.detect_workbook", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: time.Minute, MaxOutputBytes: 1 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				ArtifactID string `json:"artifact_id"`
				FileName   string `json:"file_name"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			a, err := g.loadProjectArtifact(ctx, req, args.ArtifactID, stageagent.KindRVToolsWorkbook)
			if err != nil {
				return nil, err
			}
			return rvtools.Detect(artifactBytes(a), args.FileName), nil
		},
	})

	g.Register(ToolSpec{
		Name: "rvtools.parse_workbook", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 2 * time.Minute, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				ArtifactID string `json:"artifact_id"`
				FileName   string `json:"file_name"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			a, err := g.loadProjectArtifact(ctx, req, args.ArtifactID, stageagent.KindRVToolsWorkbook)
			if err != nil {
				return nil, err
			}
			data := artifactBytes(a)
			if len(data) > rvtools.MaxUploadBytes {
				return nil, fmt.Errorf("%w", rvtools.ErrTooLarge)
			}
			det := rvtools.Detect(data, args.FileName)
			if !det.Valid {
				return nil, fmt.Errorf("%w: %s", rvtools.ErrNotRVTools, det.Reason)
			}
			inv, err := rvtools.Parse(bytes.NewReader(data), args.FileName, time.Now())
			if err != nil {
				return nil, err
			}
			vsphere, err := rvtools.ToVSphere(inv)
			if err != nil {
				return nil, err
			}
			ref, _, err := g.ScratchFor(req.ExecutionID).Put("rvtools-parse", map[string]any{"parsed": inv, "inventory": vsphere, "detection": det})
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"parse_ref": ref, "detection": det, "inventory": vsphere,
				"rvtools_version": inv.Export.RVToolsVersion, "warnings": inv.Warnings,
				"vm_count": len(inv.VMs),
			}, nil
		},
	})

	g.Register(ToolSpec{
		Name: "rvtools.normalize_inventory", SideEffect: SideEffectDBWriteScoped,
		Profiles: ro, Agents: agents, MaxRuntime: 2 * time.Minute, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				ParseRef   string `json:"parse_ref"`
				ArtifactID string `json:"artifact_id"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil || args.ParseRef == "" {
				return nil, ErrInvalidArgs
			}
			raw, ok := g.ScratchFor(req.ExecutionID).Get(args.ParseRef)
			if !ok {
				return nil, ErrInvalidArgs
			}
			var parsed struct {
				Parsed    rvtools.Inventory `json:"parsed"`
				Inventory vmware.Inventory  `json:"inventory"`
				Detection rvtools.Detection `json:"detection"`
			}
			if err := json.Unmarshal(raw, &parsed); err != nil {
				return nil, err
			}
			wb, err := g.loadProjectArtifact(ctx, req, args.ArtifactID, stageagent.KindRVToolsWorkbook)
			if err != nil {
				return nil, err
			}
			collected := parsed.Parsed.ImportedAt
			if parsed.Parsed.Export.CreatedAt != nil {
				collected = *parsed.Parsed.Export.CreatedAt
			}
			canon := inventory.FromVMware(parsed.Inventory, inventory.SourceRVTools, inventory.SourceProvenance{
				SourceKind: inventory.SourceRVTools, Reference: wb.ID, SHA256: wb.SHA256,
				RVToolsVersion: parsed.Parsed.Export.RVToolsVersion, Endpoint: parsed.Inventory.About.Name,
			}, collected)
			for _, missing := range parsed.Parsed.Sheets {
				if !missing.Found && (missing.Name == "vDisk" || missing.Name == "vNetwork") {
					canon.Completeness = inventory.Partial
				}
			}
			report := rvtools.BuildReport(&parsed.Parsed, parsed.Detection, canon)
			report.Workbook.ArtifactID = wb.ID
			reportPayload, err := json.Marshal(report)
			if err != nil {
				return nil, err
			}
			reportRef, err := g.writeArtifact(ctx, req, stageagent.KindRVToolsImportReport, stageagent.SchemaRVToolsImportReport, "application/json", store.OriginAgent, reportPayload, nil, wb.ID)
			if err != nil {
				return nil, err
			}
			hash, err := inventory.Hash(canon)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"canonical_inventory": canon, "canonical_inventory_hash": hash,
				"report": report, "report_ref": reportRef,
			}, nil
		},
	})
}
