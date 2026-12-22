package vmware

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// DefaultTimeout bounds TCP connect and TLS handshake.
const DefaultTimeout = 15 * time.Second

// ErrCertificateMismatch means the server presented a different TLS
// certificate than the configured fingerprint.
var ErrCertificateMismatch = errors.New("TLS certificate does not match the pinned fingerprint")

// ErrUnreachable means the endpoint could not be reached or did not complete TLS.
var ErrUnreachable = errors.New("vSphere endpoint unreachable")

// CertFingerprint formats a certificate's SHA-256 fingerprint as AB:CD:...
func CertFingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// NormalizeFingerprint accepts colons, spaces, or hyphens, in either case.
func NormalizeFingerprint(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	value = strings.NewReplacer(":", "", " ", "", "-", "").Replace(value)
	if len(value)%2 != 0 {
		return value
	}
	parts := make([]string, 0, len(value)/2)
	for i := 0; i < len(value); i += 2 {
		parts = append(parts, value[i:i+2])
	}
	return strings.Join(parts, ":")
}

// JoinHostPort formats host:port with a default port for zero values.
func JoinHostPort(host string, port, defaultPort int) string {
	if port <= 0 {
		port = defaultPort
	}
	return net.JoinHostPort(strings.TrimSpace(host), strconv.Itoa(port))
}

// dialTLS opens a TLS connection. With a fingerprint, trust comes from that
// pinned certificate, which supports self-signed lab certificates. Without a
// fingerprint, the certificate must chain to the system trust store.
func dialTLS(ctx context.Context, addr, serverName, expected string) (net.Conn, error) {
	expected = NormalizeFingerprint(expected)
	config := &tls.Config{
		ServerName: serverName,
		MinVersion: tls.VersionTLS12,
	}
	if expected != "" {
		config.InsecureSkipVerify = true //nolint:gosec // replaced by the pinned fingerprint check
		config.VerifyConnection = func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("server presented no certificate")
			}
			presented := CertFingerprint(state.PeerCertificates[0])
			if expected != presented {
				return fmt.Errorf("%w: expected %s, server presented %s", ErrCertificateMismatch, expected, presented)
			}
			return nil
		}
	}
	dialCtx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	raw, err := (&net.Dialer{Timeout: DefaultTimeout}).DialContext(dialCtx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot reach %s: %v", ErrUnreachable, addr, err)
	}
	conn := tls.Client(raw, config)
	if err := conn.HandshakeContext(dialCtx); err != nil {
		_ = raw.Close()
		if errors.Is(err, ErrCertificateMismatch) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: TLS handshake with %s failed: %v", ErrUnreachable, addr, err)
	}
	return conn, nil
}
