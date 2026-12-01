package rmm_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/rmm"
)

func TestDirectSyncCommandAndSingleSubmission(t *testing.T) {
	for _, kind := range []string{"autoprovision", "existing", "unauthorized", "unverified", "conflicting acceptance"} {
		t.Run(kind, func(t *testing.T) {
			var submits atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var command struct {
					Cmd    string            `json:"cmd"`
					Name   string            `json:"name"`
					Args   map[string]string `json:"args"`
					Switch []string          `json:"switch"`
				}
				if err := json.NewDecoder(req.Body).Decode(&command); err != nil {
					t.Error(err)
				}
				if command.Cmd == "auth user" {
					authResponse(w, false)
					return
				}
				submits.Add(1)
				if command.Cmd != "host sync" || command.Name != "10.162.98.238" || command.Args["--ssh-port"] != "2222" {
					t.Error("wrong sync command")
				}
				for _, flag := range command.Switch {
					if flag == "--force" || flag == "--allow-fs-deletion" {
						t.Error("destructive override included")
					}
				}
				if kind == "autoprovision" && (command.Args["--clouduser"] != "saved-cloud" || command.Args["--vpc-name"] != "vpc" || len(command.Switch) != 1 || command.Switch[0] != "--autoprovision") {
					t.Error("autoprovision mapping")
				}
				if kind == "existing" && (command.Args["--target"] != "10.0.0.9" || len(command.Switch) != 0) {
					t.Error("existing mapping")
				}
				if kind == "unauthorized" {
					w.WriteHeader(401)
					return
				}
				w.WriteHeader(202)
				if kind == "conflicting acceptance" {
					_, _ = w.Write([]byte(`{"msgid":"RSP_CMD_ACCEPTED","jobid":17813,"msghdr":{"msgid":"RSP_CMD_ACCEPTED","jobid":17814}}`))
					return
				}
				if kind == "unverified" {
					_, _ = w.Write([]byte(`{"msgid":"RSP_LOG_REPORT","jobid":999}`))
					return
				}
				_, _ = w.Write([]byte(`{"msgid":"RSP_CMD_ACCEPTED","jobid":17813}`))
			}))
			defer server.Close()
			client := newTestClient(t, configForServer(t, server))
			request := rmm.DirectSyncRequest{Source: "10.162.98.238", SourceName: "source", Username: "root", Port: 2222, TargetName: "target", TargetAddress: "10.0.0.9", JobName: "maas-job"}
			if kind == "autoprovision" {
				request.CloudName = "saved-cloud"
				request.Region = "us-south"
				request.VPC = "vpc"
			}
			result, err := client.SubmitDirectSync(t.Context(), request)
			if submits.Load() != 1 {
				t.Fatal("mutating request replayed")
			}
			if kind == "unverified" || kind == "conflicting acceptance" {
				if result.Accepted || !errors.Is(err, rmm.ErrInvalidResponse) {
					t.Fatal("HTTP acceptance inferred", err)
				}
			} else if kind == "unauthorized" {
				if result.Accepted || !result.Rejected {
					t.Fatal("unauthorized not rejected")
				}
			} else if err != nil || !result.Accepted || result.JobID != 17813 {
				t.Fatal("acceptance mapping", err)
			}
		})
	}
}
func TestWavePhasesUseExactMigrationJobAndPreserveOccurrences(t *testing.T) {
	body := []byte(`{"msgid":"RSP_SHOW_WAVE_DETAIL","jobid":9999,"payload":{"item":[{"jobid":17813,"status":"WAVE_ITEM_COMPLETE","sync_spec":{"target_pass":"must-not-be-returned"},"phase_record":[{"id":"SYNC_PHASE_EXAMINE","subject":"source","started":100,"ended":176,"status":"PHASE_COMPLETE"},{"id":"SYNC_PHASE_EXAMINE","subject":"target","started":150,"ended":180,"status":"PHASE_COMPLETE"}]}]}}`)
	result, found, err := rmm.ParseWaveMigration(body, 17813)
	if err != nil || !found || len(result.Phases) != 2 || *result.Phases[0].DurationSeconds != 76 || result.Status != models.MigrationSucceeded {
		t.Fatal("phase contract", err)
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "must-not-be-returned") {
		t.Fatal("vendor credential exposed")
	}
	if _, found, err = rmm.ParseWaveMigration(body, 9999); err != nil || found {
		t.Fatal("lookup command ID treated as migration")
	}
	duplicate := []byte(`{"msgid":"RSP_SHOW_WAVE_DETAIL","payload":{"item":[{"jobid":1},{"jobid":1}]}}`)
	if _, _, err = rmm.ParseWaveMigration(duplicate, 1); !errors.Is(err, rmm.ErrInvalidResponse) {
		t.Fatal("duplicate job match accepted")
	}
	unknown := []byte(`{"msgid":"RSP_SHOW_WAVE_DETAIL","payload":{"item":[{"jobid":1,"status":"VENDOR_NEW_STATE","phase_record":[]}]}}`)
	if result, found, err = rmm.ParseWaveMigration(unknown, 1); err != nil || !found || result.Status != models.MigrationUnknown {
		t.Fatal("unknown vendor status inferred", err)
	}
}

