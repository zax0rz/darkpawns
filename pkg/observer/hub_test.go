package observer

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

func grantsFor(key string, r wire.Rights) grants {
	hash := Digest(key)
	return grants{hash: {Hash: hash, Expires: time.Now().Add(time.Hour), Players: map[string]int{"Wren": 7}, Rights: r}}
}

func testHub(key string) *Hub {
	g := grantsFor(key, wire.Rights{Roster: true, Live: true, History: true, Export: true})
	h := &Hub{start: time.Now(), hello: wire.Hello{Run: "test", Version: 1}, queue: make(chan packet, 2), tracks: map[string]*track{}}
	h.install(g)
	return h
}

func TestPermissions(t *testing.T) {
	key := strings.Repeat("f", 64)
	h := testHub(key)
	if h.Start("Wren", 8, "login") != nil || h.Start("Rook", 7, "login") != nil {
		t.Fatal("reused identity")
	}
	src := h.Start("Wren", 7, "login")
	h.append(<-h.queue)
	mux := h.Handler()
	get := func(path, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "https://example.test/"+path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}
	if get("capabilities", "").Code != 200 || get("roster", "wrong").Code != 401 {
		t.Fatal("auth")
	}
	spec := get("openapi.json", "")
	var mounted, offline any
	encoded, err := json.Marshal(OpenAPI())
	if err != nil || json.Unmarshal(encoded, &offline) != nil || json.Unmarshal(spec.Body.Bytes(), &mounted) != nil || !reflect.DeepEqual(mounted, offline) {
		t.Fatal("offline contract drifted from HTTP")
	}
	if !strings.Contains(spec.Body.String(), "observerGrant") {
		t.Fatal("missing bearer security scheme")
	}
	for _, path := range []string{"capabilities", "roster", "history", "snapshot", "export", "live"} {
		if !strings.Contains(spec.Body.String(), "/"+path) {
			t.Fatal("missing operation", path)
		}
	}
	for mask := range 16 {
		r := wire.Rights{Roster: mask&1 != 0, History: mask&2 != 0, Live: mask&4 != 0, Export: mask&8 != 0}
		g := grantsFor(key, r)
		h.install(g)
		for path, want := range map[string]bool{"roster": r.Roster, "history?id=" + src.id: r.History && r.Live, "snapshot?id=" + src.id: r.Live, "export?id=" + src.id: r.Export && r.History && r.Live, "history?id=other": false} {
			if got := get(path, key); (got.Code == 200) != want {
				t.Fatalf("%s: %d %s", path, mask, got.Body.String())
			}
		}
		// A cancelled request lets a permitted stream return immediately.
		for _, record := range []bool{false, true} {
			path := "https://example.test/live?id=" + src.id
			if record {
				path += "&record=1"
			}
			ctx, cancel := context.WithCancel(t.Context())
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer "+key)
			cancel()
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if (rec.Code == 200) != (r.Live && (!record || r.Export && r.History)) {
				t.Fatalf("live scope %d record %v: %d", mask, record, rec.Code)
			}
		}
	}
	g := grantsFor(key, wire.Rights{Roster: true, Live: true})
	expired := g[Digest(key)]
	expired.Expires = time.Now()
	g[Digest(key)] = expired
	h.install(g)
	if src.Active() || get("roster", key).Code != 401 || get("live?id="+src.id, key).Code != 401 {
		t.Fatal("expired token")
	}
}

func TestOverflowRecoveryAndBound(t *testing.T) {
	h := testHub("test")
	s := h.Start("Wren", 7, "login")
	s.Send(wire.Event{Kind: "prompt", State: &wire.Sheet{Level: 1}})
	for range 100 {
		s.Send(wire.Event{Kind: "output"})
	}
	h.append(<-h.queue)
	h.append(<-h.queue)
	s.Send(wire.Event{Kind: "output"})
	h.append(<-h.queue)
	tr := h.tracks[s.id]
	if tr.rows[2].event.Kind != "gap" || tr.snapshot.State != nil || tr.Last != 4 {
		t.Fatal("dropped rows need an ordered state barrier")
	}
	for range maxEvents + 5 {
		tr.add(wire.Event{}, 128)
	}
	if tr.First <= 1 || len(tr.rows) != maxEvents {
		t.Fatal("unbounded")
	}
}

