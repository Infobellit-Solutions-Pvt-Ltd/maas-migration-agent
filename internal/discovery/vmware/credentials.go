package vmware

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// ErrCredentialsMissing means no vCenter connection is configured for the account reference.
var ErrCredentialsMissing = errors.New("vCenter credentials are not configured")

// EndpointFromEnv resolves a vCenter endpoint for accountRef from the process
// environment. Credentials stay inside the Tool Gateway.
//
//	VCENTER_URL          https://vcenter.example:443
//	VCENTER_USERNAME     read-only account
//	VCENTER_PASSWORD     password
//	VCENTER_CERT_SHA256  optional pinned certificate fingerprint
//	VCENTER_ACCOUNT_REF  optional account_ref this configuration belongs to
func EndpointFromEnv(accountRef string) (Endpoint, error) {
	return endpointFromLookup(accountRef, os.Getenv)
}

func endpointFromLookup(accountRef string, getenv func(string) string) (Endpoint, error) {
	if bound := strings.TrimSpace(getenv("VCENTER_ACCOUNT_REF")); bound != "" && bound != accountRef {
		return Endpoint{}, fmt.Errorf("%w: account_ref %q does not match the configured vCenter account reference", ErrCredentialsMissing, accountRef)
	}
	rawURL := strings.TrimSpace(getenv("VCENTER_URL"))
	user := strings.TrimSpace(getenv("VCENTER_USERNAME"))
	password := getenv("VCENTER_PASSWORD")
	if rawURL == "" || user == "" || password == "" {
		return Endpoint{}, fmt.Errorf("%w: set VCENTER_URL, VCENTER_USERNAME and VCENTER_PASSWORD for account_ref %q, or import an RVTools workbook", ErrCredentialsMissing, accountRef)
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "https://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return Endpoint{}, fmt.Errorf("%w: VCENTER_URL is not a valid URL", ErrCredentialsMissing)
	}
	if u.Scheme != "https" {
		return Endpoint{}, fmt.Errorf("%w: VCENTER_URL must use https", ErrCredentialsMissing)
	}
	if u.User != nil {
		return Endpoint{}, fmt.Errorf("%w: put vCenter credentials in VCENTER_USERNAME and VCENTER_PASSWORD", ErrCredentialsMissing)
	}
	ep := Endpoint{
		Host:            u.Hostname(),
		User:            user,
		Password:        password,
		CertFingerprint: strings.TrimSpace(getenv("VCENTER_CERT_SHA256")),
	}
	if p := u.Port(); p != "" {
		port, err := strconv.Atoi(p)
		if err != nil || port <= 0 || port > 65535 {
			return Endpoint{}, fmt.Errorf("%w: VCENTER_URL has an invalid port", ErrCredentialsMissing)
		}
		ep.Port = port
	}
	return ep, nil
}
