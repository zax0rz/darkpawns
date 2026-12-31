package admin

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/audit"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/notify"
)

// The console's contract for stream announcements, which ride the existing
// notifications read and save: the switch is in every read, is required in
// every save, cannot be consented to while the Discord destination is off,
// and is audited by which way it was set.
func TestNotificationStreamAnnounceConsent(t *testing.T) {
	setJWTSecret(t)
	t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin.json"))
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", "https://discord.com/api/webhooks/123/never-return-this-secret")
	auditPath := filepath.Join(t.TempDir(), "audit.log")
	logger, err := audit.NewAuditLogger(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := logger.Close(); err != nil {
			t.Errorf("close audit log: %v", err)
		}
	})
	database := newOLCTestDatabase(t, game.LVL_IMPL, 1)
	service, err := notify.New(filepath.Join(t.TempDir(), "notifications.json"))
	if err != nil {
		t.Fatal(err)
	}
	router, err := newRouter(newOLCTestWorld(t), logger, NewLogBuffer(10), database, nil, WithNotifications(service))
	if err != nil {
		t.Fatal(err)
	}
	token := generateTestToken(t, "admin")
	calls := 0
	request := func(method, path string, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		calls++
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", calls)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Requested-With", "darkpawns-admin")
		req.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		router.handler.ServeHTTP(out, req)
		if strings.Contains(out.Body.String(), "never-return-this-secret") {
			t.Fatalf("credential echoed by %s %s: %d", method, path, out.Code)
		}
		return out
	}
	body := func(c notify.Config) string {
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	out := request("GET", "/admin/notifications", "")
	if out.Code != 200 || !strings.Contains(out.Body.String(), `"announce_stream_live":false`) {
		t.Fatalf("a fresh read does not show the switch off: %d %s", out.Code, out.Body.String())
	}

	// Consent while the destination is off: refused with a fixed sentence,
	// nothing stored, nothing audited as consent.
	c := service.View().Config
	c.AnnounceStreamLive = true
	out = request("PUT", "/admin/notifications", body(c))
	if out.Code != 422 || !strings.Contains(out.Body.String(), notify.ErrStreamLiveUnavailable.Error()) {
		t.Fatalf("consent with the destination off: %d %s", out.Code, out.Body.String())
	}
	if service.View().Config.AnnounceStreamLive || service.View().Config.Revision != c.Revision {
		t.Fatalf("a refused save changed the settings: %+v", service.View().Config)
	}

	// The destination on, then consent: stored, returned, and audited.
	c.Discord = notify.Destination{Enabled: true, Events: []string{notify.Login}}
	out = request("PUT", "/admin/notifications", body(c))
	if out.Code != 200 || !strings.Contains(out.Body.String(), `"announce_stream_live":true`) || !service.StreamLiveEnabled() {
		t.Fatalf("consent was not saved: %d %s", out.Code, out.Body.String())
	}

	// A console built before the switch sends a body without the key. That
	// is refused, not read as a change: consent is neither kept nor lost by
	// a request that never named it.
	current := service.View().Config
	var withoutKey map[string]any
	if err := json.Unmarshal([]byte(body(current)), &withoutKey); err != nil {
		t.Fatal(err)
	}
	delete(withoutKey, "announce_stream_live")
	raw, err := json.Marshal(withoutKey)
	if err != nil {
		t.Fatal(err)
	}
	out = request("PUT", "/admin/notifications", string(raw))
	if out.Code != 422 || !strings.Contains(out.Body.String(), "announce_stream_live") {
		t.Fatalf("a body without the switch was not refused for lacking it: %d %s", out.Code, out.Body.String())
	}
	if !service.View().Config.AnnounceStreamLive || service.View().Config.Revision != current.Revision {
		t.Fatalf("a body without the switch changed the settings: %+v", service.View().Config)
	}
	// A value that is not a boolean is refused before the service sees it.
	current = service.View().Config
	out = request("PUT", "/admin/notifications", strings.Replace(body(current), `"announce_stream_live":true`, `"announce_stream_live":"yes"`, 1))
	if out.Code != 422 {
		t.Fatalf("a non-boolean switch was accepted: %d %s", out.Code, out.Body.String())
	}

	// Turning the destination off while the switch is on is refused too:
	// the console cannot leave consent pointing at a channel that is off.
	current = service.View().Config
	current.Discord.Enabled = false
	out = request("PUT", "/admin/notifications", body(current))
	if out.Code != 422 || service.StreamLiveEnabled() != true {
		t.Fatalf("destination off with the switch on: %d %s", out.Code, out.Body.String())
	}

	// Withdrawn explicitly: off, and audited as off.
	current = service.View().Config
	current.AnnounceStreamLive = false
	out = request("PUT", "/admin/notifications", body(current))
	if out.Code != 200 || service.StreamLiveEnabled() {
		t.Fatalf("withdrawal was not saved: %d %s", out.Code, out.Body.String())
	}

	trail, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"notifications.save", "stream announcements on", "stream announcements off"} {
		if !strings.Contains(string(trail), want) {
			t.Fatalf("audit trail lacks %q:\n%s", want, trail)
		}
	}
	if n := strings.Count(string(trail), "stream announcements on"); n != 1 {
		t.Fatalf("audit trail records consent %d times, want exactly the one accepted save:\n%s", n, trail)
	}
	if strings.Contains(string(trail), "never-return-this-secret") {
		t.Fatal("audit trail captured the credential")
	}

	// The documented contract: one boolean, required, in the save body.
	spec := router.api.OpenAPI()
	schema := spec.Paths["/admin/notifications"].Put.RequestBody.Content["application/json"].Schema
	if schema.Ref != "" {
		schema = spec.Components.Schemas.SchemaFromRef(schema.Ref)
	}
	field := schema.Properties["announce_stream_live"]
	if field == nil || field.Type != "boolean" {
		t.Fatalf("announce_stream_live is not a boolean in the save contract: %+v", field)
	}
	for _, required := range schema.Required {
		if required == "announce_stream_live" {
			return
		}
	}
	t.Fatalf("save contract does not require announce_stream_live: %v", schema.Required)
}

