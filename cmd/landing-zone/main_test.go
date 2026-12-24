package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
)

const form = "2\nyes\n\nca-tor\nca-tor-1\ntor-lz-vpc\ntor-lz-windows-1\ntor-lz-windows-sg\nNO\n"

func setup(t *testing.T) []string {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.Mkdir("design", 0700); err != nil {
		t.Fatal(err)
	}
	result := targetdesign.Result{Status: "PASS", PolicyVersion: "target-design-v3", InputHash: strings.Repeat("a", 64)}
	for _, id := range []string{"option1", "option2"} {
		data := []byte("<svg/>")
		if err := os.WriteFile(filepath.Join("design", "diagram-"+id+".svg"), data, 0600); err != nil {
			t.Fatal(err)
		}
		result.Options = append(result.Options, targetdesign.DesignSpec{ID: id, DiagramHash: fmt.Sprintf("%x", sha256.Sum256(data))})
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("design/design.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	return []string{"-design", "design/design.json", "-out", "request"}
}
func cmd(input string) (command, *bytes.Buffer, *bytes.Buffer) {
	out, stderr := new(bytes.Buffer), new(bytes.Buffer)
	return command{stdin: io.NopCloser(strings.NewReader(input)), stdout: out, stderr: stderr, newRunner: composeRunner}, out, stderr
}
func TestCaptureSavedDesignAndPermissions(t *testing.T) {
	args := setup(t)
	t.Setenv("IBM_API_KEY", "")
	t.Setenv("GROQ_API_KEY", "")
	c, _, stderr := cmd(form)
	if code := c.run(t.Context(), args); code != 0 {
		t.Fatal(code, stderr.String())
	}
	var result landingzone.Result
	if commandio.ReadJSON("request/landing-zone-request.json", 64<<10, &result) != nil || result.Design.OptionID != "option2" || result.Request.Region != "ca-tor" || result.Request.PublicIP {
		t.Fatal("wrong request")
	}
	for path, mode := range map[string]os.FileMode{"request": 0700, "request/landing-zone-request.json": 0600} {
		info, err := os.Stat(path)
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != mode) {
			t.Fatal("permissions", err)
		}
	}
	if code := c.run(t.Context(), args); code != 1 {
		t.Fatal("overwrote request")
	}
}
func TestDeclineEOFArgumentsAndOutputLimits(t *testing.T) {
	args := setup(t)
	for _, tt := range []struct {
		text, out string
		code      int
	}{{"1\nno\n", "decline", 0}, {"1\nyes\n", "eof", 1}} {
		c, _, _ := cmd(tt.text)
		args[len(args)-1] = tt.out
		if code := c.run(t.Context(), args); code != tt.code {
			t.Fatal(code)
		}
		if _, err := os.Stat(tt.out); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("incomplete request directory created")
		}
	}
	c, _, _ := cmd(form)
	for _, bad := range [][]string{nil, {"-unknown"}, {"-design", "design/design.json", "-out", "../escape"}, {"-design", "design/design.json", "-timeout", "0"}} {
		if code := c.run(t.Context(), bad); code != 2 {
			t.Fatal(code)
		}
	}
	if code := c.run(t.Context(), []string{"-h"}); code != 0 {
		t.Fatal(code)
	}
	args[len(args)-1] = "small"
	if code := c.run(t.Context(), append(args, "-max-output-bytes", "1")); code != 1 {
		t.Fatal(code)
	}
	if _, err := os.Stat("small"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("oversized output persisted")
	}
}

func TestProvisionExistingRequestWithFakeBinaries(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	planJSON, err := os.ReadFile(filepath.Join(root, "../../internal/landingzoneprovision/testdata/mock-plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	args := setup(t)
	c, _, stderr := cmd(form)
	if c.run(t.Context(), args) != 0 {
		t.Fatal(stderr.String())
	}
	t.Setenv("IBM_API_KEY", "")
	c, _, stderr = cmd("")
	provisionArgs := []string{"-request", "request/landing-zone-request.json", "-provision", "-terraform-dir", filepath.Join(root, "../../ibm-vpc-terraform")}
	if c.run(t.Context(), provisionArgs) != 1 || !strings.Contains(stderr.String(), "IBM_API_KEY") {
		t.Fatal("missing key not rejected")
	}
	if _, err := os.Stat("request/terraform"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created workspace without key")
	}
	if runtime.GOOS == "windows" {
		t.Skip("fake POSIX shell binaries require /bin/sh")
	}
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncase \"$1\" in\naccount) printf '{\"account_id\":\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"}';;\ninit) printf pinned > .terraform.lock.hcl;;\nplan) printf binary-plan > tfplan;;\nshow) cat <<'END_PLAN'\n" + string(planJSON) + "\nEND_PLAN\n;;\napply) exit 99;;\nesac\n"
	for _, name := range []string{"ibmcloud", "terraform"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("IBM_API_KEY", "fake-test-key")
	c, out, stderr := cmd("Default\n10.240.0.0/16\n10.240.1.0/24\nno\n")
	if c.run(t.Context(), provisionArgs) != 0 {
		t.Fatal(stderr.String())
	}
	if !strings.Contains(out.String(), "creation not approved") || strings.Contains(out.String(), "fake-test-key") {
		t.Fatal("wrong or unsafe summary")
	}
	var status struct {
		Status string `json:"status"`
	}
	if commandio.ReadJSON("request/terraform/execution-status.json", 4096, &status) != nil || status.Status != "planned" {
		t.Fatal("unexpected execution state")
	}
	if _, err := os.Stat("request/terraform/apply-approval.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("applied without approval")
	}
}

func TestExecutionFlagValidation(t *testing.T) {
	c, _, _ := cmd("")
	for _, args := range [][]string{
		{"-request", "saved.json"},
		{"-request", "saved.json", "-design", "design.json", "-provision"},
		{"-design", "design.json", "-provision", "-operation-timeout", "0"},
	} {
		if c.run(t.Context(), args) != 2 {
			t.Fatal("invalid combination accepted")
		}
	}
}
