package session

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// Privacy tests for structural MUDcast capture (mudcast_capture.go). These
// pin the new contract: raw player text — public or private — never reaches
// the stream; only typed room observations and typed GMCP projections do.

// startLiveMUDcastPrivacySession pairs a test session against hub and waits
// for the live status, returning the session ready for capture assertions.
func startLiveMUDcastPrivacySession(t *testing.T, hub *mockMUDcastHub) *Session {
	t.Helper()
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", `{}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	waitForGMCP(t, s, "MUDcast.Status")
	drainQueued(t, s)
	return s
}

func assertNoMUDcastFrame(t *testing.T, hub *mockMUDcastHub, d time.Duration) {
	t.Helper()
	select {
	case f := <-hub.frameCh:
		t.Fatalf("unexpected MUDcast frame: code=%q data=%s", f.Code, f.Data)
	case <-time.After(d):
	}
}

func syntheticRoomView() *game.RoomView {
	return &game.RoomView{
		VNum:        1001,
		Name:        "Synthetic Hall",
		Description: "A synthetic room.\nSecond line.",
		Exits:       []string{"north"},
		Players:     []string{"Alice"},
		Mobs:        []string{"a rat"},
		Items:       []string{"a sword"},
		ItemSources: worldItemTexts(1),
	}
}

// syntheticRoomText is syntheticRoomView() as the stream carries it: the
// room name, each item and then each occupant in the game's look colours.
var syntheticRoomText = "\x1b[36mSynthetic Hall\x1b[0m\r\n" +
	"A synthetic room.\r\nSecond line.\r\n" +
	"\x1b[32m" + padded("a sword") + "\x1b[0m\r\n" +
	"\x1b[33mAlice\x1b[0m\r\n" +
	"\x1b[33ma rat\x1b[0m\r\n"

func TestMUDcastGenericTextNeverForwarded(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := startLiveMUDcastPrivacySession(t, hub)

	// Every class of raw line the old heuristic tee had to guess at: tells,
	// whispers, asks, clan and group chat, public channels, room-flavored
	// text, mail headers, staff pages, snoop/MudLog shapes, and wiznet
	// delivered through the private sink.
	s.Send("Someone tells you, 'secret'\r\n")
	s.Send("You tell Bob, 'reply secret'\r\n")
	s.Send("Alice whispers to you, 'psst'\r\n")
	s.Send("Bob tells your clan, 'raid plan'\r\n")
	s.Send("Bob tells the group, 'heal me'\r\n")
	s.Send("Carol gossips, 'hi all'\r\n")
	s.Send("Dave says, 'hello room'\r\n")
	s.Send("A caf\xe9 stands here.\r\n")
	s.Send("There is something written upon it:\r\n\r\nFrom: Alice\r\nSecret letter.\r\n")
	s.Send("\x07\x07*Admin* urgent page\r\n")
	s.Send("% Someone tells you, 'snooped'\r\n")
	s.sendPrivateText("Immo: wiznet secret\r\n")

	// Player-facing bytes are untouched...
	playerText := string(collectRawText(t, s))
	for _, want := range []string{"secret", "psst", "raid plan", "heal me", "hi all", "Secret letter", "wiznet secret"} {
		if !strings.Contains(playerText, want) {
			t.Fatalf("player output missing %q: %q", want, playerText)
		}
	}
	// ...and none of it reached the stream.
	assertNoMUDcastFrame(t, hub, 400*time.Millisecond)
}

func TestMUDcastRoomCaptureStructural(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := startLiveMUDcastPrivacySession(t, hub)

	if err := s.sendObservationForPlayer(game.ObservationResult{Room: syntheticRoomView()}, "", s.player); err != nil {
		t.Fatalf("sendObservationForPlayer: %v", err)
	}
	drainQueued(t, s) // structured state frame for the player; not stream data

	f := hub.waitFrame(t)
	if f.Code != mudcast.CodeOutput {
		t.Fatalf("frame code = %q, want %q", f.Code, mudcast.CodeOutput)
	}
	var text string
	if err := json.Unmarshal(f.Data, &text); err != nil {
		t.Fatalf("decode output frame: %v", err)
	}
	if text != syntheticRoomText {
		t.Fatalf("room text = %q, want %q", text, syntheticRoomText)
	}
}

