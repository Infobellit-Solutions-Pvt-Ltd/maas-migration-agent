package starwind

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func (e *Engine) livePrecheck(ctx context.Context, req MigrateRequest) (PrecheckResult, error) {
	secrets, err := ResolveSecrets(req.SecretHandles)
	if err != nil {
		return PrecheckResult{}, err
	}
	if e.cfg.ScriptPath == "" {
		return PrecheckResult{}, errors.New("live_mode_unavailable: MAAS_STARWIND_SCRIPT is required for live mode")
	}
	raw, err := e.runController(ctx, "precheck", req, secrets)
	if err != nil {
		return PrecheckResult{}, err
	}
	var out PrecheckResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return PrecheckResult{}, fmt.Errorf("starwind live precheck output invalid: %w", err)
	}
	out.Mode = ModeLive
	if out.SourceVMID == "" {
		out.SourceVMID = req.SourceVMID
	}
	return out, nil
}

func (e *Engine) liveMigrate(ctx context.Context, req MigrateRequest) (MigrateResult, error) {
	secrets, err := ResolveSecrets(req.SecretHandles)
	if err != nil {
		return MigrateResult{}, err
	}
	if e.cfg.ScriptPath == "" {
		return MigrateResult{}, errors.New("live_mode_unavailable: MAAS_STARWIND_SCRIPT is required for live mode")
	}
	raw, err := e.runController(ctx, "migrate", req, secrets)
	if err != nil {
		return MigrateResult{}, err
	}
	var out MigrateResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return MigrateResult{}, fmt.Errorf("starwind live migrate output invalid: %w", err)
	}
	out.Mode = ModeLive
	if out.SourceVMID == "" {
		out.SourceVMID = req.SourceVMID
	}
	return out, nil
}

// runController invokes the non-interactive StarWind controller wrapper, passing
// credentials strictly via process environment (never CLI args or returned output).
func (e *Engine) runController(ctx context.Context, op string, req MigrateRequest, secrets ResolvedSecrets) ([]byte, error) {
	specBytes, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	args := []string{e.cfg.ScriptPath, "--no-tmux", "--non-interactive", "--op", op}
	if op == "precheck" {
		args = append(args, "--precheck")
	}
	cmd := exec.CommandContext(ctx, "bash", args...)
	cmd.Stdin = bytes.NewReader(specBytes)
	cmd.Env = append(os.Environ(),
		"MAAS_VCENTER_HOST="+secrets.VCenterHost,
		"MAAS_VCENTER_USER="+secrets.VCenterUser,
		"MAAS_VCENTER_PASSWORD="+secrets.VCenterPass,
		"MAAS_HYPERV_HOST="+secrets.HyperVHost,
		"MAAS_HYPERV_USER="+secrets.HyperVUser,
		"MAAS_HYPERV_PASSWORD="+secrets.HyperVPass,
		"MAAS_HYPERV_GUEST_USER="+secrets.GuestUser,
		"MAAS_HYPERV_GUEST_PASSWORD="+secrets.GuestPass,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("starwind live %s failed: %s", op, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}
