package session

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
	"testing"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// Private locations for a stream (mudcast_location.go): in a ROOM_PRIVATE
// room or a house the stream carries no room view, no Room.Info, none of
// the broadcaster's own says or socials, and no other event. The player's
// own screen is unchanged. Every withheld case has a control on each side
// of it, from the same stream, so a test that passes because the lane was
// broken cannot pass here.

// roomWords is a parser.Room's four .wld flag words with bit 9, 11, ... of
// word zero set to w0; room flags 0-31 live in word zero.
func roomWords(w0 int) []string {
	return []string{strconv.Itoa(w0), "0", "0", "0"}
}

func TestMUDcastPrivateRoomFlags(t *testing.T) {
	for _, tc := range []struct {
		name    string
		flags   []string
		private bool
	}{
		{"unflagged", roomWords(0), false},
		{"ROOM_PRIVATE", roomWords(1 << 9), true},
		{"ROOM_HOUSE", roomWords(1 << 11), true},
		{"ROOM_HOUSE_CRASH", roomWords(1 << 12), true},
		{"literal private", []string{"0", "0", "0", "0", "private"}, true},
		{"literal house", []string{"0", "0", "0", "0", "house"}, true},
		{"literal house_crash", []string{"0", "0", "0", "0", "HOUSE_CRASH"}, true},
		{"private among other flags", roomWords(1<<0 | 1<<3 | 1<<9), true},
		{"ROOM_DARK", roomWords(1 << 0), false},
		{"ROOM_PEACEFUL", roomWords(1 << 4), false},
		{"ROOM_INDOORS", roomWords(1 << 3), false},
		// Not in the private set, deliberately: an atrium is the public
		// room a house's door opens from, and the other two are a decision
		// for the operator, not this file (see the report). Add either
		// here when it is made.
		{"ROOM_ATRIUM", roomWords(1 << 13), false},
		{"ROOM_GODROOM", roomWords(1 << 10), false},
		{"ROOM_NO_WHO_ROOM", roomWords(1 << 19), false},
		// The same bit of word one is a different flag.
		{"bit 9 of word one", []string{"0", strconv.Itoa(1 << 9), "0", "0"}, false},
	} {
		room := &parser.Room{VNum: 1, Flags: tc.flags}
		if got := mudcastRoomIsPrivate(room); got != tc.private {
			t.Errorf("%s: mudcastRoomIsPrivate(%v) = %v, want %v", tc.name, tc.flags, got, tc.private)
		}
	}
	if mudcastRoomIsPrivate(nil) {
		t.Error("nil room = private; a caller that finds no room decides that itself")
	}
	if mudcastRoomIsPrivate(&parser.Room{VNum: 1}) {
		t.Error("room without flags = private")
	}
}

// The location answer fails closed: whatever cannot be looked up is
// private. A session with no manager or no world is the shape of many
// fixtures in this package, so none of these may panic.
func TestMUDcastPrivateLocationFailsClosed(t *testing.T) {
	if !(*Session)(nil).mudcastPrivateLocation(nil) {
		t.Error("nil session and player = not private")
	}
	for name, s := range map[string]*Session{
		"bare session":      {},
		"manager, no world": {manager: &Manager{}},
	} {
		if !s.mudcastPrivateLocation(nil) || !s.mudcastPrivateLocation(game.NewPlayer(1, "Walker", 1001)) {
			t.Errorf("%s: location answered public, want private", name)
		}
		if !s.mudcastPrivateRoomView(nil, nil) || !s.mudcastPrivateRoomView(game.NewPlayer(1, "Walker", 1001), &game.RoomView{VNum: 1001}) {
			t.Errorf("%s: room view answered public, want private", name)
		}
	}

	s := newGMCPSession(t) // Walker in room 1001, both rooms public
	if !s.mudcastPrivateLocation(nil) {
		t.Error("nil player = not private")
	}
	if s.mudcastPrivateLocation(s.player) {
		t.Error("a public room read as private")
	}
	if !s.mudcastPrivateRoomView(s.player, nil) || !s.mudcastPrivateRoomView(nil, &game.RoomView{VNum: 1001}) {
		t.Error("nil view or player = not private")
	}
	// A character whose room the world does not have cannot be shown to
	// stand anywhere public.
	if !s.mudcastPrivateLocation(game.NewPlayer(2, "Stray", 9999)) {
		t.Error("unknown room = public, want private")
	}
	if !s.mudcastPrivateRoomView(game.NewPlayer(2, "Stray", 9999), &game.RoomView{VNum: 123}) {
		t.Error("unknown room and unknown view = public, want private")
	}
	// A view whose room the world does not name decides nothing by itself.
	if s.mudcastPrivateRoomView(s.player, &game.RoomView{VNum: 123, Name: "Fence"}) {
		t.Error("unknown view room in a public location = private")
	}

	// The house next door: entered, it is private; looked into, its view is.
	if !s.manager.world.SetRoomFlagBit(1002, bits.TrailingZeros64(game.RoomHouse)) {
		t.Fatal("setup: room 1002 could not be flagged")
	}
	if s.mudcastPrivateLocation(s.player) {
		t.Error("flagging the next room made this one private")
	}
	if !s.mudcastPrivateRoomView(s.player, &game.RoomView{VNum: 1002}) {
		t.Error("view of the house from outside = public, want private")
	}
	s.player.SetRoom(1002)
	if !s.mudcastPrivateLocation(s.player) {
		t.Error("inside the house = public, want private")
	}
	if !s.mudcastPrivateRoomView(s.player, &game.RoomView{VNum: 123}) {
		t.Error("unknown view room inside the house = public, want private")
	}
}