func TestPermissionBreakDoesNotRestartQueuedSource(t *testing.T) {
	key := strings.Repeat("a", 64)
	g := grantsFor(key, wire.Rights{Live: true, History: true})
	for _, queuedLogin := range []bool{false, true} {
		h := testHub(key)
		src := h.Start("Wren", 7, "login")
		if !queuedLogin {
			h.append(<-h.queue)
			src.Send(wire.Event{Kind: "output", Text: "old"})
			delete(h.tracks, src.id)
			src.ended.Store(true) // reload retired the existing track
		}
		h.install(nil)
		h.install(g)
		h.append(<-h.queue)
		if h.tracks[src.id] != nil || src.Active() {
			t.Error("removed permission resurrected an old ID", queuedLogin)
		}
		fresh := h.Start("Wren", 7, "reconnect")
		h.install(g) // ordinary unchanged reload
		fresh.End("logout")
		h.append(<-h.queue)
		h.append(<-h.queue)
		if tr := h.tracks[fresh.id]; tr == nil || tr.Last != 2 || !tr.Ended || fresh.id == src.id {
			t.Fatal("lost a short, fully authorized session")
		}
	}
}

func TestActiveStreamExpiryWithAnotherViewer(t *testing.T) {
	key := strings.Repeat("e", 64)
	h := testHub(key)
	src := h.Start("Wren", 7, "login")
	h.append(<-h.queue)
	ctx := context.WithValue(t.Context(), accessKey{}, Digest(key))
	if !h.canStream(ctx, src.id, true, false) {
		t.Fatal("valid grant denied")
	}
	g := grantsFor("other", wire.Rights{Live: true})
	expired := h.grant(ctx)
	expired.Expires = time.Now().Add(-time.Second)
	g[Digest(key)] = expired
	h.install(g)
	if !src.Active() || h.canStream(ctx, src.id, true, false) {
		t.Fatal("wrong viewer lost access")
	}
	if _, ok := h.page(ctx, src.id, 0, "live"); ok {
		t.Fatal("expired grant read stream")
	}
}

func TestGrantsMustBePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no mode bits")
	}
	key := strings.Repeat("e", 64)
	data, err := json.Marshal(grantsFor(key, wire.Rights{Roster: true})[Digest(key)])
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		dir, file os.FileMode
		ok        bool
	}{{0o700, 0o600, true}, {0o750, 0o600, false}, {0o700, 0o604, false}} {
		dir := t.TempDir()
		path := filepath.Join(dir, "wren.json")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, tc.file); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, tc.dir); err != nil {
			t.Fatal(err)
		}
		if g, err := readGrants(dir); (err == nil) != tc.ok || (len(g) == 1) != tc.ok {
			t.Errorf("folder %o, file %o: %d grants, %v", tc.dir, tc.file, len(g), err)
		}
	}
}

