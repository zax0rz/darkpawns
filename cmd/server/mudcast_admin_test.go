package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/admin"
	"github.com/zax0rz/darkpawns/pkg/db"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/session"
	"github.com/zax0rz/darkpawns/pkg/telnet"
	"github.com/zax0rz/darkpawns/pkg/testutil"
	"golang.org/x/crypto/bcrypt"
)

// installMUDcastAdminPolicy installs a scratch policy file. The test binary
// never runs main, so "no store, default policy" is the state to restore.
func installMUDcastAdminPolicy(t *testing.T) string {
	t.Helper()
	t.Cleanup(func() {
		if err := session.LoadMUDcastPolicy(""); err != nil {
			t.Errorf("uninstall policy store: %v", err)
		}
	})
	path := filepath.Join(t.TempDir(), "mudcast-policy.json")
	if err := session.LoadMUDcastPolicy(path); err != nil {
		t.Fatal(err)
	}
	return path
}

// Every value differs from the default, and booleans are mixed so that a
// crossed pair of fields is likely to show.
func changedMUDcastAdminPolicy() admin.MUDcastPolicy {
	return admin.MUDcastPolicy{
		Enabled: true, DelaySec: 75, Combat: false, Prompt: true, Equipment: false,
		Socials: false, Score: "full", Say: "everyone", Channels: true, Inventory: true,
		Consume: true, Movement: true, Trade: true, Autoloot: true,
	}
}

func TestMUDcastAdminStoreSavesAndReadsBack(t *testing.T) {
	path := installMUDcastAdminPolicy(t)
	store := mudcastAdminStore{}

	// Each boolean alone, so no two fields can be swapped unnoticed.
	policies := []admin.MUDcastPolicy{changedMUDcastAdminPolicy()}
	for _, name := range []string{"Enabled", "Combat", "Prompt", "Equipment", "Socials", "Channels", "Inventory", "Consume", "Movement", "Trade", "Autoloot"} {
		p := admin.MUDcastPolicy{Score: "off", Say: "mine"}
		reflect.ValueOf(&p).Elem().FieldByName(name).SetBool(true)
		policies = append(policies, p)
	}
	for _, want := range policies {
		if err := store.SaveMUDcastPolicy(want); err != nil {
			t.Fatalf("save %+v: %v", want, err)
		}
		// Reload from disk: the readback must not be memory only.
		if err := session.LoadMUDcastPolicy(path); err != nil {
			t.Fatal(err)
		}
		got, err := store.CurrentMUDcastPolicy()
		if err != nil || got != want {
			t.Errorf("readback = %+v, %v; want %+v", got, err, want)
		}
	}
}

// A field added to either struct must be added to the copies above.
func TestMUDcastAdminPolicyFieldsMatch(t *testing.T) {
	fields := func(v any) (out []string) {
		typ := reflect.TypeOf(v)
		for i := range typ.NumField() {
			if f := typ.Field(i); f.IsExported() {
				out = append(out, f.Name+" "+f.Type.String()+" "+f.Tag.Get("json"))
			}
		}
		return out
	}
	a, s := fields(admin.MUDcastPolicy{}), fields(session.MUDcastPolicy{})
	if !reflect.DeepEqual(a, s) || len(a) != 14 {
		t.Errorf("admin fields %v, session fields %v; want the same fourteen", a, s)
	}
}

func TestMUDcastAdminStoreErrors(t *testing.T) {
	store := mudcastAdminStore{}
	check := func(err error, adminErr, sessionErr error) {
		t.Helper()
		if !errors.Is(err, adminErr) || !errors.Is(err, sessionErr) {
			t.Errorf("error = %v, want %v wrapping %v", err, adminErr, sessionErr)
		}
	}

	check(store.SaveMUDcastPolicy(changedMUDcastAdminPolicy()),
		admin.ErrMUDcastPolicyUnavailable, session.ErrMUDcastPolicyUnconfigured)

	path := installMUDcastAdminPolicy(t)
	before := session.CurrentMUDcastPolicy()
	bad := changedMUDcastAdminPolicy()
	bad.Score = "everything"
	check(store.SaveMUDcastPolicy(bad), admin.ErrMUDcastPolicyInvalid, session.ErrMUDcastPolicyInvalid)

	// A failed write is none of the classified errors and changes nothing.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	err := store.SaveMUDcastPolicy(changedMUDcastAdminPolicy())
	if err == nil || errors.Is(err, admin.ErrMUDcastPolicyBusy) ||
		errors.Is(err, admin.ErrMUDcastPolicyInvalid) || errors.Is(err, admin.ErrMUDcastPolicyUnavailable) {
		t.Errorf("save over a directory = %v, want an unclassified error", err)
	}
	if got := session.CurrentMUDcastPolicy(); got != before {
		t.Errorf("refused saves changed the policy to %+v", got)
	}
}

