package session

import (
	"encoding/json"
	"math/bits"
	"strings"
	"testing"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// Typed inventory for a stream (mudcast_inventory.go). Everything here is
// invented: no player, transcript or world file supplied a name. Each name
// the stream must not carry begins with "MARKER-", so one scan of a frame
// finds any that leaked, and each hazard is made by the game's own code for
// it (the mold skill, the name an item takes from its wearer, a mail
// object) and is first shown to be on the player's own screen or in the
// carried data: a test that passed because the fixture never held the
// hazard cannot pass here.

// inventoryTestSharing is the pair request of a client that knows the
// inventory category and asks for everything. policyTestSharing
// (mudcast_policy_test.go) is the request of a client that predates it, and
// is what a 1.6.0 Mudlet package sends.
const inventoryTestSharing = `{"sharing":{"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false,"inventory":true}}`

// Extra-flag bits of word zero, by the names the game layer uses
// (pkg/game/item_views.go and item_helpers.go).
const (
	inventoryFixtureGlow      = 1 << 0
	inventoryFixtureInvisible = 1 << 5
	inventoryFixtureTakeName  = 1 << 17
)

// inventoryFixtureMarkers must never be on the stream. Some are on the
// player's own inventory too and the rest only in the carried data; both
// are shown to be there (assertInventoryFixtureReachesPlayer).
var inventoryFixtureMarkers = []string{
	"MARKER-MOLD",   // the mold skill wrote the player's words into the name
	"MARKER-WEARER", // the player a worn item had taken the name of
	"gold", "coins", // a money pile: wealth is score_full's category
	"MARKER-MAIL",        // the text of a mail
	"a piece of mail",    // the mail itself, so the stream does not say it is carried
	"MARKER-NOTE",        // the text written on a note
	"MARKER-INNER",       // what a carried container holds
	"MARKER-HIDDEN",      // an item the player cannot see
	"glows white",        // the game's flag annotations
	"Encumbrance", " pt", // the game's weights
	"food", "bread loaf", // keywords
}

// carryInventoryFixture fills p's inventory, in this carrying order, with
// one item of every kind of name an inventory can hold.
func carryInventoryFixture(t *testing.T, w *game.World, p *game.Player) {
	t.Helper()
	p.Inventory.SetCapacity(18, 0, 18, 10)
	world := func(vnum int, short, keywords string, extra int) *game.ObjectInstance {
		return game.NewObjectInstance(&parser.Obj{VNum: vnum, Keywords: keywords, ShortDesc: short, Weight: 1, ExtraFlags: [4]int{extra}}, -1)
	}
	carry := func(item *game.ObjectInstance, what string) {
		t.Helper()
		if err := p.Inventory.AddItem(item); err != nil {
			t.Fatalf("carry %s: %v", what, err)
		}
	}

	carry(world(2101, "a loaf of bread", "bread loaf food", inventoryFixtureGlow), "bread")
	carry(world(2101, "a loaf of bread", "bread loaf food", inventoryFixtureGlow), "bread")
	carry(world(2102, "a red potion", "potion red", 0), "potion")

	// A molded item: the player's own words become its name
	// (pkg/game/skill_special.go, DoMold).
	clay := world(2103, "a lump of clay", "lump clay", 0)
	carry(clay, "clay")
	if res := game.DoMold(p, "clay", "dragon", "MARKER-MOLD a tiny dragon"); !res.Success {
		t.Fatalf("mold: %s", res.MessageToCh)
	}

	// An item that took its wearer's name when it was equipped
	// (pkg/game/item_equipment.go, NameEquippedObject) and has since left
	// that player's hands.
	sword := world(2104, "a longsword", "longsword", inventoryFixtureTakeName)
	game.NameEquippedObject(game.NewPlayer(2, "MARKER-WEARER", 1001), sword)
	carry(sword, "longsword")

	// A money pile in the shape createMoneyObject makes (pkg/game/death.go):
	// no prototype, and a name that says roughly how much there is.
	money := &game.ObjectInstance{VNum: -1, CustomData: map[string]any{"is_money": true, "money_amount": 4242}}
	money.Runtime.Name = "coins gold"
	money.Runtime.Keywords = "coins gold"
	money.Runtime.ShortDesc = "a big pile of gold coins"
	money.SetWeight(0)
	carry(money, "money")

	// A delivered mail (pkg/game/mail.go, CreateMailObject).
	carry(w.CreateMailObject(p, "MARKER-MAIL meet me at midnight"), "mail")

	// A container holding something, and a note with text on it.
	pack := world(2105, "a leather backpack", "backpack pack", 0)
	pack.Contains = []*game.ObjectInstance{world(2199, "MARKER-INNER a stolen ring", "ring", 0)}
	carry(pack, "backpack")
	note := world(2106, "a piece of parchment", "parchment paper note", 0)
	note.Runtime.NoteText = "MARKER-NOTE the combination is 1234"
	carry(note, "parchment")

	// An item the player cannot see: list_obj_to_char leaves it out
	// (src/act.informative.c:252), and so does the stream.
	carry(world(2107, "a MARKER-HIDDEN dagger", "dagger", inventoryFixtureInvisible), "dagger")
}

// inventoryFixtureStreamText is the fixture as the render helper lays it
// out: the player's own order, top to bottom (the carrying list is newest
// first and list_obj_to_char shows it back to front, so the bread picked up
// first is listed first), the prototype-named items counted, and one
// unnamed line for each item the stream does not name
// (mudcastInventoryProjection). C's Num column leads each line.
const inventoryFixtureStreamText = "You are carrying:\r\n" +
	"  2   a loaf of bread\r\n" +
	"  1   a red potion\r\n" +
	"  1   Something.\r\n" +
	"  1   Something.\r\n" +
	"  1   Something.\r\n" +
	"  1   Something.\r\n" +
	"  1   a leather backpack\r\n" +
	"  1   a piece of parchment\r\n"

// inventoryFixtureFrame is inventoryFixtureStreamText as the hub receives
// it: captureMUDcastEvent trims each line, so the Num column's leading pad
// never leaves, and paints each line in the policy lane's colour for
// carried items (mudcastEventText).
const inventoryFixtureFrame = "\x1b[32mYou are carrying:\x1b[0m\r\n" +
	"\x1b[32m2   a loaf of bread\x1b[0m\r\n" +
	"\x1b[32m1   a red potion\x1b[0m\r\n" +
	"\x1b[32m1   Something.\x1b[0m\r\n" +
	"\x1b[32m1   Something.\x1b[0m\r\n" +
	"\x1b[32m1   Something.\x1b[0m\r\n" +
	"\x1b[32m1   Something.\x1b[0m\r\n" +
	"\x1b[32m1   a leather backpack\x1b[0m\r\n" +
	"\x1b[32m1   a piece of parchment\x1b[0m\r\n"

// paintedInventoryText is a few lines as captureMUDcastEvent sends them:
// each trimmed, painted in the colour for carried items, closed, CRLF.
func paintedInventoryText(text string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\r\n"), "\r\n") {
		b.WriteString(screen.KGRN + strings.TrimSpace(line) + mudcastInkReset + "\r\n")
	}
	return b.String()
}

