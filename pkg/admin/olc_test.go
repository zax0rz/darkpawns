package admin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/db"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/olc"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

type fakeOLCReadStateProvider struct {
	claims []olc.ClaimEntry
	dirty  []olc.DirtyEntry
}

type fakeOLCWriteStateProvider struct {
	registry *olc.Registry
	saves    *olc.SaveList
	presence []bool
}

type afterClaimOLCWriteStateProvider struct {
	*fakeOLCWriteStateProvider
	afterClaim func(olc.Kind, int)
}

func (f *afterClaimOLCWriteStateProvider) ClaimOLC(kind olc.Kind, number int, owner olc.Owner, ttl time.Duration) (olc.Owner, bool) {
	holder, claimed := f.fakeOLCWriteStateProvider.ClaimOLC(kind, number, owner, ttl)
	if claimed && f.afterClaim != nil {
		f.afterClaim(kind, number)
	}
	return holder, claimed
}

func newFakeOLCWriteStateProvider() *fakeOLCWriteStateProvider {
	return &fakeOLCWriteStateProvider{
		registry: olc.NewRegistry(),
		saves:    olc.NewSaveList(),
	}
}

func (f *fakeOLCWriteStateProvider) GetOLCClaims() []olc.ClaimEntry {
	return f.registry.List()
}

func (f *fakeOLCWriteStateProvider) GetOLCDirtyZones() []olc.DirtyEntry {
	return f.saves.List()
}

func (f *fakeOLCWriteStateProvider) ClaimOLC(kind olc.Kind, number int, owner olc.Owner, ttl time.Duration) (olc.Owner, bool) {
	return f.registry.Claim(kind, number, owner, ttl)
}

func (f *fakeOLCWriteStateProvider) RenewOLC(kind olc.Kind, number int, owner olc.Owner, ttl time.Duration) bool {
	return f.registry.Renew(kind, number, owner, ttl)
}

func (f *fakeOLCWriteStateProvider) ReleaseOLC(kind olc.Kind, number int, owner olc.Owner) {
	f.registry.Release(kind, number, owner)
}

func (f *fakeOLCWriteStateProvider) MarkOLCDirty(kind olc.Kind, zone int) {
	f.saves.Mark(kind, zone)
}

func (f *fakeOLCWriteStateProvider) SaveOLCZone(zone int) error {
	for _, entry := range f.registry.List() {
		if entry.Number >= zone*100 && entry.Number <= zone*100+3000 {
			return &olc.ZoneSaveConflict{Entry: entry}
		}
	}
	return nil
}

func (f *fakeOLCWriteStateProvider) EmitOLCPresence(_ string, start bool) {
	f.presence = append(f.presence, start)
}

type testWebConflictOwner struct{}

func (testWebConflictOwner) Identity() string       { return "telnet-owner" }
func (testWebConflictOwner) DisplayName() string    { return "TelnetBuilder" }
func (testWebConflictOwner) Frontend() olc.Frontend { return olc.FrontendTelnet }

func (f *fakeOLCReadStateProvider) GetOLCClaims() []olc.ClaimEntry { return f.claims }

func (f *fakeOLCReadStateProvider) GetOLCDirtyZones() []olc.DirtyEntry { return f.dirty }

func newOLCTestDatabase(t *testing.T, level, zone int) *db.DB {
	t.Helper()
	database, err := db.New("sqlite://" + filepath.Join(t.TempDir(), "olc.db"))
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	player := &db.PlayerRecord{
		Name:      "TestPlayer",
		Level:     level,
		OlcZone:   zone,
		Inventory: []byte("[]"),
		Equipment: []byte("{}"),
	}
	if err := database.CreatePlayer(player); err != nil {
		t.Fatalf("CreatePlayer: %v", err)
	}
	return database
}

