//go:build desktop || observerui

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
	"github.com/zax0rz/darkpawns/observer/internal/replay"
	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

func profileServer(t *testing.T, token string) string {
	t.Helper()
	hello := wire.Hello{Version: wire.Version, Run: "profile-test", Build: "synthetic"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/observer/capabilities":
			if r.Header.Get("Authorization") != "" {
				t.Error("credential sent to discovery")
			}
			_ = json.NewEncoder(w).Encode(hello)
		case "/observer/roster":
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(wire.Roster{Hello: hello, Sessions: []wire.Session{}})
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestCredentialLifecycle(t *testing.T) {
	keyring.MockInit()
	token := strings.Repeat("a", 64)
	origin := profileServer(t, token)
	root := t.TempDir()
	d, err := openDesk(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err = d.Connect(ctx, origin, strings.Repeat("b", 64), true, false); !errors.Is(err, replay.ErrPermission) {
		t.Fatal(err)
	}
	if len(d.prefs.Profiles) != 0 {
		t.Fatal("failed sign-in saved a profile")
	}
	if err = d.Connect(ctx, origin, token, true, false); err != nil {
		t.Fatal(err)
	}
	lib, err := d.Library(ctx)
	if err != nil || len(lib.Profiles) != 1 || !lib.Profiles[0].Remember || lib.Status.Recording {
		t.Fatal(err, lib)
	}
	if err = d.Recording(ctx, true); err != nil {
		t.Fatal(err)
	}
	d.Logout()
	if d.link != nil {
		t.Fatal("connection survived logout")
	}
	d.close()
	d, err = openDesk(root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if err = d.Connect(ctx, origin, "", true, false); err != nil {
		t.Fatal(err)
	}
	if err = d.Connect(ctx, origin, token, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err = keyring.Get(service, origin); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatal("remember was unchecked but secret remains")
	}
	if err = d.Connect(ctx, origin, token, true, false); err != nil {
		t.Fatal(err)
	}
	d.Logout()
	if err = d.Forget(origin); err != nil || len(d.prefs.Profiles) != 0 {
		t.Fatal(err)
	}
	if _, err = keyring.Get(service, origin); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatal("orphaned token")
	}
	if err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if bytes.Contains(content, []byte(token)) {
			t.Error("token saved outside keyring")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReconnect(t *testing.T) {
	keyring.MockInit()
	token := strings.Repeat("d", 64)
	origin := profileServer(t, token)
	root := t.TempDir()
	ctx := t.Context()
	// Each opening of the window tries once.
	open := func(want bool) *Desk {
		t.Helper()
		d, err := openDesk(root)
		if err != nil {
			t.Fatal(err)
		}
		if tried, err := d.Reconnect(ctx); tried != want || err != nil || (d.link != nil) != want {
			t.Fatal("tried", tried, "want", want, err)
		}
		return d
	}
	d := open(false)
	if err := d.Connect(ctx, origin, token, true, true); err != nil {
		t.Fatal(err)
	}
	d.close()
	d = open(true)
	if !d.link.Status().Recording {
		t.Fatal("came back without keeping runs")
	}
	if err := d.Recording(ctx, false); err != nil {
		t.Fatal(err)
	}
	d.close()
	d = open(true)
	if d.link.Status().Recording {
		t.Fatal("kept runs the owner stopped keeping")
	}
	// Signing out is meant to last. Closing the window is not signing out.
	if err := d.Logout(); err != nil {
		t.Fatal(err)
	}
	d.close()
	d = open(false)
	if err := d.Connect(ctx, origin, "", false, false); err != nil {
		t.Fatal(err)
	}
	d.close()
	open(false).close()
}

func TestSampleLeavesNothing(t *testing.T) {
	d, err := openDesk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	ctx := t.Context()
	if _, err = d.Read(ctx, replay.Cursor{Key: samplePrefix + "x"}); !errors.Is(err, replay.ErrPermission) {
		t.Fatal("read a sample that is not open", err)
	}
	key, err := d.Demo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := d.Demo(ctx); err != nil || again != key {
		t.Fatal(again, err)
	}
	v, err := d.Read(ctx, replay.Cursor{Key: key, ID: 16})
	if err != nil || v.Track.Key != key || len(v.Peers) != 2 || !strings.HasPrefix(v.Peers[0].Key, samplePrefix) {
		t.Fatal(v.Track, v.Peers, err)
	}
	if _, err = d.Trace(ctx, v.Peers[0].Key); err != nil {
		t.Fatal(err)
	}
	if lib, err := d.Library(ctx); err != nil || len(lib.Archives) != 0 {
		t.Fatal("the sample joined the recordings", err)
	}
}

func TestLockedKeyringCannotDowngradeToPlainText(t *testing.T) {
	keyring.MockInitWithError(errors.New("locked"))
	t.Cleanup(keyring.MockInit)
	token := strings.Repeat("c", 64)
	origin := profileServer(t, token)
	d, err := openDesk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if err = d.Connect(t.Context(), origin, token, true, false); err == nil || !strings.Contains(err.Error(), "keyring unavailable") || d.link != nil {
		t.Fatal(err)
	}
	if err = d.Connect(t.Context(), origin, token, false, false); err != nil {
		t.Fatal(err)
	}
	if err = d.Retention(t.Context(), 0); err == nil || d.prefs.Days != 30 {
		t.Fatal("invalid retention applied")
	}
}

func TestTemporaryHitsKeepTheirLibrary(t *testing.T) {
	keyring.MockInit()
	ctx := t.Context()
	hello := wire.Hello{Version: wire.Version, Run: "test"}
	session := wire.Session{ID: "one", Name: "Wren", First: 1, Last: 1, Ended: true, Rights: wire.Rights{Roster: true, History: true}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch r.URL.Path {
		case "/observer/capabilities":
			result = hello
		case "/observer/roster":
			result = wire.Roster{Hello: hello, Sessions: []wire.Session{session}}
		case "/observer/history":
			result = wire.Page{Session: session, Events: []wire.Event{{ID: 1, Kind: "executed", Text: "flee"}}}
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewEncoder(w).Encode(result); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	d, err := openDesk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if err = d.Connect(ctx, srv.URL, strings.Repeat("c", 64), false, false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	var key string
	for {
		lib, err := d.Library(ctx)
		if err != nil || len(lib.Archives) != 0 {
			t.Fatal(err, lib)
		}
		if len(lib.Status.Sessions) == 1 && lib.Status.Sessions[0].Track.Last == 1 {
			key = lib.Status.Sessions[0].Track.Key
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(lib)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.HasPrefix(key, "live:") {
		t.Fatal(key)
	}
	hits, err := d.Find(ctx, replay.Filter{Key: key, Text: "flee"})
	if err != nil || len(hits) != 1 || hits[0].Key != key {
		t.Fatalf("temporary hit changed library: %+v %v", hits, err)
	}
	v, err := d.Read(ctx, replay.Cursor{Key: hits[0].Key, ID: hits[0].ID})
	if err != nil || v.ID != 1 || v.Track.Key != key {
		t.Fatal(v, err)
	}
	d.Logout()
	if _, err = d.Read(ctx, replay.Cursor{Key: key, ID: 1}); !errors.Is(err, replay.ErrPermission) {
		t.Fatal("temporary hit survived logout", err)
	}
}
