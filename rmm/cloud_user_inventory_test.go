package rmm_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/rmm"
)

const inventoryFixture = `{"ibm":{"rg":[{"name":"group"}],"region":[{"name":"us-south","zone":[{"name":"us-south-1"}],"vsi":[{"name":"profile"}],"image":[{"name":"image"}],"vpc":[{"name":"vpc","subnet":[{"name":"subnet"}],"sg":[{"name":"security-group"}]}]},{"name":"ca-tor"}]}}`

func inventoryRow(cloud string) string {
	return `{"name":"trial","provider":"CLOUD_PROVIDER_IBM_GEN2","datacenter":"us-south","state":"CLOUDUSER_STATE_READY","apikey":"secret-api-key","unknown":"secret-unknown","cloud":` + cloud + `}`
}

func inventoryServer(t *testing.T, body string, wrapped bool) *rmm.Client {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var command map[string]any
		_ = json.NewDecoder(req.Body).Decode(&command)
		if command["cmd"] == "auth user" {
			authResponse(w, false)
			return
		}
		if len(command) != 1 || command["cmd"] != "clouduser show" {
			t.Error("inventory lookup submitted an unexpected command")
		}
		if wrapped {
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return newTestClient(t, configForServer(t, server))
}

func TestCloudUserInventoryNestedResources(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		client := inventoryServer(t, lookupResponse(`[{"name":"another","cloud":false},`+inventoryRow(inventoryFixture)+`]`), wrapped)
		got, err := client.ShowCloudUserInventory(context.Background(), "trial")
		if err != nil {
			t.Fatal(err)
		}
		want := []rmm.ProvisioningRegion{
			{Name: "us-south", Zones: []string{"us-south-1"}, VSIProfiles: []string{"profile"}, Images: []string{"image"}, VPCs: []rmm.ProvisioningVPC{{Name: "vpc", Subnets: []string{"subnet"}, SecurityGroups: []string{"security-group"}}}},
			{Name: "ca-tor", Zones: []string{}, VSIProfiles: []string{}, Images: []string{}, VPCs: []rmm.ProvisioningVPC{}},
		}
		if !reflect.DeepEqual(got.Regions, want) || !reflect.DeepEqual(got.ResourceGroups, []string{"group"}) || !got.Observation.Found {
			t.Fatalf("inventory resources = %+v, want %+v", got, want)
		}
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "secret-") || strings.Contains(string(encoded), "apikey") {
			t.Fatal("inventory exposed an unknown or secret field")
		}
	}
}

func TestCloudUserInventoryValidation(t *testing.T) {
	for _, tc := range []struct {
		name, info string
		bad        bool
	}{
		{"empty lists", `[` + inventoryRow(`{"ibm":{}}`) + `]`, false},
		{"missing exact name", `[{"name":"TRIAL"},{"name":"trial-other"}]`, false},
		{"duplicate", `[` + inventoryRow(inventoryFixture) + `,` + inventoryRow(inventoryFixture) + `]`, true},
		{"missing cloud", `[` + readyRow + `]`, true},
		{"missing IBM", `[` + inventoryRow(`{}`) + `]`, true},
		{"bad resource list", `[` + inventoryRow(`{"ibm":{"rg":{}}}`) + `]`, true},
		{"bad regions", `[` + inventoryRow(`{"ibm":{"region":"invalid"}}`) + `]`, true},
		{"blank group", `[` + inventoryRow(`{"ibm":{"rg":[{"name":" "}]}}`) + `]`, true},
		{"blank region", `[` + inventoryRow(`{"ibm":{"region":[{}]}}`) + `]`, true},
		{"blank VPC", `[` + inventoryRow(`{"ibm":{"region":[{"name":"region","vpc":[{}]}]}}`) + `]`, true},
		{"bad subnet list", `[` + inventoryRow(`{"ibm":{"region":[{"name":"region","vpc":[{"name":"vpc","subnet":{}}]}]}}`) + `]`, true},
		{"blank subnet", `[` + inventoryRow(`{"ibm":{"region":[{"name":"region","vpc":[{"name":"vpc","subnet":[{}]}]}]}}`) + `]`, true},
		{"bad image", `[` + inventoryRow(strings.Replace(inventoryFixture, `"name":"image"`, `"name":42`, 1)) + `]`, true},
		{"bad info", `{}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := inventoryServer(t, lookupResponse(tc.info), false).ShowCloudUserInventory(context.Background(), "trial")
			if tc.bad {
				if !errors.Is(err, rmm.ErrInvalidResponse) {
					t.Fatalf("inventory error = %v, want invalid response", err)
				}
				return
			}
			if err != nil || got.ResourceGroups == nil || got.Regions == nil {
				t.Fatalf("inventory omitted lists not normalized: %+v, %v", got, err)
			}
		})
	}
	for _, body := range []string{`{`, `{"msgid":"OTHER","payload":{"info":[]}}`, `{"msgid":"NTC_CLOUDUSER_SHOWN","payload":{}}`} {
		if _, err := inventoryServer(t, body, false).ShowCloudUserInventory(context.Background(), "trial"); !errors.Is(err, rmm.ErrInvalidResponse) {
			t.Fatalf("invalid envelope error = %v", err)
		}
	}
}

func TestCloudUserInventoryBounds(t *testing.T) {
	for _, size := range []int{2 << 20, 16 << 20} {
		body := lookupResponse(`[` + inventoryRow(strings.Replace(inventoryFixture, `"ibm":`, `"ignored":"`+strings.Repeat("x", size)+`","ibm":`, 1)) + `]`)
		got, err := inventoryServer(t, body, false).ShowCloudUserInventory(context.Background(), "trial")
		if size == 16<<20 {
			if !errors.Is(err, rmm.ErrInvalidResponse) {
				t.Fatalf("oversize inventory error = %v", err)
			}
			continue
		}
		if err != nil || len(got.Regions) != 2 {
			t.Fatalf("inventory larger than 1 MiB rejected: %v", err)
		}
	}
}

func TestCloudUserInventoryReauthentication(t *testing.T) {
	for _, alwaysReject := range []bool{false, true} {
		var auth, lookup atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			var command map[string]any
			_ = json.NewDecoder(req.Body).Decode(&command)
			if command["cmd"] == "auth user" {
				auth.Add(1)
				authResponse(w, false)
				return
			}
			if command["cmd"] != "clouduser show" {
				t.Error("inventory attempted a write")
			}
			if lookup.Add(1) == 1 || alwaysReject {
				w.WriteHeader(401)
				return
			}
			_, _ = io.WriteString(w, lookupResponse(`[`+inventoryRow(inventoryFixture)+`]`))
		}))
		client := newTestClient(t, configForServer(t, server))
		_, err := client.ShowCloudUserInventory(context.Background(), "trial")
		server.Close()
		if auth.Load() != 2 || lookup.Load() != 2 || (alwaysReject && !errors.Is(err, rmm.ErrHTTPStatus)) || (!alwaysReject && err != nil) {
			t.Fatalf("lookup retry auth=%d lookup=%d error=%v", auth.Load(), lookup.Load(), err)
		}
	}
}

func TestCloudUserInventoryContext(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var command map[string]any
		_ = json.NewDecoder(req.Body).Decode(&command)
		if command["cmd"] == "auth user" {
			authResponse(w, false)
			return
		}
		<-req.Context().Done()
	}))
	defer server.Close()
	client := newTestClient(t, configForServer(t, server))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.ShowCloudUserInventory(ctx, "trial"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error=%v", err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := client.ShowCloudUserInventory(ctx, "trial"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline error=%v", err)
	}
}
