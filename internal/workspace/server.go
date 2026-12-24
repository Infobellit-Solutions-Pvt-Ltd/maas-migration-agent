// Package workspace serves a local chat UI that runs the existing design stages in order.
// It keeps one in-memory run per process and saves each stage's artifacts to a private run directory.
package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed" // index.html is the embedded single-page UI.
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzoneprovision"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
)

//go:embed index.html
var indexHTML []byte

const maxRequestBytes = 64 << 10

// Stages are the stage capabilities the workspace consumes; cmd/workspace composes them.
type Stages struct {
	Discover       func(context.Context) (discovery.Result, error)
	SourceDesign   func(context.Context, discovery.Result) (sourcedesign.Result, error)
	ProfileMapping func(context.Context, profilemapping.Input) (profilemapping.Result, error)
	TargetDesign   func(context.Context, targetdesign.Input) (targetdesign.Result, error)
	LandingZone    func(context.Context, landingzone.Input) (landingzone.Result, error)
	// PlanLandingZone and ApplyLandingZone are optional; nil disables provisioning (no IBM_API_KEY).
	PlanLandingZone  func(context.Context, landingzone.Result, landingzoneprovision.Parameters, string) (*landingzoneprovision.Plan, error)
	ApplyLandingZone func(context.Context, *landingzoneprovision.Plan, string) error
}

// Config locates run output and identifies the local approver.
// Context bounds Terraform apply: it outlives browser requests but ends with the server.
type Config struct {
	RunsDir string
	Actor   string
	Now     func() time.Time
	Context context.Context
}

type run struct {
	dir          string
	discovery    *discovery.Result
	selected     []string // "vm:<id>" keys, in the order the operator chose them
	sourceDesign *sourcedesign.Result
	mapping      *profilemapping.Result
	target       *targetdesign.Result
	designHash   string
	request      *landingzone.Result
	planTried    bool
	plan         *landingzoneprovision.Plan
	applyTried   bool
}

// Server owns one workflow run; stage calls are serialized.
type Server struct {
	stages Stages
	cfg    Config
	mu     sync.Mutex
	run    *run
}

var (
	errOrder    = errors.New("stage_out_of_order")
	errInput    = errors.New("invalid_request")
	errBusy     = errors.New("stage_busy")
	errOutput   = errors.New("cannot_save_artifact")
	errDisabled = errors.New("provisioning_disabled")
	// artifacts allowlists the files the UI may fetch from the current run. Terraform state is never served.
	artifacts = map[string]struct{ path, contentType string }{
		"discovery.json":            {"discovery.json", "application/json"},
		"source-design.json":        {"source-design.json", "application/json"},
		"source-design.drawio":      {"source-design.drawio", "application/xml"},
		"profile-mapping.json":      {"profile-mapping.json", "application/json"},
		"design.json":               {"design.json", "application/json"},
		"report.md":                 {"report.md", "text/markdown; charset=utf-8"},
		"diagram-option1.svg":       {"diagram-option1.svg", "image/svg+xml"},
		"diagram-option2.svg":       {"diagram-option2.svg", "image/svg+xml"},
		"landing-zone-request.json": {"landing-zone-request.json", "application/json"},
		"execution-plan.json":       {"terraform/execution-plan.json", "application/json"},
		"execution-status.json":     {"terraform/execution-status.json", "application/json"},
		"terraform-outputs.json":    {"terraform/terraform-outputs.json", "application/json"},
	}
)

// New validates its dependencies.
func New(stages Stages, cfg Config) (*Server, error) {
	if stages.Discover == nil || stages.SourceDesign == nil || stages.ProfileMapping == nil || stages.TargetDesign == nil || stages.LandingZone == nil || cfg.RunsDir == "" || cfg.Actor == "" || cfg.Now == nil {
		return nil, errInput
	}
	if (stages.PlanLandingZone == nil) != (stages.ApplyLandingZone == nil) {
		return nil, errInput
	}
	if cfg.Context == nil {
		cfg.Context = context.Background()
	}
	return &Server{stages: stages, cfg: cfg}, nil
}

