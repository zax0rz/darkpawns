package portable

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The hub URL cannot live in instance.json: the v1.0.1 persistent anchor
// and the v1.0.3 rollback launcher both decode that file with
// DisallowUnknownFields and an allowlist of server_env keys, so a new key
// would make Load fail after a rollback. An instance-local sidecar file is
// ignored by older launchers, is copied by the instance snapshot like any
// other regular file, and is the only source of DP_MUDCAST_HUB_URL below:
// instanceEnv still strips every inherited DP_* variable.
const (
	mudcastHubURLFile     = "mudcast-hub.url"
	mudcastHubEnvVar      = "DP_MUDCAST_HUB_URL"
	mudcastHubURLMaxBytes = 4096
)

// launchEnv is the child environment for one bundled-server start: the
// filtered inherited environment plus the validated hub URL, when the
// instance opts in. A malformed hub file disables broadcasting only — it
// is logged and never passed on, and the game still starts.
func launchEnv(inherited []string, bundle, instance string, cfg Config) []string {
	env := instanceEnv(inherited, bundle, instance, cfg)
	hubURL, err := mudcastHubURL(instance)
	if err != nil {
		slog.Warn("mudcast-hub.url is invalid; native broadcasting disabled",
			"instance", instance, "error", err)
		return env
	}
	if hubURL != "" {
		env = append(env, mudcastHubEnvVar+"="+hubURL)
	}
	return env
}

// mudcastHubURL reads the optional instance-local hub file. An absent or
// blank file returns ("", nil): broadcasting stays disabled. A present but
// malformed, oversized, or symlinked file returns an error whose text never
// echoes the file content, which may carry credentials; the caller must
// fail closed for broadcasting only.
func mudcastHubURL(instance string) (string, error) {
	path := filepath.Join(instance, mudcastHubURLFile)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("mudcast-hub.url must be a regular file, not a symlink")
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("mudcast-hub.url must be a regular file")
	}
	if info.Size() > mudcastHubURLMaxBytes {
		return "", errors.New("mudcast-hub.url exceeds the size limit")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	opened, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !opened.Mode().IsRegular() {
		return "", errors.New("mudcast-hub.url must be a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, mudcastHubURLMaxBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > mudcastHubURLMaxBytes {
		return "", errors.New("mudcast-hub.url exceeds the size limit")
	}
	value := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if value == "" {
		return "", nil
	}
	return validateMudcastHubBaseURL(value)
}

// validateMudcastHubBaseURL accepts exactly one HTTPS base URL: no
// credentials, query, fragment, or path (a single trailing slash is
// dropped). It is stricter than the server's own hub validation, which
// also allows loopback http and a path prefix; the portable file never
// needs either. The normalized URL has a lowercase scheme and no path.
func validateMudcastHubBaseURL(value string) (string, error) {
	if !utf8.ValidString(value) {
		return "", errors.New("invalid mudcast-hub.url: not valid UTF-8")
	}
	for _, r := range value {
		if r <= ' ' || r == 0x7f {
			return "", errors.New("invalid mudcast-hub.url: must hold one URL without whitespace")
		}
	}
	if strings.Contains(value, "\\") {
		return "", errors.New("invalid mudcast-hub.url: must be a single HTTPS base URL")
	}
	u, err := url.Parse(value)
	if err != nil {
		return "", errors.New("invalid mudcast-hub.url: must be a single HTTPS base URL")
	}
	if u.Opaque != "" || !strings.EqualFold(u.Scheme, "https") {
		return "", errors.New("invalid mudcast-hub.url: scheme must be https")
	}
	if u.User != nil {
		return "", errors.New("invalid mudcast-hub.url: must not contain credentials")
	}
	if strings.ContainsAny(value, "?#") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("invalid mudcast-hub.url: must not contain a query or fragment")
	}
	if (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return "", errors.New("invalid mudcast-hub.url: must not contain a path")
	}
	host := u.Hostname()
	if host == "" {
		return "", errors.New("invalid mudcast-hub.url: missing host")
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		return "", errors.New("invalid mudcast-hub.url: host must name a hub address")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("invalid mudcast-hub.url: invalid port")
		}
	}
	u.Scheme = "https"
	u.Path = ""
	u.RawPath = ""
	return u.String(), nil
}