func TestObserveMigrationReadsOnlyExistingWaveAndExactJobLogs(t *testing.T) {
	for _, mode := range []string{"matching phases", "missing phases", "conflicting completion"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var command struct {
					Cmd    string            `json:"cmd"`
					Name   string            `json:"name"`
					Args   map[string]string `json:"args"`
					Switch []string          `json:"switch"`
				}
				_ = json.NewDecoder(req.Body).Decode(&command)
				switch command.Cmd {
				case "auth user":
					authResponse(w, false)
				case "host show":
					_, _ = w.Write([]byte(`{"msgid":"RSP_HOST_INFO","payload":{"flex_info":{"friendlyname":"source","original_ip":"10.0.0.1","os_type":"OS_TYPE_LINUX","state":"Discovered","ssh_port":2222,"wave":["existing-wave"],"password":"never expose"}}}`))
				case "wave show":
					if command.Name != "existing-wave" || len(command.Switch) != 1 || command.Switch[0] != "--verbose" {
						t.Error("incorrect read-only wave lookup")
					}
					if mode == "missing phases" {
						_, _ = w.Write([]byte(`{"msgid":"RSP_SHOW_WAVE_DETAIL","payload":{"item":[{"jobid":999,"status":"WAVE_ITEM_COMPLETE"}]}}`))
						return
					}
					_, _ = w.Write([]byte(`{"msgid":"RSP_SHOW_WAVE_DETAIL","payload":{"item":[{"jobid":17813,"status":"WAVE_ITEM_COMPLETE","phase_record":[{"id":"SYNC_PHASE_EXAMINE","subject":"source","status":"PHASE_COMPLETE","started":100,"ended":176}]}]}}`))
				case "log show":
					if command.Args["--jobid"] != "17813" {
						t.Error("incorrect job lookup")
					}
					status := "STATUS_INFO"
					if mode == "conflicting completion" {
						status = "STATUS_ERROR"
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"msgid": "RSP_LOG_REPORT", "jobid": 999, "payload": map[string]any{"uilog": []any{map[string]any{"seqnum": 1, "msghdr": map[string]any{"jobid": 17813, "status": status}}, map[string]any{"seqnum": 2, "msghdr": map[string]any{"jobid": 999, "status": "STATUS_ERROR"}}}}})
				default:
					t.Error("reconciliation attempted a mutating or undocumented command", command.Cmd)
					w.WriteHeader(400)
				}
			}))
			defer server.Close()
			client := newTestClient(t, configForServer(t, server))
			result, err := client.ObserveMigration(t.Context(), "source", 17813)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "matching phases":
				if result.Status != models.MigrationSucceeded || len(result.Phases) != 1 {
					t.Fatal("matching stage data missing")
				}
			case "missing phases":
				if result.Status != models.MigrationRunning || len(result.Phases) != 0 {
					t.Fatal("unrelated phases used")
				}
			case "conflicting completion":
				if result.Status != models.MigrationUnknown || result.Error == "" {
					t.Fatal("conflicting completion inferred success")
				}
			}
			encoded, _ := json.Marshal(result)
			if strings.Contains(string(encoded), "never expose") {
				t.Fatal("credential leaked")
			}
		})
	}
}