// Handler routes the UI and JSON API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self'")
		_, _ = w.Write(indexHTML)
	})
	mux.HandleFunc("POST /api/discovery", s.stage(s.discover))
	mux.HandleFunc("POST /api/select", s.stage(s.selectVMs))
	mux.HandleFunc("POST /api/source-design", s.stage(s.sourceDesign))
	mux.HandleFunc("POST /api/profile-mapping", s.stage(s.profileMapping))
	mux.HandleFunc("POST /api/target-design", s.stage(s.targetDesign))
	mux.HandleFunc("POST /api/landing-zone", s.stage(s.landingZone))
	mux.HandleFunc("POST /api/lz-plan", s.stage(s.planLandingZone))
	mux.HandleFunc("POST /api/lz-apply", s.stage(s.applyLandingZone))
	mux.HandleFunc("GET /api/artifact/{name}", s.artifact)
	return localOnly(mux)
}

// localOnly rejects DNS-rebinding hosts, and cross-site form posts (JSON forces a CORS preflight).
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "json required", http.StatusUnsupportedMediaType)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type stageFunc func(context.Context, []byte) (any, error)

func (s *Server) stage(fn stageFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.mu.TryLock() {
			writeError(w, errBusy)
			return
		}
		defer s.mu.Unlock()
		body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes+1))
		if err != nil || len(body) > maxRequestBytes {
			writeError(w, errInput)
			return
		}
		if len(body) == 0 {
			body = []byte("{}")
		}
		out, err := fn(r.Context(), body)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func decodeStrict(body []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil {
		return errInput
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errInput
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError exposes only safe categories, never stage diagnostics or inventory values.
func writeError(w http.ResponseWriter, err error) {
	code, msg := http.StatusInternalServerError, "The stage failed."
	switch {
	case errors.Is(err, errBusy):
		code, msg = http.StatusConflict, "Another stage is still running."
	case errors.Is(err, errOrder):
		code, msg = http.StatusConflict, "Run the previous stage first."
	case errors.Is(err, errInput), errors.Is(err, landingzoneprovision.ErrInput):
		code, msg = http.StatusBadRequest, "Invalid request."
	case errors.Is(err, errDisabled):
		code, msg = http.StatusServiceUnavailable, "Provisioning is disabled: start the workspace with IBM_API_KEY set."
	case errors.Is(err, landingzoneprovision.ErrReconcile):
		msg = "Apply outcome uncertain: check IBM Cloud and the run's terraform folder. Do not retry."
	case errors.Is(err, landingzoneprovision.ErrPlan):
		code, msg = http.StatusUnprocessableEntity, "The Terraform plan differs from the allowed closed network skeleton; nothing was applied."
	case errors.Is(err, landingzoneprovision.ErrApproval):
		code, msg = http.StatusConflict, "The saved plan changed or was already used; nothing was applied."
	case errors.Is(err, landingzoneprovision.ErrOperation):
		code, msg = http.StatusBadGateway, "An IBM CLI or Terraform step failed; see execution-status.json."
	case errors.Is(err, errOutput):
		msg = "Could not save the stage artifacts."
	case errors.Is(err, context.DeadlineExceeded):
		code, msg = http.StatusGatewayTimeout, "The stage timed out."
	case errors.Is(err, context.Canceled):
		code, msg = http.StatusRequestTimeout, "The stage was cancelled."
	case errors.Is(err, landingzone.ErrInvalidInput):
		code, msg = http.StatusUnprocessableEntity, "A landing-zone field is invalid: use lowercase names and a zone inside the region."
	case errors.Is(err, sourcedesign.ErrInvalidInput), errors.Is(err, profilemapping.ErrInvalidInput), errors.Is(err, targetdesign.ErrInvalidInput):
		code, msg = http.StatusUnprocessableEntity, "Stage input failed validation."
	}
	writeJSON(w, code, map[string]string{"error": msg})
}

func (s *Server) save(files ...commandio.File) error {
	for i := range files {
		files[i].Path = filepath.Join(s.run.dir, files[i].Path)
	}
	if commandio.WriteNewFiles(files) != nil {
		return errOutput
	}
	return nil
}

func marshal(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, errOutput
	}
	return append(data, '\n'), nil
}

func blockerSummary(review evidence.Review, findings []evidence.Finding) string {
	if review.Status != evidence.Blocked {
		return ""
	}
	return evidence.BlockerSummary(findings)
}

// VM is the per-VM summary shown in the selection checklist.
type VM struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Datacenter string `json:"datacenter"`
	CPU        *int   `json:"cpu,omitempty"`
	MemoryMB   *int   `json:"memory_mb,omitempty"`
	OS         string `json:"os"`
}