func newOLCTestWorld(t *testing.T) *game.World {
	t.Helper()
	world, err := game.NewWorld(&parser.World{
		Rooms: []parser.Room{
			{VNum: 1001, Name: "First Room", Zone: 1, Exits: map[string]parser.Exit{}},
			{VNum: 1002, Name: "Second Room", Zone: 1, Exits: map[string]parser.Exit{}},
		},
		Mobs: []parser.Mob{{VNum: 2001, ShortDesc: "a guard"}},
		Objs: []parser.Obj{{VNum: 3001, Keywords: "sword"}},
		Zones: []parser.Zone{{
			Number:  1,
			Name:    "Test Zone",
			TopRoom: 4000,
			Commands: []parser.ZoneCommand{
				{Command: "M", Arg1: 2001, Arg3: 1001},
				{Command: "G", Arg1: 3001},
				{Command: "M", Arg1: 2001, Arg3: 1002},
			},
		}},
		Shops: []parser.ShopProto{{VNum: 3901, KeeperVNum: 2001, Products: []int{3001}}},
	})
	if err != nil {
		t.Fatalf("game.NewWorld: %v", err)
	}
	t.Cleanup(world.StopAITicker)
	return world
}

func newOLCTestRouter(t *testing.T, level, zone int, state any) http.Handler {
	t.Helper()
	setJWTSecret(t)
	t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin-store.json"))
	database := newOLCTestDatabase(t, level, zone)
	handler, err := NewRouter(newOLCTestWorld(t), nil, NewLogBuffer(10), database, state)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	return handler
}