// assertInventoryFixtureReachesPlayer fails unless playerText, the player's
// own inventory, shows the hazards the stream must withhold and names the
// prototype-named items in the order the stream keeps, and unless the
// carried data holds the ones the game keeps from that screen. Without
// this, a withheld marker would prove nothing.
func assertInventoryFixtureReachesPlayer(t *testing.T, p *game.Player, playerText string) {
	t.Helper()
	for _, want := range []string{
		"You are carrying:", "Num  Item", "Encumbrance", "1 pt", "...it glows white",
		"a loaf of bread", "a red potion", "a piece of parchment", "a leather backpack",
		"MARKER-MOLD a tiny dragon", "MARKER-WEARER's longsword", "a big pile of gold coins", "a piece of mail",
	} {
		if !strings.Contains(playerText, want) {
			t.Errorf("fixture does not reach the player's inventory: %q is missing from\n%s", want, playerText)
		}
	}
	// Top to bottom on the player's list, as top to bottom on the stream's:
	// the carrying list is newest first and the game shows it back to front.
	last := -1
	for _, named := range []string{"a loaf of bread", "a red potion", "a big pile of gold coins", "a leather backpack", "a piece of parchment"} {
		at := strings.Index(playerText, named)
		if at < 0 || at < last {
			t.Errorf("fixture: %q is at %d on the player's list, after one at %d", named, at, last)
		}
		last = at
	}

	// The game keeps these from the inventory screen. They are in the
	// carried data all the same, which is what the stream reads.
	for _, absent := range []string{"MARKER-INNER", "MARKER-NOTE", "MARKER-MAIL", "MARKER-HIDDEN"} {
		if strings.Contains(playerText, absent) {
			t.Errorf("fixture: the player's inventory shows %q, which the game does not print there", absent)
		}
	}
	var data strings.Builder
	for _, item := range p.GetInventory() {
		data.WriteString(item.GetShortDesc())
		data.WriteString(item.Runtime.NoteText)
		data.WriteString(item.Runtime.MailText)
		for _, inner := range item.Contains {
			data.WriteString(inner.GetShortDesc())
		}
	}
	for _, held := range []string{"MARKER-INNER", "MARKER-NOTE", "MARKER-MAIL", "MARKER-HIDDEN"} {
		if !strings.Contains(data.String(), held) {
			t.Errorf("fixture: %q is in neither the player's inventory nor the carried data", held)
		}
	}
	// The hidden item is hidden from this player by the game's own rule.
	for _, item := range p.GetInventory() {
		if strings.Contains(item.GetShortDesc(), "MARKER-HIDDEN") && game.ChCanSeeObj(p, item) {
			t.Error("fixture: the player can see the item meant to be invisible")
		}
	}
}