func (s *Server) discover(ctx context.Context, _ []byte) (any, error) {
	result, err := s.stages.Discover(ctx)
	if err != nil {
		return nil, err
	}
	if result.AccountID <= 0 {
		return nil, errInput
	}
	if err := os.MkdirAll(s.cfg.RunsDir, 0o700); err != nil {
		return nil, errOutput
	}
	dir := filepath.Join(s.cfg.RunsDir, s.cfg.Now().UTC().Format("20060102-150405.000"))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, errOutput
	}
	data, err := marshal(result)
	if err != nil {
		return nil, err
	}
	s.run = &run{dir: dir, discovery: &result}
	if err := s.save(commandio.File{Path: "discovery.json", Data: data}); err != nil {
		s.run = nil
		return nil, err
	}
	counts := map[string]int{}
	vms := []VM{}
	for _, r := range result.Inventory.Resources {
		counts[r.Kind]++
		if r.Kind == "vm" {
			vms = append(vms, VM{Key: sourcedesign.ResourceKey(r), Name: r.Name, Datacenter: r.DataCenter, CPU: r.CPU, MemoryMB: r.MemoryMB, OS: strings.TrimSpace(r.OS + " " + r.OSVersion)})
		}
	}
	sort.Slice(vms, func(i, j int) bool {
		if vms[i].Name != vms[j].Name {
			return vms[i].Name < vms[j].Name
		}
		return vms[i].Key < vms[j].Key
	})
	return map[string]any{"run": filepath.Base(dir), "review": result.Review.Status, "blockers": blockerSummary(result.Review, result.Findings), "counts": counts, "vms": vms}, nil
}

