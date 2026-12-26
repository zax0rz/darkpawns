package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func withEnv(t *testing.T, env map[string]string) {
	t.Helper()
	originalLookup, originalSet := lookupEnv, setEnv
	lookupEnv = func(name string) (string, bool) {
		if value, ok := env[name]; ok {
			return value, true
		}
		return "", false
	}
	setEnv = func(name, value string) error {
		env[name] = value
		return nil
	}
	t.Cleanup(func() { lookupEnv, setEnv = originalLookup, originalSet })
}

func newManager(t *testing.T, env map[string]string) *Manager {
	t.Helper()
	withEnv(t, env)
	m, err := New(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return m
}

func TestNewWithoutFileWritesDefaults(t *testing.T) {
	m := newManager(t, nil)
	if got := m.Revision(); got != 1 {
		t.Fatalf("fresh revision = %d, want 1", got)
	}
	live := m.Live()
	if live.LoginIdleTimeout != 120*time.Second || live.TelnetMaxConns != 200 || live.WebSocketMaxTotalConns != 500 {
		t.Fatalf("defaults not applied: %+v", live)
	}
	if _, err := os.Stat(m.Path()); err != nil {
		t.Fatalf("settings file not created: %v", err)
	}
}

func TestSettingsSlicesDoNotAliasCallersOrReturnedViews(t *testing.T) {
	m := newManager(t, nil)

	access := Access{
		TrustedProxies:     []string{"127.0.0.1/32"},
		CORSAllowedOrigins: []string{"https://example.com"},
	}
	if _, err := m.SaveAccess(m.Revision(), access); err != nil {
		t.Fatalf("SaveAccess: %v", err)
	}

	contact := Contact{TurnstileHostnames: []string{"example.com"}}
	if _, err := m.SaveContact(m.Revision(), contact, nil); err != nil {
		t.Fatalf("SaveContact: %v", err)
	}
	access.TrustedProxies[0] = "10.0.0.0/8"
	access.CORSAllowedOrigins[0] = "https://attacker.example"
	contact.TurnstileHostnames[0] = "attacker.example"

	view := m.SettingsView()
	if view.Access.TrustedProxies[0] != "127.0.0.1/32" || view.Access.CORSAllowedOrigins[0] != "https://example.com" {
		t.Fatalf("save input changed settings view: %+v", view.Access)
	}
	if view.Contact.TurnstileHostnames[0] != "example.com" {
		t.Fatalf("save input changed settings view contact: %+v", view.Contact.Contact)
	}
	view.Access.CORSAllowedOrigins[0] = "https://view-mutated.example"
	view.Contact.TurnstileHostnames[0] = "view-mutated.example"
	view.Meta[GroupAccess].RestartFields[0] = "mutated"
	if got := m.SettingsView(); got.Access.CORSAllowedOrigins[0] != "https://example.com" || got.Contact.TurnstileHostnames[0] != "example.com" || got.Meta[GroupAccess].RestartFields[0] == "mutated" {
		t.Fatalf("returned settings view mutated manager state: %+v", got)
	}

	effective := m.Effective()
	effective.Access.CORSAllowedOrigins[0] = "https://effective-mutated.example"
	effective.Contact.TurnstileHostnames[0] = "effective-mutated.example"
	if got := m.Effective(); got.Access.CORSAllowedOrigins[0] != "https://example.com" || got.Contact.TurnstileHostnames[0] != "example.com" {
		t.Fatalf("returned effective config mutated manager state: %+v", got)
	}

	live := m.Live()
	live.CORSAllowedOrigins[0] = "https://live-mutated.example"
	if got := m.Live(); got.CORSAllowedOrigins[0] != "https://example.com" {
		t.Fatalf("returned live settings mutated manager state: %+v", got)
	}

	if _, err := m.SaveSessions(m.Revision(), Defaults().Sessions); err != nil {
		t.Fatalf("SaveSessions after caller mutation: %v", err)
	}
	if got := m.Effective(); got.Access.TrustedProxies[0] != "127.0.0.1/32" || got.Access.CORSAllowedOrigins[0] != "https://example.com" {
		t.Fatalf("caller mutation was persisted by the next save: %+v", got.Access)
	}
}

func TestMigrationImportsEnvironmentAndSealsSecrets(t *testing.T) {
	dir := t.TempDir()
	withEnv(t, map[string]string{
		"LOGIN_IDLE_TIMEOUT":   "90",
		"DP_MUDLOG_NTFY_TOKEN": "ntfy-token",
	})
	path := filepath.Join(dir, "settings.json")
	m, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if m.Live().LoginIdleTimeout != 90*time.Second {
		t.Fatalf("LOGIN_IDLE_TIMEOUT not imported: %v", m.Live().LoginIdleTimeout)
	}
	if value, ok := m.SecretValue(SecretStaffPushToken); !ok || value != "ntfy-token" {
		t.Fatalf("staff-push token not resolvable: %q %v", value, ok)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if strings.Contains(string(raw), "ntfy-token") {
		t.Fatal("plaintext secret material written to the settings file")
	}
	view := m.SettingsView()
	if !view.StaffPush.TokenSet {
		t.Fatal("secret presence not reported")
	}
	viewJSON, _ := json.Marshal(view)
	if strings.Contains(string(viewJSON), "ntfy-token") {
		t.Fatal("view leaks secret material")
	}
}

func TestLegacyGrapevineSettingsAndEnvironmentAreIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	config := Defaults()
	config.Revision = 7
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	stored["grapevine"] = json.RawMessage(`{"mode":"full","url":"not-a-url","client_id":"legacy-client"}`)
	stored["secrets"] = json.RawMessage(`{"grapevine_client_secret":"not-a-sealed-secret"}`)
	raw, err = json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	withEnv(t, map[string]string{
		"GRAPEVINE_MODE":          "full",
		"GRAPEVINE_URL":           "not-a-url",
		"GRAPEVINE_CLIENT_ID":     "legacy-client",
		"GRAPEVINE_CLIENT_SECRET": "legacy-secret",
	})
	m, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if m.Degraded() != nil {
		t.Fatalf("legacy values degraded the settings store: %v", m.Degraded())
	}
	if _, ok := m.cfg.Secrets[legacyGrapevineSecret]; ok {
		t.Fatal("legacy sealed secret was retained")
	}
	if _, err := m.SaveSessions(m.Revision(), Defaults().Sessions); err != nil {
		t.Fatalf("save after loading legacy values: %v", err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(raw)), "grapevine") {
		t.Fatalf("saved settings retained legacy fields: %s", raw)
	}
}

func TestEnvironmentOverridesFileAndIsBadged(t *testing.T) {
	m := newManager(t, nil)
	if _, err := m.SaveSessions(1, Sessions{LoginIdleTimeoutSeconds: 60, TelnetMaxConns: 200, TelnetMaxConnsPerIP: 8, WebSocketMaxConnsPerIP: 8, WebSocketMaxTotalConns: 500, AccountFailureWindowMinutes: 60}); err != nil {
		t.Fatalf("SaveSessions: %v", err)
	}
	withEnv(t, map[string]string{"LOGIN_IDLE_TIMEOUT": "45"})
	defer withEnv(t, nil)
	reloaded, err := New(m.Path())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.Live().LoginIdleTimeout != 45*time.Second {
		t.Fatalf("exported variable must win on reload: %v", reloaded.Live().LoginIdleTimeout)
	}
	view := reloaded.SettingsView()
	if len(view.Meta[GroupSessions].EnvOverridden) != 1 || view.Meta[GroupSessions].EnvOverridden[0] != "login_idle_timeout_seconds" {
		t.Fatalf("override not badged: %+v", view.Meta[GroupSessions])
	}
	// The file value is unchanged; only the effective value reflects the env.
	if reloaded.Effective().Sessions.LoginIdleTimeoutSeconds != 45 {
		t.Fatal("effective config must carry the override")
	}
}

func TestSaveConflictOnStaleRevision(t *testing.T) {
	m := newManager(t, nil)
	if _, err := m.SaveSessions(1, Defaults().Sessions); err != nil {
		t.Fatalf("first save: %v", err)
	}
	if _, err := m.SaveSessions(1, Defaults().Sessions); err == nil {
		t.Fatal("stale revision must conflict")
	}
}

func TestValidationRejections(t *testing.T) {
	m := newManager(t, nil)
	cases := []func() error{
		func() error {
			s := Defaults().Sessions
			s.TelnetMaxConns = 0
			_, err := m.SaveSessions(m.Revision(), s)
			return err
		},
		func() error {
			_, err := m.SaveAccess(m.Revision(), Access{TrustedProxies: []string{"not-a-cidr"}})
			return err
		},
		func() error {
			_, err := m.SaveAccess(m.Revision(), Access{CORSAllowedOrigins: []string{"https://example.com/path"}})
			return err
		},
		func() error {
			_, err := m.SaveAccess(m.Revision(), Access{AdminCORSOrigin: "ftp://example.com"})
			return err
		},
		func() error {
			p := Defaults().StaffPush
			p.URL = "https://ntfy.example.com/topic"
			_, err := m.SaveStaffPush(m.Revision(), p, nil)
			return err // token missing
		},
		func() error {
			_, err := m.SaveStaffPush(m.Revision(), StaffPush{MinLevel: 31, MinType: 1, RatePerMinute: 0}, nil)
			return err
		},
		func() error {
			_, err := m.SaveContact(m.Revision(), Contact{SMTPPort: 70000}, nil)
			return err
		},
	}
	for i, attempt := range cases {
		if err := attempt(); err == nil {
			t.Fatalf("case %d accepted an invalid value", i)
		}
	}
}

func TestSecretUpdateSetAndClear(t *testing.T) {
	m := newManager(t, nil)
	token := "tok-123456"
	if _, err := m.SaveStaffPush(1, StaffPush{URL: "https://ntfy.example.com/staff", MinLevel: 31, MinType: 1, RatePerMinute: 30}, SecretUpdate{SecretStaffPushToken: &token}); err != nil {
		t.Fatalf("save with secret: %v", err)
	}
	if value, ok := m.SecretValue(SecretStaffPushToken); !ok || value != token {
		t.Fatalf("secret not stored: %q %v", value, ok)
	}
	clear := ""
	result, err := m.SaveStaffPush(2, StaffPush{MinLevel: 31, MinType: 1, RatePerMinute: 30}, SecretUpdate{SecretStaffPushToken: &clear})
	if err != nil {
		t.Fatalf("clear secret: %v", err)
	}
	if _, ok := m.SecretValue(SecretStaffPushToken); ok {
		t.Fatal("cleared secret still resolvable")
	}
	// Clearing the token invalidates the URL pair: url set without token.
	if len(result.RestartRequired) == 0 {
		t.Fatal("clearing a restart-marked secret must be reported as restart-required")
	}
	if m.SettingsView().StaffPush.TokenSet {
		t.Fatal("view still reports token after clear")
	}
}

// A key file that already exists before the first secret save goes through the
// same checks as a generated one. The 16-byte key is a valid AES-128 key, so
// only the length check refuses it.
func TestSecretSaveChecksKeyFile(t *testing.T) {
	for _, tc := range []struct {
		name     string
		size     int
		mode     os.FileMode
		unixOnly bool
		ok       bool
	}{
		{name: "generated", ok: true},
		{name: "private", size: 32, mode: 0o600, ok: true},
		{name: "short", size: 16, mode: 0o600},
		{name: "group-readable", size: 32, mode: 0o640, unixOnly: true},
		{name: "world-readable", size: 32, mode: 0o604, unixOnly: true},
		{name: "directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.unixOnly && runtime.GOOS == "windows" {
				t.Skip("Windows has no Unix mode bits")
			}
			t.Setenv("DP_SETTINGS_KEY_PATH", "")
			m := newManager(t, nil)
			key := m.Path() + ".key"
			switch tc.name {
			case "generated":
			case "directory":
				if err := os.Mkdir(key, 0o700); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.WriteFile(key, []byte(strings.Repeat("k", tc.size)), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(key, tc.mode); err != nil {
					t.Fatal(err)
				}
			}
			token := "tok-123456"
			_, err := m.SaveStaffPush(1, StaffPush{URL: "https://ntfy.example.com/staff", MinLevel: 31, MinType: 1, RatePerMinute: 30}, SecretUpdate{SecretStaffPushToken: &token})
			if !tc.ok {
				if !errors.Is(err, ErrStorage) {
					t.Fatalf("unusable key: got %v, want ErrStorage", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("usable key refused: %v", err)
			}
			restarted, err := New(m.Path())
			if err != nil {
				t.Fatalf("restart: %v", err)
			}
			if value, ok := restarted.SecretValue(SecretStaffPushToken); !ok || value != token {
				t.Fatal("secret did not survive a restart")
			}
		})
	}
}

func TestLiveApplierSeesSaves(t *testing.T) {
	m := newManager(t, nil)
	var observed *Live
	m.SetOnLive(func(l *Live) { observed = l })
	m.ApplyLive()
	s := Defaults().Sessions
	s.TelnetMaxConns = 111
	if _, err := m.SaveSessions(m.Revision(), s); err != nil {
		t.Fatalf("save: %v", err)
	}
	if observed == nil || observed.TelnetMaxConns != 111 {
		t.Fatalf("live applier not notified: %+v", observed)
	}
}

func TestLivePublicationKeepsCommitOrder(t *testing.T) {
	m := newManager(t, nil)
	older := Defaults().Sessions
	older.TelnetMaxConns = 111
	if _, err := m.SaveSessions(m.Revision(), older); err != nil {
		t.Fatalf("first save: %v", err)
	}

	newer := older
	newer.TelnetMaxConns = 222
	olderEntered := make(chan bool, 1)
	newerApplied := make(chan struct{})
	releaseOlder := make(chan struct{})
	var applied atomic.Int64
	m.SetOnLive(func(live *Live) {
		if live.TelnetMaxConns == 111 {
			locked := !m.mu.TryLock()
			if !locked {
				m.mu.Unlock()
			}
			olderEntered <- locked
			<-releaseOlder
		}
		if live.TelnetMaxConns == 222 {
			close(newerApplied)
		}
		applied.Store(int64(live.TelnetMaxConns))
	})

	applyDone := make(chan struct{})
	go func() {
		m.ApplyLive()
		close(applyDone)
	}()
	publicationLocked := <-olderEntered
	commitDone := make(chan error, 1)
	go func() {
		_, err := m.SaveSessions(m.Revision(), newer)
		commitDone <- err
	}()
	if !publicationLocked {
		<-newerApplied
	}
	close(releaseOlder)
	if err := <-commitDone; err != nil {
		t.Fatalf("second save: %v", err)
	}
	<-applyDone
	if got := applied.Load(); got != 222 {
		t.Fatalf("live applier ended at %d, want newer value 222", got)
	}
	if got := m.Live().TelnetMaxConns; got != 222 {
		t.Fatalf("live snapshot ended at %d, want newer value 222", got)
	}
}

func TestPreviousGenerationRetained(t *testing.T) {
	m := newManager(t, nil)
	if _, err := m.SaveSessions(1, Defaults().Sessions); err != nil {
		t.Fatalf("save: %v", err)
	}
	data, err := os.ReadFile(m.Path() + ".previous")
	if err != nil {
		t.Fatalf("previous generation missing: %v", err)
	}
	var stored Config
	if err := json.Unmarshal(data, &stored); err != nil || stored.Revision != 1 {
		t.Fatalf("previous generation is not the prior file: %v %v", err, stored.Revision)
	}
}

func TestExportExcludesSecretsAndRestoreRoundTrips(t *testing.T) {
	m := newManager(t, nil)
	token := "tok-123456"
	if _, err := m.SaveStaffPush(1, StaffPush{URL: "https://ntfy.example.com/staff", MinLevel: 31, MinType: 1, RatePerMinute: 30}, SecretUpdate{SecretStaffPushToken: &token}); err != nil {
		t.Fatalf("save: %v", err)
	}
	bundle := m.Export("v0.1.7-test", time.Unix(0, 0).UTC())
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	if strings.Contains(string(raw), "tok-123456") {
		t.Fatal("export contains secret material")
	}
	// Change a value, then restore the bundle: preview reports the drift.
	s := Defaults().Sessions
	s.TelnetMaxConns = 150
	if _, err := m.SaveSessions(2, s); err != nil {
		t.Fatalf("save: %v", err)
	}
	preview, err := m.RestoreValidate(raw)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(preview.Diff) != 1 || preview.Diff[0].Field != "sessions.telnet_max_conns" {
		t.Fatalf("preview diff wrong: %+v", preview.Diff)
	}
	if len(preview.SecretsUntouched) != 1 || preview.SecretsUntouched[0] != SecretStaffPushToken {
		t.Fatalf("secrets must be reported untouched: %+v", preview.SecretsUntouched)
	}
	result, err := m.RestoreApply(3, raw)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if m.Effective().Sessions.TelnetMaxConns != 200 {
		t.Fatal("restore did not apply bundle value")
	}
	if value, ok := m.SecretValue(SecretStaffPushToken); !ok || value != token {
		t.Fatal("restore must keep existing secrets")
	}
	_ = result
}

func TestExportReturnsIndependentSettingsSlices(t *testing.T) {
	m := newManager(t, nil)
	access := Access{
		TrustedProxies:     []string{"192.0.2.1/32"},
		CORSAllowedOrigins: []string{"https://game.example"},
	}
	if _, err := m.SaveAccess(m.Revision(), access); err != nil {
		t.Fatalf("save access: %v", err)
	}
	contact := Contact{TurnstileHostnames: []string{"contact.example"}}
	if _, err := m.SaveContact(m.Revision(), contact, nil); err != nil {
		t.Fatalf("save contact: %v", err)
	}

	bundle := m.Export("v", time.Unix(0, 0).UTC())
	bundle.Access.TrustedProxies[0] = "198.51.100.1/32"
	bundle.Access.CORSAllowedOrigins[0] = "https://attacker.example"
	bundle.Contact.TurnstileHostnames[0] = "attacker.example"

	effective := m.Effective()
	if effective.Access.TrustedProxies[0] != "192.0.2.1/32" || effective.Access.CORSAllowedOrigins[0] != "https://game.example" {
		t.Fatalf("mutating exported access slices changed manager state: %+v", effective.Access)
	}
	if effective.Contact.TurnstileHostnames[0] != "contact.example" {
		t.Fatalf("mutating exported contact slice changed manager state: %+v", effective.Contact)
	}
}

func TestRestoreValidateReportsUnknownKeys(t *testing.T) {
	m := newManager(t, nil)
	bundle := m.Export("v", time.Unix(0, 0).UTC())
	raw, _ := json.Marshal(bundle)
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	document["future_field"] = "ignored"
	raw, _ = json.Marshal(document)
	preview, err := m.RestoreValidate(raw)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(preview.UnknownKeys) != 1 || preview.UnknownKeys[0] != "future_field" {
		t.Fatalf("unknown key not reported: %+v", preview.UnknownKeys)
	}
}

func TestContactIncompleteIsWarningNotRejection(t *testing.T) {
	m := newManager(t, nil)
	result, err := m.SaveContact(1, Contact{To: "admin@example.com", SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPUser: "admin"}, nil)
	if err != nil {
		t.Fatalf("partial contact must save: %v", err)
	}
	if result.Warning == "" {
		t.Fatal("incomplete contact must warn")
	}
	if m.SettingsView().Contact.Effective {
		t.Fatal("incomplete contact must stay disabled")
	}
}

func TestContactAppliesLiveWithoutRestart(t *testing.T) {
	m := newManager(t, nil)
	var gotContact Contact
	var gotSMTP, gotTurnstile string
	m.SetOnContact(func(c Contact, smtpPassword, turnstileSecret string) {
		gotContact = c
		gotSMTP = smtpPassword
		gotTurnstile = turnstileSecret
	})

	smtpPass := "smtp-secret"
	turnstileSec := "turnstile-secret"
	result, err := m.SaveContact(m.Revision(), Contact{
		To:                 "admin@darkpawns.org",
		SMTPHost:           "smtp.example.com",
		SMTPPort:           587,
		SMTPUser:           "noreply@darkpawns.org",
		TurnstileSiteKey:   "0x4AAAAAA_sitekey",
		TurnstileHostnames: []string{"darkpawns.org"},
	}, SecretUpdate{
		SecretContactSMTP:      &smtpPass,
		SecretContactTurnstile: &turnstileSec,
	})
	if err != nil {
		t.Fatalf("SaveContact: %v", err)
	}
	if len(result.RestartRequired) != 0 {
		t.Fatalf("contact save should apply live without restart, got restart_required=%v", result.RestartRequired)
	}
	if gotContact.TurnstileSiteKey != "0x4AAAAAA_sitekey" || gotSMTP != smtpPass || gotTurnstile != turnstileSec {
		t.Fatalf("onContact did not receive live contact settings: contact=%+v smtp=%q turnstile=%q", gotContact, gotSMTP, gotTurnstile)
	}
	if _, err := m.SaveContact(m.Revision(), Contact{TurnstileSiteKey: "has space"}, nil); err == nil {
		t.Fatal("whitespace in turnstile_site_key must be rejected")
	}
}

func TestCorruptFileDegradesInsteadOfFailing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"format": 1, "revision": 1, "sessions":`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	m, err := New(path)
	if err == nil {
		t.Fatal("a corrupt file must report its error")
	}
	if m == nil {
		t.Fatal("manager must still be returned so the server can run degraded")
	}
	if m.Degraded() == nil {
		t.Fatal("degraded state not reported")
	}
	s := Defaults().Sessions
	if _, saveErr := m.SaveSessions(m.Revision(), s); saveErr == nil {
		t.Fatal("saves must refuse while degraded")
	}
	if live := m.Live(); live.TelnetMaxConns != 200 {
		t.Fatalf("defaults not applied in degraded mode: %+v", live)
	}
	// The corrupt file must be untouched for manual repair.
	data, readErr := os.ReadFile(path)
	if readErr != nil || !strings.Contains(string(data), `"revision": 1`) {
		t.Fatal("corrupt file was overwritten or altered")
	}
}

// A value the boot installer wrote into the environment is not an operator
// export: a console save of that field must take effect and carry no override
// badge (DP-V017-01). These tests fail if the install stops being tracked.
func TestBootInstalledEnvDoesNotMaskConsoleSaves(t *testing.T) {
	env := map[string]string{}
	withEnv(t, env)
	m, err := New(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	p := Defaults().StaffPush
	p.MinLevel = 32
	if _, err := m.SaveStaffPush(m.Revision(), p, nil); err != nil {
		t.Fatalf("save staff-push level: %v", err)
	}
	// Boot installs the non-default file value, exactly like the server does.
	if installed, err := m.InstallEnv("DP_MUDLOG_NTFY_LEVEL", "32"); err != nil || !installed {
		t.Fatalf("InstallEnv: installed=%v err=%v", installed, err)
	}
	// The operator reverts the field in the console.
	p.MinLevel = 31
	result, err := m.SaveStaffPush(m.Revision(), p, nil)
	if err != nil {
		t.Fatalf("save off: %v", err)
	}
	if len(result.EnvOverridden) != 0 {
		t.Fatalf("boot-installed variable masked the save: %v", result.EnvOverridden)
	}
	view := m.SettingsView()
	if view.StaffPush.MinLevel != 31 {
		t.Fatalf("effective min level = %d; the boot-installed copy masks the console", view.StaffPush.MinLevel)
	}
	if fields := view.Meta[GroupStaffPush].EnvOverridden; len(fields) != 0 {
		t.Fatalf("boot-installed variable badged as an override: %v", fields)
	}
}

// A genuinely inherited export keeps winning and keeps its badge, including
// against an install attempt for the same variable.
func TestInheritedExportStillBadgesAndWins(t *testing.T) {
	env := map[string]string{"DP_MUDLOG_NTFY_LEVEL": "32"}
	withEnv(t, env)
	m, err := New(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if installed, err := m.InstallEnv("DP_MUDLOG_NTFY_LEVEL", "31"); err != nil || installed {
		t.Fatalf("an inherited export was overwritten: installed=%v err=%v", installed, err)
	}
	if env["DP_MUDLOG_NTFY_LEVEL"] != "32" {
		t.Fatalf("inherited environment changed to %q", env["DP_MUDLOG_NTFY_LEVEL"])
	}
	p := Defaults().StaffPush
	if _, err := m.SaveStaffPush(m.Revision(), p, nil); err != nil {
		t.Fatalf("save: %v", err)
	}
	view := m.SettingsView()
	if view.StaffPush.MinLevel != 32 {
		t.Fatalf("inherited export must keep winning, got %d", view.StaffPush.MinLevel)
	}
	if fields := view.Meta[GroupStaffPush].EnvOverridden; len(fields) != 1 || fields[0] != "min_level" {
		t.Fatalf("inherited export not badged: %v", fields)
	}
}

// The boot-installed copy of a secret must not keep a cleared or rotated
// secret alive for the life of the process.
func TestBootInstalledSecretDoesNotMaskConsoleChanges(t *testing.T) {
	env := map[string]string{}
	withEnv(t, env)
	m, err := New(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	secret := "ntfy-token"
	p := Defaults().StaffPush
	if _, err := m.SaveStaffPush(m.Revision(), p, SecretUpdate{SecretStaffPushToken: &secret}); err != nil {
		t.Fatalf("save secret: %v", err)
	}
	// Boot resolves the sealed value and installs it, as setSecret does.
	value, ok := m.SecretValue(SecretStaffPushToken)
	if !ok || value != "ntfy-token" {
		t.Fatalf("secret not resolvable: %q %v", value, ok)
	}
	if installed, err := m.InstallEnv("DP_MUDLOG_NTFY_TOKEN", value); err != nil || !installed {
		t.Fatalf("InstallEnv: installed=%v err=%v", installed, err)
	}
	empty := ""
	if _, err := m.SaveStaffPush(m.Revision(), p, SecretUpdate{SecretStaffPushToken: &empty}); err != nil {
		t.Fatalf("clear secret: %v", err)
	}
	if view := m.SettingsView(); view.StaffPush.TokenSet {
		t.Fatal("cleared secret still reported set; the boot-installed copy masks the console")
	}
}

// A genuinely inherited secret export keeps winning after the operator clears
// the sealed copy in the console.
func TestInheritedSecretExportStillWins(t *testing.T) {
	env := map[string]string{"DP_MUDLOG_NTFY_TOKEN": "inherited-token"}
	withEnv(t, env)
	m, err := New(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// Boot reads the secret (the export wins) and must not install over it.
	value, ok := m.SecretValue(SecretStaffPushToken)
	if !ok || value != "inherited-token" {
		t.Fatalf("exported secret not resolvable: %q %v", value, ok)
	}
	if installed, err := m.InstallEnv("DP_MUDLOG_NTFY_TOKEN", value); err != nil || installed {
		t.Fatalf("an inherited secret export was overwritten: installed=%v err=%v", installed, err)
	}
	empty := ""
	if _, err := m.SaveStaffPush(m.Revision(), Defaults().StaffPush, SecretUpdate{SecretStaffPushToken: &empty}); err != nil {
		t.Fatalf("clear secret: %v", err)
	}
	if view := m.SettingsView(); !view.StaffPush.TokenSet {
		t.Fatal("inherited secret export no longer wins after the console cleared the sealed copy")
	}
}