// assertStreamCarriesNoFixtureMarker fails if any marker is on the stream.
func assertStreamCarriesNoFixtureMarker(t *testing.T, streamText, what string) {
	t.Helper()
	plain := mudcastSanitize(streamText)
	for _, marker := range inventoryFixtureMarkers {
		if strings.Contains(plain, marker) {
			t.Errorf("%s: the stream carries %q:\n%s", what, marker, plain)
		}
	}
}

// playerText drains what the session has queued for the player and returns
// its text.
func playerText(t *testing.T, s *Session) string {
	t.Helper()
	var b strings.Builder
	for {
		select {
		case raw := <-s.send:
			var msg struct {
				Type string          `json:"type"`
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(raw, &msg); err != nil {
				t.Fatalf("queued message: %v", err)
			}
			switch msg.Type {
			case MsgText:
				var td TextData
				if err := json.Unmarshal(msg.Data, &td); err != nil {
					t.Fatalf("text message: %v", err)
				}
				b.WriteString(td.Text)
			case MsgEvent:
				var ed EventData
				if err := json.Unmarshal(msg.Data, &ed); err != nil {
					t.Fatalf("event message: %v", err)
				}
				if ed.Type == "text" || ed.Type == "raw" {
					b.WriteString(ed.Text)
				}
			}
		default:
			return b.String()
		}
	}
}

// litInventoryRoom keeps the fixture's room lit whatever the game clock
// says, so what the player can see does not depend on when the test runs.
func litInventoryRoom(t *testing.T, s *Session) {
	t.Helper()
	room := s.manager.world.GetRoomInWorld(1001)
	if room == nil {
		t.Fatal("fixture room 1001 is missing")
	}
	room.Sector = game.SECT_INSIDE
}

// inventoryPolicyOn saves the first-run policy with the inventory category
// on. Call it while no stream is live: the policy cannot change under one.
func inventoryPolicyOn(t *testing.T) {
	t.Helper()
	pol := DefaultMUDcastPolicy()
	pol.Inventory = true
	if err := SaveMUDcastPolicy(pol); err != nil {
		t.Fatalf("save policy: %v", err)
	}
}

// stopMUDcastStream stops s's stream and waits until it no longer counts as
// live, so a policy may be saved or another stream paired.
func stopMUDcastStream(t *testing.T, s *Session, baseLive int) {
	t.Helper()
	s.handleMUDcastStop()
	waitUntilMUDcast(t, "stream stopped", func() bool {
		live, _ := MUDcastCounts()
		return live == baseLive
	})
}

// discardMUDcastFrames empties the hub's recorded frames.
func discardMUDcastFrames(hub *mockMUDcastHub) {
	for {
		select {
		case <-hub.frameCh:
		default:
			return
		}
	}
}

// pairMUDcastSession is pairMUDcastLive (mudcast_policy_test.go) for a
// session the test already has. It returns the JSON of the status that
// announced the stream live.
func pairMUDcastSession(t *testing.T, hub *mockMUDcastHub, s *Session, payload string) string {
	t.Helper()
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", payload)
	waitForGMCP(t, s, "MUDcast.PairCode")
	return waitForGMCP(t, s, "MUDcast.Status")
}

// TestMUDcastInventoryProjectionNamesOnlyThePrototype: an item is named by
// its prototype's short description, and only while nothing has rewritten
// the instance's name. The unnamed are carried but not named, the unseen
// are left out, and the list is the player's own order.
func TestMUDcastInventoryProjectionNamesOnlyThePrototype(t *testing.T) {
	s := newGMCPSession(t)
	// The player's own list arrives through World.MessageSink, which needs
	// the player in the world and the session under the player's name.
	registerInWorld(t, s)
	litInventoryRoom(t, s)
	p := s.player
	carryInventoryFixture(t, s.manager.world, p)

	if got := mudcastInventoryProjection(nil); got != nil {
		t.Errorf("nil player = %+v, want nil", got)
	}
	if got := mudcastInventoryProjection(game.NewPlayer(2, "Emptyhanded", 1001)); got != nil {
		t.Errorf("empty inventory = %+v, want nil", got)
	}

	// The player's own list, printed by the inventory command: it is where
	// the fixture has to reach.
	if err := ExecuteCommand(s, "inventory", nil); err != nil {
		t.Fatal(err)
	}
	assertInventoryFixtureReachesPlayer(t, p, playerText(t, s))

	entries := mudcastInventoryProjection(p)
	want := []mudcastInventoryEntry{
		{Name: "a loaf of bread", Count: 2},
		{Name: "a red potion", Count: 1},
		{Name: mudcastInventoryUnnamed, Count: 1}, // the molded clay
		{Name: mudcastInventoryUnnamed, Count: 1}, // the longsword that names its wearer
		{Name: mudcastInventoryUnnamed, Count: 1}, // the money
		{Name: mudcastInventoryUnnamed, Count: 1}, // the mail
		{Name: "a leather backpack", Count: 1},
		{Name: "a piece of parchment", Count: 1},
	}
	if len(entries) != len(want) {
		t.Fatalf("projection = %+v, want %+v", entries, want)
	}
	for i := range want {
		if entries[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, entries[i], want[i])
		}
	}
	if got := mudcastInventoryText(entries); got != inventoryFixtureStreamText {
		t.Errorf("stream text = %q, want %q", got, inventoryFixtureStreamText)
	}
	assertStreamCarriesNoFixtureMarker(t, inventoryFixtureStreamText, "projection")
}