func TestActiveRevocation(t *testing.T) {
	key := strings.Repeat("e", 64)
	g := grantsFor(key, wire.Rights{Roster: true, Live: true, History: true})
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(g[Digest(key)])
	path := filepath.Join(dir, "wren.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := Open(t.Context(), dir, "build")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h.Handler())
	defer server.Close()
	src := h.Start("Wren", 7, "login")
	src.Send(wire.Event{Kind: "output", Text: "22"})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		h.mu.RLock()
		tr := h.tracks[src.id]
		ready := tr != nil && tr.Last == 2
		h.mu.RUnlock()
		if ready {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("no source")
		case <-time.After(time.Millisecond):
		}
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/live?id="+src.id, nil)
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Last-Event-ID", "1")
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(line, "id: ") {
			if line != "id: 2\n" {
				t.Fatal(line)
			}
			break
		}
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err = io.ReadAll(r); err != nil || src.Active() {
		t.Fatal("stream did not terminate", err)
	}
}

func BenchmarkHandoff(b *testing.B) {
	h := testHub("test")
	s := h.Start("Wren", 7, "login")
	<-h.queue
	for b.Loop() {
		s.Send(wire.Event{Text: "You flee head over heels.", Kind: "output"})
		<-h.queue
	}
}

func TestHistoryOnlyRequiresEnd(t *testing.T) {
	key := strings.Repeat("b", 64)
	h := testHub(key)
	h.install(grantsFor(key, wire.Rights{Roster: true, History: true, Export: true}))
	s := h.Start("Wren", 7, "login")
	h.append(<-h.queue)
	ctx := context.WithValue(t.Context(), accessKey{}, Digest(key))
	for _, action := range []string{"snapshot", "live", "history", "export"} {
		if _, ok := h.page(ctx, s.id, 0, action); ok {
			t.Fatal("active session exposed", action)
		}
	}
	s.End("logout")
	h.append(<-h.queue)
	for _, action := range []string{"history", "export"} {
		if p, ok := h.page(ctx, s.id, 0, action); !ok || len(p.Events) != 2 || !p.Session.Ended {
			t.Fatal("missing ended session", action)
		}
	}
}

func TestSnapshotKeepsSheetAge(t *testing.T) {
	key := strings.Repeat("a", 64)
	h := testHub(key)
	s := h.Start("Wren", 7, "login")
	h.append(<-h.queue)
	ctx := context.WithValue(t.Context(), accessKey{}, Digest(key))
	for _, e := range []wire.Event{
		{Kind: "prompt", State: &wire.Sheet{Room: "The Road"}},
		{Kind: "damage", Vitals: &wire.Vitals{HP: 9, MaxHP: 21}},
		{Kind: "round", Vitals: &wire.Vitals{HP: 5, MaxHP: 21}},
	} {
		s.Send(e)
		h.append(<-h.queue)
	}
	p, ok := h.page(ctx, s.id, 0, "snapshot")
	if !ok || len(p.Events) != 1 || p.Events[0].ID != 4 || p.Events[0].SheetID != 2 || p.Events[0].State.Vitals.HP != 5 {
		t.Fatal(p)
	}
	s.Send(wire.Event{Kind: "link-dead"})
	h.append(<-h.queue)
	p, ok = h.page(ctx, s.id, 0, "snapshot")
	if !ok || len(p.Events) != 1 || p.Events[0].Kind != "link-dead" || p.Events[0].State != nil {
		t.Fatal("stale snapshot", p)
	}
	for _, kind := range []string{"link-dead", "gap"} {
		s.Send(wire.Event{Kind: kind})
		h.append(<-h.queue)
		id := h.tracks[s.id].Last
		s.Send(wire.Event{Kind: "output", Text: "discarded"})
		h.append(<-h.queue)
		p, ok = h.page(ctx, s.id, 0, "snapshot")
		if !ok || len(p.Events) != 1 || p.Events[0].Kind != kind || p.Events[0].ID != id || p.Events[0].State != nil {
			t.Fatalf("snapshot lost %s behind unrelated output: %+v", kind, p)
		}
	}
}

// Inject a normal closure when the stream starts writing. No goroutine
// scheduling or wall-time assumption determines which events are in the race.
type closeOnConnect struct {
	*httptest.ResponseRecorder
	onConnect func()
}

func (w *closeOnConnect) Flush() {
	w.ResponseRecorder.Flush()
	if w.onConnect != nil {
		w.onConnect()
		w.onConnect = nil
	}
}

func TestStreamJoinDoesNotMissSnapshotChange(t *testing.T) {
	for _, tc := range []struct {
		change  string
		history bool
		want    string
	}{
		{"gap", false, "gap logout"},
		{"link-dead", false, "link-dead logout"},
		{"prompt", false, "snapshot logout"},
		{"", false, "logout"},
		{"prompt", true, "output prompt output logout"},
	} {
		key := strings.Repeat("d", 64)
		h := testHub(key)
		h.install(grantsFor(key, wire.Rights{Live: true, History: tc.history}))
		s := h.Start("Wren", 7, "login")
		h.append(<-h.queue)
		add := func(e wire.Event) {
			s.Send(e)
			h.append(<-h.queue)
		}
		add(wire.Event{Kind: "prompt", State: &wire.Sheet{Room: "Before"}})
		ctx := context.WithValue(t.Context(), accessKey{}, Digest(key))
		snapshot, ok := h.page(ctx, s.id, 0, "snapshot")
		if !ok || len(snapshot.Events) != 1 || snapshot.Events[0].ID != 2 {
			t.Fatal(snapshot)
		}
		// These arrive after the snapshot response but before the SSE GET.
		add(wire.Event{Kind: "output", Text: "earlier terminal text"})
		if tc.change != "" {
			e := wire.Event{Kind: tc.change}
			if tc.change == "prompt" {
				e.State = &wire.Sheet{Room: "Now"}
				e.Text = "earlier prompt"
			}
			add(e)
		}
		add(wire.Event{Kind: "output", Text: "earlier terminal text"})
		w := &closeOnConnect{ResponseRecorder: httptest.NewRecorder(), onConnect: func() {
			s.End("logout")
			h.append(<-h.queue)
		}}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.test/live?id="+s.id, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Last-Event-ID", "2")
		h.Handler().ServeHTTP(w, req)
		var kinds []string
		var previous int64 = 2
		for line := range strings.SplitSeq(w.Body.String(), "\n") {
			data, ok := strings.CutPrefix(line, "data: ")
			if !ok {
				continue
			}
			var e wire.Event
			if err := json.Unmarshal([]byte(data), &e); err != nil || e.ID <= previous {
				t.Fatal(err, data)
			}
			previous = e.ID
			if !tc.history && e.Text != "" {
				t.Fatal("live-only replayed text", e)
			}
			if e.Kind == "snapshot" && (e.State == nil || e.ID != 4 || e.State.Room != "Now") {
				t.Fatal("wrong sheet at join", e)
			}
			kinds = append(kinds, e.Kind)
		}
		if got := strings.Join(kinds, " "); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.change, got, tc.want)
		}
	}
}

