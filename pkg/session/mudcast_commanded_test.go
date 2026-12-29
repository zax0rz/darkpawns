package session

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
)

// A forced or ordered character did not author what it says or does, so none
// of it may reach that character's stream (mudcast_speech.go). These tests
// run the real dispatch paths. Each also checks that the game still delivered
// the line, and that the same character's own command is captured afterward,
// so an empty capture cannot come from a dead fixture.

// commandedFixture is a commander and a live-streaming charmed follower in
// one room, with the command callbacks wired as the server wires them.
func commandedFixture(t *testing.T) (m *Manager, commander, follower *Session, got *[]speechCapture) {
	t.Helper()
	m = makeTestManager(t)
	m.SetCommandExecFunc()
	commander = speechSession(t, m, "Master", false)
	follower = liveSpeechSession(t, m, "Walker")
	follower.player.SetFollowing(commander.player.Name)
	follower.player.SetAffect(game.AffCharm, true)
	return m, commander, follower, recordMUDcastSpeech(t)
}

// assertOwnSpeechCaptured is the control: unmarked again, the follower's own
// say and social are both captured.
func assertOwnSpeechCaptured(t *testing.T, follower *Session, got *[]speechCapture) {
	t.Helper()
	*got = nil
	if err := ExecuteCommand(follower, "say", []string{"my", "own", "words"}); err != nil {
		t.Fatalf("own say: %v", err)
	}
	if err := ExecuteCommand(follower, "grin", nil); err != nil {
		t.Fatalf("own social: %v", err)
	}
	if len(*got) != 2 || (*got)[0].category != mudcastCategorySaySelf || (*got)[1].category != mudcastCategorySocials {
		t.Fatalf("own say and social: captured %+v, want one say and one social", *got)
	}
}

func TestMUDcastSpeechOrderedIsNotCaptured(t *testing.T) {
	_, commander, follower, got := commandedFixture(t)

	for _, order := range [][]string{
		{"Walker", "say", "orderer", "words"},
		{"followers", "say", "orderer", "words"},
		{"Walker", "grin"},
	} {
		speechShown(t, follower)
		if err := cmdOrder(commander, order); err != nil {
			t.Fatalf("order %v: %v", order, err)
		}
		shown := speechShown(t, follower)
		want := "You say 'orderer words'"
		if order[1] == "grin" {
			want = "You grin"
		}
		if !strings.Contains(shown, want) {
			t.Fatalf("order %v: follower was sent %q, want it to contain %q", order, shown, want)
		}
		assertNoSpeech(t, got, "order "+strings.Join(order, " "))
	}
	assertOwnSpeechCaptured(t, follower, got)
}

func TestMUDcastSpeechForcedIsNotCaptured(t *testing.T) {
	_, commander, follower, got := commandedFixture(t)

	for _, command := range []string{"say staff words", "' staff words", "grin"} {
		speechShown(t, follower)
		forceSessionCommand(commander, follower, command, true)
		if shown := speechShown(t, follower); !strings.Contains(shown, "You say 'staff words'") && !strings.Contains(shown, "You grin") {
			t.Fatalf("force %q: command did not run, follower was sent %q", command, shown)
		}
		assertNoSpeech(t, got, "force "+command)
	}
	assertOwnSpeechCaptured(t, follower, got)
}

// Lua action() and combat scripts command a player through the same callback
// as order.
func TestMUDcastSpeechScriptCommandIsNotCaptured(t *testing.T) {
	m, _, follower, got := commandedFixture(t)

	speechShown(t, follower)
	if !m.world.CommandExecFunc(follower.player, "say script words") {
		t.Fatal("script command did not run")
	}
	if shown := speechShown(t, follower); !strings.Contains(shown, "You say 'script words'") {
		t.Fatalf("follower was sent %q", shown)
	}
	assertNoSpeech(t, got, "script command")
	assertOwnSpeechCaptured(t, follower, got)
}