// TestMUDcastInventoryNameRejects: one item per way a name can be anything
// but world text, each made the way the game makes it.
func TestMUDcastInventoryNameRejects(t *testing.T) {
	w := makeTestManager(t).world
	proto := func(short string) *parser.Obj { return &parser.Obj{VNum: 1, ShortDesc: short} }
	byProto := func(short string) *game.ObjectInstance { return game.NewObjectInstance(proto(short), -1) }

	// The real mold skill on a carried lump of clay.
	molder := game.NewPlayer(1, "Molder", 1001)
	clay := byProto("a lump of clay")
	clay.Prototype.Keywords = "lump clay"
	if err := molder.Inventory.AddItem(clay); err != nil {
		t.Fatal(err)
	}
	if res := game.DoMold(molder, "clay", "dragon", "MARKER-MOLD dragon"); !res.Success {
		t.Fatalf("mold: %s", res.MessageToCh)
	}
	// The real name-taker, for another player's worn item.
	worn := byProto("a longsword")
	worn.Prototype.ExtraFlags[0] = inventoryFixtureTakeName
	game.NameEquippedObject(game.NewPlayer(2, "MARKER-WEARER", 1001), worn)
	// The builder's string command on a live instance.
	retitled := byProto("a longsword")
	retitled.SetLiveShortDesc("MARKER-STAFF sword")
	// A script's table_to_obj (pkg/game/world_bridge.go) writes this field.
	scripted := byProto("a longsword")
	scripted.Runtime.ShortDescOverride = "MARKER-SCRIPT sword"
	// Synthetic objects, as pkg/game/death.go and mail.go make them.
	mail := w.CreateMailObject(game.NewPlayer(3, "Reader", 1001), "MARKER-MAIL text")
	money := &game.ObjectInstance{VNum: -1}
	money.Runtime.ShortDesc = "a big pile of gold coins"
	corpse := &game.ObjectInstance{VNum: -1}
	corpse.Runtime.ShortDesc = "the corpse of MARKER-PLAYER"

	rewritten := map[string]*game.ObjectInstance{
		"molded": clay, "worn": worn, "retitled": retitled, "scripted": scripted, "mail": mail, "money": money, "corpse": corpse,
	}
	for name, tc := range map[string]struct {
		item *game.ObjectInstance
		want string
		ok   bool
	}{
		"nil":                  {nil, "", false},
		"no prototype":         {&game.ObjectInstance{}, "", false},
		"unnamed prototype":    {byProto(""), "", false},
		"blank prototype":      {byProto(" \t "), "", false},
		"prototype name":       {byProto("a loaf of bread"), "a loaf of bread", true},
		"padded prototype":     {byProto("  a loaf of bread "), "a loaf of bread", true},
		"tab in the name":      {byProto("a\tbread"), "a\tbread", true},
		"molded":               {clay, "", false},
		"took a wearer's name": {worn, "", false},
		"staff string command": {retitled, "", false},
		"script name":          {scripted, "", false},
		"mail":                 {mail, "", false},
		"money":                {money, "", false},
		"corpse":               {corpse, "", false},
		"two lines":            {byProto("a bread\r\nMARKER second line"), "", false},
		"escape sequence":      {byProto("a bread\x1b[31m"), "", false},
		"NUL":                  {byProto("a bread\x00"), "", false},
		"DEL":                  {byProto("a bread\x7f"), "", false},
		"C1 byte":              {byProto("a bread\x9b"), "", false},
	} {
		got, ok := mudcastInventoryName(tc.item)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: mudcastInventoryName = %q, %v; want %q, %v", name, got, ok, tc.want, tc.ok)
		}
		if ok && mudcastMultiline(got) {
			t.Errorf("%s: an accepted name does not stay on one line: %q", name, got)
		}
	}
	// Each rewritten item has a name on the player's screen all the same:
	// that is why the rule is the prototype's name and not GetShortDesc's.
	for name, item := range rewritten {
		shown := item.GetShortDesc()
		if shown == "" || (item.Prototype != nil && shown == item.Prototype.ShortDesc) {
			t.Errorf("fixture %q does not rewrite the name: %q", name, shown)
		}
	}
}