// mudcastFramesBeforeFence returns every frame the hub received for the
// stream during offer and up to the fence. Char.Vitals is the fence: it is not a
// location lane, so it reaches the hub from a private room too, and the
// emit loop is FIFO, so every earlier frame has arrived when it does. A
// withheld case is therefore decided without waiting on a timeout.
func mudcastFramesBeforeFence(t *testing.T, s *Session, hub *mockMUDcastHub, offer func()) []mudcast.Frame {
	t.Helper()
	// Start before offering anything: the hub may receive even a private
	// leak before the caller finishes enqueueing the rest of the batch.
	before := len(hub.framesSnapshot())
	offer()
	s.forwardMUDcastGMCP("Char.Vitals", `{"hp":1,"maxhp":2,"mp":3,"maxmp":4,"mv":5,"maxmv":6}`)
	waitUntilMUDcast(t, "Char.Vitals fence at the hub", func() bool {
		frames := hub.framesSnapshot()
		return len(frames) > before && strings.Contains(string(frames[len(frames)-1].Data), "Char.Vitals")
	})
	frames := hub.framesSnapshot()
	return frames[before : len(frames)-1]
}

func framesContain(frames []mudcast.Frame, marker string) bool {
	for _, f := range frames {
		var text string
		if json.Unmarshal(f.Data, &text) != nil {
			text = string(f.Data)
		}
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func assertFramesWithheld(t *testing.T, frames []mudcast.Frame, markers ...string) {
	t.Helper()
	for _, marker := range markers {
		if framesContain(frames, marker) {
			t.Errorf("stream published %q: %q", marker, framesText(frames))
		}
	}
}

func framesText(frames []mudcast.Frame) string {
	parts := make([]string, len(frames))
	for i, f := range frames {
		parts[i] = string(f.Data)
	}
	return strings.Join(parts, " | ")
}

// The room view and Room.Info of a house reach the stream from neither
// side of its door.
func TestMUDcastPrivateRoomWithholdsRoomViewAndInfo(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	hub := newMockMUDcastHub(t, 0)
	// A legacy pairing: the room view is this stream's whole text.
	s, _ := pairMUDcastLive(t, hub, 0, `{}`)
	if !s.manager.world.SetRoomFlagBit(1002, bits.TrailingZeros64(game.RoomHouse)) {
		t.Fatal("setup: room 1002 could not be flagged as a house")
	}
	const info = `{"num":%d,"name":"%s","area":"Proving Grounds","environment":"Forest","exits":{}}`
	show := func(vnum int, name string) {
		t.Helper()
		if err := s.sendObservationForPlayer(game.ObservationResult{Room: &game.RoomView{VNum: vnum, Name: name}}, "", s.player); err != nil {
			t.Fatal(err)
		}
	}
	stand := func(vnum int) {
		s.player.SetRoom(vnum)
		drainQueued(t, s)
	}

	// Control: in the public room, the view and Room.Info are streamed.
	frames := mudcastFramesBeforeFence(t, s, hub, func() {
		show(1001, "PUBLIC_A")
		s.forwardMUDcastGMCP("Room.Info", fmt.Sprintf(info, 1001, "PUBLIC_A"))
	})
	if !framesContain(frames, "PUBLIC_A") {
		t.Errorf("public room did not reach the stream: %q", framesText(frames))
	}
	if !framesContain(frames, "Room.Info") || !framesContain(frames, `"num":1001`) {
		t.Errorf("public Room.Info did not reach the stream: %q", framesText(frames))
	}

	// In the house: the house is not streamed, and neither is a look back
	// out, while the stream itself is still live (the fence arrived).
	frames = mudcastFramesBeforeFence(t, s, hub, func() {
		stand(1002)
		show(1002, "HOUSE_B")
		s.forwardMUDcastGMCP("Room.Info", fmt.Sprintf(info, 1002, "HOUSE_B"))
		show(1001, "PUBLIC_C")
	})
	assertFramesWithheld(t, frames, "HOUSE_B", "PUBLIC_C", "Room.Info", `"num":1002`)

	// Outside again: a view of the house is withheld by the room it shows.
	// A view whose room the world does not name (the fence rooms other
	// tests use) is left to the broadcaster's location, which is public.
	frames = mudcastFramesBeforeFence(t, s, hub, func() {
		stand(1001)
		show(1002, "HOUSE_D")
		show(123, "PUBLIC_E")
	})
	assertFramesWithheld(t, frames, "HOUSE_D")
	if !framesContain(frames, "PUBLIC_E") {
		t.Errorf("view of an unknown room from a public location withheld: %q", framesText(frames))
	}
}

// Every captureMUDcastEvent category is withheld in a private room: combat,
// prompt, equipment, inventory, socials, score (both levels), the everyday
// categories, and the broadcaster's own say, through its source. Combat is
// offered twice: as plain text, and as the game's observer delivers it, in
// every tone, through the styled lane. The same offers reach the stream
// from the public room on either side of the visit.
func TestMUDcastPrivateRoomWithholdsEveryEvent(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	// One save for both lanes: the second of two saves would replace the
	// first, and the inventory control below would go with it.
	everydayPolicyOnWith(t, func(p *MUDcastPolicy) { p.Inventory = true })
	hub := newMockMUDcastHub(t, 0)
	s, _ := pairMUDcastLive(t, hub, 0, everydayTestSharing)
	if !s.manager.world.SetRoomFlagBit(1002, bits.TrailingZeros64(game.RoomPrivate)) {
		t.Fatal("setup: room 1002 could not be flagged private")
	}
	categories := []string{MUDcastEventCombat, MUDcastEventPrompt, MUDcastEventEquipment, MUDcastEventInventory, MUDcastEventSocials, MUDcastEventScore, MUDcastEventSaySelf}
	for _, category := range everydayEventCategories {
		categories = append(categories, category)
	}
	bread := game.NewObjectInstance(&parser.Obj{VNum: 3001, Keywords: "bread", ShortDesc: "a loaf of bread"}, -1)
	offer := func(tag string) {
		t.Helper()
		for _, category := range categories {
			s.captureMUDcastEvent(s.player, category, tag+" "+category)
		}
		s.captureMUDcastEvent(s.player, MUDcastEventScoreFull, tag+" "+MUDcastEventScoreFull)
		// The stat surfaces hand the capture lane their own text.
		s.captureMUDcastStatsPrompt(s.player, true)
		s.captureMUDcastStatsEquipment(s.player)
		s.captureMUDcastStatsInventory(s.player)
		// The everyday sources: the game's observer, and the shop command's.
		// The speech and combat sources, as the game's observer calls them.
		o := gmcpObserver{m: s.manager}
		o.ItemConsumed(s.player, game.ConsumeEat, bread)
		o.MoveBlocked(s.player, "n", game.MoveBlockedNoWay)
		o.ItemAutoLooted(s.player, bread)
		o.DoorMet(s.player, s.player.GetRoom(), "e", game.DoorStateClosed)
		s.captureMUDcastPurchase(s.player, 1, bread)
		// The speech source, as the game's observer calls it.
		o.AuthoredLine(s.player, "say", "You say '"+tag+" spoken'\r\n")
		o.AuthoredLine(s.player, "social", "You grin at "+tag+".\r\n")
		o.CombatLine(s.player, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneOutgoing, Text: "You hit the " + tag + " target.\r\n"})
		o.CombatLine(s.player, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneIncoming, Text: "The " + tag + " target hits you.\r\n"})
		o.CombatLine(s.player, game.CombatNarration{Kind: game.CombatNarrationCondition, Tone: combat.CombatToneWounded, Text: "Your " + tag + " wounds bleed.\r\n"})
		o.CombatLine(s.player, game.CombatNarration{Kind: game.CombatNarrationDeath, Text: "The " + tag + " target is dead!  R.I.P.\r\n"})
	}
	everydayText := []string{"You eat a loaf of bread.", "north: Alas, you cannot go that way...", "You get a loaf of bread.", "east: the door seems to be closed.", "You now have a loaf of bread."}

	frames := mudcastFramesBeforeFence(t, s, hub, func() {
		offer("PUBLIC")
		// Force the early delivery that used to fall outside the window.
		waitUntilMUDcast(t, "first public output before fence", func() bool {
			return framesContain(hub.framesSnapshot(), "PUBLIC combat")
		})
	})
	for _, marker := range categories {
		if !framesContain(frames, "PUBLIC "+marker) {
			t.Errorf("control: %s did not reach the stream from a public room: %q", marker, framesText(frames))
		}
	}
	for _, marker := range append([]string{"PUBLIC spoken", "grin at PUBLIC", "You are using:", "You are carrying:", "V >", "PUBLIC target", "PUBLIC wounds bleed"}, everydayText...) {
		if !framesContain(frames, marker) {
			t.Errorf("control: %q did not reach the stream from a public room: %q", marker, framesText(frames))
		}
	}

	frames = mudcastFramesBeforeFence(t, s, hub, func() {
		s.player.SetRoom(1002)
		offer("PRIVATE")
	})
	assertFramesWithheld(t, frames, append([]string{"PRIVATE", "You are using:", "You are carrying:", "V >"}, everydayText...)...)

	frames = mudcastFramesBeforeFence(t, s, hub, func() {
		s.player.SetRoom(1001)
		offer("AGAIN")
	})
	for _, marker := range append([]string{"AGAIN combat", "AGAIN prompt", "AGAIN equipment", "AGAIN inventory", "AGAIN socials", "AGAIN score", "AGAIN say_self", "AGAIN spoken", "grin at AGAIN", "AGAIN target", "AGAIN wounds bleed", "You are using:", "You are carrying:"}, everydayText...) {
		if !framesContain(frames, marker) {
			t.Errorf("after leaving: %q did not reach the stream: %q", marker, framesText(frames))
		}
	}
}