func (s *Server) selectVMs(_ context.Context, body []byte) (any, error) {
	if s.run == nil || s.run.sourceDesign != nil {
		return nil, errOrder
	}
	var req struct {
		Count int      `json:"count"`
		Keys  []string `json:"keys"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, err
	}
	if req.Count <= 0 || len(req.Keys) != req.Count {
		return nil, errInput
	}
	known := map[string]bool{}
	for _, r := range s.run.discovery.Inventory.Resources {
		if r.Kind == "vm" {
			known[sourcedesign.ResourceKey(r)] = true
		}
	}
	seen := map[string]bool{}
	for _, key := range req.Keys {
		if !known[key] || seen[key] {
			return nil, errInput
		}
		seen[key] = true
	}
	s.run.selected = slices.Clone(req.Keys)
	return map[string]any{"selected": s.run.selected}, nil
}

func (s *Server) sourceDesign(ctx context.Context, _ []byte) (any, error) {
	if s.run == nil || len(s.run.selected) == 0 || s.run.sourceDesign != nil {
		return nil, errOrder
	}
	result, err := s.stages.SourceDesign(ctx, *s.run.discovery)
	if err != nil {
		return nil, err
	}
	data, err := marshal(result)
	if err != nil {
		return nil, err
	}
	if err := s.save(commandio.File{Path: "source-design.json", Data: data}, commandio.File{Path: "source-design.drawio", Data: []byte(result.Artifact.XML)}); err != nil {
		return nil, err
	}
	s.run.sourceDesign = &result
	return map[string]any{"review": result.Review.Status, "resources": len(result.Topology.Resources), "findings": len(result.Findings), "blockers": blockerSummary(result.Review, result.Findings)}, nil
}

func (s *Server) profileMapping(ctx context.Context, _ []byte) (any, error) {
	if s.run == nil || s.run.sourceDesign == nil || s.run.mapping != nil {
		return nil, errOrder
	}
	result, err := s.stages.ProfileMapping(ctx, profilemapping.Input{AccountID: s.run.discovery.AccountID, SourceDesign: *s.run.sourceDesign})
	if err != nil {
		return nil, err
	}
	data, err := marshal(result)
	if err != nil {
		return nil, err
	}
	if err := s.save(commandio.File{Path: "profile-mapping.json", Data: data}); err != nil {
		return nil, err
	}
	s.run.mapping = &result
	rows := []profilemapping.Mapping{}
	for _, m := range result.Mappings {
		if slices.Contains(s.run.selected, m.ResourceKind()+":"+m.ResourceID()) {
			rows = append(rows, m)
		}
	}
	findings := []profilemapping.Finding{}
	for _, f := range result.Findings {
		if slices.Contains(s.run.selected, f.ResourceKey) {
			findings = append(findings, f)
		}
	}
	return map[string]any{"mappings": rows, "findings": findings, "classic_datacenter": s.observedDatacenter()}, nil
}

// observedDatacenter returns the selected VMs' shared observed datacenter, or "" when unknown or mixed.
// Region and zone are never derived here; the operator supplies them.
func (s *Server) observedDatacenter() string {
	dc := ""
	for _, r := range s.run.discovery.Inventory.Resources {
		if !slices.Contains(s.run.selected, sourcedesign.ResourceKey(r)) {
			continue
		}
		if dc != "" && dc != r.DataCenter {
			return ""
		}
		dc = r.DataCenter
	}
	return dc
}

type targetRequest struct {
	Name              string   `json:"name"`
	Access            string   `json:"access"`
	ClassicDatacenter string   `json:"classic_datacenter"`
	Region            string   `json:"region"`
	Zone              string   `json:"zone"`
	AddressPrefix     string   `json:"address_prefix"`
	SubnetCIDR        string   `json:"subnet_cidr"`
	RangesReviewed    bool     `json:"ranges_reviewed"`
	PublicWorkloads   []string `json:"public_workloads"`
}

func (s *Server) targetDesign(ctx context.Context, body []byte) (any, error) {
	// A non-passing design may be retried with corrected requirements; a passing one is final.
	if s.run == nil || s.run.mapping == nil || s.run.target != nil {
		return nil, errOrder
	}
	var req targetRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, err
	}
	for _, key := range req.PublicWorkloads {
		if !slices.Contains(s.run.selected, key) {
			return nil, errInput
		}
	}
	if req.PublicWorkloads == nil {
		req.PublicWorkloads = []string{}
	}
	input := targetdesign.Input{SourceDesign: *s.run.sourceDesign, ProfileMapping: *s.run.mapping, Requirements: targetdesign.Requirements{
		AccountID: s.run.discovery.AccountID, Selected: slices.Clone(s.run.selected), Name: req.Name, Access: req.Access,
		Placement:     targetdesign.Placement{ClassicDatacenter: req.ClassicDatacenter, Region: req.Region, Zone: req.Zone},
		AddressPrefix: req.AddressPrefix, SubnetCIDR: req.SubnetCIDR, ClassicCIDRs: []string{}, OnPremCIDRs: []string{},
		RangesReviewed: req.RangesReviewed, PublicWorkloads: req.PublicWorkloads,
	}}
	result, err := s.stages.TargetDesign(ctx, input)
	if err != nil {
		return nil, err
	}
	if result.Status != "PASS" {
		// Not saved: the operator corrects the form and retries within this run.
		return map[string]any{"status": result.Status, "rules": result.Rules, "warnings": result.Warnings, "options": []any{}}, nil
	}
	if len(result.Options) != 2 {
		return nil, errOutput
	}
	data, err := marshal(result)
	if err != nil {
		return nil, err
	}
	files := []commandio.File{{Path: "design.json", Data: data}, {Path: "report.md", Data: []byte(result.Report)}}
	options := []map[string]any{}
	for i, o := range result.Options {
		name := fmt.Sprintf("diagram-option%d.svg", i+1)
		files = append(files, commandio.File{Path: name, Data: []byte(o.Diagram)})
		options = append(options, map[string]any{"id": o.ID, "name": o.Name, "diagram": name, "public_gateway": o.PublicGateway, "workloads": o.Workloads})
	}
	if err := s.save(files...); err != nil {
		return nil, err
	}
	s.run.target = &result
	sum := sha256.Sum256(data) // Binds the landing-zone request to the exact saved design bytes.
	s.run.designHash = hex.EncodeToString(sum[:])
	return map[string]any{"status": result.Status, "rules": result.Rules, "recommended": result.RecommendedOption, "warnings": result.Warnings, "options": options}, nil
}

func (s *Server) landingZone(ctx context.Context, body []byte) (any, error) {
	if s.run == nil || s.run.target == nil || s.run.request != nil {
		return nil, errOrder
	}
	var req struct {
		OptionID string              `json:"option_id"`
		Approved bool                `json:"approved"`
		Request  landingzone.Request `json:"request"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, err
	}
	if !req.Approved {
		return nil, errInput
	}
	var ref *landingzone.DesignReference
	for _, o := range s.run.target.Options {
		if o.ID == req.OptionID {
			ref = &landingzone.DesignReference{DesignSHA256: s.run.designHash, InputSHA256: s.run.target.InputHash, PolicyVersion: s.run.target.PolicyVersion, OptionID: o.ID, DiagramSHA256: o.DiagramHash}
		}
	}
	if ref == nil {
		return nil, errInput
	}
	input := landingzone.Input{Request: req.Request, Design: *ref, Approval: landingzone.Approval{Approved: true, Actor: s.cfg.Actor, ApprovedAt: s.cfg.Now().UTC()}}
	result, err := s.stages.LandingZone(ctx, input)
	if err != nil {
		return nil, err
	}
	data, err := marshal(result)
	if err != nil {
		return nil, err
	}
	if err := s.save(commandio.File{Path: "landing-zone-request.json", Data: data}); err != nil {
		return nil, err
	}
	s.run.request = &result
	return map[string]any{"status": result.Status, "execution": result.ExecutionStatus, "request": result.Request, "run": filepath.Base(s.run.dir), "provision_enabled": s.stages.PlanLandingZone != nil}, nil
}