// TestMUDcastInventoryNeedsBothOptIns: the category is off in the first-run
// policy and absent from an older client's request, and a stream carries it
// only when the operator's policy and the player's request both say so.
func TestMUDcastInventoryNeedsBothOptIns(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	baseLive, _ := MUDcastCounts()
	if DefaultMUDcastPolicy().Inventory {
		t.Fatal("the first-run policy has inventory on")
	}
	hub := newMockMUDcastHub(t, 0)

	// Policy off (the default), request on: narrowed away, and said so.
	s, status := pairMUDcastLive(t, hub, 0, inventoryTestSharing)
	if frozenSharing(s).Inventory || !strings.Contains(status, `"inventory":false`) {
		t.Fatalf("policy off granted inventory: scope %+v, status %s", frozenSharing(s), status)
	}
	carryInventoryFixture(t, s.manager.world, s.player)
	s.captureMUDcastStatsInventory(s.player)
	assertNoMUDcastOutput(t, hub, "policy off, request on")
	stopMUDcastStream(t, s, baseLive)

	// Policy on, request off: what a client that predates the category
	// sends (a 1.6.0 Mudlet package). Same answer.
	inventoryPolicyOn(t)
	s, status = pairMUDcastLive(t, hub, 0, policyTestSharing)
	if frozenSharing(s).Inventory || !strings.Contains(status, `"inventory":false`) {
		t.Fatalf("an old client was granted inventory: scope %+v, status %s", frozenSharing(s), status)
	}
	carryInventoryFixture(t, s.manager.world, s.player)
	s.captureMUDcastStatsInventory(s.player)
	assertNoMUDcastOutput(t, hub, "policy on, request off")
	stopMUDcastStream(t, s, baseLive)

	// Both on: granted, reported as granted, and streamed once.
	s, status = pairMUDcastLive(t, hub, 0, inventoryTestSharing)
	if !frozenSharing(s).Inventory || !strings.Contains(status, `"inventory":true`) {
		t.Fatalf("both opt-ins did not grant inventory: scope %+v, status %s", frozenSharing(s), status)
	}
	litInventoryRoom(t, s)
	carryInventoryFixture(t, s.manager.world, s.player)
	s.captureMUDcastStatsInventory(s.player)
	if got := waitMUDcastOutput(t, hub); got != inventoryFixtureFrame {
		t.Fatalf("stream inventory = %q, want %q", got, inventoryFixtureFrame)
	}
	assertStreamCarriesNoFixtureMarker(t, inventoryFixtureStreamText, "granted")
	assertNoMUDcastOutput(t, hub, "one capture is one frame")
}