type slowSpectator struct {
	*httptest.ResponseRecorder
	blocked, release chan struct{}
	frames           int
}

func (s *slowSpectator) Write(data []byte) (int, error) {
	if strings.HasPrefix(string(data), "id: ") {
		s.frames++
		if s.frames == 1 {
			close(s.blocked)
			<-s.release
		}
	}
	return s.ResponseRecorder.Write(data)
}

func TestBlockedStreamLosesPermissionBetweenWrites(t *testing.T) {
	key := strings.Repeat("d", 64)
	h := testHub(key)
	src := h.Start("Wren", 7, "login")
	h.append(<-h.queue)
	src.Send(wire.Event{Kind: "output", Text: "You flee head over heels."})
	h.append(<-h.queue)
	writer := &slowSpectator{ResponseRecorder: httptest.NewRecorder(), blocked: make(chan struct{}), release: make(chan struct{})}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.test/live?id="+src.id+"&record=1", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	done := make(chan struct{})
	go func() { defer close(done); h.Handler().ServeHTTP(writer, req) }()
	select {
	case <-writer.blocked:
	case <-time.After(2 * time.Second):
		close(writer.release)
		t.Fatal("viewer did not reach write")
	}
	produced := make(chan struct{})
	go func() {
		defer close(produced)
		for range 10000 {
			src.Send(wire.Event{Kind: "round"})
		}
	}()
	select {
	case <-produced:
	case <-time.After(2 * time.Second):
		close(writer.release)
		t.Fatal("viewer blocked gameplay")
	}
	if len(h.queue) != cap(h.queue) || src.drops.Load() == 0 {
		close(writer.release)
		t.Fatal("producer failed to bound queue")
	}
	h.install(grantsFor(key, wire.Rights{Roster: true, Live: true, History: true}))
	close(writer.release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream survived export revocation")
	}
	if writer.frames != 1 || strings.Contains(writer.Body.String(), "head over heels") {
		t.Fatal("revoked record grant drained buffered rows")
	}
}
