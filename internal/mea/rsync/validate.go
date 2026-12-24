package rsync

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultSSHPort is the standard SSH port used when a machine omits one.
	DefaultSSHPort = 22

	// MaxExcludes bounds sync_options.exclude / extra_mounts entries.
	MaxExcludes = 64

	// MaxExcludeLength bounds each path entry.
	MaxExcludeLength = 256

	// ExtraMountsAll and ExtraMountsNone are Echo's literal keywords for
	// whole-server extra_mounts.
	ExtraMountsAll  = "*"
	ExtraMountsNone = "none"

	connectivityTimeout = 5 * time.Second
)

var connectivityHostSyntax = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

// DialConnectivityCheck opens and immediately closes a plain TCP connection.
// Tests may replace this to avoid real network calls.
var DialConnectivityCheck = func(ctx context.Context, address string) error {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	return conn.Close()
}

// ConnectivityTarget is one host:port to probe before starting Rsync.
type ConnectivityTarget struct {
	IP   string `json:"ip"`
	Port int    `json:"port,omitempty"`
}

// ConnectivityResult is the outcome of a single TCP pre-flight probe.
type ConnectivityResult struct {
	Reachable bool   `json:"reachable"`
	Error     string `json:"error,omitempty"`
}

// CheckConnectivity probes source and destination SSH ports with a plain TCP
// dial (no SSH handshake, no credentials).
func CheckConnectivity(ctx context.Context, source, destination ConnectivityTarget) map[string]ConnectivityResult {
	probeCtx, cancel := context.WithTimeout(ctx, connectivityTimeout)
	defer cancel()
	return map[string]ConnectivityResult{
		"source":      checkConnectivityTarget(probeCtx, source),
		"destination": checkConnectivityTarget(probeCtx, destination),
	}
}

func checkConnectivityTarget(ctx context.Context, target ConnectivityTarget) ConnectivityResult {
	addr := strings.TrimSpace(target.IP)
	if addr == "" {
		return ConnectivityResult{Reachable: false, Error: "address is required"}
	}
	if net.ParseIP(addr) == nil && !connectivityHostSyntax.MatchString(addr) {
		return ConnectivityResult{Reachable: false, Error: "invalid address"}
	}
	port := target.Port
	if port == 0 {
		port = DefaultSSHPort
	}
	if port < 1 || port > 65535 {
		return ConnectivityResult{Reachable: false, Error: "port must be between 1 and 65535"}
	}
	if err := DialConnectivityCheck(ctx, net.JoinHostPort(addr, strconv.Itoa(port))); err != nil {
		return ConnectivityResult{Reachable: false, Error: err.Error()}
	}
	return ConnectivityResult{Reachable: true}
}

// NormalizeEndpoint fills defaults (fallback IP/user/port, default port 22,
// default user root) and enforces Echo v1.2 path/user rules for whole-server
// vs folder copies.
func NormalizeEndpoint(
	endpoint HostEndpoint, fallbackIP, fallbackUser string, fallbackPort int, wholeServer bool,
) (HostEndpoint, error) {
	endpoint.IP = strings.TrimSpace(endpoint.IP)
	if endpoint.IP == "" {
		endpoint.IP = strings.TrimSpace(fallbackIP)
	}
	endpoint.User = strings.TrimSpace(endpoint.User)
	if endpoint.User == "" {
		endpoint.User = strings.TrimSpace(fallbackUser)
	}
	if endpoint.User == "" {
		endpoint.User = "root"
	}
	if endpoint.Port == 0 {
		endpoint.Port = fallbackPort
	}
	if endpoint.Port == 0 {
		endpoint.Port = DefaultSSHPort
	}
	endpoint.Path = strings.TrimSpace(endpoint.Path)
	if wholeServer {
		endpoint.Path = WholeServerPath
		if endpoint.User != "root" {
			return HostEndpoint{}, fmt.Errorf("a whole-server migration runs as root on both machines, not as %q", endpoint.User)
		}
	} else {
		if endpoint.Path == "" {
			return HostEndpoint{}, errors.New("host path is required")
		}
		if !path.IsAbs(endpoint.Path) || path.Clean(endpoint.Path) != endpoint.Path {
			return HostEndpoint{}, errors.New("host path must be an absolute, normalized directory, such as /data")
		}
		if endpoint.Path == "/" {
			return HostEndpoint{}, errors.New("host path must be a directory below /; enable whole_server to copy the whole file system")
		}
	}
	if endpoint.IP == "" {
		return HostEndpoint{}, errors.New("host ip is required")
	}
	if endpoint.Port < 1 || endpoint.Port > 65535 {
		return HostEndpoint{}, errors.New("host port must be between 1 and 65535")
	}
	return endpoint, nil
}

