package agentsorch_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery/vmware"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/google/uuid"
	"github.com/vmware/govmomi/simulator"
	"github.com/xuri/excelize/v2"
)

func rvtoolsWorkbook(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	sheets := map[string][][]any{
		"vInfo": {
			{"VM", "Powerstate", "Template", "CPUs", "Memory", "Firmware", "OS according to the configuration file", "Datacenter", "Cluster", "Host", "VM ID", "VM UUID", "VI SDK Server"},
			{"web01", "poweredOn", "False", 4, 8192, "efi", "Ubuntu Linux (64-bit)", "DC1", "Prod", "esx01", "vm-1", "uuid-1", "vc01"},
			{"db01", "poweredOff", "False", 8, 16384, "bios", "Microsoft Windows Server 2019 (64-bit)", "DC1", "Prod", "esx01", "vm-2", "uuid-2", "vc01"},
		},
		"vDisk": {
			{"VM", "Disk", "Disk Key", "Capacity MiB", "Thin", "Path", "VM ID", "VM UUID", "VI SDK Server"},
			{"web01", "Hard disk 1", 2000, 40960, "True", "[ds1] web01/web01.vmdk", "vm-1", "uuid-1", "vc01"},
			{"db01", "Hard disk 1", 2000, 61440, "False", "[ds1] db01/db01.vmdk", "vm-2", "uuid-2", "vc01"},
		},
		"vNetwork": {
			{"VM", "NIC label", "Adapter", "Network", "Connected", "Mac Address", "VM ID", "VM UUID", "VI SDK Server"},
			{"web01", "Network adapter 1", "Vmxnet3", "VM-Net", "True", "00:50:56:00:00:01", "vm-1", "uuid-1", "vc01"},
			{"db01", "Network adapter 1", "Vmxnet3", "VM-Net", "True", "00:50:56:00:00:02", "vm-2", "uuid-2", "vc01"},
		},
		"vHost":      {{"Host", "Datacenter", "Cluster", "# Cores", "# Memory", "VI SDK Server"}, {"esx01", "DC1", "Prod", 16, 262144, "vc01"}},
		"vDatastore": {{"Name", "Type", "Capacity MiB", "Free MiB", "VI SDK Server"}, {"ds1", "VMFS", 1048576, 524288, "vc01"}},
		"vPort":      {{"Host", "Port Group", "Switch", "VLAN", "VI SDK Server"}, {"esx01", "VM-Net", "vSwitch0", 120, "vc01"}},
		"vSource":    {{"Name", "Fullname", "API type", "Version", "VI SDK Server", "VI SDK UUID"}, {"VMware vCenter Server", "VMware vCenter Server 8.0.3", "VirtualCenter", "8.0.3", "vc01", "vc-uuid-1"}},
		"vMetaData":  {{"RVTools major version", "RVTools version", "xlsx creation datetime", "Server"}, {"4.8", "4.8.2.1", "2026/11/02 15:23:00", "vc01"}},
	}
	first := true
	for name, rows := range sheets {
		if first {
			_ = f.SetSheetName("Sheet1", name)
			first = false
		} else {
			_, _ = f.NewSheet(name)
		}
		for r, values := range rows {
			cell, _ := excelize.CoordinatesToCellName(1, r+1)
			_ = f.SetSheetRow(name, cell, &values)
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func vmwareSetup(t *testing.T, mode string, endpoint *vmware.Endpoint, sourceVMs []string) (*store.Memory, *agentsorch.Orchestrator, string, string, string) {
	t.Helper()
	mem := store.NewMemory()
	tenantID, userID := uuid.NewString(), uuid.NewString()
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: tenantID, Status: store.TenantActive})
	_ = mem.CreateUser(t.Context(), store.User{ID: userID, Subject: userID})
	agent, err := discovery.NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	deps := toolgateway.DiscoveryDeps{
		Classic: fakeClassic{inv: richInventory()}, Managed: fakeManaged{}, Analyzer: agent,
		Resolve: func(context.Context, string) (string, error) { return "test-key", nil },
		ResolveVCenter: func(_ context.Context, ref string) (vmware.Endpoint, error) {
			if endpoint == nil {
				return vmware.Endpoint{}, vmware.ErrCredentialsMissing
			}
			return *endpoint, nil
		},
	}
	orch, _, _ := agentsorch.WireDiscovery(mem, deps)
	projectID := uuid.NewString()
	if err := orch.BootstrapProjectWithPlatform(t.Context(), tenantID, projectID, "vmware", mode, "vc-lab", 0, sourceVMs, userID, "", stageagent.PlatformVMware); err != nil {
		t.Fatal(err)
	}
	return mem, orch, tenantID, projectID, userID
}

func outputOf(t *testing.T, mem *store.Memory, tenantID, id string) stageagent.DiscoveryOutput {
	t.Helper()
	art, err := mem.GetArtifact(t.Context(), tenantID, id)
	if err != nil {
		t.Fatal(err)
	}
	var out stageagent.DiscoveryOutput
	if err := json.Unmarshal(art.PayloadJSON, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func assertActiveHandoffs(t *testing.T, mem *store.Memory, tenantID, projectID, artifactID string) {
	t.Helper()
	handoffs, err := mem.ListHandoffs(t.Context(), tenantID, projectID)
	if err != nil {
		t.Fatal(err)
	}
	targets := map[string]bool{}
	for _, h := range handoffs {
		if h.FromStage == stageagent.StageDiscovery && h.Status == store.HandoffActive && h.ArtifactID == artifactID {
			targets[h.ToStage] = true
		}
	}
	if !targets["SOURCE_DESIGN"] || !targets["TARGET_DESIGN"] {
		t.Fatalf("active discovery handoffs missing: %+v", handoffs)
	}
}

func TestRVToolsImportHandoff(t *testing.T) {
	mem, orch, tenantID, projectID, userID := vmwareSetup(t, stageagent.ModeGuided, nil, nil)
	data := rvtoolsWorkbook(t)
	wbID, _, det, err := orch.ImportRVTools(t.Context(), tenantID, projectID, 0, "export.xlsx", data, "", userID, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if det.RVToolsVersion != "4.8.2.1" {
		t.Fatalf("version = %q", det.RVToolsVersion)
	}
	wb, _ := mem.GetArtifact(t.Context(), tenantID, wbID)
	if !bytes.Equal(wb.PayloadBytes, data) || wb.Kind != stageagent.KindRVToolsWorkbook {
		t.Fatal("original workbook bytes were not preserved")
	}

	exec, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exec.ValidationVerdict != stageagent.VerdictAccepted {
		vals, _ := mem.LatestValidation(t.Context(), tenantID, mustStage(t, mem, tenantID, projectID))
		t.Fatalf("verdict=%s outcome=%s failure=%s report=%s", exec.ValidationVerdict, exec.Outcome, exec.FailureCategory, string(vals.Report))
	}
	out := outputOf(t, mem, tenantID, exec.OutputArtifactID)
	if out.Platform != stageagent.PlatformVMware || out.SourceKind != inventory.SourceRVTools || out.CanonicalInventory == nil || len(out.CanonicalInventory.VMs()) != 2 {
		t.Fatalf("output = platform %s source %s", out.Platform, out.SourceKind)
	}
	if out.RVToolsReportRef == nil {
		t.Fatal("import report reference missing")
	}
	report, err := orch.RVToolsReport(t.Context(), tenantID, projectID, wbID)
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		RVToolsVersion string   `json:"rvtools_version"`
		MissingSheets  []string `json:"missing_sheets"`
	}
	_ = json.Unmarshal(report.PayloadJSON, &rep)
	if rep.RVToolsVersion != "4.8.2.1" {
		t.Fatalf("report = %s", report.PayloadJSON)
	}

	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	if st.State != store.StageAwaitingApproval {
		t.Fatalf("guided state = %s", st.State)
	}
	art, _ := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	if _, err := orch.ApproveDiscovery(t.Context(), tenantID, projectID, art.ID, art.Version, art.SHA256, userID); err != nil {
		t.Fatal(err)
	}
	assertActiveHandoffs(t, mem, tenantID, projectID, art.ID)
}

func mustStage(t *testing.T, mem *store.Memory, tenantID, projectID string) string {
	t.Helper()
	st, err := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	if err != nil {
		t.Fatal(err)
	}
	return st.ID
}

func TestRVToolsRejectsNonExport(t *testing.T) {
	_, orch, tenantID, projectID, userID := vmwareSetup(t, stageagent.ModeGuided, nil, nil)
	f := excelize.NewFile()
	_ = f.SetSheetName("Sheet1", "Budget")
	var buf bytes.Buffer
	_ = f.Write(&buf)
	if _, _, _, err := orch.ImportRVTools(t.Context(), tenantID, projectID, 0, "budget.xlsx", buf.Bytes(), "", userID, false, false); err == nil {
		t.Fatal("non-RVTools workbook accepted")
	}
}

func simulatorEndpoint(t *testing.T, password string) vmware.Endpoint {
	t.Helper()
	model := simulator.VPX()
	if err := model.Create(); err != nil {
		t.Fatal(err)
	}
	model.Service.TLS = new(tls.Config)
	model.Service.Listen = &url.URL{User: url.UserPassword("migration-ro@vsphere.local", "read-only-secret")}
	server := model.Service.NewServer()
	t.Cleanup(func() {
		server.Close()
		model.Remove()
	})
	port, _ := strconv.Atoi(server.URL.Port())
	conn, err := tls.Dial("tcp", server.URL.Host, &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // reads simulator certificate
	if err != nil {
		t.Fatal(err)
	}
	fp := vmware.CertFingerprint(conn.ConnectionState().PeerCertificates[0])
	_ = conn.Close()
	if password == "" {
		password = "read-only-secret"
	}
	return vmware.Endpoint{Host: server.URL.Hostname(), Port: port, User: "migration-ro@vsphere.local", Password: password, CertFingerprint: fp}
}

func TestVCenterLiveHandoff(t *testing.T) {
	ep := simulatorEndpoint(t, "")
	mem, orch, tenantID, projectID, userID := vmwareSetup(t, stageagent.ModeAutonomous, &ep, nil)
	exec, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exec.ValidationVerdict != stageagent.VerdictAccepted {
		t.Fatalf("verdict=%s outcome=%s failure=%s", exec.ValidationVerdict, exec.Outcome, exec.FailureCategory)
	}
	out := outputOf(t, mem, tenantID, exec.OutputArtifactID)
	if out.SourceKind != inventory.SourceVCenter || out.CanonicalInventory == nil || len(out.CanonicalInventory.VMs()) == 0 || out.RawEvidenceRef == nil {
		t.Fatalf("output source=%s raw=%v", out.SourceKind, out.RawEvidenceRef)
	}
	if out.CanonicalInventory.Extensions.VMware == nil || !out.CanonicalInventory.Extensions.VMware.VCenter.IsVCenter() {
		t.Fatal("VMware extension missing vCenter identity")
	}
	raw, err := mem.GetArtifact(t.Context(), tenantID, out.RawEvidenceRef.ArtifactID)
	if err != nil || raw.Kind != stageagent.KindVMwareRawInventory {
		t.Fatalf("raw evidence artifact: %v %+v", err, raw.Kind)
	}
	if bytes.Contains(raw.PayloadBytes, []byte("read-only-secret")) {
		t.Fatal("credential leaked into raw evidence")
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	if st.State != store.StageCompleted {
		t.Fatalf("state = %s", st.State)
	}
	assertActiveHandoffs(t, mem, tenantID, projectID, exec.OutputArtifactID)
}

func TestVCenterLoginFailureIsAccessFailure(t *testing.T) {
	ep := simulatorEndpoint(t, "wrong-password")
	mem, orch, tenantID, projectID, userID := vmwareSetup(t, stageagent.ModeGuided, &ep, nil)
	exec, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exec.FailureCategory != "credentials_rejected" {
		t.Fatalf("failure category = %q outcome=%s", exec.FailureCategory, exec.Outcome)
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	if st.State != store.StageAwaitingInput {
		t.Fatalf("state = %s", st.State)
	}
}

func TestSampleRVToolsAssets(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "assets", "*.xlsx"))
	if len(files) == 0 {
		t.Skip("no sample RVTools workbooks in assets")
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		mem, orch, tenantID, projectID, userID := vmwareSetup(t, stageagent.ModeGuided, nil, nil)
		if _, _, _, err := orch.ImportRVTools(t.Context(), tenantID, projectID, 0, filepath.Base(path), data, "", userID, false, false); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		exec, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if exec.ValidationVerdict != stageagent.VerdictAccepted {
			t.Fatalf("%s: verdict=%s outcome=%s", path, exec.ValidationVerdict, exec.Outcome)
		}
		out := outputOf(t, mem, tenantID, exec.OutputArtifactID)
		t.Logf("%s: %d VMs, completeness %s, %d findings", filepath.Base(path), len(out.CanonicalInventory.VMs()), out.Completeness, len(out.Findings))
	}
}
