// Package terraform runs fixed IBM CLI and Terraform operations without shell interpolation.
package terraform

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ErrCommand is safe to display: subprocess diagnostics and credentials are discarded.
var ErrCommand = errors.New("IBM CLI or Terraform operation failed")

// Config keeps credentials inside this process adapter, outside agent inputs and files.
type Config struct {
	APIKey           string `json:"-"`
	Timeout          time.Duration
	MaxResponseBytes int
}

// Client owns a private temporary IBM CLI session until Close. It never retries.
type Client struct {
	key, home, terraform, ibmcloud string
	timeout                        time.Duration
	limit                          int
}

// NewClient resolves installed binaries without logging in or making requests.
func NewClient(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.APIKey) == "" || cfg.Timeout <= 0 || cfg.MaxResponseBytes <= 0 {
		return nil, ErrCommand
	}
	tf, err := exec.LookPath("terraform")
	if err != nil {
		return nil, ErrCommand
	}
	ibm, err := exec.LookPath("ibmcloud")
	if err != nil {
		return nil, ErrCommand
	}
	home, err := os.MkdirTemp("", "maas-ibm-session-")
	if err != nil {
		return nil, ErrCommand
	}
	return &Client{key: cfg.APIKey, home: home, terraform: tf, ibmcloud: ibm, timeout: cfg.Timeout, limit: cfg.MaxResponseBytes}, nil
}

// Close removes this adapter's CLI token cache, without touching the operator's login.
func (c *Client) Close() error {
	if os.RemoveAll(c.home) != nil {
		return ErrCommand
	}
	return nil
}

// Login authenticates an isolated CLI session using an environment-only API key.
func (c *Client) Login(ctx context.Context, dir, region, group string) error {
	_, err := c.run(ctx, dir, c.ibmcloud, []string{"login", "-a", "https://cloud.ibm.com", "-r", region, "-g", group, "-q"}, false)
	return err
}

// Account returns bounded account metadata for the operator's plan review.
func (c *Client) Account(ctx context.Context, dir string) ([]byte, error) {
	return c.run(ctx, dir, c.ibmcloud, []string{"account", "show", "--output", "JSON"}, true)
}

// Init installs the pinned provider in the isolated deployment directory.
func (c *Client) Init(ctx context.Context, dir string) error {
	_, err := c.run(ctx, dir, c.terraform, []string{"init", "-input=false", "-no-color"}, false)
	return err
}

// Validate checks the generated Terraform configuration.
func (c *Client) Validate(ctx context.Context, dir string) error {
	_, err := c.run(ctx, dir, c.terraform, []string{"validate", "-no-color"}, false)
	return err
}

// Plan creates one saved plan, not an implicit apply.
func (c *Client) Plan(ctx context.Context, dir string) error {
	_, err := c.run(ctx, dir, c.terraform, []string{"plan", "-input=false", "-no-color", "-lock-timeout=30s", "-out=tfplan"}, false)
	return err
}

// Show returns bounded machine-readable saved-plan data; callers must not log it raw.
func (c *Client) Show(ctx context.Context, dir string) ([]byte, error) {
	return c.run(ctx, dir, c.terraform, []string{"show", "-json", "tfplan"}, true)
}

// Apply applies only the saved plan after application authorization.
func (c *Client) Apply(ctx context.Context, dir string) error {
	_, err := c.run(ctx, dir, c.terraform, []string{"apply", "-input=false", "-no-color", "-lock-timeout=30s", "tfplan"}, false)
	return err
}

// Outputs reads resulting cloud IDs into a private bounded artifact.
func (c *Client) Outputs(ctx context.Context, dir string) ([]byte, error) {
	return c.run(ctx, dir, c.terraform, []string{"output", "-json"}, true)
}

type limitedBuffer struct {
	bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		b.overflow = true
		return 0, ErrCommand
	}
	return b.Buffer.Write(p)
}
func (c *Client) run(ctx context.Context, dir, binary string, args []string, capture bool) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = dir
	// Do not inherit TF_CLI_ARGS, TF_LOG, IBM traces or unrelated provider credentials.
	for _, name := range []string{"PATH", "HOME", "LANG", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "IC_API_KEY="+c.key, "IBMCLOUD_API_KEY="+c.key, "IBMCLOUD_HOME="+c.home, "IBMCLOUD_VERSION_CHECK=false", "IBMCLOUD_COLOR=false", "TF_IN_AUTOMATION=1", "CHECKPOINT_DISABLE=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
		}
		return nil
	}
	cmd.WaitDelay = 7 * time.Second
	out := &limitedBuffer{limit: c.limit}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if capture {
		cmd.Stdout = out
	}
	if err := cmd.Start(); err != nil {
		return nil, ErrCommand
	}
	done, watched := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watched)
		select {
		case <-done:
			return
		case <-ctx.Done():
		}
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-done:
			return
		case <-timer.C:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}()
	err := cmd.Wait()
	close(done)
	<-watched
	// The directory is private even while Terraform writes; enforce private artifact modes.
	for _, name := range []string{"tfplan", "terraform.tfstate", "terraform.tfstate.backup", ".terraform.lock.hcl"} {
		p := filepath.Join(dir, name)
		if info, e := os.Lstat(p); e == nil && info.Mode().IsRegular() {
			_ = os.Chmod(p, 0600)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || out.overflow {
		return nil, ErrCommand
	}
	return out.Bytes(), nil
}