// A closed concealed door must reach the stream through neither path. The open
// north exit is the control showing Room.Info still carries exits.
//
// The room text's exit line follows the player's: a new character's autoexit
// is on, so this look ends "[ Exits: north ]" and the stream's line is that
// one. It names directions and nothing else, so the door's keyword and its
// destination are not in it either.
func TestMUDcastClosedConcealedExitNotStreamed(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := startLiveMUDcastPrivacySession(t, hub)

	room := s.manager.world.GetRoomInWorld(1001)
	room.Sector = game.SECT_INSIDE // Keep this fixture lit even at game night.
	room.Exits["east"] = parser.Exit{
		Direction: "east", ToRoom: 1002, Keywords: "secret hatch",
		ExitInfo: parser.ExitIsDoor | parser.ExitClosed,
	}

	if !s.player.GetAutoExit() {
		t.Fatal("setup: the fixture's autoexit preference must be on, or no exit line is shown")
	}
	result := s.manager.world.DoLookRoomAt(s.player, 1001, true)
	if result.Room == nil || !strings.Contains(strings.Join(result.Room.Exits, " "), "east") {
		t.Fatalf("setup: view must carry the closed exit: %+v", result.Room)
	}
	if err := s.sendObservation(result, ""); err != nil {
		t.Fatalf("sendObservation: %v", err)
	}

	// Room.Info is sent while the render is delivered, before the room text.
	var gp mudcast.GMCPPayload
	if err := json.Unmarshal(hub.waitFrameCode(t, mudcast.CodeGMCP).Data, &gp); err != nil || gp.Pkg != "Room.Info" {
		t.Fatalf("gmcp frame = %+v err=%v", gp, err)
	}
	var info mudcastRoomProjection
	if err := json.Unmarshal(gp.Data, &info); err != nil {
		t.Fatal(err)
	}
	if len(info.Exits) != 1 || info.Exits["n"] != 1002 {
		t.Fatalf("Room.Info exits = %v, want only open north", info.Exits)
	}

	var text string
	if err := json.Unmarshal(hub.waitFrameCode(t, mudcast.CodeOutput).Data, &text); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "[ Exits: north ]") {
		t.Fatalf("room text lacks the exit line the player was shown: %q", text)
	}
	for _, leak := range []string{"east", "hatch", "1002", "Room B"} {
		if strings.Contains(text, leak) {
			t.Fatalf("room text leaked %q: %q", leak, text)
		}
	}
	if !strings.Contains(text, "Room A") {
		t.Fatalf("room text missing: %q", text)
	}
}

func TestMUDcastRoomCaptureMaskSuppressesAtSource(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := startLiveMUDcastPrivacySession(t, hub)

	// Map mask: room text and Room.Info are suppressed at capture, while
	// vitals still flow.
	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	hub.waitFrameCode(t, mudcast.CodeStatus)
	waitForGMCP(t, s, "MUDcast.Status")

	s.captureMUDcastRoomView(s.player, syntheticRoomView())
	s.forwardMUDcastGMCP("Room.Info", `{"num":1001,"name":"Synthetic Hall","area":"Proving Grounds","environment":"Forest","exits":{"n":1002}}`)
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)

	s.forwardMUDcastGMCP("Char.Vitals", `{"hp":1,"maxhp":2,"mp":3,"maxmp":4,"mv":5,"maxmv":6}`)
	f := hub.waitFrameCode(t, mudcast.CodeGMCP)
	var gp mudcast.GMCPPayload
	if err := json.Unmarshal(f.Data, &gp); err != nil || gp.Pkg != "Char.Vitals" {
		t.Fatalf("vitals under map mask: %+v err=%v", gp, err)
	}

	// Back to none: the same capture flows again, proving the suppression
	// above was the mask and not a broken lane.
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	hub.waitFrameCode(t, mudcast.CodeStatus)
	waitForGMCP(t, s, "MUDcast.Status")
	s.captureMUDcastRoomView(s.player, syntheticRoomView())
	f = hub.waitFrameCode(t, mudcast.CodeOutput)
	var text string
	_ = json.Unmarshal(f.Data, &text)
	if text != syntheticRoomText {
		t.Fatalf("room text after mask none = %q", text)
	}
}

