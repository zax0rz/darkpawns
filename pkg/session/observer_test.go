package session

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/observer"
	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

func grantObserver(t *testing.T, s *Session) *observer.Hub {
	t.Helper()
	p := s.player
	grants := t.TempDir()
	if err := os.Chmod(grants, 0o700); err != nil {
		t.Fatal(err)
	}
	grant := observer.Grant{Hash: observer.Digest(strings.Repeat("x", 64)), Players: map[string]int{p.GetName(): p.GetID()}, Rights: wire.Rights{Live: true, Roster: true, History: true}, Expires: time.Now().Add(time.Hour)}
	data, err := json.Marshal(grant)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(grants, "test.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	hub, err := observer.Open(t.Context(), grants, "test")
	if err != nil {
		t.Fatal(err)
	}
	s.manager.SetObserver(hub)
	return hub
}

func TestObserverPromptIdentityAndVisibility(t *testing.T) {
	s := newGMCPSession(t)
	p := s.player
	grantObserver(t, s)
	p.SetLevel(game.LVL_IMMORT)
	s.beginObservation("login")
	if s.watch.Load() != nil {
		t.Fatal("observer followed an immortal")
	}
	p.SetLevel(1)
	s.beginObservation("login")
	o := s.watch.Load()
	if o == nil {
		t.Fatal("failed to attach to a granted mortal")
	}
	if view := s.observerSheet(o); view.Room != "" || view.Exits != nil {
		t.Fatal("unseen room disclosed")
	}
	o.shown.Store(1001)
	p.SetAffect(10, true) // AFF_INFRAVISION, src/structs.h:320. Independent of world time.
	p.SetHP(5)
	msg := []byte("first")
	s.rememberSheet(msg, "> ")
	clone := slices.Clone(msg)
	s.moveSheet(msg, clone)
	p.SetHP(10)
	later := []byte("second")
	s.rememberSheet(later, "> ")
	s.rememberSheet([]byte("secret"), "] ")
	before, after := o.pending[&clone[0]], o.pending[&later[0]]
	if len(o.pending) != 2 || before == nil || after == nil || before.Vitals.HP != 5 || after.Vitals.HP != 10 {
		t.Fatal("delayed prompt did not preserve its own state")
	}
	if before.Room != "Room A" || len(before.Exits) != 1 || before.Exits[0] != "n" {
		t.Fatalf("closed or hidden exit leaked: %s %v", before.Room, before.Exits)
	}
	p.SetAffect(game.AffBlind, true)
	if view := s.observerSheet(o); view.Room != "" || view.Exits != nil {
		t.Fatal("blind room disclosure")
	}
	s.ObserveTerminal(clone, TerminalFrame{Kind: FramePrompt, Text: "> "})
	if len(o.pending) != 1 {
		t.Fatal("prompt not consumed exactly once")
	}
	s.detachObservation()
	if _, attached := s.manager.observers.Load(p); attached {
		t.Fatal("linkless player retained in the round callback")
	}
	if s.watch.Load() != nil || s.detachedWatch.Load() == nil {
		t.Fatal("linkless perspective retained")
	}
	s.endObservation("forced rent")
	if o.src.Active() || s.detachedWatch.Load() != nil {
		t.Fatal("lifecycle not retired")
	}
}

func TestObserverEditorAndCombatProvenance(t *testing.T) {
	m, _, s, _, _, _ := combatDescriptorFixture(t)
	s.player.SetLevel(1)
	h := grantObserver(t, s).Handler()
	s.beginObservation("login")
	s.player.SetPlrFlag(game.PlrWriting, true)
	if err := s.handleCommand(json.RawMessage(`{"command":"kill","args":["rook"],"rawLine":"kill rook"}`)); err != nil {
		t.Fatal(err)
	}
	s.player.SetPlrFlag(game.PlrWriting, false)
	s.ObserveTerminal([]byte("secret"), TerminalFrame{Kind: FrameEntryPrompt, Secret: true, Text: "rest"})
	const text = "Rook hits you."
	m.combatEngine.Callbacks.SendToChar(s.player, text)
	got := renderedOutput(s)
	if got != text+"\r\n" {
		t.Fatalf("combat delivery: %q", got)
	}
	// A matching emote after the real frame gets no second use of the grant.
	for range 2 {
		s.ObserveTerminal([]byte("played"), TerminalFrame{Kind: FrameText, Text: got})
	}
	s.endObservation("logout")
	read := func(path string, out any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://example.test/"+path, nil)
		req.Header.Set("Authorization", "Bearer "+strings.Repeat("x", 64))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatal(path, w.Code)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		var list wire.Roster
		read("roster", &list)
		if len(list.Sessions) == 1 && list.Sessions[0].Ended {
			var page wire.Page
			read("history?id="+list.Sessions[0].ID, &page)
			events := page.Events
			if len(events) != 4 || events[0].Kind != "login" || events[1].Text != got || events[2].Kind != "omitted" || events[2].Text != "" || events[3].Kind != "logout" {
				t.Fatalf("unexpected observed history: %+v", events)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("missing observer history")
		}
		time.Sleep(time.Millisecond)
	}
}

// Shutdown tears sessions down without cleanupSession, so it has to end the
// spectator's view itself, and must not wait for a slow save to do it.
func TestObserverEndsAtShutdown(t *testing.T) {
	m, sessions := shutdownSaveFixture(t, &slowSaveStore{stuck: "Watched"}, "Watched")
	s := sessions["Watched"]
	s.player.SetLevel(1)
	grantObserver(t, s)
	s.beginObservation("login")
	o := s.watch.Load()
	if o == nil {
		t.Fatal("failed to attach to a granted mortal")
	}
	m.ShutdownGracefullyWithoutNotice(100 * time.Millisecond)
	if o.src.Active() || s.watch.Load() != nil {
		t.Fatal("spectator view outlived the server's shutdown")
	}
}

// Exercise the full snapshot path separately from the bounded queue handoff.
// Timing is informational. Shared build hosts should not fail on jitter.
func TestObserverSheetTiming(t *testing.T) {
	if os.Getenv("OBSERVER_BENCH") != "1" {
		t.Skip("set OBSERVER_BENCH=1")
	}
	s := newGMCPSession(t)
	s.player.SetLevel(1)
	o := &observation{player: s.player}
	o.shown.Store(1001)
	samples := make([]time.Duration, 10000)
	for i := range samples {
		at := time.Now()
		st := s.observerSheet(o)
		samples[i] = time.Since(at)
		if st.Level != 1 || st.Practice == "" || len(st.Abilities) != 6 {
			t.Fatal("incomplete sheet")
		}
	}
	slices.Sort(samples)
	t.Logf("Level 1 sheet n=%d median=%s p95=%s max=%s", len(samples), samples[5000], samples[9500], samples[9999])
}

func TestPracticeCacheUsesCapturedValues(t *testing.T) {
	p := newGMCPSession(t).player
	o := &observation{player: p}
	p.SetClass(game.ClassWarrior)
	p.SetLevel(20)
	check := func() string {
		t.Helper()
		want := wire.Plain(game.RenderSkillList(p))
		for range 2 {
			if got := o.practiceText(); got != want {
				t.Fatalf("practice differs\n%s\nwant\n%s", got, want)
			}
		}
		return want
	}
	before := check()
	p.SetSkill("kick", 85)
	if check() == before {
		t.Fatal("fixture does not change skill")
	}
	p.SetPractices(42)
	check()
	p.SetLevel(1)
	check()
	p.SetClass(game.ClassCleric)
	check()
}

// The price list is the shop's own text. The same bytes from anywhere else,
// or a second time, stay private.
func TestObserverShopList(t *testing.T) {
	_, m, _, _ := shopOutputFixture(t, 1)
	s := addShopOutputSession(t, m, "Wren")
	s.player.SetLevel(1)
	grantObserver(t, s)
	s.beginObservation("login")
	o := s.watch.Load()
	if o == nil {
		t.Fatal("failed to attach to a granted mortal")
	}
	if err := cmdList(s, nil); err != nil {
		t.Fatal(err)
	}
	got := renderedOutput(s)
	if !strings.Contains(got, "Cost") || !o.trusted(got) || o.trusted(got) {
		t.Fatalf("price list: %q", got)
	}
}
