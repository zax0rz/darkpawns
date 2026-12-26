package portable

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHostingConfigurationFailsClosed(t *testing.T) {
	for _, cfg := range []Config{
		{HTTPPort: 4350, TelnetPort: 4350},
		{HTTPPort: 4350, TelnetPort: 7777, WhodPort: 7777},
		{HTTPPort: 4350, WhodPort: -1},
		{HTTPPort: 4350, TelnetTLSPort: 7778},
		{HTTPPort: 4350, ServerEnv: map[string]string{"DP_ALLOW_NO_DB": "1"}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"JWT_SECRET": "foreign"}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"DP_MUDLET_MAP_URL": "http://example.invalid/map"}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"DP_MUDLET_MAP_URL": "https://user:password@example.invalid/map"}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"DP_DISCORD_INVITE_URL": "http://example.invalid/discord"}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"DP_DISCORD_APPLICATION_ID": "not-a-snowflake"}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"DP_MSSP_WEBSITE": "http://example.invalid"}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"DP_MSSP_DISCORD": "example.invalid/discord"}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"DP_MSSP_ICON": "https://user:password@example.invalid/icon.png"}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"DP_MSSP_CONTACT": ""}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"DP_MSSP_CONTACT": "admin@example.invalid\x01PLAYERS"}},
		{HTTPPort: 4350, ServerEnv: map[string]string{"TELNET_TLS_KEY_FILE": "relative.key"}},
		{HTTPPort: 4350, MudletDirectory: "relative"},
	} {
		if err := cfg.validateHosting(); err == nil {
			t.Fatalf("unsafe hosting configuration accepted: %+v", cfg)
		}
	}
	cfg := Config{HTTPPort: 4350, TelnetPort: 7777, TelnetTLSPort: 7778, WhodPort: 7779, ServerEnv: map[string]string{
		"TELNET_TLS_CERT_FILE":      filepath.Join(t.TempDir(), "cert"),
		"TELNET_TLS_KEY_FILE":       filepath.Join(t.TempDir(), "key"),
		"DP_MUDLET_PACKAGE_URL":     "https://example.invalid/darkpawns.xml",
		"DP_DISCORD_APPLICATION_ID": "1581796896517787750",
		"DP_DISCORD_INVITE_URL":     "https://darkpawns.org/discord/",
		"DP_DISCORD_SMALL_IMAGE":    "discord_server_icon_1024_square",
		"DP_MSSP_NAME":              "Example Pawns",
		"DP_MSSP_DESCRIPTION":       "An example world.",
		"DP_MSSP_WEBSITE":           "https://example.invalid",
		"DP_MSSP_CONTACT":           "admin@example.invalid",
		"DP_MSSP_DISCORD":           "https://example.invalid/discord",
		"DP_MSSP_ICON":              "https://example.invalid/icon.png",
	}}
	if err := cfg.validateHosting(); err != nil {
		t.Fatal(err)
	}
	env := strings.Join(instanceEnv([]string{"DP_MUDLET_PACKAGE_URL=https://foreign.invalid/pkg", "TELNET_TLS_KEY_FILE=foreign", "DP_MSSP_CONTACT=foreign", "DP_MSSP_LOCATION=foreign"}, "bundle", "instance", cfg), "\n")
	if strings.Contains(env, "foreign") || !strings.Contains(env, "DP_MUDLET_PACKAGE_URL=https://example.invalid/darkpawns.xml") || !strings.Contains(env, "DP_MSSP_CONTACT=admin@example.invalid") {
		t.Fatal("hosting settings leaked from another instance or explicit configuration was lost")
	}
}