// ValidateExcludes enforces Echo v1.2 rules on sync_options.exclude, including
// folder containment for non-whole-server copies.
func ValidateExcludes(excludes []string, sourcePath string, wholeServer bool) error {
	if err := validatePathList(
		"excluded path", `"/" cannot be excluded: that would leave nothing to copy`, excludes,
	); err != nil {
		return err
	}
	folder := strings.TrimSpace(sourcePath)
	if wholeServer || folder == "" || folder == "/" {
		return nil
	}
	for _, raw := range excludes {
		entry := strings.TrimSpace(raw)
		if entry == "" || strings.HasPrefix(entry, folder+"/") {
			continue
		}
		return fmt.Errorf(
			"excluded path %q is not inside %s, the folder this migration copies: "+
				"leave out something within it, such as %s/cache, or copy the whole file system instead",
			entry, folder, folder)
	}
	return nil
}

// ValidateExtraMounts enforces Echo v1.2 rules on sync_options.extra_mounts.
func ValidateExtraMounts(mounts []string, wholeServer bool) error {
	if len(mounts) == 0 {
		return nil
	}
	if !wholeServer {
		return errors.New("extra_mounts can only be configured for a whole-server migration")
	}
	if len(mounts) == 1 && (strings.TrimSpace(mounts[0]) == ExtraMountsAll || strings.TrimSpace(mounts[0]) == ExtraMountsNone) {
		return nil
	}
	for _, raw := range mounts {
		entry := strings.TrimSpace(raw)
		switch {
		case entry == ExtraMountsAll:
			return fmt.Errorf("%q covers every other disk, so it cannot be listed next to a named one", ExtraMountsAll)
		case entry == ExtraMountsNone:
			return fmt.Errorf("%q means no other disk, so it cannot be listed next to a named one", ExtraMountsNone)
		case strings.ContainsAny(entry, "*?["):
			return fmt.Errorf("extra mount %q cannot contain wildcards", entry)
		}
	}
	return validatePathList(
		"extra mount", `"/" is already copied as the root file system`, mounts,
	)
}

func validatePathList(noun, rootMessage string, paths []string) error {
	if len(paths) > MaxExcludes {
		return fmt.Errorf("at most %d %ss, got %d", MaxExcludes, noun, len(paths))
	}
	seen := make(map[string]struct{}, len(paths))
	for _, raw := range paths {
		entry := strings.TrimSpace(raw)
		switch {
		case entry == "":
			return fmt.Errorf("an %s cannot be blank", noun)
		case !strings.HasPrefix(entry, "/"):
			return fmt.Errorf("%s %q must be absolute, such as /var/lib/mysql", noun, entry)
		case entry == "/":
			return errors.New(rootMessage)
		case len(entry) > MaxExcludeLength:
			return fmt.Errorf("%s %q is longer than %d characters", noun, entry, MaxExcludeLength)
		case strings.HasSuffix(entry, "/"):
			return fmt.Errorf("%s %q must not end in a slash", noun, entry)
		case strings.Contains(entry, ".."):
			return fmt.Errorf("%s %q must not contain a .. step", noun, entry)
		}
		if _, repeat := seen[entry]; repeat {
			return fmt.Errorf("%s %q is listed twice", noun, entry)
		}
		seen[entry] = struct{}{}
	}
	return nil
}

// TrimmedPaths cleans a path slice and returns nil when empty so omitempty
// drops it from Echo JSON payloads.
func TrimmedPaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, entry := range paths {
		if entry = strings.TrimSpace(entry); entry != "" {
			out = append(out, entry)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// BuildSyncOptions constructs the Echo v1.2 SyncOptions payload. MaaS always
// sets DirectionPull explicitly and omits extra_mounts on folder copies.
func BuildSyncOptions(wholeServer bool, excludes, extraMounts []string, bandwidthKbps int) *SyncOptions {
	opts := &SyncOptions{
		Direction:               DirectionPull,
		RsyncBandwidthLimitKbps: bandwidthKbps,
		WholeServer:             wholeServer,
		Exclude:                 TrimmedPaths(excludes),
	}
	if wholeServer {
		opts.ExtraMounts = TrimmedPaths(extraMounts)
	}
	return opts
}