// A real telnet player asks to pair while the hub holds the device-code
// request open, which leaves the session's own pairing reservation standing.
func TestMUDcastAdminStoreBusyWhilePairing(t *testing.T) {
	t.Setenv("JWT_SECRET", "mudcast-admin-test-jwt-secret-at-least-32")
	installMUDcastAdminPolicy(t)
	store := mudcastAdminStore{}
	baseLive, basePairing := store.MUDcastCounts()

	var entered atomic.Bool
	release := make(chan struct{})
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		entered.Store(true)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(hub.Close)
	t.Cleanup(func() { close(release) })
	t.Cleanup(func() { session.SetMUDcastConfig(session.MUDcastConfig{}) })
	if store.MUDcastConfigured() {
		t.Fatal("configured with no hub")
	}
	session.SetMUDcastConfig(session.MUDcastConfig{HubURL: hub.URL})
	if !store.MUDcastConfigured() {
		t.Fatal("not configured with a hub")
	}

	conn := dialMUDcastAdminPlayer(t)
	// IAC DO GMCP, then IAC SB GMCP "MUDcast.Pair {}" IAC SE.
	if _, err := conn.Write([]byte("\xff\xfd\xc9\xff\xfa\xc9MUDcast.Pair {}\xff\xf0")); err != nil {
		t.Fatal(err)
	}
	waitMUDcastAdmin(t, "device-code request", entered.Load)

	if live, pairing := store.MUDcastCounts(); live != baseLive || pairing != basePairing+1 {
		t.Fatalf("counts while pending = (%d, %d), want (%d, %d)", live, pairing, baseLive, basePairing+1)
	}
	before := session.CurrentMUDcastPolicy()
	err := store.SaveMUDcastPolicy(changedMUDcastAdminPolicy())
	if !errors.Is(err, admin.ErrMUDcastPolicyBusy) || !errors.Is(err, session.ErrMUDcastPolicyBusy) {
		t.Errorf("save while pending = %v, want both busy sentinels", err)
	}
	if got := session.CurrentMUDcastPolicy(); got != before {
		t.Errorf("busy save changed the policy to %+v", got)
	}

	// The hub fails the request, the session releases, and the save goes in.
	release <- struct{}{}
	waitMUDcastAdmin(t, "pairing release", func() bool {
		_, pairing := store.MUDcastCounts()
		return pairing == basePairing
	})
	if err := store.SaveMUDcastPolicy(changedMUDcastAdminPolicy()); err != nil {
		t.Errorf("save after release = %v", err)
	}
}

func waitMUDcastAdmin(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// dialMUDcastAdminPlayer logs a seeded character into the world over a real
// loopback telnet listener and keeps draining what the server sends.
func dialMUDcastAdminPlayer(t *testing.T) net.Conn {
	t.Helper()
	database, err := db.New("sqlite://" + filepath.Join(t.TempDir(), "mudcast-admin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	hash, err := bcrypt.GenerateFromPassword([]byte("oraclepass"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.CreatePlayer(&db.PlayerRecord{
		Name: "Aiko", Password: string(hash), RoomVNum: game.MortalStartRoom, Level: 1,
		Health: 20, MaxHealth: 20, Mana: 20, MaxMana: 20, Move: 100, MaxMove: 100,
		Class: game.ClassThief, Race: game.RaceKender,
		StatStr: 10, StatInt: 10, StatWis: 10, StatDex: 10, StatCon: 10, StatCha: 10,
		Inventory: []byte("[]"), Equipment: []byte("{}"),
	}); err != nil {
		t.Fatal(err)
	}
	world := testutil.NewTestWorld()
	t.Cleanup(world.StopAITicker)
	manager := session.NewManager(world, database)
	t.Cleanup(manager.Stop)
	t.Cleanup(telnet.Stop)

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	if err := telnet.Listen(port, manager); err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}

	var seen strings.Builder
	buf := make([]byte, 4096)
	until := func(needle string) {
		for !strings.Contains(seen.String(), needle) {
			n, err := conn.Read(buf)
			if err != nil {
				t.Fatalf("telnet read waiting for %q: %v; output=%q", needle, err, seen.String())
			}
			seen.Write(buf[:n])
		}
		seen.Reset()
	}
	step := func(input, prompt string) {
		if _, err := conn.Write([]byte(input + "\r\n")); err != nil {
			t.Fatal(err)
		}
		until(prompt)
	}
	until("By what name do you wish to be known?")
	step("Aiko", "Password: ")
	step("oraclepass", "PRESS RETURN: ")
	step("", "Make your choice: ")
	step("1", "A Burning Hut")
	go func() { _, _ = io.Copy(io.Discard, conn) }()
	return conn
}
