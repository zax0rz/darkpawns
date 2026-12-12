package replay_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/observer/internal/replay"
	"github.com/zax0rz/darkpawns/pkg/observer"
	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

func eventually(t *testing.T, name string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal(name)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func linkFor(t *testing.T, url, token string, record bool) (*replay.Link, *replay.Store) {
	t.Helper()
	r, err := replay.NewRemote(url, token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = r.SignIn(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, err := replay.Open(filepath.Join(t.TempDir(), "archive.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	l, err := replay.NewLink(t.Context(), r, s, record)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l, s
}

func TestResumeRestartAndLostData(t *testing.T) {
	first, _, token, _ := withGame(t)
	second, _, _, _ := withGame(t)
	var endpoint atomic.Value
	endpoint.Store(first.Handler())
	var outage atomic.Bool
	server := httptest.NewServer(http.StripPrefix("/observer", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if outage.Load() {
			w.WriteHeader(503)
			return
		}
		endpoint.Load().(http.Handler).ServeHTTP(w, r)
	})))
	defer server.CloseClientConnections()
	t.Cleanup(server.Close)
	src := first.Start("Wren", 1, "login")
	src.Send(wire.Event{Kind: "prompt", State: &wire.Sheet{Room: "Before", Vitals: &wire.Vitals{HP: 17, MaxHP: 21}}})
	l, db := linkFor(t, server.URL, token, true)
	var old string
	eventually(t, "late join", func() bool {
		status := l.Status()
		if len(status.Sessions) != 1 {
			return false
		}
		old = status.Sessions[0].Track.Key
		return status.Sessions[0].Track.Last == 2
	})
	outage.Store(true)
	server.CloseClientConnections()
	eventually(t, "network interruption", func() bool { return l.Status().State != "Connected" })
	if len(l.Status().Sessions) != 1 {
		t.Fatal("lost cursor during interruption")
	}
	// More than four MiB guarantees eviction even if the producer never drops.
	for range 90 {
		src.Send(wire.Event{Kind: "output", Text: strings.Repeat("a", 60<<10)})
	}
	src.Send(wire.Event{Kind: "received", Text: "look"})
	outage.Store(false)
	eventually(t, "resume", func() bool {
		tr, err := db.Get(t.Context(), old)
		return err == nil && tr.Last == 93 && tr.Partial
	})
	v, err := db.View(t.Context(), replay.Cursor{Key: old})
	if err != nil || v.Sheet != nil {
		t.Fatal("stale sheet crossed loss", err)
	}
	gap, err := db.View(t.Context(), replay.Cursor{Key: old, ID: 2, Mode: "next"})
	if err != nil || gap.ID <= 3 || !strings.Contains(gap.Lines[len(gap.Lines)-1].Flag, "Gap") {
		t.Fatal("missing gap", err)
	}
	resumed := second.Start("Wren", 1, "login")
	resumed.Send(wire.Event{Kind: "prompt", State: &wire.Sheet{Room: "After"}})
	endpoint.Store(second.Handler())
	server.CloseClientConnections()
	eventually(t, "new server run", func() bool {
		st := l.Status()
		return len(st.Sessions) == 1 && st.Sessions[0].Track.Key != old && st.Sessions[0].Track.Last == 2
	})
	list, err := db.List(t.Context())
	if err != nil || len(list) != 2 {
		t.Fatal("archives collided", err, list)
	}
	for _, t1 := range list {
		if t1.Key != old {
			now, err := db.View(t.Context(), replay.Cursor{Key: t1.Key})
			if err != nil || now.Sheet == nil || now.Sheet.Room != "After" || len(now.Lines) != 2 {
				t.Fatal("new perspective", err)
			}
		}
	}
}

func TestTemporaryAndRevocation(t *testing.T) {
	h, url, token, path := withGame(t)
	src := h.Start("Wren", 1, "login")
	src.Send(wire.Event{Kind: "prompt", State: &wire.Sheet{Room: "Road"}})
	l, db := linkFor(t, url, token, false)
	var key string
	eventually(t, "join", func() bool {
		st := l.Status()
		if len(st.Sessions) != 1 {
			return false
		}
		key = strings.TrimPrefix(st.Sessions[0].Track.Key, "live:")
		return st.Sessions[0].Track.Last == 2
	})
	mem, err := l.Temporary(key)
	if err != nil {
		t.Fatal(err)
	}
	src.Send(wire.Event{Kind: "link-dead"})
	eventually(t, "link loss", func() bool {
		v, err := mem.View(t.Context(), replay.Cursor{Key: key})
		return err == nil && v.ID == 3 && v.Sheet == nil
	})
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	eventually(t, "revoke while viewing", func() bool {
		_, err := l.Temporary(key)
		tr, _ := mem.List(t.Context())
		return errors.Is(err, replay.ErrPermission) && len(tr) == 0 && l.Status().State == replay.ErrPermission.Error()
	})
	if list, err := db.List(t.Context()); err != nil || len(list) != 0 {
		t.Fatal("temporary data persisted", err, list)
	}
}

func TestLiveOnlyExpires(t *testing.T) {
	h, url, key, path := withGame(t)
	g := observer.Grant{Hash: observer.Digest(key), Expires: time.Now().Add(5 * time.Second), Players: map[string]int{"Wren": 1}, Rights: wire.Rights{Live: true, Roster: true}}
	b, _ := json.Marshal(g)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	src := h.Start("Wren", 1, "login")
	src.Send(wire.Event{Kind: "output", Text: "before join"})
	src.Send(wire.Event{Kind: "prompt", State: &wire.Sheet{Room: "Road"}})
	r, err := replay.NewRemote(url, key)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "reload reduced rights", func() bool {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"/observer/roster", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		defer res.Body.Close()
		var list wire.Roster
		return json.NewDecoder(res.Body).Decode(&list) == nil && len(list.Sessions) == 1 && !list.Sessions[0].Rights.History
	})
	l, db := linkFor(t, url, key, true)
	eventually(t, "snapshot", func() bool {
		st := l.Status()
		return len(st.Sessions) == 1 && !st.Sessions[0].Recording && st.Sessions[0].Track.Last == 3
	})
	track := l.Status().Sessions[0].Track
	k := strings.TrimPrefix(track.Key, "live:")
	mem, err := l.Temporary(k)
	if err != nil {
		t.Fatal(err)
	}
	v, err := mem.View(t.Context(), replay.Cursor{Key: k})
	if err != nil || len(v.Lines) != 1 || v.Lines[0].Event.Kind != "snapshot" || v.Sheet.Room != "Road" {
		t.Fatal("live-only history disclosure", err)
	}
	eventually(t, "token expiry", func() bool { return len(l.Status().Sessions) == 0 && l.Status().State == replay.ErrPermission.Error() })
	if err = r.SignIn(t.Context()); !errors.Is(err, replay.ErrPermission) {
		t.Fatal("expired grant resumed", err)
	}
	if rows, err := db.List(t.Context()); err != nil || len(rows) != 0 {
		t.Fatal("grant allowed disk recording", err)
	}
}
