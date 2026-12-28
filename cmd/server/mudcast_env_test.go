package main

import (
	"encoding/base64"
	"strings"
	"testing"

	mudcast "github.com/mudcast/mudcast/sdk/go"
)

func mudcastLookup(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func validMUDcastSigningKey(t *testing.T) string {
	t.Helper()
	_, priv, err := mudcast.GenerateSigningKey()
	if err != nil {
		t.Fatalf("GenerateSigningKey: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(priv.Seed())
}

// DP_MUDCAST_HUB_URL is the only opt-in: without it every other MUDcast
// variable is inert and streaming stays disabled, preserving the default.
func TestMUDcastConfigDisabledWithoutHubURL(t *testing.T) {
	key := validMUDcastSigningKey(t)
	cases := map[string]map[string]string{
		"empty":            {},
		"blank hub":        {"DP_MUDCAST_HUB_URL": "  "},
		"delay only":       {"DP_MUDCAST_MIN_DELAY": "30"},
		"signing key only": {"DP_MUDCAST_SIGNING_KEY": key},
		"legacy key only":  {"MUDCAST_SIGNING_KEY": key},
	}
	for name, values := range cases {
		t.Run(name, func(t *testing.T) {
			cfg, enabled, err := mudcastConfigFromEnv(mudcastLookup(values))
			if err != nil {
				t.Fatalf("mudcastConfigFromEnv: %v", err)
			}
			if enabled || cfg.HubURL != "" {
				t.Fatalf("disabled config = (%+v, %v), want off", cfg, enabled)
			}
		})
	}
}

func TestValidateMUDcastHubURL(t *testing.T) {
	valid := map[string]string{
		"https://hub.example.com":          "https://hub.example.com",
		"https://hub.example.com/":         "https://hub.example.com",
		"https://hub.example.com/mudcast/": "https://hub.example.com/mudcast",
		"https://127.0.0.1:8443":           "https://127.0.0.1:8443",
		"http://127.0.0.1:8080":            "http://127.0.0.1:8080",
		"http://localhost:9000":            "http://localhost:9000",
		"http://[::1]:9000":                "http://[::1]:9000",
		"HTTPS://HUB.EXAMPLE.COM":          "https://HUB.EXAMPLE.COM",
	}
	for raw, want := range valid {
		if got, err := validateMUDcastHubURL(raw); err != nil || got != want {
			t.Errorf("validateMUDcastHubURL(%q) = (%q, %v), want (%q, nil)", raw, got, err, want)
		}
	}
	invalid := []string{
		"http://hub.example.com",
		"http://192.168.1.10:8080",
		"ws://hub.example.com",
		"wss://hub.example.com",
		"ftp://hub.example.com",
		"https://",
		"//hub.example.com",
		"https://user:pass@hub.example.com",
		"https://hub.example.com?token=secret",
		"https://hub.example.com#fragment",
		"https://0.0.0.0:8443",
		"https://hub.example.com/a b",
		"",
	}
	for _, raw := range invalid {
		if got, err := validateMUDcastHubURL(raw); err == nil {
			t.Errorf("validateMUDcastHubURL(%q) = (%q, nil), want error", raw, got)
		}
	}
	// Errors must never echo a credential from the rejected URL.
	_, err := validateMUDcastHubURL("https://user:hunter2secret@hub.example.com")
	if err == nil || strings.Contains(err.Error(), "hunter2secret") {
		t.Fatalf("credential leaked in hub URL error: %v", err)
	}
	// The same plaintext-remote refusal applies through the config gate.
	cfg, enabled, err := mudcastConfigFromEnv(mudcastLookup(map[string]string{
		"DP_MUDCAST_HUB_URL": "http://hub.example.com",
	}))
	if err == nil || enabled || cfg.HubURL != "" {
		t.Fatalf("plaintext remote hub = (%+v, %v, %v), want disabled with error", cfg, enabled, err)
	}
}

func TestParseMUDcastMinDelay(t *testing.T) {
	valid := []struct {
		raw  string
		want int
	}{{"", 90}, {"0", 0}, {"90", 90}, {"3600", 3600}}
	for _, tc := range valid {
		if got, err := parseMUDcastMinDelay(tc.raw); err != nil || got != tc.want {
			t.Errorf("parseMUDcastMinDelay(%q) = (%d, %v), want (%d, nil)", tc.raw, got, err, tc.want)
		}
	}
	if got, err := parseMUDcastMinDelay(" 45"); err != nil || got != 45 {
		t.Errorf("parseMUDcastMinDelay with surrounding space = (%d, %v), want (45, nil)", got, err)
	}
	for _, raw := range []string{"-1", "3601", "abc", "1.5", "99999999999999999999"} {
		if got, err := parseMUDcastMinDelay(raw); err == nil {
			t.Errorf("parseMUDcastMinDelay(%q) = (%d, nil), want error", raw, got)
		}
	}
	// An invalid delay with a valid hub disables streaming instead of
	// silently substituting a default.
	_, enabled, err := mudcastConfigFromEnv(mudcastLookup(map[string]string{
		"DP_MUDCAST_HUB_URL":   "https://hub.example.com",
		"DP_MUDCAST_MIN_DELAY": "-5",
	}))
	if err == nil || enabled {
		t.Fatalf("invalid delay = (enabled=%v, err=%v), want disabled with error", enabled, err)
	}
}

func TestMUDcastConfigSigningKeyValidation(t *testing.T) {
	key := validMUDcastSigningKey(t)
	cfg, enabled, err := mudcastConfigFromEnv(mudcastLookup(map[string]string{
		"DP_MUDCAST_HUB_URL":     "https://hub.example.com",
		"DP_MUDCAST_SIGNING_KEY": key,
	}))
	if err != nil || !enabled {
		t.Fatalf("valid signing config = (enabled=%v, err=%v)", enabled, err)
	}
	if cfg.SigningKey != key || cfg.SigningKID != "dp-2026-01" || cfg.Domain != "darkpawns.org" {
		t.Fatalf("unexpected signing defaults: %+v", cfg)
	}
	if cfg.MinDelaySec != 90 || cfg.MUD != "darkpawns" || cfg.MUDName != "Dark Pawns" ||
		cfg.PlayURL != "https://darkpawns.org/play" || cfg.LiveURL != "https://darkpawns.org/live" {
		t.Fatalf("unexpected fixed defaults: %+v", cfg)
	}
	// No external announce is wired: a go-live callback would leak stream
	// metadata before t_pub.
	if cfg.OnGoLive != nil {
		t.Fatal("OnGoLive must stay nil so no external announce fires at connect time")
	}

	// An invalid configured key disables streaming rather than connecting
	// unattested, and the error never echoes the key value.
	_, enabled, err = mudcastConfigFromEnv(mudcastLookup(map[string]string{
		"DP_MUDCAST_HUB_URL":     "https://hub.example.com",
		"DP_MUDCAST_SIGNING_KEY": "invalid-key-material-xyz",
	}))
	if err == nil || enabled {
		t.Fatalf("invalid key = (enabled=%v, err=%v), want disabled with error", enabled, err)
	}
	if strings.Contains(err.Error(), "invalid-key-material-xyz") {
		t.Fatalf("signing key leaked in error: %v", err)
	}
	short := base64.RawURLEncoding.EncodeToString([]byte("short"))
	if _, enabled, err := mudcastConfigFromEnv(mudcastLookup(map[string]string{
		"DP_MUDCAST_HUB_URL":     "https://hub.example.com",
		"DP_MUDCAST_SIGNING_KEY": short,
	})); err == nil || enabled {
		t.Fatalf("short key = (enabled=%v, err=%v), want disabled with error", enabled, err)
	}
}

func TestMUDcastConfigSigningOptions(t *testing.T) {
	key := validMUDcastSigningKey(t)
	cfg, enabled, err := mudcastConfigFromEnv(mudcastLookup(map[string]string{
		"DP_MUDCAST_HUB_URL":     "https://hub.example.com",
		"DP_MUDCAST_SIGNING_KEY": key,
		"DP_MUDCAST_SIGNING_KID": "dp-2026-02",
		"DP_MUDCAST_DOMAIN":      "MUD.Example.COM",
		"DP_MUDCAST_MIN_DELAY":   "120",
	}))
	if err != nil || !enabled {
		t.Fatalf("custom signing config = (enabled=%v, err=%v)", enabled, err)
	}
	if cfg.SigningKID != "dp-2026-02" || cfg.Domain != "mud.example.com" || cfg.MinDelaySec != 120 {
		t.Fatalf("custom options not honored: %+v", cfg)
	}

	for name, values := range map[string]map[string]string{
		"KID with space":     {"DP_MUDCAST_SIGNING_KID": "bad kid!"},
		"KID path":           {"DP_MUDCAST_SIGNING_KID": "a/b"},
		"KID too long":       {"DP_MUDCAST_SIGNING_KID": strings.Repeat("a", 65)},
		"domain no dot":      {"DP_MUDCAST_DOMAIN": "localhost"},
		"domain scheme":      {"DP_MUDCAST_DOMAIN": "https://example.com"},
		"domain port":        {"DP_MUDCAST_DOMAIN": "example.com:8443"},
		"domain underscore":  {"DP_MUDCAST_DOMAIN": "bad_domain.com"},
		"domain hyphen":      {"DP_MUDCAST_DOMAIN": "-bad.com"},
		"domain empty label": {"DP_MUDCAST_DOMAIN": "a..com"},
	} {
		t.Run(name, func(t *testing.T) {
			values["DP_MUDCAST_HUB_URL"] = "https://hub.example.com"
			values["DP_MUDCAST_SIGNING_KEY"] = key
			if _, enabled, err := mudcastConfigFromEnv(mudcastLookup(values)); err == nil || enabled {
				t.Fatalf("enabled=%v err=%v, want disabled with error", enabled, err)
			}
		})
	}
}

// The legacy alternate spellings and the play/live overrides are not part of
// the config anymore: the hub URL alone opts in, with fixed Dark Pawns URLs.
func TestMUDcastConfigIgnoresLegacyEnv(t *testing.T) {
	cfg, enabled, err := mudcastConfigFromEnv(mudcastLookup(map[string]string{
		"DP_MUDCAST_HUB_URL":  "https://hub.example.com",
		"DP_MUDCAST_PLAY_URL": "https://evil.example.invalid/play",
		"DP_MUDCAST_LIVE_URL": "https://evil.example.invalid/live",
		"MUDCAST_SIGNING_KEY": validMUDcastSigningKey(t),
		"MUDCAST_SIGNING_KID": "legacy-kid",
	}))
	if err != nil || !enabled {
		t.Fatalf("config = (enabled=%v, err=%v)", enabled, err)
	}
	if cfg.PlayURL != "https://darkpawns.org/play" || cfg.LiveURL != "https://darkpawns.org/live" {
		t.Fatalf("play/live overrides honored: %+v", cfg)
	}
	if cfg.SigningKey != "" || cfg.SigningKID != "dp-2026-01" {
		t.Fatalf("legacy signing spellings honored: %+v", cfg)
	}
}
