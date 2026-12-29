package replay

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

func openTest(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestRemovalSurvivesConnectionReplacement(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, filepath.Join(t.TempDir(), "my library.sqlite"))
	tr, err := s.Append(ctx, Track{ID: "one", Name: "Wren"}, []wire.Event{{ID: 1, Kind: "output", Text: "Look for this phrase"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Bookmark(ctx, tr.Key, 1, "remember", false); err != nil {
		t.Fatal(err)
	}
	// The pool may discard an idle connection at any time. Force that
	// between the initial migration and an ordinary recording deletion.
	s.db.SetMaxIdleConns(0)
	if err = s.Remove(ctx, tr.Key); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		"SELECT count(*) FROM tracks", "SELECT count(*) FROM events",
		"SELECT count(*) FROM words", "SELECT count(*) FROM marks",
	} {
		var n int
		if err = s.db.QueryRowContext(ctx, query).Scan(&n); err != nil || n != 0 {
			t.Error(query, n, err)
		}
	}
	for name, want := range map[string]int{"foreign_keys": 1, "secure_delete": 1, "busy_timeout": 5000, "temp_store": 2, "cache_size": -16000} {
		var n int
		if err = s.db.QueryRowContext(ctx, "PRAGMA "+name).Scan(&n); err != nil || n != want {
			t.Error(name, n, err)
		}
	}
}

func TestReplayFromBeginning(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, ":memory:")
	track := Track{Origin: "local", Run: "run", ID: "a", Name: "Wren"}
	events := []wire.Event{
		{ID: 1, Kind: "login"},
		{ID: 2, Kind: "prompt", State: &wire.Sheet{Room: "The Bridge", Inventory: []string{}, Vitals: &wire.Vitals{HP: 21, MaxHP: 21}}},
		{ID: 3, Kind: "executed", Text: "get key"},
		{ID: 4, Kind: "prompt", State: &wire.Sheet{Room: "The Bridge", Inventory: []string{"key"}, Vitals: &wire.Vitals{HP: 21, MaxHP: 21}}},
		{ID: 5, Kind: "round", Vitals: &wire.Vitals{HP: 5, MaxHP: 21}},
		{ID: 6, Kind: "damage", Vitals: &wire.Vitals{HP: -12, MaxHP: 21}},
		{ID: 7, Kind: "death"},
		{ID: 8, Kind: "reconnect"},
		{ID: 9, Kind: "prompt", State: &wire.Sheet{Room: "Infirmary", Equipment: []string{"tunic"}, Vitals: &wire.Vitals{HP: 1, MaxHP: 21}}},
		{ID: 10, Kind: "link-dead"},
		{ID: 11, Kind: "forced rent"},
		{ID: 12, Kind: "login"},
		{ID: 13, Kind: "prompt", State: &wire.Sheet{Equipment: []string{"sword"}, Vitals: &wire.Vitals{HP: 20, MaxHP: 21}}},
		{ID: 16, Kind: "output", Text: "Nothing."},
		{ID: 17, Kind: "round", Vitals: &wire.Vitals{HP: 9, MaxHP: 21}},
		{ID: 18, Kind: "gap"},
		{ID: 19, Kind: "logout"},
	}
	for i := range events {
		events[i].Tick = events[i].ID * 1e6
		events[i].At = 1780000000000 + events[i].ID*1000
	}
	events[10].Tick = 4800e6
	// Compute expected data independently by scanning forward.
	expected := map[int64]*wire.Sheet{}
	var state *wire.Sheet
	var previous int64
	for _, e := range events {
		if e.ID != previous+1 {
			state = nil
		}
		switch e.Kind {
		case "login", "reconnect", "gap", "logout", "link-dead", "death", "forced rent":
			state = nil
		}
		if e.State != nil {
			state = e.State
		}
		if e.Vitals != nil {
			copy := wire.Sheet{}
			if state != nil {
				copy = *state
			}
			copy.Vitals = e.Vitals
			state = &copy
		}
		expected[e.ID] = state
		previous = e.ID
	}
	tr, err := s.Append(ctx, track, events)
	if err != nil || !tr.Partial {
		t.Fatal(err, tr)
	}
	if _, err = s.Append(ctx, track, events); err != nil {
		t.Fatal(err)
	}
	for i, e := range slices.Backward(events) {
		v, err := s.View(ctx, Cursor{Key: tr.Key, ID: e.ID})
		if err != nil || !reflect.DeepEqual(v.Sheet, expected[e.ID]) || len(v.Lines) != i+1 || v.VitalsID > e.ID || v.StateID > e.ID {
			t.Fatalf("event %d: %+v want %+v, err %v", e.ID, v.Sheet, expected[e.ID], err)
		}
		if v.Lines[i].Event.State != nil {
			t.Fatal("unbounded sheet payload")
		}
		if i == 10 && !strings.Contains(v.Lines[i].Flag, "Idle") {
			t.Fatal("no idle interval")
		}
		if i == 11 && v.Lines[i].Flag != "Clock reset" {
			t.Fatal("no clock reset")
		}
		if e.ID == 16 && !strings.Contains(v.Lines[i].Flag, "Gap") {
			t.Fatal("no gap marker")
		}
	}
	if _, err = s.View(ctx, Cursor{Key: tr.Key, ID: 15}); err == nil {
		t.Fatal("silently jumped across missing id")
	}
	for _, test := range []struct {
		mode     string
		id, want int64
	}{{"next", 13, 16}, {"previous", 16, 13}, {"round-", 16, 5}, {"round+", 6, 17}, {"command-", 7, 3}, {"command+", 1, 3}, {"tick", 5e6, 5}, {"time", events[7].At, 8}, {"since", events[7].At - 1, 8}} {
		v, err := s.View(ctx, Cursor{Key: tr.Key, ID: test.id, Mode: test.mode})
		if err != nil || v.ID != test.want {
			t.Fatal(test, v.ID, err)
		}
	}
}

func TestLibraryRestartSearchDelete(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.sqlite")
	s := openTest(t, path)
	tr, err := s.Append(ctx, Track{Origin: "local", Run: "a", ID: "7", Name: "Wren", Build: "abc"}, []wire.Event{
		{ID: 1, At: 145, Source: "client", Kind: "received", Text: "kill guard"},
		{ID: 2, At: 146, Kind: "output", Text: "\x1b[31mA guard scratches you.\x1b[0m\r\n"},
		{ID: 3, At: 147, Kind: "prompt", Text: "5H 100M 80V > ", State: &wire.Sheet{Room: "Café", Vitals: &wire.Vitals{HP: 5, MaxHP: 21}}},
		{ID: 4, At: 148, Kind: "decision", Decision: &wire.Decision{Goal: "Private plan"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Bookmark(ctx, tr.Key, 2, "private note", false); err != nil {
		t.Fatal(err)
	}
	if err = s.SetFavorite(ctx, tr.Key, true); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, path)
	v, err := s.View(ctx, Cursor{Key: tr.Key, ID: 2})
	if err != nil || !v.Track.Favorite || v.Lines[1].Note != "private note" {
		t.Fatal(err, v)
	}
	for _, f := range []Filter{{Text: "GUARD scrat"}, {Bookmarks: true}, {From: 146, Until: 146, Category: "combat"}, {Text: "scratch", Before: 3}} {
		f.Key = tr.Key
		h, err := s.Search(ctx, f)
		if err != nil || len(h) != 1 || h[0].ID != 2 {
			t.Fatal(f, h, err)
		}
	}
	var red bytes.Buffer
	if err = s.Export(ctx, tr.Key, 1, 4, "v1", &red); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"Wren", "guard", "Café", "private note", "Private plan", "scratches"} {
		if strings.Contains(red.String(), word) {
			t.Fatal("export leaked", word)
		}
	}
	for _, word := range []string{"abc", "kill", "MaxHP", "v1", tr.Key} {
		if !strings.Contains(red.String(), word) {
			t.Fatal("missing", word)
		}
	}
	if err = s.Remove(ctx, tr.Key); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Get(ctx, tr.Key); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	for _, table := range []string{"words", "events", "tracks", "marks"} {
		var n int
		if err = s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Fatal(table, n, err)
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	buf, err := os.ReadFile(path)
	if err != nil || bytes.Contains(buf, []byte("scratches")) || bytes.Contains(buf, []byte("private note")) {
		t.Fatal("deleted data in DB file", err)
	}
}

func TestCapsPruneAndRollback(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, ":memory:")
	s.limit = 5
	tr := Track{Run: "test", ID: "caps"}
	var events []wire.Event
	for id := int64(1); id <= 12; id++ {
		events = append(events, wire.Event{ID: id, Kind: "output", Text: "Nothing."})
	}
	tr, err := s.Append(ctx, tr, events)
	if err != nil || tr.First != 8 || tr.Last != 12 || !tr.Partial {
		t.Fatal(tr, err)
	}
	if _, err = s.Append(ctx, tr, []wire.Event{{ID: 13}, {ID: -1}}); err == nil {
		t.Fatal("expected rejection")
	}
	v, err := s.View(ctx, Cursor{Key: tr.Key})
	if err != nil || len(v.Lines) != 5 || v.ID != 12 {
		t.Fatal(err, v)
	}
	s.bytes = 200
	tr, err = s.Append(ctx, tr, []wire.Event{{ID: 13}})
	if err != nil || tr.First != 13 {
		t.Fatal(tr, err)
	}
	if _, err = s.db.Exec("UPDATE tracks SET touched=?", time.Now().Add(-48*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err = s.Prune(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if got, err := s.List(ctx); err != nil || len(got) > 0 {
		t.Fatal(err, got)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.Append(cancelled, tr, events); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRejectFutureSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s := openTest(t, path)
	if _, err := s.db.Exec("PRAGMA user_version=99"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(path); err == nil {
		t.Fatal("accepted incompatible db")
	}
}

func TestUpgradeRepairsOnlyOrphans(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "saved #1 %25.sqlite")
	s := openTest(t, path)
	ids := map[string]string{}
	for _, name := range []string{"Wren", "Rook"} {
		tr, err := s.Append(ctx, Track{ID: name, Name: name}, []wire.Event{{ID: 1, Kind: "output", Text: "Recall " + name}})
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Bookmark(ctx, tr.Key, 1, name, false); err != nil {
			t.Fatal(err)
		}
		ids[name] = tr.Key
	}
	// Construct a v2 database after the loss of a connection setting.
	if _, err := s.db.ExecContext(ctx, "PRAGMA user_version=2; PRAGMA foreign_keys=OFF;"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM tracks WHERE k=?", ids["Rook"]); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM events").Scan(&n); err != nil || n != 2 {
		t.Fatal("fixture missing orphan", err, n)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, path)
	for _, query := range []string{"SELECT count(*) FROM events", "SELECT count(*) FROM marks", "SELECT count(*) FROM words"} {
		if err := s.db.QueryRowContext(ctx, query).Scan(&n); err != nil || n != 1 {
			t.Fatal(query, err, n)
		}
	}
	hits, err := s.Search(ctx, Filter{Text: "Recall", Bookmarks: true})
	if err != nil || len(hits) != 1 || hits[0].Key != ids["Wren"] || hits[0].Note != "Wren" {
		t.Fatal(hits, err)
	}
}

func TestAcrossRecordings(t *testing.T) {
	s := openTest(t, ":memory:")
	ctx := t.Context()
	for _, n := range []string{"Rook", "Wren"} {
		tr, err := s.Append(ctx, Track{Origin: "Sample play", Name: n, ID: "battle"}, []wire.Event{{ID: 1, Kind: "executed", Text: "flee"}, {ID: 2, Kind: "output", Text: "You flee head over heels."}})
		if err != nil {
			t.Fatal(err)
		}
		if err = s.interrupt(ctx, tr.Key, 1); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		f Filter
		n int
	}{{Filter{Text: "flee"}, 4}, {Filter{Name: "Rook", Text: "flee", Category: "combat"}, 1}, {Filter{Text: "flee", Category: "lifecycle"}, 2}, {Filter{Text: "flee", Before: 3}, 2}} {
		hits, err := s.Search(ctx, tc.f)
		if err != nil || len(hits) != tc.n {
			t.Fatal(err, hits)
		}
		for _, h := range hits {
			v, err := s.View(ctx, Cursor{Key: h.Key, ID: h.ID})
			if err != nil || v.Track.Name != h.Name || v.Track.Origin != h.Origin || v.ID != h.ID || tc.f.Name != "" && tc.f.Name != h.Name {
				t.Fatal(err, h)
			}
		}
	}
}

func TestLiveSnapshotAge(t *testing.T) {
	s := openTest(t, ":memory:")
	tr, err := s.Append(t.Context(), Track{Origin: "Game"}, []wire.Event{
		{ID: 10, Kind: "snapshot", SheetID: 6, State: &wire.Sheet{Room: "Road", Vitals: &wire.Vitals{HP: 5, MaxHP: 21}}},
		{ID: 11, Kind: "round", Vitals: &wire.Vitals{HP: 2, MaxHP: 21}},
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.View(t.Context(), Cursor{Key: tr.Key, ID: 10})
	if err != nil || v.StateID != 6 || v.VitalsID != 10 || v.Track.HP != 5 || v.Track.MaxHP != 21 || !v.Track.Partial {
		t.Fatal(err, v)
	}
}

func TestHostileExportMetadata(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, ":memory:")
	tr, err := s.Append(ctx, Track{Origin: "Local file", Run: "Wren", ID: "name-of-Wren", Name: "Wren", Build: "Wren private text"}, []wire.Event{
		{ID: 1, Kind: "secret private text", Ref: "Wren", Source: "private text", Text: "Wren"},
		{ID: 2, Kind: "executed", Ref: "seq 11 · wait 3", Source: "alias", Text: "look Wren"},
		{ID: 3, Kind: "received", Source: "client", Text: "tell Wren secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = s.Export(ctx, tr.Key, 1, 3, "v1", &out); err != nil {
		t.Fatal(err)
	}
	for _, term := range []string{"Wren", "secret", "private text", "tell"} {
		if strings.Contains(out.String(), term) {
			t.Fatalf("leaked %q", term)
		}
	}
	for _, term := range []string{"seq 11 · wait 3", "alias", "executed", "look", tr.Key} {
		if !strings.Contains(out.String(), term) {
			t.Fatalf("lost %q", term)
		}
	}
}

func TestInterleavedSearchPaging(t *testing.T) {
	s := openTest(t, ":memory:")
	ctx := t.Context()
	var first Track
	for id := int64(1); id <= 66; id++ {
		for _, name := range []string{"Wren", "Rook"} {
			track, err := s.Append(ctx, Track{Name: name, ID: name, Run: "a"}, []wire.Event{{ID: id * 2, Kind: "output", At: id, Text: "A chapel guard scratches you."}})
			if err != nil {
				t.Fatal(err)
			}
			if name == "Wren" {
				first = track
			}
		}
	}
	for _, key := range []string{"", first.Key} {
		var ids []int64
		query := Filter{Key: key, Text: "guard scrat", Category: "combat", From: 6, Until: 58}
		for {
			h, err := s.Search(ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			for _, hit := range h {
				cursor := hit.Row
				if key != "" {
					cursor = hit.ID
				}
				if query.Before != 0 && cursor >= query.Before {
					t.Fatal("unexpected duplicate or order", cursor)
				}
				ids = append(ids, cursor)
				query.Before = cursor
			}
			if len(h) < 50 {
				break
			}
		}
		want := 53
		if key == "" {
			want *= 2
		}
		if len(ids) != want {
			t.Fatal("missing hits", len(ids), want)
		}
	}
}
