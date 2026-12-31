package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/audit"
	"github.com/zax0rz/darkpawns/pkg/game"
)

// fakeMUDcastStore stands in for the session package's policy: it is the only
// thing the operations can reach, so every refusal below is asserted as "the
// store was not asked to save".
type fakeMUDcastStore struct {
	mu         sync.Mutex
	policy     MUDcastPolicy
	live       int
	pairing    int
	configured bool
	readErr    error
	saveErr    error
	onSave     func() // runs inside Save, lock held: the race window
	saves      []MUDcastPolicy
}

func (f *fakeMUDcastStore) CurrentMUDcastPolicy() (MUDcastPolicy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.policy, f.readErr
}

func (f *fakeMUDcastStore) SaveMUDcastPolicy(policy MUDcastPolicy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves = append(f.saves, policy)
	if f.onSave != nil {
		f.onSave()
	}
	if f.saveErr != nil {
		return f.saveErr
	}
	f.policy = policy
	return nil
}

func (f *fakeMUDcastStore) MUDcastCounts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live, f.pairing
}

func (f *fakeMUDcastStore) MUDcastConfigured() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configured
}

func (f *fakeMUDcastStore) saved() []MUDcastPolicy {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]MUDcastPolicy(nil), f.saves...)
}

func (f *fakeMUDcastStore) current() MUDcastPolicy {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.policy
}

