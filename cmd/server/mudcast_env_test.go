package main

import (
	"encoding/base64"
	"path/filepath"
	"strings"
	"testing"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/notify"
	"github.com/zax0rz/darkpawns/pkg/session"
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
	// A blank DP_MUDCAST_MIN_DELAY is unset: it adds no floor, and the admin
	// policy's delay_sec (30 by default, session.DefaultMUDcastPolicy) is
	// the least delay instead.
	valid := []struct {
		raw  string
		want int
	}{{"", 0}, {"0", 0}, {"30", 30}, {"90", 90}, {"3600", 3600}}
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

// The unset minimum is no longer the 30 second default in disguise: the
// admin policy owns that (session.DefaultMUDcastPolicy), and a floor the
// administrator could not lower would make delay_sec a lie.
func TestMUDcastDefaultDelayComesFromPolicy(t *testing.T) {
	cfg, enabled, err := mudcastConfigFromEnv(mudcastLookup(map[string]string{
		"DP_MUDCAST_HUB_URL": "https://hub.example.com",
	}))
	if err != nil || !enabled {
		t.Fatalf("mudcastConfigFromEnv = (enabled=%v, err=%v), want enabled", enabled, err)
	}
	if cfg.MinDelaySec != 0 {
		t.Errorf("unset DP_MUDCAST_MIN_DELAY: MinDelaySec = %d, want 0 (no operator floor)", cfg.MinDelaySec)
	}
	if want := 30; session.DefaultMUDcastPolicy().DelaySec != want {
		t.Errorf("session.DefaultMUDcastPolicy().DelaySec = %d, want %d", session.DefaultMUDcastPolicy().DelaySec, want)
	}
	explicit, _, err := mudcastConfigFromEnv(mudcastLookup(map[string]string{
		"DP_MUDCAST_HUB_URL":   "https://hub.example.com",
		"DP_MUDCAST_MIN_DELAY": "120",
	}))
	if err != nil || explicit.MinDelaySec != 120 {
		t.Errorf("explicit DP_MUDCAST_MIN_DELAY = (%d, %v), want (120, nil)", explicit.MinDelaySec, err)
	}
}

func TestMUDcastPolicyPath(t *testing.T) {
	tests := []struct {
		name        string
		settings    string
		env         map[string]string
		want        string
		wantAbsRoot string
	}{
		{
			name:     "beside the launcher's settings file",
			settings: "/srv/instances/main/lib/data/settings.json",
			want:     filepath.FromSlash("/srv/instances/main/lib/data/mudcast-policy.json"),
		}, {
			name:     "explicit override wins",
			settings: "/srv/instances/main/lib/data/settings.json",
			env:      map[string]string{"DP_MUDCAST_POLICY_PATH": " /etc/dp/broadcast.json "},
			want:     "/etc/dp/broadcast.json",
		}, {
			name:     "blank override is no override",
			settings: "/srv/instances/main/lib/data/settings.json",
			env:      map[string]string{"DP_MUDCAST_POLICY_PATH": "  "},
			want:     filepath.FromSlash("/srv/instances/main/lib/data/mudcast-policy.json"),
		}, {
			name:        "checkout default is relative to the game root",
			settings:    "",
			wantAbsRoot: "data",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mudcastPolicyPath(tc.settings, mudcastLookup(tc.env))
			if tc.wantAbsRoot != "" {
				abs, err := filepath.Abs(got)
				if err != nil || !strings.HasSuffix(filepath.ToSlash(abs), "/"+tc.wantAbsRoot+"/mudcast-policy.json") {
					t.Errorf("mudcastPolicyPath(%q) = %q (abs %q, %v), want under %q", tc.settings, got, abs, err, tc.wantAbsRoot)
				}
				return
			}
			if got != tc.want {
				t.Errorf("mudcastPolicyPath(%q) = %q, want %q", tc.settings, got, tc.want)
			}
		})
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
	if cfg.MinDelaySec != 0 || cfg.MUD != "darkpawns" || cfg.MUDName != "Dark Pawns" ||
		cfg.PlayURL != "https://darkpawns.org/play" || cfg.LiveURL != "https://darkpawns.org/live" {
		t.Fatalf("unexpected fixed defaults: %+v", cfg)
	}
	// The link an announcement would carry is built from the hub URL
	// validated above: nothing in the environment names another public
	// base, so a link can never point away from the operator's hub.
	if cfg.PublicURL != "" {
		t.Fatalf("PublicURL = %q from the environment, want unset (it defaults to the validated hub URL)", cfg.PublicURL)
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

// Discord go-live announcements have no environment switch. The legacy
// webhook variable still supplies the Discord destination's credentials,
// but consent itself is one boolean in the notification routing that only
// the console sets: a server that starts with nothing but environment
// settings cannot announce a stream, whatever an operator might type into
// a unit file.
func TestMUDcastAnnounceRouteIsOffByDefault(t *testing.T) {
	key := validMUDcastSigningKey(t)
	base := map[string]string{"DP_MUDCAST_HUB_URL": "https://hub.example.com", "DP_MUDCAST_SIGNING_KEY": key}
	plain, enabled, err := mudcastConfigFromEnv(mudcastLookup(base))
	if err != nil || !enabled {
		t.Fatalf("baseline config = (enabled=%v, err=%v)", enabled, err)
	}
	// Plausible spellings of a switch are not read: none changes the
	// MUDcast configuration or fails it.
	for _, name := range []string{
		"DP_MUDCAST_ANNOUNCE_DISCORD", "DP_MUDCAST_DISCORD_ANNOUNCE", "DP_MUDCAST_DISCORD_WEBHOOK",
		"DP_DISCORD_STREAM_ANNOUNCE", "DP_NOTIFY_ANNOUNCE_STREAM_LIVE", "DP_NOTIFY_STREAM_LIVE",
		"MUDCAST_ANNOUNCE", "DP_MUDCAST_ON_GO_LIVE",
	} {
		values := map[string]string{"DP_MUDCAST_HUB_URL": base["DP_MUDCAST_HUB_URL"], "DP_MUDCAST_SIGNING_KEY": key, name: "1"}
		cfg, on, err := mudcastConfigFromEnv(mudcastLookup(values))
		if err != nil || !on || cfg != plain {
			t.Errorf("%s changed the MUDcast configuration: (%+v, %v, %v)", name, cfg, on, err)
		}
	}

	// Credentials alone are not consent: with the webhook in the
	// environment the destination is ready, and the route is still off.
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", "https://discord.com/api/webhooks/123456/invented-fixture")
	service, err := notify.New(filepath.Join(t.TempDir(), "notifications.json"))
	if err != nil {
		t.Fatal(err)
	}
	view := service.View()
	if !view.Status[notify.Discord].Ready || view.Status[notify.Discord].Source != "environment" {
		t.Fatalf("fixture should leave the Discord destination ready from the environment: %+v", view.Status[notify.Discord])
	}
	if view.Config.AnnounceStreamLive || service.StreamLiveEnabled() {
		t.Fatal("a server that starts with only environment settings can announce streams")
	}
	// Enabling the destination for character events is still not consent.
	c := view.Config
	c.Discord = notify.Destination{Enabled: true, Events: []string{notify.Login}}
	if err := service.Save(c); err != nil {
		t.Fatal(err)
	}
	if service.StreamLiveEnabled() {
		t.Fatal("enabling Discord character events turned on stream announcements")
	}
	// Consent on top of that is the only way on, and it is refused without
	// the destination: there is no state in which a stream can be
	// announced while the route reads off.
	c = service.View().Config
	c.AnnounceStreamLive = true
	if err := service.Save(c); err != nil {
		t.Fatal(err)
	}
	if !service.StreamLiveEnabled() {
		t.Fatal("consent on an enabled, ready destination did not arm the route")
	}
}