// TestMUDcastInventoryStreamGates: with both opt-ins given, the stream's
// other gates still hold for the inventory: another body, a switched
// session, a private room, the map and blackout masks, and a panic each
// withhold it, and the same capture reaches the stream from the public room
// on either side of each.
func TestMUDcastInventoryStreamGates(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	inventoryPolicyOn(t)
	hub := newMockMUDcastHub(t, 0)
	s, _ := pairMUDcastLive(t, hub, 0, inventoryTestSharing)
	litInventoryRoom(t, s)
	carryInventoryFixture(t, s.manager.world, s.player)
	reaches := func(when string) {
		t.Helper()
		s.captureMUDcastStatsInventory(s.player)
		if got := waitMUDcastOutput(t, hub); got != inventoryFixtureFrame {
			t.Fatalf("control: the inventory did not reach the stream %s: %q", when, got)
		}
	}

	// Control: granted, own body, public room, no mask.
	reaches("to start")

	// Another body: a foreign player's inventory is never this stream's,
	// however it was filled, and neither is nobody's.
	foreign := game.NewPlayer(2, "Foreign", 1001)
	foreign.Inventory.SetCapacity(18, 0, 18, 10)
	carryInventoryFixture(t, s.manager.world, foreign)
	s.captureMUDcastStatsInventory(foreign)
	s.captureMUDcastStatsInventory(nil)
	assertNoMUDcastOutput(t, hub, "foreign body")

	// Switched into a mobile: the session's own character is not what it plays.
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = true, s.player
	s.manager.mu.Unlock()
	s.captureMUDcastStatsInventory(s.player)
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = false, nil
	s.manager.mu.Unlock()
	assertNoMUDcastOutput(t, hub, "switched session")
	reaches("after switching back")

	// A private room: withheld there, and only there.
	if !s.manager.world.SetRoomFlagBit(1002, bits.TrailingZeros64(game.RoomPrivate)) {
		t.Fatal("setup: room 1002 could not be flagged private")
	}
	frames := mudcastFramesBeforeFence(t, s, hub, func() {
		s.player.SetRoom(1002)
		s.captureMUDcastStatsInventory(s.player)
	})
	assertFramesWithheld(t, frames, "You are carrying:", "Something.", "parchment")
	s.player.SetRoom(1001)
	reaches("after leaving the private room")

	// The masks. Under map the hub's ack clears the local suppress gate;
	// under blackout it stays engaged, which is the point of blackout.
	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	waitUntilMUDcast(t, "map mask confirmed", func() bool { return s.mudcastMask() == mudcast.MaskMap && !s.mudcast.suppress.Load() })
	s.captureMUDcastStatsInventory(s.player)
	assertNoMUDcastOutput(t, hub, "under the map mask")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"blackout"}`)
	waitUntilMUDcast(t, "blackout confirmed", func() bool { return s.mudcastMask() == mudcast.MaskBlackout })
	s.captureMUDcastStatsInventory(s.player)
	assertNoMUDcastOutput(t, hub, "under blackout")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	waitUntilMUDcast(t, "no mask confirmed", func() bool { return s.mudcastMask() == mudcast.MaskNone && !s.mudcast.suppress.Load() })
	reaches("after the masks")

	// Panic: a local blackout at once. Nothing more is published, whatever
	// the scope says.
	s.HandleGMCP("MUDcast.Panic", `{}`)
	s.captureMUDcastStatsInventory(s.player)
	assertNoMUDcastOutput(t, hub, "after panic")
}

// TestMUDcastInventoryCommandStreamsAndLeavesPlayerBytesAlone: the
// inventory command, on the path a player types, is what feeds the lane,
// and it prints the player the same bytes with a stream live as without.
func TestMUDcastInventoryCommandStreamsAndLeavesPlayerBytesAlone(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	inventoryPolicyOn(t)
	hub := newMockMUDcastHub(t, 0)
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	registerInWorld(t, s)
	litInventoryRoom(t, s)
	carryInventoryFixture(t, s.manager.world, s.player)

	if err := ExecuteCommand(s, "inventory", nil); err != nil {
		t.Fatal(err)
	}
	before := playerText(t, s)
	if before == "" {
		t.Fatal("the inventory command printed the player nothing")
	}
	assertInventoryFixtureReachesPlayer(t, s.player, before)

	if status := pairMUDcastSession(t, hub, s, inventoryTestSharing); !strings.Contains(status, `"inventory":true`) {
		t.Fatalf("stream not granted inventory: %s", status)
	}
	discardMUDcastFrames(hub)
	if err := ExecuteCommand(s, "inventory", nil); err != nil {
		t.Fatal(err)
	}
	if after := playerText(t, s); after != before {
		t.Fatalf("the player's inventory bytes changed under a live stream\n--- with stream ---\n%s\n--- without ---\n%s", after, before)
	}
	got := waitMUDcastOutput(t, hub)
	if got != inventoryFixtureFrame {
		t.Fatalf("stream inventory = %q, want %q", got, inventoryFixtureFrame)
	}
	assertStreamCarriesNoFixtureMarker(t, got, "from the command")
	for _, stream := range []string{"You are carrying:\r\n   1", "   2   a loaf of bread\r\n"} {
		if strings.Contains(before, stream) {
			t.Errorf("the player was sent the stream's text %q", stream)
		}
	}
	assertNoMUDcastOutput(t, hub, "one command is one frame")
}

// TestMUDcastInventoryReadOnlyWhenGranted: with the category off, the
// default, the inventory is not so much as read. The projection is
// consulted only for the session's own, non-switched character, and only
// on a stream that was granted the category.
func TestMUDcastInventoryReadOnlyWhenGranted(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	hub := newMockMUDcastHub(t, 0)
	s, _ := pairMUDcastLive(t, hub, 0, policyTestSharing)
	litInventoryRoom(t, s)
	carryInventoryFixture(t, s.manager.world, s.player)

	var asked []*game.Player
	prev := mudcastInventoryProjectionOf
	mudcastInventoryProjectionOf = func(p *game.Player) []mudcastInventoryEntry {
		asked = append(asked, p)
		return nil
	}
	t.Cleanup(func() { mudcastInventoryProjectionOf = prev })

	// Not granted: not read, not streamed, by the capture or the command.
	if err := ExecuteCommand(s, "inventory", nil); err != nil {
		t.Fatal(err)
	}
	playerText(t, s)
	s.captureMUDcastStatsInventory(s.player)
	s.captureMUDcastStatsInventory(nil)
	if len(asked) != 0 {
		t.Fatalf("not granted, the projection was consulted %d time(s)", len(asked))
	}
	assertNoMUDcastOutput(t, hub, "not granted")

	// Granted on this stream, but for another body: still not read.
	s.mudcast.mu.Lock()
	s.mudcast.sharing.Inventory = true
	s.mudcast.mu.Unlock()
	s.captureMUDcastStatsInventory(game.NewPlayer(2, "Foreign", 1001))
	s.captureMUDcastStatsInventory(nil)
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = true, s.player
	s.manager.mu.Unlock()
	s.captureMUDcastStatsInventory(s.player)
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = false, nil
	s.manager.mu.Unlock()
	if len(asked) != 0 {
		t.Fatalf("for a body that is not the stream's own, the projection was consulted %d time(s)", len(asked))
	}
	assertNoMUDcastOutput(t, hub, "not the stream's own body")

	// Granted, own body: read once, for that character, and streamed.
	s.captureMUDcastStatsInventory(s.player)
	if len(asked) != 1 || asked[0] != s.player {
		t.Fatalf("granted: the projection was consulted for %+v, want once for the stream's own character", asked)
	}
	if got, want := waitMUDcastOutput(t, hub), paintedInventoryText("You are carrying:\r\nNothing.\r\n"); got != want {
		t.Fatalf("stream inventory = %q, want %q", got, want)
	}
}
