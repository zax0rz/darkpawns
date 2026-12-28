package portable

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const maliciousHubEnv = "DP_MUDCAST_HUB_URL=https://user:hunter2secret@evil.example.invalid/"

func writeHubFile(t *testing.T, instance, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(instance, mudcastHubURLFile), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func hubEnvEntries(env []string) []string {
	var entries []string
	for _, entry := range env {
		if strings.HasPrefix(entry, mudcastHubEnvVar+"=") {
			entries = append(entries, entry)
		}
	}
	return entries
}

func TestMudcastHubURLAbsentDisablesBroadcasting(t *testing.T) {
	instance := t.TempDir()
	if got, err := mudcastHubURL(instance); err != nil || got != "" {
		t.Fatalf("absent hub file = (%q, %v), want disabled without error", got, err)
	}
	cfg := Config{JWTSecret: strings.Repeat("a", 64)}
	env := launchEnv([]string{"PATH=tools", maliciousHubEnv}, "bundle", instance, cfg)
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "evil.example.invalid") || strings.Contains(joined, "hunter2secret") || len(hubEnvEntries(env)) != 0 {
		t.Fatal("inherited hub URL leaked into the child environment")
	}
	if !strings.Contains(joined, "PATH=tools") {
		t.Fatal("unrelated inherited environment was dropped")
	}
}

func TestMudcastHubURLFileOverridesInheritedValue(t *testing.T) {
	instance := t.TempDir()
	writeHubFile(t, instance, "https://hub.example.org/\n")
	cfg := Config{JWTSecret: strings.Repeat("a", 64)}
	env := launchEnv([]string{"PATH=tools", maliciousHubEnv}, "bundle", instance, cfg)
	entries := hubEnvEntries(env)
	if len(entries) != 1 || entries[0] != "DP_MUDCAST_HUB_URL=https://hub.example.org" {
		t.Fatalf("hub entries = %v, want exactly the validated file URL", entries)
	}
	if strings.Contains(strings.Join(env, "\n"), "hunter2secret") {
		t.Fatal("inherited credential leaked alongside the file URL")
	}
}

func TestMudcastHubURLMalformedFileFailsClosed(t *testing.T) {
	instance := t.TempDir()
	writeHubFile(t, instance, "http://hub.example.org\n")
	if _, err := mudcastHubURL(instance); err == nil {
		t.Fatal("plaintext hub URL accepted")
	}
	cfg := Config{JWTSecret: strings.Repeat("a", 64)}
	env := launchEnv([]string{"PATH=tools", maliciousHubEnv}, "bundle", instance, cfg)
	if len(hubEnvEntries(env)) != 0 || !strings.Contains(strings.Join(env, "\n"), "PATH=tools") {
		t.Fatal("malformed hub file must disable broadcasting only, not the game environment")
	}
}

func TestValidateMudcastHubBaseURL(t *testing.T) {
	valid := map[string]string{
		"https://hub.example.org":       "https://hub.example.org",
		"https://hub.example.org/":      "https://hub.example.org",
		"https://hub.example.org:8443/": "https://hub.example.org:8443",
		"https://127.0.0.1:8443":        "https://127.0.0.1:8443",
		"https://[::1]:8443/":           "https://[::1]:8443",
		"HTTPS://HUB.EXAMPLE.ORG/":      "https://HUB.EXAMPLE.ORG",
	}
	for raw, want := range valid {
		if got, err := validateMudcastHubBaseURL(raw); err != nil || got != want {
			t.Errorf("validateMudcastHubBaseURL(%q) = (%q, %v), want (%q, nil)", raw, got, err, want)
		}
	}
	invalid := []string{
		"http://hub.example.org",
		"http://127.0.0.1:8080",
		"ws://hub.example.org",
		"https://",
		"https://user:pass@hub.example.org",
		"https://hub.example.org?token=secret",
		"https://hub.example.org?",
		"https://hub.example.org#fragment",
		"https://hub.example.org#",
		"https://hub.example.org/mudcast",
		"https://hub.example.org/mudcast/",
		"https://hub.example.org//",
		"https://hub.example.org/%2e/",
		"https://0.0.0.0:8443",
		"https://[::]:8443",
		"https://hub.example.org:0",
		"https://hub.example.org:99999",
		"hub.example.org",
		"//hub.example.org",
		"https://hub.example.org https://evil.example.invalid",
		"https://hub.example.org\nhttps://evil.example.invalid",
		"https://hub.example.org\\@evil.example.invalid",
		"",
	}
	for _, raw := range invalid {
		if got, err := validateMudcastHubBaseURL(raw); err == nil {
			t.Errorf("validateMudcastHubBaseURL(%q) = (%q, nil), want error", raw, got)
		}
	}
	// Errors must never echo a credential from the rejected URL.
	_, err := validateMudcastHubBaseURL("https://user:hunter2secret@hub.example.org")
	if err == nil || strings.Contains(err.Error(), "hunter2secret") {
		t.Fatalf("credential leaked in hub URL error: %v", err)
	}
}

