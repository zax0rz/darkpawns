//go:build adminpreview

package admin

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/zax0rz/darkpawns/pkg/mudlog"
	"github.com/zax0rz/darkpawns/pkg/telemetry"

	"github.com/zax0rz/darkpawns/pkg/apidoc"
	"github.com/zax0rz/darkpawns/pkg/db"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/notify"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/settings"
)

type consolePreviewSessions struct{ *fakeOLCWriteStateProvider }

func (*consolePreviewSessions) ReserveOfflinePlayer(string) (func(), bool) { return func() {}, true }

// TestConsolePreview is an opt-in, disposable real-API preview for visual QA.
// Run with -tags adminpreview -run '^TestConsolePreview$' -timeout 0.
// All mutable data belongs to t.TempDir; no production credentials are used.
func TestConsolePreview(t *testing.T) {
	if os.Getenv("ADMIN_PREVIEW") != "1" {
		t.Skip("set ADMIN_PREVIEW=1 to serve the fixture console")
	}
	setJWTSecret(t)
	fixedNow, err := time.Parse(time.RFC3339, "2026-10-29T20:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	previousDashboardClock := dashboardClock
	dashboardClock = func() time.Time { return fixedNow }
	t.Cleanup(func() { dashboardClock = previousDashboardClock })
	processStartTime = fixedNow.Add(-3 * time.Hour)
	t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin.json"))
	database := newOLCTestDatabase(t, game.LVL_IMPL, 1)
	world := newOLCTestWorld(t)
	world.StopAITicker()
	// Fill optional fixture fields before serving; real parsed records include them.
	if mob, ok := world.GetMobPrototype(2001); ok {
		mob.Keywords = "guard"
		mob.LongDesc = "A guard stands here."
		mob.ActionFlags = []string{"SENTINEL"}
		mob.AffectFlags = []string{}
	}
	if obj, ok := world.GetObjPrototype(3001); ok {
		obj.ShortDesc = "a steel sword"
		obj.LongDesc = "A steel sword lies here."
		obj.ExtraFlags[0] |= game.FlagNoRent
	}
	if os.Getenv("ADMIN_PREVIEW_ITEMS") == "1" {
		for _, obj := range []parser.Obj{
			{VNum: 3002, Keywords: "leather satchel bag", ShortDesc: "a weathered leather satchel", TypeFlag: game.ITEM_CONTAINER},
			{VNum: 3003, Keywords: "silver ring", ShortDesc: "a tarnished silver ring", TypeFlag: 9},
			{VNum: 3004, Keywords: "linen cloak", ShortDesc: "a travel-stained linen cloak", TypeFlag: 9},
			{VNum: 3005, Keywords: "pouch bag", ShortDesc: "a small drawstring pouch", TypeFlag: game.ITEM_CONTAINER},
			{VNum: 3006, Keywords: "blue stone gem", ShortDesc: "a blue river stone", TypeFlag: 8},
		} {
			world.CommitEditedObj(obj)
		}
	}
	for _, vnum := range []int{1001, 1002} {
		if room := world.GetRoomInWorld(vnum); room != nil {
			room.Flags = []string{"0", "0", "0", "0"}
			room.Description = "A room in the synthetic console test world."
		}
	}
	world.ScriptsDir = t.TempDir()
	world.LibTextDir = t.TempDir()
	for path, body := range map[string]string{filepath.Join(world.ScriptsDir, "guard.lua"): "return true\n", filepath.Join(world.LibTextDir, "news"): "Local console preview. Synthetic test world.\n", filepath.Join(world.LibTextDir, "motd"): "&WWelcome to the Wyldlands&n\n\n&cA synthetic welcome for a disposable preview world.&n\n\nRead NEWS for the latest changes. Type HELP to find your feet.\n", filepath.Join(world.LibTextDir, "imotd"): "&YWelcome back, immortals.&n\n\nA synthetic staff welcome. Check the logs before opening the world.\n", filepath.Join(world.LibTextDir, "credits"): "Dark Pawns console fixture.\n"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	online := game.NewPlayer(1, "TestPlayer", 1001)
	online.Level = game.LVL_IMPL
	if err := world.AddPlayer(online); err != nil {
		t.Fatal(err)
	}
	record := &db.PlayerRecord{Name: "Returner", Level: game.LVL_IMMORT, Health: 10, MaxHealth: 20, Mana: 10, MaxMana: 20, Move: 10, MaxMove: 20, StatStr: 15, StatCon: 15, StatInt: 15, StatWis: 15, StatDex: 15, StatCha: 15, Inventory: []byte(`[{"vnum":3001,"count":1}]`), Equipment: []byte(`[]`), CharacterData: []byte(`{"save_version":2}`)}
	if os.Getenv("ADMIN_PREVIEW_ITEMS") == "1" {
		record.Inventory = []byte(`[{"vnum":3001,"count":1,"state":{"timer":7}},{"vnum":3002,"count":1},{"vnum":3005,"count":1,"container_index":2},{"vnum":3006,"count":3,"container_index":3}]`)
		record.Equipment = []byte(`[{"vnum":3003,"count":1,"locate":2},{"vnum":3004,"count":1,"locate":13}]`)
	}
	if err := database.CreatePlayer(record); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ADMIN_PREVIEW_LOGIN") == "1" {
		hash, err := bcrypt.GenerateFromPassword([]byte("previewpass"), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"TestPlayer", "Returner"} {
			rec, err := database.GetPlayer(name)
			if err != nil {
				t.Fatal(err)
			}
			if err := database.UpdatePassword(rec.ID, string(hash)); err != nil {
				t.Fatal(err)
			}
		}
	}
	service, err := notify.New(filepath.Join(t.TempDir(), "notifications.json"))
	if err != nil {
		t.Fatal(err)
	}
	historyStart := fixedNow
	if os.Getenv("ADMIN_PREVIEW_EMPTY") != "1" {
		historyStart = historyStart.Add(-6 * 24 * time.Hour)
	}
	history := telemetry.New(historyStart)
	if os.Getenv("ADMIN_PREVIEW_EMPTY") != "1" {
		// Explicitly synthetic history, confined to this opt-in test harness.
		for i := 0; i < 6*24*60; i++ {
			for j := 0; j < (i % 5); j++ {
				telemetry.Login()
			}
			if i%20 == 0 {
				telemetry.Character()
			}
			if i%7 == 0 {
				telemetry.Death()
			}
			if i%131 == 0 {
				telemetry.Error()
			}
			if i%37 == 0 {
				telemetry.Warning()
			}
			history.Sample(fixedNow.Add(time.Duration(i-6*24*60)*time.Minute), i%12)
		}
	}
	if os.Getenv("ADMIN_PREVIEW_EMPTY") != "1" {
		for _, e := range []telemetry.Activity{{Player: "DemoScout", Class: "Ranger", MinLevel: 31}, {Player: "DemoMage", Class: "Mage", MinLevel: 31}} {
			telemetry.RecordCharacter(e)
			telemetry.RecordLogin(e)
		}
		for _, e := range []telemetry.Activity{
			{Player: "DemoScout", Class: "Ranger", RoomVNum: 1001, RoomName: "The Eastern Road", Cause: "mob", MobName: "a watchful guard", MobVNum: 2001, MinLevel: 31},
			{Player: "DemoMage", Class: "Mage", RoomVNum: 1002, RoomName: "The Old Arena", Cause: "player", MinLevel: 31},
			{Player: "DemoThief", Class: "Thief", RoomVNum: 3100, RoomName: "A Crumbling Ledge", Cause: "trap", MinLevel: 31},
		} {
			telemetry.RecordPlayerDeath(e)
		}
		if os.Getenv("ADMIN_PREVIEW_LOGIN") == "1" {
			telemetry.RecordLogin(telemetry.Activity{Player: "DemoWarden", Class: "Mage", MinLevel: 40})
		}
		history.Sample(fixedNow, 1)
	}
	history.ObserveRelease(telemetry.Release{Version: "synthetic preview", Commit: "fixture", Identity: "fixture"}, fixedNow)
	feed := mudlog.NewFeed(64, 1000)
	feed.Start()
	defer feed.Stop()
	feed.Tap("preview", "Synthetic visible mudlog event", 1, 31, true)
	feed.Tap("preview", "Synthetic implementor-only event", 1, 40, true)
	logs := NewLogBuffer(20)
	if _, err := fmt.Fprintln(logs, "INFO 2026-10-27T12:00:00-04:00 Local console preview started (synthetic fixture)"); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"WARN " + fixedNow.Format(time.RFC3339) + " Synthetic warning: history write retried", "ERROR " + fixedNow.Format(time.RFC3339) + " Synthetic error: test database unavailable"} {
		if _, err := logs.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	doc := apidoc.New()
	previewSettings, err := settings.New(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewRouter(world, nil, logs, database, &consolePreviewSessions{newFakeOLCWriteStateProvider()}, WithSharedSpec(doc), WithNotifications(service), WithSettings(previewSettings), WithBuildInfo("v0.1.7-preview", "preview"), WithHistory(history), WithMudlogFeed(feed))
	if err != nil {
		t.Fatal(err)
	}
	token := generateTestToken(t, "admin")
	mux := http.NewServeMux()
	previewAPI := doc.NewAPI(mux)
	apidoc.RegisterHealth(previewAPI, func() error { return nil })
	setupCount := database.CountPlayers
	setupState := os.Getenv("ADMIN_PREVIEW_SETUP_STATE")
	if setupState == "fresh" {
		// Synthetic empty-world status for landing-page screenshots only.
		setupCount = func() (int, error) { return 0, nil }
	}
	apidoc.RegisterSetupStatus(previewAPI, setupCount, setupState == "fresh" || setupState == "restart")
	mux.HandleFunc("/api/openapi.json", doc.Handler())
	mux.HandleFunc("/preview-session", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "admin_token", Value: token, Path: "/admin", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		_, _ = w.Write([]byte("Local synthetic fixture session ready"))
	})
	var active atomic.Value
	active.Store(handler)
	mux.HandleFunc("/preview-reset", func(w http.ResponseWriter, r *http.Request) {
		next, err := NewRouter(world, nil, logs, database, &consolePreviewSessions{newFakeOLCWriteStateProvider()}, WithNotifications(service), WithSettings(previewSettings), WithBuildInfo("v0.1.7-preview", "preview"), WithHistory(history), WithMudlogFeed(feed))
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		active.Store(next)
		w.WriteHeader(204)
	})
	if webDir := os.Getenv("ADMIN_PREVIEW_WEB_DIR"); webDir != "" {
		files := http.FileServer(http.Dir(webDir))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/admin/") || r.URL.Path == "/login" {
				active.Load().(http.Handler).ServeHTTP(w, r)
				return
			}
			files.ServeHTTP(w, r)
		})
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { active.Load().(http.Handler).ServeHTTP(w, r) })
	}
	// Parallel agents each need their own fixture: 4350 stays the default, and
	// ADMIN_PREVIEW_PORT lets a second run take another port.
	port := os.Getenv("ADMIN_PREVIEW_PORT")
	if port == "" {
		port = "4350"
	}
	t.Fatal(http.ListenAndServe("127.0.0.1:"+port, mux))
}