func TestPublishMudletPreservesOtherFilesAndRefusesMissingPayload(t *testing.T) {
	bundle, public := t.TempDir(), t.TempDir()
	source := filepath.Join(bundle, "release-assets", "mudlet")
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	packageFile := filepath.Join(source, "darkpawns.xml")
	if err := os.WriteFile(packageFile, []byte("new package"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(public, "other.xml")
	if err := os.WriteFile(other, []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{MudletDirectory: public}
	for range 2 {
		if err := publishMudlet(bundle, cfg); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(filepath.Join(public, "darkpawns.xml"))
	if err != nil || string(got) != "new package" {
		t.Fatal(string(got), err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(public, "darkpawns.xml"))
		if err != nil || info.Mode().Perm() != 0o644 {
			t.Fatal("public package must be readable by the reverse proxy", err)
		}
	}
	if err := os.Remove(packageFile); err != nil {
		t.Fatal(err)
	}
	if err := publishMudlet(bundle, cfg); err == nil {
		t.Fatal("missing package accepted")
	}
	got, err = os.ReadFile(other)
	if err != nil || string(got) != "unrelated" {
		t.Fatal("unrelated public file changed", err)
	}
	got, err = os.ReadFile(filepath.Join(public, "darkpawns.xml"))
	if err != nil || string(got) != "new package" {
		t.Fatal("failed publication changed the active package", err)
	}
}

func TestSupervisionRespectsStopAndPendingRecovery(t *testing.T) {
	bundle := fixture(t)
	// Reach the instance through a symlink on every platform that allows one,
	// as macOS temp dirs always do (/var -> /private/var). readUpdate compares
	// the journal against the canonical instance, so a fixture built from the
	// link path must fail here on Linux too, not only on the macOS runner.
	root := t.TempDir()
	instance := filepath.Join(root, "world")
	if runtime.GOOS != "windows" {
		real := filepath.Join(root, "real")
		if err := os.Mkdir(real, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
		instance = filepath.Join(root, "link", "world")
	}
	if err := Init(bundle, instance, 4350); err != nil {
		t.Fatal(err)
	}
	if err := updateJSON(filepath.Join(instance, ".supervision.json"), supervisionState{Wanted: true}); err != nil {
		t.Fatal(err)
	}
	if err := Stop(context.Background(), instance); err != nil {
		t.Fatal(err)
	}
	if err := ensureSupervised(context.Background(), "missing bundle must not launch", instance); err != nil {
		t.Fatal("an intentional stop tried to launch a game", err)
	}
	if err := setSupervisionIntent(instance, true); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(instance, ".updates"), 0o700); err != nil {
		t.Fatal(err)
	}
	// PrepareUpdate writes the journal from the canonical instance path;
	// journalRecord builds the fixture the same way.
	if err := saveUpdate(instance, journalRecord(instance, strings.Repeat("a", 32), "prepared")); err != nil {
		t.Fatal(err)
	}
	if err := ensureSupervised(context.Background(), "missing bundle must not launch", instance); err != nil {
		t.Fatal("pending recovery was not left to the operator", err)
	}
	if err := os.WriteFile(filepath.Join(instance, ".updates", "transaction.json"), []byte("broken journal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ensureSupervised(context.Background(), "missing bundle must not launch", instance); err == nil || !strings.Contains(err.Error(), filepath.Join(instance, ".updates", "transaction.json")) {
		t.Fatalf("journal parse failure = %v, want an error naming transaction.json", err)
	}
	var state supervisionState
	if err := readJSON(filepath.Join(instance, ".supervision.json"), &state); err != nil || !state.Wanted {
		t.Fatal("update wait changed desired state", err)
	}
}

func TestHostedListenerPreflightRefusesOccupiedPort(t *testing.T) {
	// Occupy the same wildcard listener used by the game and its preflight.
	// On macOS an IPv4-only loopback listener can coexist with the wildcard
	// IPv6 listener selected by net.Listen("tcp", ":port").
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	if err := preflightHosting(context.Background(), Config{TelnetPort: port}); err == nil {
		t.Fatal("occupied hosted listener was accepted")
	}
}

func TestNewLocalConfigAndExistingHostedBindings(t *testing.T) {
	bundle := fixture(t)
	instance := filepath.Join(t.TempDir(), "new-local")
	if err := Init(bundle, instance, 4350); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(instance)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TelnetPort != 7777 || cfg.TelnetBind != "127.0.0.1" || !cfg.GreetingOverlay {
		t.Fatalf("local defaults: %+v", cfg)
	}
	old := Config{Format: Format, HTTPPort: 4350, TelnetPort: 7777, JWTSecret: cfg.JWTSecret}
	path := filepath.Join(instance, "instance.json")
	if err := updateJSON(path, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(instance)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.TelnetBind != "" || loaded.GreetingOverlay {
		t.Fatal("existing host configuration changed")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("load rewrote existing configuration")
	}
	for _, bind := range []string{"localhost", "127.0.0.1:7777", "bad\nbind"} {
		if err := (Config{HTTPPort: 4350, TelnetBind: bind}).validateHosting(); err == nil {
			t.Fatal(bind)
		}
	}
}
