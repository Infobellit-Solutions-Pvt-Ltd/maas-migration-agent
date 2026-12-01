// Package landingzone captures proposed landing-zone inputs without cloud operations.
package landingzone

import (
	"errors"
	"time"
)

// Safe categories contain no submitted values or dependency diagnostics.
var (
	ErrInvalidInput = errors.New("invalid landing-zone input")
	ErrApproval     = errors.New("local design confirmation is required")
	ErrLimit        = errors.New("landing-zone capture limit exceeded")
	ErrGeneration   = errors.New("landing-zone capture failed")
)

// Config requires positive execution and byte bounds; human prompts are outside them.
type Config struct {
	Timeout                       time.Duration
	MaxInputBytes, MaxOutputBytes int
}

// Request holds proposed names, not existing cloud resource identifiers.
type Request struct {
	TargetType        string `json:"target_type"`
	Region            string `json:"region"`
	Zone              string `json:"zone"`
	VPCName           string `json:"vpc_name"`
	SubnetName        string `json:"subnet_name"`
	SecurityGroupName string `json:"security_group_name"`
	PublicIP          bool   `json:"public_ip"`
}

// DesignReference binds local review to exact saved bytes, not authenticated authorship.
type DesignReference struct {
	DesignSHA256  string `json:"design_sha256"`
	InputSHA256   string `json:"input_sha256"`
	PolicyVersion string `json:"policy_version"`
	OptionID      string `json:"option_id"`
	DiagramSHA256 string `json:"diagram_sha256"`
}

// Approval records a local operator confirmation; it never authorizes cloud creation.
type Approval struct {
	Approved   bool      `json:"approved"`
	Actor      string    `json:"actor"`
	ApprovedAt time.Time `json:"approved_at"`
}

// Input contains no credential, provider client or framework object.
type Input struct {
	Request  Request         `json:"request"`
	Design   DesignReference `json:"target_design"`
	Approval Approval        `json:"design_approval"`
}

// Result is a captured, unsynchronized request, with no Terraform execution.
type Result struct {
	Version          string          `json:"version"`
	Status           string          `json:"status"`
	DesignSyncStatus string          `json:"design_sync_status"`
	ExecutionStatus  string          `json:"execution_status"`
	Request          Request         `json:"request"`
	Design           DesignReference `json:"target_design"`
	Approval         Approval        `json:"design_approval"`
}

// FieldError names an allowlisted field needing correction, never its supplied value.
type FieldError struct{ Field string }

func (e *FieldError) Error() string { return "invalid landing-zone field" }
func (e *FieldError) Unwrap() error { return ErrInvalidInput }
