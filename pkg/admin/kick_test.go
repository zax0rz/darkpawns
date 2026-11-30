package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/audit"
	"github.com/zax0rz/darkpawns/pkg/auth"
	"github.com/zax0rz/darkpawns/pkg/game"
)

type fakeKicker struct {
	online    map[string]bool
	gotName   string
	gotNotice string
	onKick    func()
}

func (f *fakeKicker) Kick(playerName string, notice string) bool {
	f.gotName, f.gotNotice = playerName, notice
	if f.onKick != nil {
		f.onKick()
	}
	return f.online[playerName]
}

func adminContext(role string) context.Context {
	return auth.SetClaimsOnContext(context.Background(), &auth.Claims{PlayerName: "Admin", Role: role})
}

func serveKick(t *testing.T, kicker sessionKicker, role string) *httptest.ResponseRecorder {
	t.Helper()
	handler := handlePlayerDetail(testWorld(t), nil, kicker)
	req := httptest.NewRequest(http.MethodPost, "/admin/players/TestPlayer/kick", nil).WithContext(adminContext(role))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestHandlePlayerKick(t *testing.T) {
	kicker := &fakeKicker{online: map[string]bool{"TestPlayer": true}}
	rec := serveKick(t, kicker, "admin")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body["status"] != "kicked" {
		t.Fatalf("status field = %q, want %q", body["status"], "kicked")
	}
	if kicker.gotName != "TestPlayer" {
		t.Fatalf("kicked name = %q, want TestPlayer", kicker.gotName)
	}
	if !strings.Contains(kicker.gotNotice, "disconnected by an administrator") {
		t.Fatalf("notice = %q, want the administrator disconnect notice", kicker.gotNotice)
	}
}

func TestHandlePlayerKick_OfflineIsNotFound(t *testing.T) {
	kicker := &fakeKicker{online: map[string]bool{}}
	rec := serveKick(t, kicker, "admin")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for an offline player", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "player not online") {
		t.Fatalf("body = %q, want 'player not online'", rec.Body.String())
	}
}

func TestHandlePlayerKick_RequiresAdminRole(t *testing.T) {
	kicker := &fakeKicker{online: map[string]bool{"TestPlayer": true}}
	rec := serveKick(t, kicker, "builder")

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 for a builder-role token", rec.Code)
	}
	if kicker.gotName != "" {
		t.Fatalf("builder role reached the kicker for %q", kicker.gotName)
	}
}

func TestHumaPlayerKickUsesLegacyHandlerAndOrder(t *testing.T) {
	setJWTSecret(t)
	t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin-store.json"))
	world := testWorld(t)
	var order []string
	world.PlayerSaver = func(*game.Player, string, int) game.SaveResult {
		order = append(order, "save")
		return game.SaveSucceeded
	}
	kicker := &fakeKicker{
		online: map[string]bool{"TestPlayer": true},
		onKick: func() { order = append(order, "disconnect") },
	}
	auditPath := filepath.Join(t.TempDir(), "audit.log")
	auditLogger, err := audit.NewAuditLogger(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := auditLogger.Close(); err != nil {
			t.Errorf("close audit logger: %v", err)
		}
	})
	handler, err := NewRouter(world, auditLogger, NewLogBuffer(10), nil, kicker)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/players/TestPlayer/kick", nil)
	req.Header.Set("Authorization", "Bearer "+generateTestToken(t, "admin"))
	req.Header.Set(adminCSRFHeader, "test")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"status\":\"kicked\"}\n" {
		t.Fatalf("kick response = %d %q, want 200 with legacy body", rec.Code, rec.Body.String())
	}
	if kicker.gotName != "TestPlayer" || kicker.gotNotice != "\r\nYou have been disconnected by an administrator.\r\n" {
		t.Fatalf("Kick(%q, %q) did not preserve the legacy name and notice", kicker.gotName, kicker.gotNotice)
	}
	if len(order) != 2 || order[0] != "save" || order[1] != "disconnect" {
		t.Fatalf("save/disconnect order = %v, want [save disconnect]", order)
	}
	data, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	var event audit.AuditEvent
	if err := json.Unmarshal(data, &event); err != nil {
		t.Fatalf("decode kick audit event: %v", err)
	}
	if event.Action != "admin_kick" || event.Details != "kicked player TestPlayer" || !event.Success {
		t.Fatalf("kick audit event = %+v", event)
	}
}