// planLandingZone runs IBM CLI login and Terraform init/validate/plan once per run. It never applies.
func (s *Server) planLandingZone(ctx context.Context, body []byte) (any, error) {
	if s.stages.PlanLandingZone == nil {
		return nil, errDisabled
	}
	if s.run == nil || s.run.request == nil || s.run.planTried {
		return nil, errOrder
	}
	var p landingzoneprovision.Parameters
	if err := decodeStrict(body, &p); err != nil {
		return nil, err
	}
	// Invalid parameters are rejected before the plan directory exists, so the operator can retry.
	if err := landingzoneprovision.ValidateParameters(s.run.request.Request, p); err != nil {
		return nil, err
	}
	s.run.planTried = true // Prepare needs a fresh directory; a failed plan needs a new run.
	plan, err := s.stages.PlanLandingZone(ctx, *s.run.request, p, filepath.Join(s.run.dir, "terraform"))
	if err != nil {
		return nil, err
	}
	s.run.plan = plan
	return map[string]any{"account_id": plan.AccountID, "request": plan.Request, "parameters": plan.Parameters, "changes": plan.Changes, "digest": plan.Digest, "phrase": "apply " + plan.Digest}, nil
}

// applyLandingZone applies the saved plan once, only after the exact typed phrase.
func (s *Server) applyLandingZone(_ context.Context, body []byte) (any, error) {
	if s.stages.ApplyLandingZone == nil {
		return nil, errDisabled
	}
	if s.run == nil || s.run.plan == nil || s.run.applyTried {
		return nil, errOrder
	}
	var req struct {
		Phrase string `json:"phrase"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, err
	}
	if req.Phrase != "apply "+s.run.plan.Digest {
		return nil, errInput
	}
	s.run.applyTried = true // Never replay: an uncertain apply needs manual reconciliation.
	// Detached from the request so closing the browser cannot interrupt Terraform mid-apply.
	if err := s.stages.ApplyLandingZone(s.cfg.Context, s.run.plan, req.Phrase); err != nil {
		return nil, err
	}
	return map[string]any{"status": s.run.plan.Status, "run": filepath.Base(s.run.dir)}, nil
}

func (s *Server) artifact(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	entry, ok := artifacts[name]
	s.mu.Lock()
	dir := ""
	if s.run != nil {
		dir = s.run.dir
	}
	s.mu.Unlock()
	if !ok || dir == "" {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open(entry.path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = file.Close() }()
	w.Header().Set("Content-Type", entry.contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'")
	if !strings.HasSuffix(name, ".svg") {
		w.Header().Set("Content-Disposition", "attachment; filename="+name)
	}
	_, _ = io.Copy(w, file)
}