// The speech source stops in a private room before the policy gate, as it
// does under a mask: the broadcaster is shown the line the game sends, and
// nothing is offered to the stream.
func TestMUDcastSpeechSourceStopsInPrivateRoom(t *testing.T) {
	m := makeTestManager(t)
	s := liveSpeechSession(t, m, "Walker")              // room 1001
	other := makeTestSession(t, m, "Other", 1002, true) // room 1002
	registerInWorld(t, other)
	other.player.SetPosition(combat.PosStanding)
	other.player.SetStat("INT", 11)
	other.player.SetStat("WIS", 11)
	other.player.CopyBaseAttributes()
	other.mudcast.active.Store(true)

	type offered struct {
		player   *game.Player
		category string
	}
	var got []offered
	prev := mudcastSpeechGate
	mudcastSpeechGate = func(_ *Session, player *game.Player, category, _ string) {
		got = append(got, offered{player, category})
	}
	t.Cleanup(func() { mudcastSpeechGate = prev })
	take := func() []offered {
		t.Helper()
		out := got
		got = nil
		return out
	}

	// Control: a say and a social in the open are offered, each once.
	if err := cmdSayText(s, "in the open"); err != nil {
		t.Fatal(err)
	}
	game.DoAction(m.world, s.player, "grin", "")
	if got := take(); len(got) != 2 || got[0].category != mudcastCategorySaySelf || got[1].category != mudcastCategorySocials {
		t.Fatalf("in the open: offered %+v, want one say and one social", got)
	}

	drainQueued(t, s)
	// The room goes private. The player is shown exactly what the game
	// sends, and nothing is offered.
	if !m.world.SetRoomFlagBit(1001, bits.TrailingZeros64(game.RoomPrivate)) {
		t.Fatal("setup: room 1001 could not be flagged private")
	}
	if err := cmdSayText(s, "zqsecret words"); err != nil {
		t.Fatal(err)
	}
	if shown := speechShown(t, s); shown != "You say 'zqsecret words'\r\n" {
		t.Fatalf("private say: player was sent %q, want C's line", shown)
	}
	game.DoAction(m.world, s.player, "grin", "")
	if shown := speechShown(t, s); shown != "You grin evilly.\r\n" {
		t.Fatalf("private social: player was sent %q, want C's line", shown)
	}
	s.captureMUDcastSpeech(s.player, mudcastCategorySaySelf, "You say 'offered directly'\r\n")
	s.captureMUDcastSpeech(s.player, mudcastCategorySocials, "You grin.\r\n")
	if got := take(); len(got) != 0 {
		t.Fatalf("private room: offered %+v, want nothing", got)
	}

	// Control: the next room is still public, and the same say there is
	// offered, so the flag was the only thing that stopped the lines above.
	if err := cmdSayText(other, "next door"); err != nil {
		t.Fatal(err)
	}
	if got := take(); len(got) != 1 || got[0].player != other.player || got[0].category != mudcastCategorySaySelf {
		t.Fatalf("next door: offered %+v, want Other's say once", got)
	}
}