func TestMUDcastGMCPProjectionsAllowlist(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := startLiveMUDcastPrivacySession(t, hub)

	// Unknown fields in the player payload cannot leak: projections are
	// rebuilt from typed structs.
	s.forwardMUDcastGMCP("Char.Vitals", `{"hp":7,"maxhp":10,"mp":3,"maxmp":9,"mv":5,"maxmv":8,"gold":12345,"secret":"nope"}`)
	f := hub.waitFrameCode(t, mudcast.CodeGMCP)
	var gp mudcast.GMCPPayload
	if err := json.Unmarshal(f.Data, &gp); err != nil {
		t.Fatal(err)
	}
	if gp.Pkg != "Char.Vitals" {
		t.Fatalf("pkg = %q, want Char.Vitals", gp.Pkg)
	}
	var vitals map[string]any
	if err := json.Unmarshal(gp.Data, &vitals); err != nil {
		t.Fatal(err)
	}
	if vitals["mana"] != float64(3) || vitals["maxmana"] != float64(9) || vitals["hp"] != float64(7) {
		t.Fatalf("vitals projection = %+v", vitals)
	}
	if _, ok := vitals["gold"]; ok {
		t.Fatalf("vitals leaked gold: %+v", vitals)
	}
	if _, ok := vitals["secret"]; ok {
		t.Fatalf("vitals leaked unknown field: %+v", vitals)
	}

	// Char.Status: gold stripped, identity kept.
	s.forwardMUDcastGMCP("Char.Status", `{"name":"Walker","level":50,"race":"Human","class":"Warrior","gold":777}`)
	f = hub.waitFrameCode(t, mudcast.CodeGMCP)
	_ = json.Unmarshal(f.Data, &gp)
	if gp.Pkg != "Char.Status" {
		t.Fatalf("pkg = %q, want Char.Status", gp.Pkg)
	}
	var status map[string]any
	_ = json.Unmarshal(gp.Data, &status)
	if status["name"] != "Walker" || status["level"] != float64(50) {
		t.Fatalf("status projection = %+v", status)
	}
	if _, ok := status["gold"]; ok {
		t.Fatalf("status leaked gold: %+v", status)
	}

	// Char.Combat is the typed public combat lane.
	s.forwardMUDcastGMCP("Char.Combat", `{"fighting":true,"target":"a rat","condition":"wounded","health_bucket":2}`)
	f = hub.waitFrameCode(t, mudcast.CodeGMCP)
	_ = json.Unmarshal(f.Data, &gp)
	if gp.Pkg != "Char.Combat" {
		t.Fatalf("pkg = %q, want Char.Combat", gp.Pkg)
	}

	// Comm.Channel.Text is never forwarded, even for public channels and
	// even end-to-end through gmcpChannelText (player still receives it).
	s.forwardMUDcastGMCP("Comm.Channel.Text", `{"channel":"gossip","talker":"Carol","text":"Carol gossips, 'hi all'"}`)
	s.gmcpChannelText("gossip", "Carol", "Carol gossips, 'hi all'\r\n")
	s.gmcpChannelText("tell", "Someone", "Someone tells you, 'secret'\r\n")
	playerEntries := drainQueued(t, s)
	foundComm := false
	for _, e := range playerEntries {
		if e.pkg == "Comm.Channel.Text" {
			foundComm = true
		}
	}
	if !foundComm {
		t.Fatal("player GMCP Comm.Channel.Text missing; test setup broken")
	}
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
}

