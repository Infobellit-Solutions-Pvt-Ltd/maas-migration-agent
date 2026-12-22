package vmware

import (
	"context"
	"crypto/tls"
	"errors"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/vmware/govmomi/simulator"
)

func startSimulator(t *testing.T, model *simulator.Model, user, password string) Endpoint {
	t.Helper()
	if err := model.Create(); err != nil {
		t.Fatal(err)
	}
	model.Service.TLS = new(tls.Config)
	model.Service.Listen = &url.URL{User: url.UserPassword(user, password)}
	server := model.Service.NewServer()
	t.Cleanup(func() {
		server.Close()
		model.Remove()
	})
	port, _ := strconv.Atoi(server.URL.Port())
	return Endpoint{Host: server.URL.Hostname(), Port: port, User: user, Password: password}
}

func pinned(t *testing.T, endpoint Endpoint) Endpoint {
	t.Helper()
	conn, err := dialTLS(context.Background(), endpoint.Address(), endpoint.Host, "")
	if err == nil {
		_ = conn.Close()
		t.Fatal("self-signed simulator certificate passed system trust verification")
	}
	tlsConn, err := tls.Dial("tcp", endpoint.Address(), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // test reads the presented certificate
	if err != nil {
		t.Fatal(err)
	}
	defer tlsConn.Close()
	endpoint.CertFingerprint = CertFingerprint(tlsConn.ConnectionState().PeerCertificates[0])
	return endpoint
}

func TestCollectFromVCenterSimulator(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	endpoint := pinned(t, startSimulator(t, simulator.VPX(), "migration-ro@vsphere.local", "read-only-secret"))

	about, err := Probe(ctx, endpoint)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if !about.IsVCenter() {
		t.Fatalf("expected vCenter, got %+v", about)
	}
	session, err := Login(ctx, endpoint)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	vms, hosts, err := session.Counts(ctx)
	if err != nil || vms == 0 || hosts == 0 {
		t.Fatalf("counts = %d VMs, %d hosts, err %v", vms, hosts, err)
	}
	inventory, err := session.Collect(ctx)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	session.Logout(ctx)
	if len(inventory.VMs) != vms || len(inventory.Hosts) != hosts {
		t.Fatalf("collected %d VMs / %d hosts, counts said %d / %d", len(inventory.VMs), len(inventory.Hosts), vms, hosts)
	}
	if len(inventory.Datacenters) == 0 || len(inventory.Networks) == 0 || len(inventory.Datastores) == 0 || len(inventory.Clusters) == 0 {
		t.Fatalf("incomplete inventory: %d DCs, %d networks, %d datastores, %d clusters",
			len(inventory.Datacenters), len(inventory.Networks), len(inventory.Datastores), len(inventory.Clusters))
	}
	for _, vm := range inventory.VMs {
		if vm.NumCPU == 0 || vm.MemoryMB == 0 || len(vm.Disks) == 0 || len(vm.NICs) == 0 || vm.Host == "" {
			t.Fatalf("VM %s is missing configuration: %+v", vm.Name, vm)
		}
	}
	if _, _, err := session.Counts(ctx); err == nil {
		t.Fatal("session still usable after logout")
	}
}

func TestLoginRejectsWrongCertificate(t *testing.T) {
	endpoint := startSimulator(t, simulator.VPX(), "user", "secret")
	endpoint.CertFingerprint = "00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF"
	_, err := Login(context.Background(), endpoint)
	if !errors.Is(err, ErrCertificateMismatch) {
		t.Fatalf("expected certificate mismatch, got %v", err)
	}
}

func TestLoginRejectsWrongPassword(t *testing.T) {
	endpoint := pinned(t, startSimulator(t, simulator.VPX(), "user", "secret"))
	endpoint.Password = "wrong"
	_, err := Login(context.Background(), endpoint)
	if !errors.Is(err, ErrLoginFailed) {
		t.Fatalf("expected login failure, got %v", err)
	}
}

func TestStandaloneESXiCollection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	endpoint := pinned(t, startSimulator(t, simulator.ESX(), "root", "secret"))
	session, err := Login(ctx, endpoint)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	defer session.Logout(ctx)
	if session.About.IsVCenter() {
		t.Fatalf("expected standalone ESXi, got %+v", session.About)
	}
	inventory, err := session.Collect(ctx)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(inventory.VMs) == 0 || len(inventory.Hosts) == 0 {
		t.Fatalf("ESXi inventory empty: %d VMs %d hosts", len(inventory.VMs), len(inventory.Hosts))
	}
}

func TestEndpointFromEnv(t *testing.T) {
	env := map[string]string{
		"VCENTER_URL": "https://vc.example.test:8443/sdk", "VCENTER_USERNAME": "ro", "VCENTER_PASSWORD": "pw",
		"VCENTER_CERT_SHA256": "AA:BB", "VCENTER_ACCOUNT_REF": "vc-lab",
	}
	get := func(k string) string { return env[k] }
	ep, err := endpointFromLookup("vc-lab", get)
	if err != nil {
		t.Fatal(err)
	}
	if ep.Host != "vc.example.test" || ep.Port != 8443 || ep.User != "ro" || ep.CertFingerprint != "AA:BB" {
		t.Fatalf("endpoint = %+v", ep)
	}
	if _, err := endpointFromLookup("other", get); !errors.Is(err, ErrCredentialsMissing) {
		t.Fatalf("mismatched account_ref: %v", err)
	}
	if _, err := endpointFromLookup("vc-lab", func(string) string { return "" }); !errors.Is(err, ErrCredentialsMissing) {
		t.Fatalf("missing config: %v", err)
	}
	env["VCENTER_URL"] = "http://vc.example.test"
	if _, err := endpointFromLookup("vc-lab", get); !errors.Is(err, ErrCredentialsMissing) {
		t.Fatalf("plain http accepted: %v", err)
	}
}