func (f *fakeMUDcastStore) set(fn func(*fakeMUDcastStore)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

// mudcastDefault is the contract's first-run policy.
var mudcastDefault = MUDcastPolicy{Enabled: true, DelaySec: 30, Combat: true, Prompt: true, Equipment: true, Socials: true, Score: "standard", Say: "mine"}

func TestMUDcastPolicyAPI(t *testing.T) {
	setJWTSecret(t)
	t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin.json"))
	database := newOLCTestDatabase(t, game.LVL_IMPL, 1)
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
	store := &fakeMUDcastStore{policy: mudcastDefault, configured: true, live: 2, pairing: 1}
	handler, err := NewRouter(newOLCTestWorld(t), logger, NewLogBuffer(10), database, nil, WithMUDcastPolicy(store))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	request := func(method, path, body, token string, csrf bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		calls++
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", calls)
		req.Header.Set("Content-Type", "application/json")
		if csrf {
			req.Header.Set("X-Requested-With", "darkpawns-admin")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	admin := generateTestToken(t, "admin")

	// The notification-settings gate: a credential, the CSRF header, and the
	// admin role re-read from storage.
	body := `{"enabled":true,"delay_sec":30,"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false,"inventory":false,"consume":false,"movement":false,"trade":false,"autoloot":false}`
	// What a console built before the inventory field sends: no key for it.
	preInventory := `{"enabled":true,"delay_sec":30,"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false}`
	// What a console built before the everyday categories sends.
	preEveryday := `{"enabled":true,"delay_sec":30,"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false,"inventory":false}`
	for _, tc := range []struct {
		token string
		csrf  bool
	}{{"", true}, {admin, false}, {generateTestToken(t, "builder"), true}, {generateTestToken(t, "player"), true}} {
		for _, op := range []struct{ method, path, body string }{{"GET", "/admin/mudcast", ""}, {"PUT", "/admin/mudcast", body}} {
			out := request(op.method, op.path, op.body, tc.token, tc.csrf)
			want := http.StatusForbidden
			if tc.token == "" || !tc.csrf {
				want = http.StatusUnauthorized
			}
			if out.Code != want {
				t.Fatalf("%s %s auth: %d %s", op.method, op.path, out.Code, out.Body.String())
			}
		}
	}
	if got := len(store.saved()); got != 0 {
		t.Fatalf("unauthenticated requests reached the store: %d saves", got)
	}

	// GET answers the contract wrapper, snake_case policy inside, nothing else.
	out := request("GET", "/admin/mudcast", "", admin, true)
	if out.Code != 200 || out.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("read %d %s", out.Code, out.Body.String())
	}
	var view map[string]json.RawMessage
	if err := json.Unmarshal(out.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(sortedKeys(view)) != "[configured live pairing policy]" {
		t.Fatalf("wrapper keys %v", sortedKeys(view))
	}
	var policy map[string]any
	if err := json.Unmarshal(view["policy"], &policy); err != nil {
		t.Fatal(err)
	}
	if string(view["live"]) != "2" || string(view["pairing"]) != "1" || string(view["configured"]) != "true" {
		t.Fatalf("status fields %s", out.Body.String())
	}
	if fmt.Sprint(sortedKeysAny(policy)) != "[autoloot channels combat consume delay_sec enabled equipment inventory movement prompt say score socials trade]" || policy["delay_sec"] != float64(30) || policy["say"] != "mine" || policy["channels"] != false || policy["inventory"] != false || policy["consume"] != false || policy["movement"] != false || policy["trade"] != false || policy["autoloot"] != false {
		t.Fatalf("policy %v", policy)
	}

	// Locked while a stream is pending or live: nothing reaches the store.
	changed := `{"enabled":true,"delay_sec":0,"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"full","say":"everyone","channels":true,"inventory":true,"consume":true,"movement":true,"trade":true,"autoloot":true}`
	out = request("PUT", "/admin/mudcast", changed, admin, true)
	if out.Code != 409 || !strings.Contains(out.Body.String(), "Stop pending and live MUDcast streams") {
		t.Fatalf("live save %d %s", out.Code, out.Body.String())
	}
	store.set(func(f *fakeMUDcastStore) { f.live = 0 })
	out = request("PUT", "/admin/mudcast", changed, admin, true)
	if out.Code != 409 {
		t.Fatalf("pairing save %d %s", out.Code, out.Body.String())
	}
	if got := store.saved(); len(got) != 0 || store.current() != mudcastDefault {
		t.Fatalf("locked saves reached the store: %v", got)
	}

	// Unlocked: the body is the policy object; the reply is the wrapper read
	// back from the store.
	store.set(func(f *fakeMUDcastStore) { f.pairing = 0 })
	out = request("PUT", "/admin/mudcast", changed, admin, true)
	if out.Code != 200 {
		t.Fatalf("save %d %s", out.Code, out.Body.String())
	}
	got := store.saved()
	if len(got) != 1 || got[0] != (MUDcastPolicy{Enabled: true, Combat: true, Prompt: true, Equipment: true, Socials: true, Score: "full", Say: "everyone", Channels: true, Inventory: true, Consume: true, Movement: true, Trade: true, Autoloot: true}) {
		t.Fatalf("store received %+v", got)
	}
	var saved MUDcastView
	if err := json.Unmarshal(out.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Policy != got[0] || saved.Live != 0 || saved.Pairing != 0 || !saved.Configured || out.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("save reply %+v", saved)
	}

	// Store refusals map by sentinel; anything else is a fixed 500 whose
	// text never carries the store's own error.
	store.set(func(f *fakeMUDcastStore) { f.saveErr = fmt.Errorf("%w: 1 live", ErrMUDcastPolicyBusy) })
	if out := request("PUT", "/admin/mudcast", body, admin, true); out.Code != 409 {
		t.Fatalf("busy %d %s", out.Code, out.Body.String())
	}
	store.set(func(f *fakeMUDcastStore) { f.saveErr = ErrMUDcastPolicyInvalid })
	if out := request("PUT", "/admin/mudcast", body, admin, true); out.Code != 422 {
		t.Fatalf("invalid %d %s", out.Code, out.Body.String())
	}
	store.set(func(f *fakeMUDcastStore) { f.saveErr = ErrMUDcastPolicyUnavailable })
	if out := request("PUT", "/admin/mudcast", body, admin, true); out.Code != 503 {
		t.Fatalf("unavailable %d %s", out.Code, out.Body.String())
	}
	store.set(func(f *fakeMUDcastStore) {
		f.saveErr = errors.New("open /srv/private/mudcast-policy.json: driver secret-marker")
	})
	out = request("PUT", "/admin/mudcast", body, admin, true)
	if out.Code != 500 || strings.Contains(out.Body.String(), "secret-marker") {
		t.Fatalf("unknown error %d %s", out.Code, out.Body.String())
	}
	// A stream that goes live inside the race window is still refused by the
	// store, and is visible afterwards: the answer is the lock, not a 500,
	// even though the store's error is not one of ours.
	store.set(func(f *fakeMUDcastStore) {
		f.saveErr = errors.New("unclassified refusal")
		f.onSave = func() { f.live = 1 }
	})
	out = request("PUT", "/admin/mudcast", body, admin, true)
	if out.Code != 409 || !strings.Contains(out.Body.String(), "Stop pending and live MUDcast streams") {
		t.Fatalf("race %d %s", out.Code, out.Body.String())
	}
	store.set(func(f *fakeMUDcastStore) { f.live, f.onSave = 0, nil })
	store.set(func(f *fakeMUDcastStore) { f.saveErr, f.readErr = nil, errors.New("read secret-marker") })
	for _, method := range []string{"GET", "PUT"} {
		if out := request(method, "/admin/mudcast", body, admin, true); out.Code != 500 || strings.Contains(out.Body.String(), "secret-marker") {
			t.Fatalf("read failure %s %d %s", method, out.Code, out.Body.String())
		}
	}
	store.set(func(f *fakeMUDcastStore) { f.readErr = nil })

	// Malformed or widening-by-accident bodies are refused before the store:
	// a missing field, an unknown key, text where an enum belongs, a delay
	// outside 0..3600, a wrong type, an oversized body, another method.
	before := len(store.saved())
	for name, bad := range map[string]string{
		"missing": `{"enabled":true,"delay_sec":30}`,
		"unknown": `{"enabled":true,"delay_sec":30,"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false,"inventory":false,"consume":false,"movement":false,"trade":false,"autoloot":false,"note":"secret-marker"}`,
		// A console from before the inventory field: nothing saved, so the
		// category cannot be switched off by a form that never showed it.
		"no inventory key": preInventory,
		// A console from before the everyday categories: same refusal, so
		// none of them can be switched off by a form that never showed it.
		"no everyday keys": preEveryday,
		"inventory type":   strings.Replace(body, `"inventory":false`, `"inventory":"secret-marker"`, 1),
		"consume type":     strings.Replace(body, `"consume":false`, `"consume":"secret-marker"`, 1),
		"movement type":    strings.Replace(body, `"movement":false`, `"movement":1`, 1),
		"trade type":       strings.Replace(body, `"trade":false`, `"trade":null`, 1),
		"autoloot type":    strings.Replace(body, `"autoloot":false`, `"autoloot":"on"`, 1),
		"score":            strings.Replace(body, `"score":"standard"`, `"score":"secret-marker"`, 1),
		"say":              strings.Replace(body, `"say":"mine"`, `"say":"secret-marker"`, 1),
		"delay low":        strings.Replace(body, `"delay_sec":30`, `"delay_sec":-1`, 1),
		"delay high":       strings.Replace(body, `"delay_sec":30`, `"delay_sec":3601`, 1),
		"delay type":       strings.Replace(body, `"delay_sec":30`, `"delay_sec":"30"`, 1),
		"enabled type":     strings.Replace(body, `"enabled":true`, `"enabled":"secret-marker"`, 1),
		"not json":         `secret-marker`,
		"oversized":        `{"enabled":true,"delay_sec":30,"junk":"` + strings.Repeat("x", 2048) + `"}`,
	} {
		out := request("PUT", "/admin/mudcast", bad, admin, true)
		want := http.StatusUnprocessableEntity
		switch name {
		case "oversized":
			want = http.StatusRequestEntityTooLarge
		case "not json":
			want = http.StatusBadRequest // an undecodable body, before schema validation
		}
		if out.Code != want {
			t.Fatalf("%s: %d %s", name, out.Code, out.Body.String())
		}
		// Huma's 422 names the offending location (body.note) and, like every
		// typed operation on this router, shows the submitting admin their own
		// rejected value. It is never stored and never audited: both are
		// asserted below.
	}
	if out := request("POST", "/admin/mudcast", body, admin, true); out.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST %d %s", out.Code, out.Body.String())
	}
	if got := len(store.saved()) - before; got != 0 {
		t.Fatalf("refused bodies reached the store: %d saves", got)
	}

	// The audit trail names the action and the fourteen fields, never free text.
	raw, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	trail := string(raw)
	for _, want := range []string{
		`"action":"mudcast.policy.save"`,
		`"details":"enabled=true delay_sec=0 combat=true prompt=true equipment=true socials=true score=full say=everyone channels=true inventory=true consume=true movement=true trade=true autoloot=true"`,
		`"details":"refused: a stream is pending or live"`,
		`"details":"refused: the policy store rejected the change"`,
	} {
		if !strings.Contains(trail, want) {
			t.Fatalf("audit trail lacks %s:\n%s", want, trail)
		}
	}
	// Nothing about a refused field, the everyday ones included: a rejected
	// value is shown to the submitting admin only, never audited.
	if strings.Contains(trail, "secret-marker") || strings.Count(trail, `"action":"mudcast.policy.save"`) != 9 || strings.Count(trail, `"details":"refused:`) != 7 {
		t.Fatalf("audit trail captured text or wrong count (want 9 events, 7 refused):\n%s", trail)
	}

	// Storage, not the token, decides the tier: below HIGOD the same admin
	// token is refused on both operations.
	if _, err := database.Exec("UPDATE players SET level=? WHERE name=?", game.LVL_HIGOD-1, "TestPlayer"); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT"} {
		if out := request(method, "/admin/mudcast", body, admin, true); out.Code != 403 {
			t.Fatalf("below HIGOD %s %d %s", method, out.Code, out.Body.String())
		}
	}
}

func TestMUDcastPolicyWithoutStore(t *testing.T) {
	setJWTSecret(t)
	t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin.json"))
	database := newOLCTestDatabase(t, game.LVL_IMPL, 1)
	router, err := newRouter(newOLCTestWorld(t), nil, NewLogBuffer(10), database, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The operations are documented whenever the router is, so the spec does
	// not depend on how the server is wired.
	if item := router.api.OpenAPI().Paths["/admin/mudcast"]; item == nil || item.Get == nil || item.Put == nil || item.Get.OperationID != "get-mudcast-policy" || item.Put.OperationID != "save-mudcast-policy" {
		t.Fatalf("mudcast operations not documented: %+v", item)
	}
	// The published contract (the console's generated types and the website
	// reference derive from it): fourteen required keys, no others, bounded delay.
	schema := router.api.OpenAPI().Paths["/admin/mudcast"].Put.RequestBody.Content["application/json"].Schema
	if schema.Ref != "" {
		schema = router.api.OpenAPI().Components.Schemas.SchemaFromRef(schema.Ref)
	}
	bound := func(v *float64) string {
		if v == nil {
			return "unbounded"
		}
		return fmt.Sprint(*v)
	}
	if schema == nil || schema.Type != "object" || schema.AdditionalProperties != false || fmt.Sprint(schema.Required) != "[enabled delay_sec combat prompt equipment socials score say channels inventory consume movement trade autoloot]" || bound(schema.Properties["delay_sec"].Minimum) != "0" || bound(schema.Properties["delay_sec"].Maximum) != "3600" || fmt.Sprint(schema.Properties["say"].Enum) != `[off mine everyone]` || fmt.Sprint(schema.Properties["score"].Enum) != `[off standard full]` || schema.Properties["inventory"].Type != "boolean" || schema.Properties["consume"].Type != "boolean" || schema.Properties["movement"].Type != "boolean" || schema.Properties["trade"].Type != "boolean" || schema.Properties["autoloot"].Type != "boolean" || len(schema.Properties) != 14 {
		t.Fatalf("documented body schema: %+v", schema)
	}
	admin := generateTestToken(t, "admin")
	// A valid body, so the 503 is the missing store and not body validation.
	valid := `{"enabled":true,"delay_sec":30,"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false,"inventory":false,"consume":false,"movement":false,"trade":false,"autoloot":false}`
	for _, method := range []string{"GET", "PUT"} {
		req := httptest.NewRequest(method, "/admin/mudcast", strings.NewReader(valid))
		req.Header.Set("X-Requested-With", "darkpawns-admin")
		req.Header.Set("Authorization", "Bearer "+admin)
		out := httptest.NewRecorder()
		router.handler.ServeHTTP(out, req)
		if out.Code != 503 {
			t.Fatalf("unwired %s %d %s", method, out.Code, out.Body.String())
		}
	}
}

func TestMUDcastPolicyWithoutStorage(t *testing.T) {
	setJWTSecret(t)
	t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin.json"))
	// No database: the gate cannot re-read the tier and lets nobody through.
	handler, err := NewRouter(newOLCTestWorld(t), nil, NewLogBuffer(10), nil, nil, WithMUDcastPolicy(&fakeMUDcastStore{}))
	if err != nil {
		t.Fatal(err)
	}
	admin := generateTestToken(t, "admin")
	for _, method := range []string{"GET", "PUT"} {
		req := httptest.NewRequest(method, "/admin/mudcast", strings.NewReader(`{}`))
		req.Header.Set("X-Requested-With", "darkpawns-admin")
		req.Header.Set("Authorization", "Bearer "+admin)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != http.StatusServiceUnavailable {
			t.Fatalf("storage-less %s %d %s", method, out.Code, out.Body.String())
		}
	}
}

func sortedKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func sortedKeysAny(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