func TestMUDcastSwitchedAndForeignViewerCaptureNothing(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := startLiveMUDcastPrivacySession(t, hub)

	// An observation built for somebody else is not this stream's to send.
	s.captureMUDcastRoomView(&game.Player{}, syntheticRoomView())

	// Switched onto a mobile: nothing captures, typed or otherwise.
	s.isSwitched = true
	s.captureMUDcastRoomView(s.player, syntheticRoomView())
	s.forwardMUDcastGMCP("Char.Vitals", `{"hp":1,"maxhp":2,"mp":3,"maxmp":4,"mv":5,"maxmv":6}`)
	s.forwardMUDcastGMCP("Room.Info", `{"num":1001,"name":"Synthetic Hall","area":"Proving Grounds","environment":"Forest","exits":{}}`)
	s.isSwitched = false

	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
}

func TestMUDcastBlackoutSuppressesAtEnqueue(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := startLiveMUDcastPrivacySession(t, hub)

	// Simulate the emit loop having applied a panic blackout.
	s.mudcast.mu.Lock()
	s.mudcast.mask = mudcast.MaskBlackout
	s.mudcast.mu.Unlock()

	s.enqueueMUDcast(mudcastEmitItem{kind: mudcastEmitText, text: "must not send\r\n"})
	s.enqueueMUDcast(mudcastEmitItem{kind: mudcastEmitGMCP, pkg: "Char.Vitals", data: json.RawMessage(`{"hp":1}`)})
	s.captureMUDcastRoomView(s.player, syntheticRoomView())
	s.forwardMUDcastGMCP("Char.Vitals", `{"hp":1,"maxhp":2,"mp":3,"maxmp":4,"mv":5,"maxmv":6}`)

	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
}

func TestMUDcastRoomTextSynthesis(t *testing.T) {
	if got := mudcastRoomText(nil); got != "" {
		t.Fatalf("nil view = %q, want empty", got)
	}
	if got := mudcastRoomText(&game.RoomView{}); got != "" {
		t.Fatalf("empty view = %q, want empty", got)
	}
	// ANSI in stored world text is stripped, leaving only the stream's own
	// colour; brief mode arrives as an empty description and stays empty.
	// (mudcast_style_test.go holds the colour and the sanitizing to account.)
	view := &game.RoomView{Name: "\x1b[36mHall\x1b[0m", Description: "Plain."}
	if got, want := mudcastRoomText(view), "\x1b[36mHall\x1b[0m\r\nPlain.\r\n"; got != want {
		t.Fatalf("ansi room text = %q, want %q", got, want)
	}
	brief := &game.RoomView{Name: "Hall"}
	if got, want := mudcastRoomText(brief), "\x1b[36mHall\x1b[0m\r\n"; got != want {
		t.Fatalf("brief room text = %q, want %q", got, want)
	}
}

// TestMUDcastCaptureRaceSmoke hammers capture, projection, mask flips and
// stop concurrently. It asserts nothing about frames — under -race it
// proves the mask/queue/active state stays consistent (no send on closed
// channel, no torn mask read) while streams come and go.
func TestMUDcastCaptureRaceSmoke(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := startLiveMUDcastPrivacySession(t, hub)

	view := syntheticRoomView()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				s.captureMUDcastRoomView(s.player, view)
				s.forwardMUDcastGMCP("Char.Vitals", `{"hp":1,"maxhp":2,"mp":3,"maxmp":4,"mv":5,"maxmv":6}`)
				s.forwardMUDcastGMCP("Room.Info", `{"num":1001,"name":"Synthetic Hall","area":"Proving Grounds","environment":"Forest","exits":{"n":1002}}`)
			}
		})
	}
	wg.Go(func() {
		for range 20 {
			s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
			s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
		}
	})
	wg.Wait()
	s.HandleGMCP("MUDcast.Stop", ``)
	time.Sleep(100 * time.Millisecond)
}
