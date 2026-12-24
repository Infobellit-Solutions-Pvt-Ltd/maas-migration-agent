package workspace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzoneprovision"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
)

const fakeHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type fakes struct {
	target     targetdesign.Result
	gotTarget  targetdesign.Input
	gotCapture landingzone.Input
	planCalls  int
	applyCalls int
	applyErr   error
	applyCtx   context.Context
}

func newTestServer(t *testing.T, f *fakes) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	f.target = targetdesign.Result{Status: "PASS", InputHash: fakeHash, PolicyVersion: "v1", Options: []targetdesign.DesignSpec{
		{ID: "option1", Diagram: "<svg/>", DiagramHash: fakeHash}, {ID: "option2", Diagram: "<svg/>", DiagramHash: fakeHash},
	}}
	stages := Stages{
		Discover: func(context.Context) (discovery.Result, error) {
			return discovery.Result{AccountID: 7, Inventory: classic.Inventory{Resources: []classic.Resource{
				{ID: "1", Kind: "vm", Name: "b", DataCenter: "tor04"}, {ID: "2", Kind: "vm", Name: "a", DataCenter: "tor04"},
				{ID: "3", Kind: "vm", Name: "c", DataCenter: "dal10"}, {ID: "9", Kind: "vlan"},
			}}}, nil
		},
		SourceDesign: func(context.Context, discovery.Result) (sourcedesign.Result, error) {
			return sourcedesign.Result{Artifact: sourcedesign.Artifact{XML: "<mxfile/>"}}, nil
		},
		ProfileMapping: func(_ context.Context, in profilemapping.Input) (profilemapping.Result, error) {
			if in.AccountID != 7 {
				t.Errorf("account = %d", in.AccountID)
			}
			return profilemapping.Result{Mappings: []profilemapping.Mapping{
				{Resource: profilemapping.ResourceInfo{Kind: "vm", ID: "1"}, Mapping: profilemapping.MappingMeta{MappingStatus: "mapped"}},
				{Resource: profilemapping.ResourceInfo{Kind: "vm", ID: "3"}, Mapping: profilemapping.MappingMeta{MappingStatus: "mapped"}},
			}}, nil
		},
		TargetDesign: func(_ context.Context, in targetdesign.Input) (targetdesign.Result, error) {
			f.gotTarget = in
			return f.target, nil
		},
		LandingZone: func(_ context.Context, in landingzone.Input) (landingzone.Result, error) {
			f.gotCapture = in
			return landingzone.Result{Status: "captured", Request: in.Request, Design: in.Design, Approval: in.Approval}, nil
		},
		PlanLandingZone: func(_ context.Context, record landingzone.Result, p landingzoneprovision.Parameters, dir string) (*landingzoneprovision.Plan, error) {
			f.planCalls++
			if filepath.Base(dir) != "terraform" {
				t.Errorf("plan dir = %s", dir)
			}
			return &landingzoneprovision.Plan{Directory: dir, Status: "planned", AccountID: "acct", Request: record.Request, Parameters: p, Digest: "d1"}, nil
		},
		ApplyLandingZone: func(ctx context.Context, plan *landingzoneprovision.Plan, phrase string) error {
			f.applyCalls++
			f.applyCtx = ctx
			if phrase != "apply d1" {
				t.Errorf("phrase = %q", phrase)
			}
			if f.applyErr != nil {
				plan.Status = "reconciliation_required"
				return f.applyErr
			}
			plan.Status = "applied"
			return nil
		},
	}
	s, err := New(stages, Config{RunsDir: dir, Actor: "test", Now: func() time.Time { return time.Unix(0, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func call(t *testing.T, h http.Handler, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestWorkflowHappyPath(t *testing.T) {
	f := &fakes{}
	s, dir := newTestServer(t, f)
	h := s.Handler()
	code, out := call(t, h, "discovery", "{}")
	if code != 200 || len(out["vms"].([]any)) != 3 {
		t.Fatalf("discovery = %d %v", code, out)
	}
	if first := out["vms"].([]any)[0].(map[string]any)["name"]; first != "a" {
		t.Errorf("VMs not sorted by name: first = %v", first)
	}
	steps := []struct{ path, body string }{
		{"select", `{"count":2,"keys":["vm:1","vm:2"]}`},
		{"source-design", "{}"},
		{"profile-mapping", "{}"},
		{"target-design", `{"name":"n","access":"outbound_only","classic_datacenter":"tor04","region":"ca-tor","zone":"ca-tor-1","address_prefix":"10.240.0.0/16","subnet_cidr":"10.240.1.0/24","ranges_reviewed":true,"public_workloads":["vm:1"]}`},
		{"landing-zone", `{"option_id":"option2","approved":true,"request":{"target_type":"Autoprovision","region":"ca-tor","zone":"ca-tor-1","vpc_name":"v","subnet_name":"s","security_group_name":"g","public_ip":false}}`},
	}
	for _, st := range steps {
		code, out = call(t, h, st.path, st.body)
		if code != 200 {
			t.Fatalf("%s = %d %v", st.path, code, out)
		}
		if st.path == "profile-mapping" {
			if rows := out["mappings"].([]any); len(rows) != 1 {
				t.Errorf("mapping rows not filtered to selection: %v", rows)
			}
			if out["classic_datacenter"] != "tor04" {
				t.Errorf("datacenter = %v", out["classic_datacenter"])
			}
		}
	}
	req := f.gotTarget.Requirements
	if req.AccountID != 7 || strings.Join(req.Selected, ",") != "vm:1,vm:2" || req.Placement.Region != "ca-tor" {
		t.Errorf("requirements = %+v", req)
	}
	d := f.gotCapture.Design
	if d.OptionID != "option2" || len(d.DesignSHA256) != 64 || d.InputSHA256 != fakeHash || !f.gotCapture.Approval.Approved || f.gotCapture.Approval.Actor != "test" {
		t.Errorf("capture input = %+v", f.gotCapture)
	}
	runs, _ := os.ReadDir(dir)
	if len(runs) != 1 {
		t.Fatalf("runs = %d", len(runs))
	}
	for _, name := range []string{"discovery.json", "source-design.json", "source-design.drawio", "profile-mapping.json", "design.json", "report.md", "diagram-option1.svg", "diagram-option2.svg", "landing-zone-request.json"} {
		info, err := os.Stat(filepath.Join(dir, runs[0].Name(), name))
		if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if code, _ := call(t, h, "landing-zone", steps[4].body); code != http.StatusConflict {
		t.Errorf("second capture = %d, want 409", code)
	}
}

func TestSelectValidation(t *testing.T) {
	tests := []struct{ name, body string }{
		{"wrong count", `{"count":2,"keys":["vm:1"]}`},
		{"unknown vm", `{"count":1,"keys":["vm:404"]}`},
		{"not a vm", `{"count":1,"keys":["vlan:9"]}`},
		{"duplicate", `{"count":2,"keys":["vm:1","vm:1"]}`},
		{"zero", `{"count":0,"keys":[]}`},
		{"unknown field", `{"count":1,"keys":["vm:1"],"x":1}`},
		{"trailing json", `{"count":1,"keys":["vm:1"]} {}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestServer(t, &fakes{})
			h := s.Handler()
			call(t, h, "discovery", "{}")
			if code, _ := call(t, h, "select", tc.body); code != http.StatusBadRequest {
				t.Errorf("code = %d, want 400", code)
			}
		})
	}
}

func TestStageOrder(t *testing.T) {
	for _, path := range []string{"select", "source-design", "profile-mapping", "target-design", "landing-zone"} {
		t.Run(path, func(t *testing.T) {
			s, _ := newTestServer(t, &fakes{})
			if code, _ := call(t, s.Handler(), path, "{}"); code != http.StatusConflict {
				t.Errorf("code = %d, want 409", code)
			}
		})
	}
}

func TestNonPassingTargetDesignCanBeRetried(t *testing.T) {
	f := &fakes{}
	s, _ := newTestServer(t, f)
	h := s.Handler()
	for _, st := range []struct{ path, body string }{{"discovery", "{}"}, {"select", `{"count":1,"keys":["vm:1"]}`}, {"source-design", "{}"}, {"profile-mapping", "{}"}} {
		if code, out := call(t, h, st.path, st.body); code != 200 {
			t.Fatalf("%s = %d %v", st.path, code, out)
		}
	}
	pass := f.target
	f.target = targetdesign.Result{Status: "NEEDS_INPUT"}
	if code, out := call(t, h, "target-design", `{"name":"n"}`); code != 200 || out["status"] != "NEEDS_INPUT" {
		t.Fatalf("needs input = %d %v", code, out)
	}
	if code, _ := call(t, h, "landing-zone", `{"option_id":"option1","approved":true,"request":{}}`); code != http.StatusConflict {
		t.Errorf("capture after non-pass = %d, want 409", code)
	}
	f.target = pass
	if code, out := call(t, h, "target-design", `{"name":"n"}`); code != 200 || out["status"] != "PASS" {
		t.Fatalf("retry = %d %v", code, out)
	}
	if code, _ := call(t, h, "target-design", `{"name":"n"}`); code != http.StatusConflict {
		t.Errorf("second passing design = %d, want 409", code)
	}
}

func TestTargetDesignRejectsPublicWorkloadOutsideSelection(t *testing.T) {
	s, _ := newTestServer(t, &fakes{})
	h := s.Handler()
	for _, st := range []struct{ path, body string }{{"discovery", "{}"}, {"select", `{"count":1,"keys":["vm:1"]}`}, {"source-design", "{}"}, {"profile-mapping", "{}"}} {
		call(t, h, st.path, st.body)
	}
	if code, _ := call(t, h, "target-design", `{"public_workloads":["vm:3"]}`); code != http.StatusBadRequest {
		t.Errorf("code = %d, want 400", code)
	}
}

func TestLocalOnlyGuards(t *testing.T) {
	s, _ := newTestServer(t, &fakes{})
	h := s.Handler()
	tests := []struct {
		name, method, url, contentType string
		want                           int
	}{
		{"rebinding host", http.MethodGet, "http://evil.example/", "", http.StatusForbidden},
		{"form post", http.MethodPost, "http://127.0.0.1/api/discovery", "application/x-www-form-urlencoded", http.StatusUnsupportedMediaType},
		{"index", http.MethodGet, "http://localhost:8080/", "", http.StatusOK},
		{"unlisted artifact", http.MethodGet, "http://127.0.0.1/api/artifact/secret.txt", "", http.StatusNotFound},
		{"artifact before run", http.MethodGet, "http://127.0.0.1/api/artifact/discovery.json", "", http.StatusNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.url, strings.NewReader("{}"))
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("code = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestStageErrorsAreSafe(t *testing.T) {
	s, _ := newTestServer(t, &fakes{})
	s.stages.Discover = func(context.Context) (discovery.Result, error) {
		return discovery.Result{}, &os.PathError{Op: "open", Path: "/secret/inventory.json", Err: os.ErrPermission}
	}
	code, out := call(t, s.Handler(), "discovery", "{}")
	if code != http.StatusInternalServerError || strings.Contains(out["error"].(string), "secret") {
		t.Errorf("error = %d %v", code, out)
	}
}

func TestBusyStageIsRejected(t *testing.T) {
	s, _ := newTestServer(t, &fakes{})
	s.mu.Lock()
	defer s.mu.Unlock()
	if code, _ := call(t, s.Handler(), "discovery", "{}"); code != http.StatusConflict {
		t.Errorf("code = %d, want 409", code)
	}
}

const (
	lzRequest = `{"option_id":"option1","approved":true,"request":{"target_type":"Autoprovision","region":"ca-tor","zone":"ca-tor-1","vpc_name":"v","subnet_name":"s","security_group_name":"g","public_ip":false}}`
	lzParams  = `{"resource_group":"Default","network_cidr":"10.240.0.0/16","subnet_cidr":"10.240.1.0/24"}`
)

// captured runs every stage up to a saved landing-zone request.
func captured(t *testing.T, f *fakes) (*Server, http.Handler) {
	t.Helper()
	s, _ := newTestServer(t, f)
	h := s.Handler()
	for _, st := range []struct{ path, body string }{{"discovery", "{}"}, {"select", `{"count":1,"keys":["vm:1"]}`}, {"source-design", "{}"}, {"profile-mapping", "{}"}, {"target-design", `{"name":"n"}`}, {"landing-zone", lzRequest}} {
		if code, out := call(t, h, st.path, st.body); code != 200 {
			t.Fatalf("%s = %d %v", st.path, code, out)
		}
	}
	return s, h
}

func TestProvisionPlanAndApply(t *testing.T) {
	f := &fakes{}
	_, h := captured(t, f)
	if code, _ := call(t, h, "lz-apply", `{"phrase":"apply d1"}`); code != http.StatusConflict {
		t.Errorf("apply before plan = %d, want 409", code)
	}
	code, out := call(t, h, "lz-plan", lzParams)
	if code != 200 || out["phrase"] != "apply d1" || out["account_id"] != "acct" {
		t.Fatalf("plan = %d %v", code, out)
	}
	if code, _ := call(t, h, "lz-plan", lzParams); code != http.StatusConflict {
		t.Errorf("second plan = %d, want 409", code)
	}
	if code, _ := call(t, h, "lz-apply", `{"phrase":"apply d2"}`); code != http.StatusBadRequest || f.applyCalls != 0 {
		t.Errorf("wrong phrase = %d, apply calls %d", code, f.applyCalls)
	}
	if code, out := call(t, h, "lz-apply", `{"phrase":"apply d1"}`); code != 200 || out["status"] != "applied" {
		t.Fatalf("apply = %d %v", code, out)
	}
	if code, _ := call(t, h, "lz-apply", `{"phrase":"apply d1"}`); code != http.StatusConflict || f.applyCalls != 1 {
		t.Errorf("second apply = %d, apply calls %d", code, f.applyCalls)
	}
}

func TestProvisionRejectsInvalidParametersBeforePlanning(t *testing.T) {
	f := &fakes{}
	_, h := captured(t, f)
	for _, body := range []string{
		`{"resource_group":"Default","network_cidr":"10.240.0.0/16","subnet_cidr":"10.9.1.0/24"}`, // subnet outside prefix
		`{"resource_group":"","network_cidr":"10.240.0.0/16","subnet_cidr":"10.240.1.0/24"}`,
		`{"resource_group":"Default","network_cidr":"10.240.0.0/16","subnet_cidr":"10.240.1.0/24","x":1}`,
	} {
		if code, _ := call(t, h, "lz-plan", body); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", body, code)
		}
	}
	if f.planCalls != 0 {
		t.Fatalf("plan called %d times", f.planCalls)
	}
	if code, _ := call(t, h, "lz-plan", lzParams); code != 200 {
		t.Errorf("valid plan after invalid attempts = %d", code)
	}
}

func TestProvisionReconcileLocksRun(t *testing.T) {
	f := &fakes{applyErr: landingzoneprovision.ErrReconcile}
	_, h := captured(t, f)
	call(t, h, "lz-plan", lzParams)
	code, out := call(t, h, "lz-apply", `{"phrase":"apply d1"}`)
	if code != http.StatusInternalServerError || !strings.Contains(out["error"].(string), "Do not retry") {
		t.Fatalf("reconcile = %d %v", code, out)
	}
	if code, _ := call(t, h, "lz-apply", `{"phrase":"apply d1"}`); code != http.StatusConflict || f.applyCalls != 1 {
		t.Errorf("retry after reconcile = %d, apply calls %d", code, f.applyCalls)
	}
}

func TestProvisionApplyOutlivesRequest(t *testing.T) {
	f := &fakes{}
	_, h := captured(t, f)
	call(t, h, "lz-plan", lzParams)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // The browser has gone away.
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/lz-apply", strings.NewReader(`{"phrase":"apply d1"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if f.applyCalls != 1 || f.applyCtx == nil || f.applyCtx.Err() != nil {
		t.Errorf("apply ran with a cancelled request context: calls=%d", f.applyCalls)
	}
}

func TestProvisionDisabledWithoutKey(t *testing.T) {
	s, h := captured(t, &fakes{})
	s.stages.PlanLandingZone, s.stages.ApplyLandingZone = nil, nil
	if code, _ := call(t, h, "lz-plan", lzParams); code != http.StatusServiceUnavailable {
		t.Errorf("plan = %d, want 503", code)
	}
	if _, err := New(Stages{PlanLandingZone: s.stages.PlanLandingZone}, Config{}); err == nil {
		t.Error("New accepted an incomplete configuration")
	}
}

func TestTerraformStateIsNeverServed(t *testing.T) {
	_, h := captured(t, &fakes{})
	for _, name := range []string{"terraform.tfstate", "terraform%2Fterraform.tfstate", "apply-approval.json", "terraform.tfvars.json"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/artifact/"+name, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", name, rec.Code)
		}
	}
}