// An order expands the follower's aliases, and the rest of a multi-command
// alias waits out wait state on the input queue. It still carries the
// orderer's words when the drain runs it, after order has returned.
func TestMUDcastSpeechOrderedAliasTailIsNotCaptured(t *testing.T) {
	m, commander, follower, got := commandedFixture(t)
	follower.player.Aliases = []game.Alias{{Alias: "x", Replacement: " say $*;say $*;grin", Type: game.AliasComplex}}
	follower.player.SetWaitStatePulses(1)

	speechShown(t, follower)
	if err := cmdOrder(commander, []string{"Walker", "x", "orderer", "words"}); err != nil {
		t.Fatalf("order alias: %v", err)
	}
	shown := speechShown(t, follower)
	for range 4 {
		m.DrainInputQueues()
		shown += speechShown(t, follower)
	}
	if n := strings.Count(shown, "You say 'orderer words'"); n != 2 || !strings.Contains(shown, "You grin") {
		t.Fatalf("alias did not run in full (%d says): %q", n, shown)
	}
	assertNoSpeech(t, got, "ordered alias")
	assertOwnSpeechCaptured(t, follower, got)
}

// The alias table records no author, so even the follower's own alias offers
// nothing, deferred tail included.
func TestMUDcastSpeechOwnAliasIsNotCaptured(t *testing.T) {
	m, _, follower, got := commandedFixture(t)
	follower.player.Aliases = []game.Alias{{Alias: "x", Replacement: " say $*;say $*", Type: game.AliasComplex}}
	follower.player.SetWaitStatePulses(1)

	speechShown(t, follower)
	if err := ExecuteCommand(follower, "x", []string{"mine"}); err != nil {
		t.Fatalf("own alias: %v", err)
	}
	shown := speechShown(t, follower)
	for range 3 {
		m.DrainInputQueues()
		shown += speechShown(t, follower)
	}
	if n := strings.Count(shown, "You say 'mine'"); n != 2 {
		t.Fatalf("alias did not run in full (%d says): %q", n, shown)
	}
	assertNoSpeech(t, got, "own alias")
	assertOwnSpeechCaptured(t, follower, got)
}

// An order or force can define an alias on its target. Typing it later must
// not stream the planter's words as the target's own.
func TestMUDcastSpeechPlantedAliasIsNotCaptured(t *testing.T) {
	_, commander, follower, got := commandedFixture(t)
	t.Chdir(t.TempDir()) // defining an alias writes ./data/aliases

	if err := cmdOrder(commander, []string{"Walker", "alias", "hi", "say", "planted", "words"}); err != nil {
		t.Fatalf("order alias: %v", err)
	}
	forceSessionCommand(commander, follower, "alias yo grin", true)
	if len(follower.player.Aliases) != 2 {
		t.Fatalf("aliases = %+v, want the ordered and the forced one", follower.player.Aliases)
	}
	for trigger, want := range map[string]string{"hi": "You say 'planted words'", "yo": "You grin"} {
		speechShown(t, follower)
		if err := ExecuteCommand(follower, trigger, nil); err != nil {
			t.Fatalf("%s: %v", trigger, err)
		}
		if shown := speechShown(t, follower); !strings.Contains(shown, want) {
			t.Fatalf("%s: follower was sent %q, want %q", trigger, shown, want)
		}
		assertNoSpeech(t, got, "planted alias "+trigger)
	}
	assertOwnSpeechCaptured(t, follower, got)
}

// A command that commands again must not clear the outer mark on return.
func TestMUDcastSpeechCommandedMarkNests(t *testing.T) {
	p := &game.Player{}
	outer := markMUDcastCommanded(p)
	markMUDcastCommanded(p)()
	if !isMUDcastCommanded(p) {
		t.Fatal("inner release cleared the outer mark")
	}
	outer()
	if isMUDcastCommanded(p) {
		t.Fatal("mark outlived its dispatch")
	}
}