func doOLCTestRequest(t *testing.T, handler http.Handler, path string, authenticated bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if authenticated {
		req.Header.Set("Authorization", "Bearer "+generateTestToken(t, "builder"))
		req.Header.Set(adminCSRFHeader, "test")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func doOLCJSONRequest(t *testing.T, handler http.Handler, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+generateTestToken(t, "builder"))
	req.Header.Set(adminCSRFHeader, "test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestOLCGateAuthorizationBoundaryAndUnauthenticated(t *testing.T) {
	handler := newOLCTestRouter(t, 32, 2, nil)

	for _, path := range []string{
		"/admin/olc/room/1001/preview",
		"/admin/olc/held",
		"/admin/olc/pending",
	} {
		if rec := doOLCTestRequest(t, handler, path, false); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s unauthenticated status = %d, want 401; body: %s", path, rec.Code, rec.Body.String())
		}
	}

	rec := doOLCTestRequest(t, handler, "/admin/olc/room/1001/preview", true)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("outside-zone status = %d, want 403; body: %s", rec.Code, rec.Body.String())
	}
	var refusal struct {
		Error string `json:"error"`
		Zone  int    `json:"zone"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refusal); err != nil {
		t.Fatalf("unmarshal refusal: %v", err)
	}
	if refusal.Zone != 1 || !strings.Contains(refusal.Error, "OLC zone") {
		t.Fatalf("refusal = %+v, want zone 1", refusal)
	}
}

func TestOLCGateLevel35IsUnconfined(t *testing.T) {
	handler := newOLCTestRouter(t, 35, 2, nil)
	rec := doOLCTestRequest(t, handler, "/admin/olc/room/1001/preview", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("level 35 outside-zone status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
}

func TestOLCSchemaIsAuthenticatedButNotZoneConfined(t *testing.T) {
	handler := newOLCTestRouter(t, 31, 2, nil)
	if rec := doOLCTestRequest(t, handler, "/admin/olc/schema/obj", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated schema status = %d, want 401", rec.Code)
	}
	rec := doOLCTestRequest(t, handler, "/admin/olc/schema/obj", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("schema status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Kind        string                       `json:"kind"`
		ValueMatrix []map[string]json.RawMessage `json:"value_matrix"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	if body.Kind != "obj" || len(body.ValueMatrix) != len(olc.ItemTypeNames) {
		t.Fatalf("schema identity/matrix = %q/%d, want obj/%d", body.Kind, len(body.ValueMatrix), len(olc.ItemTypeNames))
	}
	if strings.Contains(rec.Body.String(), "set_level") || strings.Contains(rec.Body.String(), "set_timer") {
		t.Fatal("schema exposes faithful no-op operation names")
	}
	if !strings.Contains(rec.Body.String(), `"control":"spell_picker"`) {
		t.Fatal("object schema does not expose spell picker controls")
	}
}

func TestOLCPreviewAndZoneCommandView(t *testing.T) {
	handler := newOLCTestRouter(t, 31, 1, nil)
	rec := doOLCTestRequest(t, handler, "/admin/olc/zone/1001/preview", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("zone preview status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Kind string `json:"kind"`
		VNum int    `json:"vnum"`
		Zone struct {
			Commands []parser.ZoneCommand `json:"commands"`
		} `json:"zone"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal zone preview: %v", err)
	}
	if body.Kind != "zone" || body.VNum != 1001 {
		t.Fatalf("zone preview identity = %+v", body)
	}
	if len(body.Zone.Commands) != 2 || body.Zone.Commands[0].Command != "M" || body.Zone.Commands[1].Command != "G" {
		t.Fatalf("zone commands = %+v, want M/G room-scoped view", body.Zone.Commands)
	}
}

func TestOLCVNumReadsAreReadOnly(t *testing.T) {
	handler := newOLCTestRouter(t, 31, 1, nil)
	mapRec := doOLCTestRequest(t, handler, "/admin/olc/zones/1/vnums", true)
	if mapRec.Code != http.StatusOK {
		t.Fatalf("vnum map status = %d; body: %s", mapRec.Code, mapRec.Body.String())
	}
	var vnumMap olcVNumMap
	if err := json.Unmarshal(mapRec.Body.Bytes(), &vnumMap); err != nil {
		t.Fatalf("decode vnum map: %v", err)
	}
	if vnumMap.Zone != 1 || len(vnumMap.Kinds) != 4 {
		t.Fatalf("vnum map = %+v, want zone 1 and four kinds", vnumMap)
	}
	for _, kind := range vnumMap.Kinds {
		if kind.Suggested == 0 || len(kind.Free) == 0 {
			t.Fatalf("kind %+v has no free suggestion", kind)
		}
	}

	lookupRec := doOLCTestRequest(t, handler, "/admin/olc/lookup/room/1001/name", true)
	if lookupRec.Code != http.StatusOK {
		t.Fatalf("lookup status = %d; body: %s", lookupRec.Code, lookupRec.Body.String())
	}
	var lookup olcVNumLookup
	if err := json.Unmarshal(lookupRec.Body.Bytes(), &lookup); err != nil {
		t.Fatalf("decode lookup: %v", err)
	}
	if !lookup.Exists || lookup.Name != "First Room" || lookup.ZoneNumber != 1 {
		t.Fatalf("lookup = %+v, want existing First Room in zone 1", lookup)
	}

	missingRec := doOLCTestRequest(t, handler, "/admin/olc/lookup/room/1003/name", true)
	if missingRec.Code != http.StatusOK {
		t.Fatalf("missing lookup status = %d; body: %s", missingRec.Code, missingRec.Body.String())
	}
	if err := json.Unmarshal(missingRec.Body.Bytes(), &lookup); err != nil {
		t.Fatalf("decode missing lookup: %v", err)
	}
	if lookup.Exists {
		t.Fatalf("missing lookup = %+v, want exists=false", lookup)
	}

	var claims []olc.ClaimEntry
	claimsRec := doOLCTestRequest(t, handler, "/admin/olc/held", true)
	if err := json.Unmarshal(claimsRec.Body.Bytes(), &claims); err != nil {
		t.Fatalf("decode claims: %v", err)
	}
	if len(claims) != 0 {
		t.Fatalf("read lookups changed claims: %+v", claims)
	}
	var dirty []olc.DirtyEntry
	dirtyRec := doOLCTestRequest(t, handler, "/admin/olc/pending", true)
	if err := json.Unmarshal(dirtyRec.Body.Bytes(), &dirty); err != nil {
		t.Fatalf("decode pending: %v", err)
	}
	if len(dirty) != 0 {
		t.Fatalf("read lookups changed pending saves: %+v", dirty)
	}
}

func TestOLCNewEntityDraftsUseFaithfulDefaults(t *testing.T) {
	tests := []struct {
		kind string
		vnum int
		want string
	}{
		{kind: "room", vnum: 1003, want: "An unfinished room"},
		{kind: "mob", vnum: 100, want: "the unfinished mob"},
		{kind: "obj", vnum: 101, want: "an unfinished object"},
		{kind: "shop", vnum: 102, want: "KeeperVNum"},
	}
	for _, test := range tests {
		t.Run(test.kind, func(t *testing.T) {
			handler := newOLCTestRouter(t, 31, 1, newFakeOLCWriteStateProvider())
			path := "/admin/olc/" + test.kind + "/" + strconv.Itoa(test.vnum)
			open := doOLCJSONRequest(t, handler, http.MethodPost, path, nil)
			if open.Code != http.StatusOK || !strings.Contains(open.Body.String(), test.want) {
				t.Fatalf("open status/body = %d/%s; want %q", open.Code, open.Body.String(), test.want)
			}
			commit := doOLCJSONRequest(t, handler, http.MethodPost, path+"/draft/commit", nil)
			if commit.Code != http.StatusOK {
				t.Fatalf("commit status = %d; body: %s", commit.Code, commit.Body.String())
			}
		})
	}
}

func TestOLCDraftOpenClaimsBeforeSnapshot(t *testing.T) {
	for _, test := range []struct {
		name string
		path string
		kind olc.Kind
		vnum int
	}{
		{name: "room", path: "/admin/olc/room/1001", kind: olc.KindRoom, vnum: 1001},
		{name: "mob", path: "/admin/olc/mob/2001", kind: olc.KindMob, vnum: 2001},
	} {
		t.Run(test.name, func(t *testing.T) {
			world := newOLCTestWorld(t)
			state := &afterClaimOLCWriteStateProvider{fakeOLCWriteStateProvider: newFakeOLCWriteStateProvider()}
			state.afterClaim = func(kind olc.Kind, number int) {
				if kind != test.kind || number != test.vnum {
					t.Fatalf("claimed %s %d; want %s %d", kind, number, test.kind, test.vnum)
				}
				switch kind {
				case olc.KindRoom:
					room, ok := world.SnapshotRoom(number)
					if !ok {
						t.Fatal("room missing at claim")
					}
					room.Name = "changed after claim"
					if !world.CommitEditedRoom(room) {
						t.Fatal("room mutation at claim failed")
					}
				case olc.KindMob:
					mob, ok := world.SnapshotMob(number)
					if !ok {
						t.Fatal("mob missing at claim")
					}
					mob.Level = 30
					if !world.CommitEditedMob(mob) {
						t.Fatal("mob mutation at claim failed")
					}
				}
			}
			setJWTSecret(t)
			t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin-store.json"))
			database := newOLCTestDatabase(t, 31, 1)
			defer func() { _ = database.Close() }()
			handler, err := NewRouter(world, nil, NewLogBuffer(10), database, state)
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}
			opened := doOLCJSONRequest(t, handler, http.MethodPost, test.path, nil)
			if opened.Code != http.StatusOK {
				t.Fatalf("open status = %d; body: %s", opened.Code, opened.Body.String())
			}
			if test.kind == olc.KindRoom {
				var body roomDraftBody
				if err := json.Unmarshal(opened.Body.Bytes(), &body); err != nil {
					t.Fatalf("decode room draft: %v", err)
				}
				if body.Room.Name != "changed after claim" {
					t.Fatalf("room snapshot name = %q; want post-claim room", body.Room.Name)
				}
				return
			}
			var body entityDraftBody
			if err := json.Unmarshal(opened.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode entity draft: %v", err)
			}
			if body.Mob == nil || body.Mob.Level != 30 {
				t.Fatalf("mob snapshot level = %+v; want post-claim level 30", body.Mob)
			}
		})
	}
}

func TestOLCEntityDraftLifecycleForMobObjectShopAndZone(t *testing.T) {
	state := newFakeOLCWriteStateProvider()
	tests := []struct {
		kind  string
		vnum  int
		patch string
		want  string
	}{
		{"mob", 2001, `[{"kind":"set_level","value":30}]`, `"Level":30`},
		{"obj", 3001, `[{"kind":"add_affect","location":1,"modifier":2}]`, `"Location":1`},
		{"shop", 3901, `[{"kind":"add_product","value":3001}]`, `"Products":[3001,3001]`},
		{"zone", 1001, `[{"kind":"reorder_command","index":1,"to_index":0}]`, `"position":0`},
	}
	for _, test := range tests {
		t.Run(test.kind, func(t *testing.T) {
			handler := newOLCTestRouter(t, 31, 1, state)
			open := doOLCJSONRequest(t, handler, http.MethodPost, "/admin/olc/"+test.kind+"/"+strconv.Itoa(test.vnum), nil)
			if open.Code != http.StatusOK {
				t.Fatalf("open status = %d; body: %s", open.Code, open.Body.String())
			}
			patch := doOLCJSONRequest(t, handler, http.MethodPatch, "/admin/olc/"+test.kind+"/"+strconv.Itoa(test.vnum)+"/draft", []byte(test.patch))
			if patch.Code != http.StatusOK || !strings.Contains(patch.Body.String(), test.want) {
				t.Fatalf("patch status/body = %d/%s; want %q", patch.Code, patch.Body.String(), test.want)
			}
			commit := doOLCJSONRequest(t, handler, http.MethodPost, "/admin/olc/"+test.kind+"/"+strconv.Itoa(test.vnum)+"/draft/commit", nil)
			if commit.Code != http.StatusOK {
				t.Fatalf("commit status = %d; body: %s", commit.Code, commit.Body.String())
			}
		})
	}
}

func TestOLCEntityCommitPreservesLiveScript(t *testing.T) {
	tests := []struct {
		name       string
		kind       string
		vnum       int
		oldScript  string
		newScript  string
		setScript  func(*game.World, string) bool
		snapScript func(*game.World) (string, bool)
	}{
		{
			name:      "mob",
			kind:      "mob",
			vnum:      2001,
			oldScript: "mob-old",
			newScript: "mob-live",
			setScript: func(world *game.World, name string) bool {
				return world.SetMobScript(2001, name, 0)
			},
			snapScript: func(world *game.World) (string, bool) {
				mob, ok := world.SnapshotMob(2001)
				return mob.ScriptName, ok
			},
		},
		{
			name:      "object",
			kind:      "obj",
			vnum:      3001,
			oldScript: "obj-old",
			newScript: "obj-live",
			setScript: func(world *game.World, name string) bool {
				return world.SetObjScript(3001, name, 0)
			},
			snapScript: func(world *game.World) (string, bool) {
				object, ok := world.SnapshotObj(3001)
				return object.ScriptName, ok
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			world := newOLCTestWorld(t)
			if !test.setScript(world, test.oldScript) {
				t.Fatal("initial live script write failed")
			}
			state := newFakeOLCWriteStateProvider()
			setJWTSecret(t)
			t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin-store.json"))
			database := newOLCTestDatabase(t, 31, 1)
			handler, err := NewRouter(world, nil, NewLogBuffer(10), database, state)
			if err != nil {
				t.Fatalf("NewRouter: %v", err)
			}

			path := "/admin/olc/" + test.kind + "/" + strconv.Itoa(test.vnum)
			open := doOLCJSONRequest(t, handler, http.MethodPost, path, nil)
			if open.Code != http.StatusOK {
				t.Fatalf("open status = %d; body: %s", open.Code, open.Body.String())
			}
			patch := doOLCJSONRequest(t, handler, http.MethodPatch, path+"/draft", []byte(`[{"kind":"set_script_name","text":"`+test.newScript+`"},{"kind":"set_keywords","text":"edited"}]`))
			if patch.Code != http.StatusOK {
				t.Fatalf("patch status = %d; body: %s", patch.Code, patch.Body.String())
			}
			if got, ok := test.snapScript(world); !ok || got != test.newScript {
				t.Fatalf("live script after patch = %q, exists=%v; want %q", got, ok, test.newScript)
			}
			commit := doOLCJSONRequest(t, handler, http.MethodPost, path+"/draft/commit", nil)
			if commit.Code != http.StatusOK {
				t.Fatalf("commit status = %d; body: %s", commit.Code, commit.Body.String())
			}
			if got, ok := test.snapScript(world); !ok || got != test.newScript {
				t.Fatalf("live script after commit = %q, exists=%v; want %q", got, ok, test.newScript)
			}
		})
	}
}

func TestOLCReadLists(t *testing.T) {
	state := &fakeOLCReadStateProvider{
		claims: []olc.ClaimEntry{{
			Kind:             olc.KindRoom,
			Number:           1001,
			OwnerIdentity:    "builder-1",
			OwnerDisplayName: "Builder",
			OwnerFrontend:    olc.FrontendTelnet,
		}},
		dirty: []olc.DirtyEntry{{Kind: olc.KindRoom, Zone: 1}},
	}
	handler := newOLCTestRouter(t, 35, 99, state)

	for _, test := range []struct {
		path string
		want string
	}{
		{path: "/admin/olc/held", want: "builder-1"},
		{path: "/admin/olc/pending", want: "\"zone\":1"},
	} {
		t.Run(test.path, func(t *testing.T) {
			rec := doOLCTestRequest(t, handler, test.path, true)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), test.want) {
				t.Fatalf("body = %s, want substring %q", rec.Body.String(), test.want)
			}
		})
	}
}

func TestOLCRoomDraftLifecycleAndEffectivePatch(t *testing.T) {
	state := newFakeOLCWriteStateProvider()
	handler := newOLCTestRouter(t, 31, 1, state)

	open := doOLCJSONRequest(t, handler, http.MethodPost, "/admin/olc/room/1001", nil)
	if open.Code != http.StatusOK {
		t.Fatalf("open status = %d, want 200; body: %s", open.Code, open.Body.String())
	}

	patch := []byte(`[{"kind":"set_room_name","text":"` + strings.Repeat("x", olc.MaxRoomName+10) + `"}]`)
	patched := doOLCJSONRequest(t, handler, http.MethodPatch, "/admin/olc/room/1001/draft", patch)
	if patched.Code != http.StatusOK {
		t.Fatalf("patch status = %d, want 200; body: %s", patched.Code, patched.Body.String())
	}
	var response roomDraftBody
	if err := json.Unmarshal(patched.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode patch response: %v; body: %s", err, patched.Body.String())
	}
	if len(response.Room.Name) != olc.MaxRoomName-1 || len(response.Dirty) != 1 || response.Dirty[0] != "name" {
		t.Fatalf("effective patch = name length %d dirty %#v", len(response.Room.Name), response.Dirty)
	}
	if strings.Contains(patched.Body.String(), "set_room_name") {
		t.Fatal("patch response echoed the input operation")
	}

	get := doOLCJSONRequest(t, handler, http.MethodGet, "/admin/olc/room/1001/draft", nil)
	if get.Code != http.StatusOK {
		t.Fatalf("get status = %d, want 200; body: %s", get.Code, get.Body.String())
	}
	commit := doOLCJSONRequest(t, handler, http.MethodPost, "/admin/olc/room/1001/draft/commit", nil)
	if commit.Code != http.StatusOK {
		t.Fatalf("commit status = %d, want 200; body: %s", commit.Code, commit.Body.String())
	}
	if len(state.presence) != 2 || !state.presence[0] || state.presence[1] {
		t.Fatalf("presence transitions = %#v, want start/stop", state.presence)
	}
	if !state.saves.Dirty(olc.KindRoom, 1) {
		t.Fatal("commit did not mark room zone dirty")
	}
}

func TestDiscardOLCRoomDraftRestoresPriorScript(t *testing.T) {
	world := newOLCTestWorld(t)
	if !world.SetRoomScript(1001, 1<<1, "original.lua") {
		t.Fatal("could not set initial room script")
	}
	state := newFakeOLCWriteStateProvider()
	setJWTSecret(t)
	t.Setenv("ADMIN_STORE_PATH", filepath.Join(t.TempDir(), "admin-store.json"))
	database := newOLCTestDatabase(t, 31, 1)
	defer func() { _ = database.Close() }()
	handler, err := NewRouter(world, nil, NewLogBuffer(10), database, state)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	opened := doOLCJSONRequest(t, handler, http.MethodPost, "/admin/olc/room/1001", nil)
	if opened.Code != http.StatusOK {
		t.Fatalf("open status = %d; body: %s", opened.Code, opened.Body.String())
	}
	patched := doOLCJSONRequest(t, handler, http.MethodPatch, "/admin/olc/room/1001/draft", []byte(`[
		{"kind":"set_script_name","text":"candidate.lua"},
		{"kind":"set_script_flag","bit":3,"enabled":true},
		{"kind":"set_room_name","text":"discarded name"}
	]`))
	if patched.Code != http.StatusOK {
		t.Fatalf("patch status = %d; body: %s", patched.Code, patched.Body.String())
	}
	room, ok := world.SnapshotRoom(1001)
	if !ok || room.ScriptName != "candidate.lua" || room.ScriptFunctions != (1<<1)|(1<<3) {
		t.Fatalf("live room script after patch = name %q flags %d; want candidate script", room.ScriptName, room.ScriptFunctions)
	}

	discarded := doOLCJSONRequest(t, handler, http.MethodDelete, "/admin/olc/room/1001/draft", nil)
	if discarded.Code != http.StatusNoContent {
		t.Fatalf("discard status = %d; body: %s", discarded.Code, discarded.Body.String())
	}
	room, ok = world.SnapshotRoom(1001)
	if !ok || room.ScriptName != "original.lua" || room.ScriptFunctions != 1<<1 {
		t.Fatalf("live room script after discard = name %q flags %d; want original.lua and %d", room.ScriptName, room.ScriptFunctions, 1<<1)
	}
	if room.Name != "First Room" {
		t.Fatalf("room name after discard = %q, want prior live room name", room.Name)
	}
}

func TestOLCRoomClaimConflictIncludesFrontendAndIdle(t *testing.T) {
	state := newFakeOLCWriteStateProvider()
	if _, ok := state.registry.Claim(olc.KindRoom, 1001, testWebConflictOwner{}, olc.DefaultClaimTTL); !ok {
		t.Fatal("telnet fixture claim refused")
	}
	handler := newOLCTestRouter(t, 31, 1, state)
	rec := doOLCJSONRequest(t, handler, http.MethodPost, "/admin/olc/room/1001", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("conflict status = %d, want 409; body: %s", rec.Code, rec.Body.String())
	}
	var conflict olcConflictError
	if err := json.Unmarshal(rec.Body.Bytes(), &conflict); err != nil {
		t.Fatalf("decode conflict: %v; body: %s", err, rec.Body.String())
	}
	if conflict.Frontend != string(olc.FrontendTelnet) || conflict.Holder != "TelnetBuilder" || conflict.IdleSecs < 0 {
		t.Fatalf("conflict = %#v", conflict)
	}
}

func TestOLCZoneSaveRefusesHeldMemberWithFrontend(t *testing.T) {
	state := newFakeOLCWriteStateProvider()
	handler := newOLCTestRouter(t, 31, 1, state)
	owner := testWebConflictOwner{}
	if _, ok := state.registry.Claim(olc.KindMob, 2001, owner); !ok {
		t.Fatal("claim refused")
	}
	rec := doOLCJSONRequest(t, handler, http.MethodPost, "/admin/olc/zones/1/save", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("save status = %d, want 409; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"frontend":"telnet"`) || !strings.Contains(rec.Body.String(), "zone save refused") {
		t.Fatalf("save refusal = %s", rec.Body.String())
	}
}
