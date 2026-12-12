package session

import (
	"encoding/json"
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

func TestObserverPromptIdentityAndVisibility(t *testing.T) {
	s := newGMCPSession(t)
	p := s.player
	grants := t.TempDir()
	if err := os.Chmod(grants, 0o700); err != nil {
		t.Fatal(err)
	}
	grant := observer.Grant{Hash: observer.Digest(strings.Repeat("x", 64)), Players: map[string]int{p.GetName(): p.GetID()}, Rights: wire.Rights{Live: true}, Expires: time.Now().Add(time.Hour)}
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
	if s.watch.Load() != nil || s.detachedWatch.Load() == nil {
		t.Fatal("linkless perspective retained")
	}
	s.endObservation("forced rent")
	if o.src.Active() || s.detachedWatch.Load() != nil {
		t.Fatal("lifecycle not retired")
	}
}