func TestMudcastHubURLFileForms(t *testing.T) {
	for _, content := range []string{"\ufeffhttps://hub.example.org\r\n", "  https://hub.example.org  \n"} {
		instance := t.TempDir()
		writeHubFile(t, instance, content)
		if got, err := mudcastHubURL(instance); err != nil || got != "https://hub.example.org" {
			t.Errorf("hub file %q = (%q, %v), want the normalized URL", content, got, err)
		}
	}
	for _, content := range []string{"\n", "  \n"} {
		instance := t.TempDir()
		writeHubFile(t, instance, content)
		if got, err := mudcastHubURL(instance); err != nil || got != "" {
			t.Errorf("blank hub file = (%q, %v), want disabled without error", got, err)
		}
	}
	instance := t.TempDir()
	writeHubFile(t, instance, strings.Repeat("a", mudcastHubURLMaxBytes+1))
	if _, err := mudcastHubURL(instance); err == nil {
		t.Fatal("oversized hub file accepted")
	}
	instance = t.TempDir()
	if err := os.Mkdir(filepath.Join(instance, mudcastHubURLFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := mudcastHubURL(instance); err == nil {
		t.Fatal("directory named mudcast-hub.url accepted")
	}
}

func TestMudcastHubURLRejectsSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs privilege on Windows")
	}
	instance := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("https://hub.example.org\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(instance, mudcastHubURLFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := mudcastHubURL(instance); err == nil {
		t.Fatal("symlinked hub file accepted")
	}
	cfg := Config{JWTSecret: strings.Repeat("a", 64)}
	if entries := hubEnvEntries(launchEnv(nil, "bundle", instance, cfg)); len(entries) != 0 {
		t.Fatalf("symlinked hub file produced %v, want broadcasting disabled", entries)
	}
}

// The v1.0.1 anchor and the v1.0.3 rollback decode instance.json strictly,
// so enabling the hub must leave that file byte-identical and must not gain
// a server_env route either.
func TestMudcastHubStaysOutOfInstanceJSON(t *testing.T) {
	bundle := fixture(t)
	instance := filepath.Join(t.TempDir(), "world")
	if err := Init(bundle, instance, 4350); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(instance, "instance.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeHubFile(t, instance, "https://hub.example.org\n")
	if _, err := Load(instance); err != nil {
		t.Fatalf("instance with hub file no longer loads: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) || strings.Contains(string(after), "mudcast") {
		t.Fatal("hub file changed instance.json")
	}
	if err := (Config{HTTPPort: 4350, ServerEnv: map[string]string{"DP_MUDCAST_HUB_URL": "https://hub.example.org"}}).validateHosting(); err == nil {
		t.Fatal("server_env hub URL accepted; it would break older launchers")
	}
}

func TestDoctorReportsMudcastHub(t *testing.T) {
	bundle := fixture(t)
	instance := filepath.Join(t.TempDir(), "world")
	if err := Init(bundle, instance, freePort(t)); err != nil {
		t.Fatal(err)
	}
	find := func() Check {
		t.Helper()
		for _, check := range Doctor(context.Background(), bundle, instance) {
			if check.Name == "MUDcast hub" {
				return check
			}
		}
		t.Fatal("doctor has no MUDcast hub check")
		return Check{}
	}
	if check := find(); !check.OK || !strings.Contains(check.Detail, "Disabled") {
		t.Fatalf("absent hub file doctor check = %+v, want disabled OK", check)
	}
	writeHubFile(t, instance, "https://hub.example.org/\n")
	if check := find(); !check.OK || !strings.Contains(check.Detail, "https://hub.example.org") {
		t.Fatalf("valid hub file doctor check = %+v, want enabled OK", check)
	}
	writeHubFile(t, instance, "http://hub.example.org\n")
	if check := find(); check.OK || !strings.Contains(check.Detail, mudcastHubURLFile) {
		t.Fatalf("invalid hub file doctor check = %+v, want a failure naming the file", check)
	}
}