// Removing the Discord credentials disables that destination and withdraws
// consent with it: the switch cannot outlive the channel it routes to.
func TestNotificationCredentialRemovalWithdrawsStreamConsent(t *testing.T) {
	setJWTSecret(t)
	t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin.json"))
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", "https://discord.com/api/webhooks/123/never-return-this-secret")
	database := newOLCTestDatabase(t, game.LVL_IMPL, 1)
	service, err := notify.New(filepath.Join(t.TempDir(), "notifications.json"))
	if err != nil {
		t.Fatal(err)
	}
	router, err := newRouter(newOLCTestWorld(t), nil, NewLogBuffer(10), database, nil, WithNotifications(service))
	if err != nil {
		t.Fatal(err)
	}
	token := generateTestToken(t, "admin")
	c := service.View().Config
	c.Discord = notify.Destination{Enabled: true}
	c.AnnounceStreamLive = true
	if err := service.Save(c); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("DELETE", "/admin/notifications/discord/credentials", strings.NewReader(fmt.Sprintf(`{"revision":%d}`, service.View().Config.Revision)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "darkpawns-admin")
	req.Header.Set("Authorization", "Bearer "+token)
	out := httptest.NewRecorder()
	router.handler.ServeHTTP(out, req)
	if out.Code != 200 {
		t.Fatalf("credential removal %d %s", out.Code, out.Body.String())
	}
	view := service.View()
	if view.Config.Discord.Enabled || view.Config.AnnounceStreamLive || service.StreamLiveEnabled() {
		t.Fatalf("consent outlived the destination: %+v", view.Config)
	}
	// A later save of that state is not blocked by a switch nobody set.
	if err := service.Save(service.View().Config); err != nil {
		t.Fatalf("saving after credential removal: %v", err)
	}
}
