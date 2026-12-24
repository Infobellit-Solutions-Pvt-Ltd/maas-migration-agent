package targetdesign

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign/hyperv"
)

func (a StageAgent) runHyperV(ctx context.Context, env stageagent.ExecutionEnvelope, base stageagent.ResultEnvelope, profile string, input stageagent.TargetDesignInput, disc stageagent.DiscoveryOutput, discSHA string, sdOut stageagent.SourceDesignOutput, sdSHA string, pmOut stageagent.ProfileMappingOutput, pmSHA string) (stageagent.ResultEnvelope, error) {
	if missingHyperVRequirements(input.Requirements) {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "missing_requirements", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "Hyper-V cluster requirements are incomplete", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}
	req := hyperv.RequirementsFromInput(input.Requirements.HyperV)
	vms := hyperv.VMsFromMapping(pmOut.Mappings)

	topoRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "targetdesign.hyperv_cluster_topology", map[string]any{
		"requirements": req, "vms": vms,
	})
	if err != nil {
		return failEnv(base, "hyperv_topology_failed"), err
	}
	var topo hyperv.Topology
	if err := decodeJSON(topoRaw, &topo); err != nil {
		return failEnv(base, "hyperv_topology_decode_failed"), nil
	}

	policy, err := hyperv.LoadPolicy()
	if err != nil {
		return failEnv(base, "hyperv_policy_unavailable"), nil
	}
	sizeRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "targetdesign.hyperv_size", map[string]any{
		"topology": topo, "policy": policy,
		"cpu_headroom_percent": policy.CPUHeadroomPercent, "memory_headroom_percent": policy.MemoryHeadroomPercent,
		"storage_headroom_percent": policy.StorageHeadroomPercent,
	})
	if err != nil {
		return failEnv(base, "hyperv_size_failed"), err
	}
	var sized struct {
		Evidence  hyperv.SizingEvidence `json:"evidence"`
		Placement []hyperv.Placement    `json:"placement"`
		Gaps      []hyperv.Gap          `json:"gaps"`
	}
	if err := decodeJSON(sizeRaw, &sized); err != nil {
		return failEnv(base, "hyperv_size_decode_failed"), nil
	}

	failRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "targetdesign.hyperv_failover_simulate", map[string]any{
		"topology": topo, "policy": policy, "placement": sized.Placement,
		"cpu_headroom_percent": policy.CPUHeadroomPercent, "memory_headroom_percent": policy.MemoryHeadroomPercent,
	})
	if err != nil {
		return failEnv(base, "hyperv_failover_failed"), err
	}
	var failover hyperv.FailoverReport
	if err := decodeJSON(failRaw, &failover); err != nil {
		return failEnv(base, "hyperv_failover_decode_failed"), nil
	}

	genRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "targetdesign.generate_options", map[string]any{
		"hyperv": true, "hyperv_requirements": req, "hyperv_vms": vms,
		"requirements": Requirements{Name: input.Requirements.HyperV.ClusterName},
	})
	if err != nil {
		return failEnv(base, "generate_options_failed"), err
	}
	hv, err := decodeHyperVResult(genRaw)
	if err != nil {
		return failEnv(base, "generate_decode_failed"), nil
	}
	if hv.Status == "NEEDS_INPUT" {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "missing_requirements", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "Hyper-V cluster design needs operator input", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}
	if hv.Status == "BLOCK" {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "hyperv_cluster_blocked", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "Hyper-V cluster alternatives could not be sized", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}

	diagramRefs := map[string]stageagent.ArtifactRef{}
	drawioRefs := map[string]stageagent.ArtifactRef{}
	for _, alt := range hv.Alternatives {
		if alt.Diagram == "" {
			continue
		}
		diagWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.write", map[string]any{
			"kind": stageagent.KindTargetDesignDiagram, "schema_name": stageagent.SchemaTargetDesignDiagram,
			"sensitivity": "restricted", "origin": "AGENT", "content_type": "image/svg+xml",
			"payload_text": alt.Diagram,
		})
		if err != nil {
			return failEnv(base, "diagram_write_failed"), err
		}
		diagramRefs[alt.ID] = artifactRefFromAny(diagWrite)
		if alt.Drawio != "" {
			dioWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.write", map[string]any{
				"kind": stageagent.KindTargetDesignDrawio, "schema_name": stageagent.SchemaTargetDesignDrawio,
				"sensitivity": "restricted", "origin": "AGENT", "content_type": "application/vnd.jgraph.mxfile",
				"payload_text": alt.Drawio,
			})
			if err != nil {
				return failEnv(base, "drawio_write_failed"), err
			}
			drawioRefs[alt.ID] = artifactRefFromAny(dioWrite)
		}
	}

	output := BuildHyperVStageOutput(input, hv, discSHA, sdSHA, pmSHA, diagramRefs, drawioRefs)
	outWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.write", map[string]any{
		"kind": stageagent.KindTargetDesignOutput, "schema_name": stageagent.SchemaTargetDesignOutput,
		"sensitivity": "normal", "origin": "AGENT", "payload": output,
	})
	if err != nil {
		return failEnv(base, "artifact_write_failed"), err
	}
	outRef := artifactRefFromAny(outWrite)
	base.Outcome = stageagent.OutcomeSucceeded
	base.Summary = "Hyper-V cluster alternatives generated"
	base.OutputSchema = stageagent.SchemaTargetDesignOutput
	base.OutputArtifactRef = outRef.ArtifactID
	base.OutputSHA256 = outRef.SHA256
	base.CompletedAt = time.Now().UTC()
	_ = disc
	_ = sdOut
	_ = failover
	return base, nil
}

func decodeJSON(raw any, dest any) error {
	b, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dest)
}

func decodeHyperVResult(raw any) (hyperv.Result, error) {
	switch v := raw.(type) {
	case hyperv.Result:
		return v, nil
	case *hyperv.Result:
		if v == nil {
			return hyperv.Result{}, errNilHyperV
		}
		return *v, nil
	}
	var out hyperv.Result
	return out, decodeJSON(raw, &out)
}

var errNilHyperV = errString("nil hyper-v result")

type errString string

func (e errString) Error() string { return string(e) }
