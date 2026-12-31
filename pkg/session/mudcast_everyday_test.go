package session

import (
	"encoding/json"
	"math/bits"
	"sort"
	"strings"
	"testing"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// Typed everyday events for a stream (mudcast_everyday.go). Everything here
// is invented: no player, transcript or world file supplied a name. A name
// the stream must not carry begins with "MARKER-", so one scan of a frame
// finds any that leaked. Every hazard is made by the game's own code for it
// and is first shown to be on the player's own screen: a test that passed
// because the fixture never held the hazard cannot pass here.

// everydayTestSharing is the pair request of a client that knows every
// category and asks for everything. inventoryTestSharing
// (mudcast_inventory_test.go) is what a client that predates the everyday
// categories sends, and policyTestSharing what a 1.6.0 package sends.
const everydayTestSharing = `{"sharing":{"combat":true,"prompt":true,"equipment":true,"socials":true,"score":"standard","say":"mine","channels":false,"inventory":true,"consume":true,"movement":true,"trade":true,"autoloot":true}}`

// everydayMarkers must never be on the stream. Most reach the player's own
// screen; each test's reach checks show which.
var everydayMarkers = []string{
	// A door's name, as the player's own line prints it, and a concealed
	// exit's name, which the player is never told.
	"MARKERDOOR", "MARKER-SECRET",
	// A name a player wrote into an item.
	"MARKER-MOLD",
	// Who died (the corpse's name), another player, and whom a charmed
	// character follows.
	"MARKER-PLAYER", "MARKER-OTHER", "MARKER-MASTER",
	// An invisible item: not the player's to see, so not the stream's to name.
	"MARKER-HIDDEN",
	// The liquid.
	"beer",
	// What the mouthful did.
	"tasted rather strange", "You are full", "You feel drunk",
	// Wealth: prices, purse, loot.
	"There were", "coins", "thanks", "poor", "afford",
	// What else the shop list knows, and the list's own columns.
	"Unlimited", "partially used", " of water", "Cost", "Available",
	// The shopkeeper's speech, whatever it says.
	"tells you", "merchant",
	// Door keywords, either way round.
	"hatch", "gate",
	// Withheld reasons, and their text.
	"master", "enough room", "weep", "mount",
	// What the player typed, which the game may echo to them.
	"MARKER-TYPED", "marker-typed",
}

// everydayEventCategories: the policy field, and the event category it grants.
var everydayEventCategories = map[string]string{
	"consume":  MUDcastEventConsume,
	"movement": MUDcastEventMovement,
	"trade":    MUDcastEventTrade,
	"autoloot": MUDcastEventAutoloot,
}

func everydayEventCategoriesByName() map[string]string {
	return everydayEventCategories
}

func everydayPolicyFields(p MUDcastPolicy) map[string]bool {
	return map[string]bool{"consume": p.Consume, "movement": p.Movement, "trade": p.Trade, "autoloot": p.Autoloot}
}

func everydaySharingFields(sh MUDcastSharing) map[string]bool {
	return map[string]bool{"consume": sh.Consume, "movement": sh.Movement, "trade": sh.Trade, "autoloot": sh.Autoloot}
}

func setEverydayPolicyFields(p *MUDcastPolicy, on bool) {
	for name := range everydayEventCategories {
		setEverydayPolicyField(p, name, on)
	}
}

func setEverydayPolicyField(p *MUDcastPolicy, name string, on bool) {
	switch name {
	case "consume":
		p.Consume = on
	case "movement":
		p.Movement = on
	case "trade":
		p.Trade = on
	case "autoloot":
		p.Autoloot = on
	}
}

func setEverydaySharingField(sh *MUDcastSharing, name string, on bool) {
	switch name {
	case "consume":
		sh.Consume = on
	case "movement":
		sh.Movement = on
	case "trade":
		sh.Trade = on
	case "autoloot":
		sh.Autoloot = on
	}
}

// everydaySharingFieldsOn names the first everyday field that is on.
func everydaySharingFieldsOn(sh *MUDcastSharing) (string, bool) {
	for _, name := range sortedEverydayNames() {
		if everydaySharingFields(*sh)[name] {
			return name, true
		}
	}
	return "", false
}

// everydaySharingFieldsOff lists the everyday fields that are off.
func everydaySharingFieldsOff(sh *MUDcastSharing) string {
	var off []string
	for _, name := range sortedEverydayNames() {
		if !everydaySharingFields(*sh)[name] {
			off = append(off, name)
		}
	}
	return strings.Join(off, ",")
}

func sortedEverydayNames() []string {
	names := make([]string, 0, len(everydayEventCategories))
	for name := range everydayEventCategories {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// everydayPolicyOn saves the first-run policy with every everyday category
// on. Call it while no stream is live. A policy save replaces the whole
// policy, so a test that also needs another lane's category saves both in
// one go (everydayPolicyOnWith) rather than calling this after that lane's
// helper.
func everydayPolicyOn(t *testing.T) {
	t.Helper()
	everydayPolicyOnWith(t, func(*MUDcastPolicy) {})
}

// everydayPolicyOnWith is everydayPolicyOn after apply has set the other
// lanes' categories on the policy it saves.
func everydayPolicyOnWith(t *testing.T, apply func(p *MUDcastPolicy)) {
	t.Helper()
	pol := DefaultMUDcastPolicy()
	setEverydayPolicyFields(&pol, true)
	apply(&pol)
	if err := SaveMUDcastPolicy(pol); err != nil {
		t.Fatalf("save policy: %v", err)
	}
}

// newEverydaySession is the fixture: a crossing with every kind of exit, a
// shop, and the prototypes the lanes act on. The session plays its own
// character in room 1001, hungry and thirsty enough to eat and drink.
func newEverydaySession(t *testing.T) (*Session, *game.MobInstance) {
	t.Helper()
	w, err := game.NewWorld(&parser.World{
		Zones: []parser.Zone{{Number: 1, Name: "Proving Grounds", TopRoom: 1099}},
		Rooms: []parser.Room{
			{VNum: 1001, Name: "Crossing", Zone: 1, Sector: game.SECT_INSIDE, Exits: map[string]parser.Exit{
				"north": {Direction: "north", ToRoom: 1002},
				"east":  {Direction: "east", ToRoom: 1002, Keywords: "MARKERDOOR gate", ExitInfo: parser.ExitIsDoor | parser.ExitClosed},
				"south": {Direction: "south", ToRoom: 1002, ExitInfo: parser.ExitIsDoor | parser.ExitClosed},
				"west":  {Direction: "west", ToRoom: 1002, Keywords: "secret MARKER-SECRET hatch", ExitInfo: parser.ExitIsDoor | parser.ExitClosed},
				"up":    {Direction: "up", ToRoom: 1003},
			}},
			{VNum: 1002, Name: "Beyond", Zone: 1, Sector: game.SECT_INSIDE},
			{VNum: 1003, Name: "Far Water", Zone: 1, Sector: game.SECT_WATER_NOSWIM},
		},
		Mobs: []parser.Mob{
			{
				VNum: 5001, Keywords: "keeper merchant", ShortDesc: "a merchant",
				Level: 10, Gold: 1000, Int: 11, Wis: 11,
			},
			// Killed, it leaves "the corpse of MARKER-PLAYER".
			{VNum: 5002, Keywords: "victim", ShortDesc: "MARKER-PLAYER", Level: 5},
		},
		Objs: []parser.Obj{
			{VNum: 3001, Keywords: "bread loaf", ShortDesc: "a loaf of bread", TypeFlag: game.ITEM_FOOD, Values: [4]int{3, 0, 0, 0}, WearFlags: [4]int{1}, Weight: 1},
			{VNum: 3002, Keywords: "berry tainted", ShortDesc: "a tainted berry", TypeFlag: game.ITEM_FOOD, Values: [4]int{1, 0, 0, 1}, WearFlags: [4]int{1}, Weight: 1},
			{VNum: 3003, Keywords: "pitcher small", ShortDesc: "a small pitcher", TypeFlag: game.ITEM_DRINKCON, Values: [4]int{10, 5, game.LiqBeer, 0}, WearFlags: [4]int{1}, Weight: 1},
			{VNum: 3004, Keywords: "manual field", ShortDesc: "a field manual", WearFlags: [4]int{1}, Weight: 1},
			{VNum: 3005, Keywords: "longsword", ShortDesc: "a longsword", TypeFlag: game.ITEM_WEAPON, WearFlags: [4]int{1}, Weight: 1},
			// Shop stock.
			{VNum: 6001, Keywords: "apple red", ShortDesc: "a red apple", TypeFlag: game.ITEM_FOOD, Cost: 10, Weight: 1, WearFlags: [4]int{1}, Values: [4]int{3, 0, 0, 0}},
			{VNum: 6003, Keywords: "manual", ShortDesc: "a field manual", Cost: 15, Weight: 1, WearFlags: [4]int{1}},
			{VNum: 6004, Keywords: "flask", ShortDesc: "a flask", TypeFlag: game.ITEM_DRINKCON, Cost: 12, Weight: 1, WearFlags: [4]int{1}, Values: [4]int{5, 3, game.LiqWater, 0}},
			{VNum: 6005, Keywords: "wand wooden", ShortDesc: "a wooden wand", TypeFlag: game.ITEM_WAND, Cost: 50, Weight: 1, WearFlags: [4]int{1}, Values: [4]int{1, 5, 2, 0}},
			// Invisible by prototype (ITEM_INVISIBLE, extra flag bit 5): the
			// player cannot see them to act on them, so the stream must never
			// name them either.
			{VNum: 3006, Keywords: "MARKER-HIDDEN bread", ShortDesc: "a MARKER-HIDDEN bread", TypeFlag: game.ITEM_FOOD, Values: [4]int{3, 0, 0, 0}, WearFlags: [4]int{1}, Weight: 1, ExtraFlags: [4]int{1 << 5}},
			{VNum: 6006, Keywords: "MARKER-HIDDEN veil", ShortDesc: "a MARKER-HIDDEN veil", Cost: 20, Weight: 1, WearFlags: [4]int{1}, ExtraFlags: [4]int{1 << 5}},
		},
		Shops: []parser.ShopProto{{
			VNum: 77, KeeperVNum: 5001, Rooms: []int{1001}, Products: []int{6001},
			BuyTypes: []int{int(game.ItemOther)}, BuyProfit: 1, SellProfit: 1,
			OpenHour1: 0, CloseHour1: 28, OpenHour2: 0, CloseHour2: 28,
			Messages: [7]string{"%s No such item.", "%s You don't have that.", "%s I don't buy that.", "%s I can't afford that!", "%s You're too poor!", "%s That'll be %d coins, thanks.", "%s I'll give you %d coins for that."},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)
	m := newTestManager(t, w, nil)
	s := makeTestSession(t, m, "Walker", 1001, true)
	setShopOutputTestAttributes(s.player)
	s.player.Inventory.MaxWeight = 100
	s.player.SetMove(100)
	s.player.SetCondition(game.CondFull, 5)
	s.player.SetCondition(game.CondThirst, 5)
	registerInWorld(t, s)
	keeper, err := w.SpawnMob(5001, 1001)
	if err != nil {
		t.Fatalf("spawn shopkeeper: %v", err)
	}
	keeper.SetGold(1000)
	return s, keeper
}

// stockEverydayShop fills the keeper's stock, in this adding order: each new
// one goes to the front, and the shop's own sort then lists them back to
// front, so the list reads apple, the renamed wand, the flask, the manual.
// It returns the renamed wand.
func stockEverydayShop(t *testing.T, s *Session, keeper *game.MobInstance) *game.ObjectInstance {
	t.Helper()
	// The stock sort discards a non-produced item on one roll in six
	// (sort_shop's slide_obj); a fixed roller keeps every item in the list.
	oldRoller := combat.GetRoller()
	combat.SetRoller(shopStockRoller{})
	t.Cleanup(func() { combat.SetRoller(oldRoller) })
	addShopKeeperStock(t, s.manager.world, keeper, 6003)
	addShopKeeperStock(t, s.manager.world, keeper, 6004)
	renamed := addShopKeeperStock(t, s.manager.world, keeper, 6005)
	// The staff string command, or a script, writes this field
	// (pkg/game/live_strings.go, world_bridge.go).
	renamed.SetLiveShortDesc("MARKER-MOLD tiny dragon")
	addShopKeeperStock(t, s.manager.world, keeper, 6001)
	return renamed
}

func carryEveryday(t *testing.T, s *Session, vnum int) *game.ObjectInstance {
	t.Helper()
	item, err := s.manager.world.SpawnObject(vnum, -1)
	if err != nil {
		t.Fatalf("spawn %d: %v", vnum, err)
	}
	// The world's own move, so the item is carried the way play carries
	// it, with its location set.
	if err := s.manager.world.MoveObjectToPlayerInventory(item, s.player); err != nil {
		t.Fatalf("carry %d: %v", vnum, err)
	}
	return item
}

// victimEveryday puts a mobile named MARKER-PLAYER in the player's room,
// carrying a longsword and five coins, and returns it. Killed, it leaves
// "the corpse of MARKER-PLAYER": a corpse's name is who died.
func victimEveryday(t *testing.T, s *Session) *game.MobInstance {
	t.Helper()
	w := s.manager.world
	victim, err := w.SpawnMob(5002, 1001)
	if err != nil {
		t.Fatalf("spawn victim: %v", err)
	}
	sword, err := w.SpawnObject(3005, -1)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.MoveObjectToMobInventoryFront(sword, victim); err != nil {
		t.Fatal(err)
	}
	victim.SetGold(5)
	return victim
}

// killEveryday is a lethal blow delivered outside combat: the mob is at
// negative hit points when the death handler runs, so the death guard lets
// it die. What the player is sent is returned.
func killEveryday(t *testing.T, s *Session, victim *game.MobInstance) string {
	t.Helper()
	victim.CurrentHP = -1
	s.manager.world.HandleDeath(victim, s.player, -1)
	return playerText(t, s)
}

// run executes a game command as the player typed it and returns what the
// player was sent.
func run(t *testing.T, s *Session, cmd string, args ...string) string {
	t.Helper()
	if err := ExecuteCommand(s, cmd, args); err != nil {
		t.Fatalf("%s %v: %v", cmd, args, err)
	}
	return playerText(t, s)
}

// streamLine is one stream line as captureMUDcastEvent sends an unpainted
// event: trimmed, CRLF-terminated.
func streamLine(line string) string { return line + "\r\n" }

func assertNoEverydayMarker(t *testing.T, streamText, what string) {
	t.Helper()
	plain := mudcastSanitize(streamText)
	for _, marker := range everydayMarkers {
		if strings.Contains(plain, marker) {
			t.Errorf("%s: the stream carries %q:\n%s", what, marker, plain)
		}
	}
}

// collectMUDcastOutput returns every output frame that reaches the hub until
// quiet has passed with none, so a step that streams nothing costs one quiet
// period and nothing is attributed to the step before it.
func collectMUDcastOutput(t *testing.T, hub *mockMUDcastHub, quiet time.Duration) string {
	t.Helper()
	var b strings.Builder
	for {
		select {
		case f := <-hub.frameCh:
			if f.Code != mudcast.CodeOutput {
				continue
			}
			var text string
			if err := json.Unmarshal(f.Data, &text); err != nil {
				t.Fatalf("decode output frame: %v", err)
			}
			b.WriteString(text)
		case <-time.After(quiet):
			return b.String()
		}
	}
}

// everydayCommand is one act of a script and what it sent the player.
type everydayCommand struct {
	name string
	act  func(t *testing.T, s *Session, keeper *game.MobInstance) string
}

// everydayRun plays a script and returns, per act, what the player was sent
// and, for a live stream, what it carried.
type everydayRun struct {
	player []string
	stream []string
}

func playEveryday(t *testing.T, s *Session, keeper *game.MobInstance, hub *mockMUDcastHub, script []everydayCommand) everydayRun {
	t.Helper()
	var r everydayRun
	for _, c := range script {
		r.player = append(r.player, c.act(t, s, keeper))
		if hub != nil {
			r.stream = append(r.stream, collectMUDcastOutput(t, hub, 150*time.Millisecond))
		} else {
			r.stream = append(r.stream, "")
		}
	}
	return r
}

// liveEveryday pairs s's stream with only the granted categories: nothing of
// the stream's other lanes (combat experience, the room view) mixes into
// what a step carried.
func liveEveryday(t *testing.T, s *Session, grant func(sh *MUDcastSharing)) *mockMUDcastHub {
	t.Helper()
	// The stream must not outlive the test: a live one freezes the policy
	// store for every test that follows (ErrMUDcastPolicyBusy).
	t.Cleanup(s.closeMUDcast)
	hub := newMockMUDcastHub(t, 0)
	if status := pairMUDcastSession(t, hub, s, `{}`); !strings.Contains(status, `"state":"live"`) {
		t.Fatalf("stream not live: %s", status)
	}
	s.mudcast.mu.Lock()
	s.mudcast.sharing = MUDcastSharing{}
	grant(&s.mudcast.sharing)
	s.mudcast.mu.Unlock()
	discardMUDcastFrames(hub)
	return hub
}

// assertEverydayScript ran the same script on a session without a stream
// and on one with: the player's bytes are identical act for act, and the
// stream carried exactly want, act for act.
func assertEverydayScript(t *testing.T, plain, live everydayRun, want []string, script []everydayCommand) {
	t.Helper()
	if len(plain.player) != len(script) || len(live.player) != len(script) || len(live.stream) != len(script) || len(want) != len(script) {
		t.Fatalf("lengths: plain %d live %d stream %d want %d script %d", len(plain.player), len(live.player), len(live.stream), len(want), len(script))
	}
	var all strings.Builder
	for i, c := range script {
		if plain.player[i] != live.player[i] {
			t.Errorf("%s: the player's bytes changed under a live stream\n--- with stream ---\n%s\n--- without ---\n%s", c.name, live.player[i], plain.player[i])
		}
		if live.stream[i] != want[i] {
			t.Errorf("%s: stream = %q, want %q", c.name, live.stream[i], want[i])
		}
		if plain.stream[i] != "" {
			t.Errorf("%s: the stream-less run recorded %q", c.name, plain.stream[i])
		}
		all.WriteString(live.stream[i])
	}
	assertNoEverydayMarker(t, all.String(), "the script")
}

// TestMUDcastEverydayNeedsBothOptIns: each category is off in the first-run
// policy and absent from an older client's request, and a stream carries it
// only when the operator's policy and the player's request both say so.
func TestMUDcastEverydayNeedsBothOptIns(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	baseLive, _ := MUDcastCounts()
	hub := newMockMUDcastHub(t, 0)
	item := game.NewObjectInstance(&parser.Obj{VNum: 3001, Keywords: "bread", ShortDesc: "a loaf of bread"}, -1)
	offers := []struct {
		category, want string
		offer          func(s *Session)
	}{
		{"consume", "You eat a loaf of bread.\r\n", func(s *Session) { s.captureMUDcastConsume(s.player, game.ConsumeEat, item) }},
		{"movement", "north: Alas, you cannot go that way...\r\n", func(s *Session) { s.captureMUDcastMoveBlocked(s.player, "n", game.MoveBlockedNoWay) }},
		{"trade", "You now have a loaf of bread.\r\n", func(s *Session) { s.captureMUDcastPurchase(s.player, 1, item) }},
		{"autoloot", "You get a loaf of bread.\r\n", func(s *Session) { s.captureMUDcastAutoLoot(s.player, item) }},
	}
	// Policy off (the default), request on: narrowed away, and said so.
	s, status := pairMUDcastLive(t, hub, 0, everydayTestSharing)
	for name := range everydayEventCategories {
		if on(name, s) || !strings.Contains(status, `"`+name+`":false`) {
			t.Fatalf("policy off granted %s: scope %+v, status %s", name, frozenSharing(s), status)
		}
	}
	for _, o := range offers {
		o.offer(s)
	}
	assertNoMUDcastOutput(t, hub, "policy off, request on")
	stopMUDcastStream(t, s, baseLive)

	// Policy on, request off: what a client that predates the categories
	// sends (a 1.6.0 package, and one that knows inventory only).
	everydayPolicyOn(t)
	for _, old := range []string{policyTestSharing, inventoryTestSharing} {
		s, status = pairMUDcastLive(t, hub, 0, old)
		for name := range everydayEventCategories {
			if on(name, s) || !strings.Contains(status, `"`+name+`":false`) {
				t.Fatalf("an old client (%s) was granted %s: scope %+v, status %s", old, name, frozenSharing(s), status)
			}
		}
		for _, o := range offers {
			o.offer(s)
		}
		assertNoMUDcastOutput(t, hub, "policy on, request off")
		stopMUDcastStream(t, s, baseLive)
	}

	// Both on: granted, reported as granted, and streamed once each.
	s, status = pairMUDcastLive(t, hub, 0, everydayTestSharing)
	for name := range everydayEventCategories {
		if !on(name, s) || !strings.Contains(status, `"`+name+`":true`) {
			t.Fatalf("both opt-ins did not grant %s: scope %+v, status %s", name, frozenSharing(s), status)
		}
	}
	for _, o := range offers {
		o.offer(s)
		if got := waitMUDcastOutput(t, hub); got != o.want {
			t.Errorf("%s: stream = %q, want %q", o.category, got, o.want)
		}
	}
	assertNoMUDcastOutput(t, hub, "one capture is one frame")
}

// on is whether s's frozen scope grants the everyday field name.
func on(name string, s *Session) bool {
	return everydaySharingFields(frozenSharing(s))[name]
}

// TestMUDcastEverydayConsumeStreamsTheActNotTheEffects: eat, taste, sip and
// drink stream what was consumed, by the item's world name, and nothing of
// what the mouthful was or did. A renamed item is unnamed; a refused bite is
// not streamed.
func TestMUDcastEverydayConsumeStreamsTheActNotTheEffects(t *testing.T) {
	setup := func(t *testing.T, s *Session) {
		// Carried oldest first, so the renamed loaf is the last bread left.
		cake := carryEveryday(t, s, 3001)
		cake.SetLiveShortDesc("MARKER-MOLD a tiny dragon")
		for _, vnum := range []int{3001, 3001, 3002, 3003, 3004} {
			carryEveryday(t, s, vnum)
		}
	}
	script := []everydayCommand{
		{"eat bread", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "eat", "bread") }},
		{"taste bread", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "taste", "bread") }},
		{"sip pitcher", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "sip", "pitcher") }},
		{"drink pitcher", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "drink", "pitcher") }},
		{"eat manual (not food)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "eat", "manual") }},
		{"eat berry (poisoned)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "eat", "berry") }},
		{"eat bread (the last whole loaf)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "eat", "bread") }},
		{"eat bread (renamed)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "eat", "bread") }},
		{"eat nothing", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "eat") }},
	}
	want := []string{
		streamLine("You eat a loaf of bread."),
		streamLine("You nibble a little bit of a loaf of bread."),
		streamLine("You sip from a small pitcher."),
		streamLine("You drink from a small pitcher."),
		"",
		streamLine("You eat a tainted berry."),
		streamLine("You eat a loaf of bread."),
		streamLine("You eat Something."),
		"",
	}
	// What each act sent the player: the stream's own line, and beside it
	// what the stream left out.
	reaches := []string{
		"You eat a loaf of bread.", "You nibble a little bit of a loaf of bread.",
		"It tastes like beer.", "You drink the beer.",
		"You can't eat THAT!", "Oops, that tasted rather strange!",
		"You eat a loaf of bread.", "You eat MARKER-MOLD a tiny dragon.", "Eat what?",
	}

	s, keeper := newEverydaySession(t)
	setup(t, s)
	plain := playEveryday(t, s, keeper, nil, script)

	s, keeper = newEverydaySession(t)
	setup(t, s)
	hub := liveEveryday(t, s, func(sh *MUDcastSharing) { sh.Consume = true })
	live := playEveryday(t, s, keeper, hub, script)
	assertEverydayScript(t, plain, live, want, script)
	assertReachesPlayer(t, script, live, reaches)
}

// assertReachesPlayer fails unless each act sent the player its line: a
// withheld marker proves nothing unless the player's own screen held it.
func assertReachesPlayer(t *testing.T, script []everydayCommand, live everydayRun, reaches []string) {
	t.Helper()
	if len(reaches) != len(script) {
		t.Fatalf("fixture: %d acts, %d reach checks", len(script), len(reaches))
	}
	for i, want := range reaches {
		if !strings.Contains(live.player[i], want) {
			t.Errorf("%s: the player was not sent %q:\n%s", script[i].name, want, live.player[i])
		}
	}
}

// TestMUDcastEverydayMovementStreamsDirectionAndStateOnly: a door the
// broadcaster meets is streamed by direction and state, never by name; a
// move that does not happen is streamed by direction and the game's own
// line, for the three reasons that are the broadcaster's alone. Concealed
// exits and every other refusal stream nothing.
func TestMUDcastEverydayMovementStreamsDirectionAndStateOnly(t *testing.T) {
	s, keeper := newEverydaySession(t)
	script := []everydayCommand{
		{"east (named closed door)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "east") }},
		{"south (unnamed closed door)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "south") }},
		{"west (concealed door)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "west") }},
		{"down (no exit)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "down") }},
		{"up (water)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "up") }},
		{"north (too tired)", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			s.player.SetMove(0)
			return run(t, s, "north")
		}},
		{"look east", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "look", "east") }},
		{"look west (concealed)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "look", "west") }},
		{"open gate", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "open", "gate") }},
		{"close gate east", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "close", "gate", "east") }},
		{"lock gate east (no key)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "lock", "gate", "east") }},
		{"open gate east (locked)", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			if !s.manager.world.SetExitInfo(1001, "east", parser.ExitIsDoor|parser.ExitClosed|parser.ExitLocked) {
				t.Fatal("setup: east exit could not be locked")
			}
			return run(t, s, "open", "gate", "east")
		}},
		{"open hatch west (concealed)", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			return run(t, s, "open", "hatch", "west")
		}},
		{"open chest (a container, not a door)", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			return run(t, s, "open", "chest")
		}},
	}
	want := []string{
		streamLine("east: the door seems to be closed."),
		streamLine("south: the door seems to be closed."),
		streamLine("west: Alas, you cannot go that way..."),
		streamLine("down: Alas, you cannot go that way..."),
		streamLine("up: You need a boat to go there."),
		streamLine("north: You are too exhausted."),
		streamLine("east: the door seems to be closed."),
		// A concealed exit has no door to describe, and names none.
		"",
		streamLine("A door is open."),
		streamLine("east: the door seems to be closed."),
		"",
		streamLine("east: the door seems to be locked."),
		"",
		"",
	}

	plain := playEveryday(t, s, keeper, nil, script)
	s, keeper = newEverydaySession(t)
	hub := liveEveryday(t, s, func(sh *MUDcastSharing) { sh.Movement = true })
	live := playEveryday(t, s, keeper, hub, script)
	assertEverydayScript(t, plain, live, want, script)

	reaches := []string{
		"The MARKERDOOR seems to be closed.", "It seems to be closed.",
		"Alas, you cannot go that way...", "Alas, you cannot go that way...",
		"You need a boat to go there.", "You are too exhausted.",
		"The MARKERDOOR is closed.", "You see nothing special.", "Okay.", "Okay.", "You don't seem to have the proper key.",
		"It seems to be locked.", "I really don't see how you can do anything there.", "There doesn't seem to be a chest here.",
	}
	assertReachesPlayer(t, script, live, reaches)

	// The concealed exit is in the room's data, and was never named: not to
	// the player, whose lines above never say it, and not to the stream.
	room := s.manager.world.GetRoomInWorld(1001)
	if west, ok := room.Exits["west"]; !ok || !strings.Contains(west.Keywords, "MARKER-SECRET") {
		t.Fatalf("fixture: the concealed exit is missing: %+v", room.Exits)
	}
	for _, text := range append(live.player, live.stream...) {
		if strings.Contains(text, "MARKER-SECRET") {
			t.Errorf("the concealed exit was named: %q", text)
		}
	}
}

// TestMUDcastEverydayTradeStreamsNamesOnly: a purchase streams what was
// bought and a list streams the goods, by world name and nothing else. The
// price, the purse, what the shopkeeper says, and every refusal stay out.
func TestMUDcastEverydayTradeStreamsNamesOnly(t *testing.T) {
	setup := func(t *testing.T, s *Session, keeper *game.MobInstance) {
		stockEverydayShop(t, s, keeper)
		s.player.SetGold(100)
	}
	script := []everydayCommand{
		{"list", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "list") }},
		{"list apple", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "list", "apple") }},
		{"list zzz (no match)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "list", "zzz") }},
		{"buy apple", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "buy", "apple") }},
		{"buy 3 apple", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "buy", "3", "apple") }},
		{"buy wand (renamed stock)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "buy", "wand") }},
		{"buy nosuch", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "buy", "nosuch") }},
		{"buy flask (too poor)", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			s.player.SetGold(0)
			return run(t, s, "buy", "flask")
		}},
		{"sell apple (not this lane)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "sell", "apple") }},
	}
	want := []string{
		"For sale:\r\n1)  a red apple\r\n2)  Something.\r\n3)  a flask\r\n4)  a field manual\r\n",
		"For sale:\r\n1)  a red apple\r\n",
		"",
		streamLine("You now have a red apple."),
		streamLine("You now have a red apple (x 3)."),
		streamLine("You now have Something."),
		"",
		"",
		"",
	}
	reaches := []string{
		"  1)  Unlimited   A red apple", // stock: the shop makes these, and how many it holds
		"  1)  Unlimited   A red apple",
		"Presently, none of those are for sale",
		"That'll be 10 coins, thanks", // the keeper's tell, with the price
		"That'll be 30 coins, thanks", // and again
		"You now have MARKER-MOLD tiny dragon.",
		"No such item", // the keeper's tell
		"too poor",     // the purse, as the keeper puts it
		"I don't buy that.",
	}
	// The whole list, as the player's own screen shows it, carries what the
	// stream leaves out.
	stockList := []string{"Unlimited", "(partially used)", "A flask of water", "MARKER-MOLD tiny dragon", "Cost"}

	s, keeper := newEverydaySession(t)
	setup(t, s, keeper)
	plain := playEveryday(t, s, keeper, nil, script)

	s, keeper = newEverydaySession(t)
	setup(t, s, keeper)
	hub := liveEveryday(t, s, func(sh *MUDcastSharing) { sh.Trade = true })
	live := playEveryday(t, s, keeper, hub, script)
	assertEverydayScript(t, plain, live, want, script)
	assertReachesPlayer(t, script, live, reaches)
	for _, held := range stockList {
		if !strings.Contains(live.player[0], held) {
			t.Errorf("fixture: the player's list does not show %q:\n%s", held, live.player[0])
		}
	}
}

// TestMUDcastEverydayAutoLootStreamsItemsOnly: the auto-loot tail streams
// each item it took, by world name. Money, the corpse's name and a get the
// player typed stay out.
func TestMUDcastEverydayAutoLootStreamsItemsOnly(t *testing.T) {
	setup := func(t *testing.T, s *Session, _ *game.MobInstance) {}
	script := []everydayCommand{
		{"kill (auto-loot off)", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			s.player.SetPlrFlag(game.PrfAutoLoot, false)
			return killEveryday(t, s, victimEveryday(t, s))
		}},
		{"get all corpse (typed)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "get", "all", "corpse") }},
		{"kill (auto-loot on)", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			s.player.SetPlrFlag(game.PrfAutoLoot, true)
			return killEveryday(t, s, victimEveryday(t, s))
		}},
		{"kill (auto-loot on, nothing left)", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			victim := victimEveryday(t, s)
			victim.Inventory = nil
			victim.SetGold(0)
			return killEveryday(t, s, victim)
		}},
	}
	want := []string{
		"",
		"",
		streamLine("You get a longsword."),
		"",
	}

	s, keeper := newEverydaySession(t)
	setup(t, s, keeper)
	plain := playEveryday(t, s, keeper, nil, script)

	s, keeper = newEverydaySession(t)
	setup(t, s, keeper)
	hub := liveEveryday(t, s, func(sh *MUDcastSharing) { sh.Autoloot = true })
	live := playEveryday(t, s, keeper, hub, script)
	assertEverydayScript(t, plain, live, want, script)

	assertReachesPlayer(t, script, live, []string{
		"You receive one lousy experience point.",
		"You get a longsword from the corpse of MARKER-PLAYER.\r\n",
		"You get a longsword from the corpse of MARKER-PLAYER.\r\n",
		"The corpse of MARKER-PLAYER seems to be empty.",
	})
	// The money is announced to the player each time it is taken: five
	// coins, twice.
	if got := strings.Count(live.player[1]+live.player[2], "There were 5 coins."); got != 2 {
		t.Errorf("fixture: the player was told about the coins %d times, want 2:\n%s\n%s", got, live.player[1], live.player[2])
	}
	if !strings.Contains(live.player[1], "gold coins from the corpse of MARKER-PLAYER.") {
		t.Errorf("fixture: the typed get did not take the coins:\n%s", live.player[1])
	}
}

// TestMUDcastEverydayHiddenItemsAreNotNamed: an item the broadcaster cannot
// see is nowhere for them to act on, so it is nowhere for the stream either.
// Invisible goods are in the shop's stock and are neither listed nor
// buyable, an invisible carried item cannot be eaten, and the auto-loot tail
// leaves an invisible item in the corpse. Each refusal reaches the player
// first, and each fixture is shown to hold the hidden item.
func TestMUDcastEverydayHiddenItemsAreNotNamed(t *testing.T) {
	// The same stock for the session without a stream and the one with.
	setup := func(t *testing.T, s *Session, keeper *game.MobInstance) *game.ObjectInstance {
		t.Helper()
		s.player.SetPlrFlag(game.PrfAutoLoot, true)
		stockEverydayShop(t, s, keeper)
		// Added after the four visible goods, and so to the shop's own
		// list-making, where the visibility filter drops it.
		veil := addShopKeeperStock(t, s.manager.world, keeper, 6006)
		if game.CanSeeObject(s.player, veil) || !veil.Location.IsInInventory() {
			t.Fatalf("fixture: the veil is not invisible stock: sees=%v at %+v", game.CanSeeObject(s.player, veil), veil.Location)
		}
		return veil
	}
	var veil, hiddenBread, hiddenLoot *game.ObjectInstance
	script := []everydayCommand{
		{"list (invisible goods in stock)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "list") }},
		{"buy veil (cannot see it)", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "buy", "veil") }},
		{"eat bread (an invisible one is all that is carried)", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			hiddenBread = carryEveryday(t, s, 3006)
			if game.CanSeeObject(s.player, hiddenBread) {
				t.Fatal("fixture: the hidden bread is visible")
			}
			return run(t, s, "eat", "bread")
		}},
		{"kill (an invisible item in the corpse)", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			victim := victimEveryday(t, s)
			var err error
			hiddenLoot, err = s.manager.world.SpawnObject(3006, -1)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.manager.world.MoveObjectToMobInventoryFront(hiddenLoot, victim); err != nil {
				t.Fatal(err)
			}
			return killEveryday(t, s, victim)
		}},
	}
	// The stream shows what the player's own screen shows: the four visible
	// goods, and only the sword the tail took.
	want := []string{
		"For sale:\r\n1)  a red apple\r\n2)  Something.\r\n3)  a flask\r\n4)  a field manual\r\n",
		"",
		"",
		streamLine("You get a longsword."),
	}

	s, keeper := newEverydaySession(t)
	setup(t, s, keeper)
	plain := playEveryday(t, s, keeper, nil, script)

	s, keeper = newEverydaySession(t)
	veil = setup(t, s, keeper)
	hub := liveEveryday(t, s, func(sh *MUDcastSharing) { sh.Trade, sh.Autoloot, sh.Consume = true, true, true })
	live := playEveryday(t, s, keeper, hub, script)
	assertEverydayScript(t, plain, live, want, script)

	// Reach: the visible goods were listed, and each hidden item refused.
	assertReachesPlayer(t, script, live, []string{
		"  1)  Unlimited   A red apple",
		"No such item",
		"You don't seem to have a bread.",
		"You get a longsword from the corpse of MARKER-PLAYER.",
	})
	// And the hidden items stayed where they were: carried, not eaten; in
	// the corpse, not looted; in stock, not sold.
	if !hiddenBread.Location.InInventoryOfPlayer(s.player.GetName()) {
		t.Errorf("fixture: the hidden bread was eaten or moved: %+v", hiddenBread.Location)
	}
	if !hiddenLoot.Location.IsInContainer() {
		t.Errorf("the auto-loot tail took the invisible item: %+v", hiddenLoot.Location)
	}
	if !veil.Location.IsInInventory() {
		t.Errorf("the invisible goods were sold: %+v", veil.Location)
	}
}

// grantEverydayAll grants every everyday category.
func grantEverydayAll(sh *MUDcastSharing) {
	setEverydaySharingField(sh, "consume", true)
	setEverydaySharingField(sh, "movement", true)
	setEverydaySharingField(sh, "trade", true)
	setEverydaySharingField(sh, "autoloot", true)
}

// everydayOfferLines is what one capture of every lane, in order, puts on
// the stream for bread.
const everydayOfferLines = "You eat a loaf of bread.\r\n" +
	"north: Alas, you cannot go that way...\r\n" +
	"You now have a loaf of bread.\r\n" +
	"You get a loaf of bread.\r\n"

// TestMUDcastEverydayStreamGates: with the categories granted, the stream's
// other gates hold for every lane: another body, a switched session, a
// private room, the map and blackout masks, and a panic each withhold them,
// and the same captures reach the stream from the public room on either
// side of each.
func TestMUDcastEverydayStreamGates(t *testing.T) {
	s, _ := newEverydaySession(t)
	bread := carryEveryday(t, s, 3001)
	hub := liveEveryday(t, s, grantEverydayAll)
	offer := func(p *game.Player) string {
		t.Helper()
		s.captureMUDcastConsume(p, game.ConsumeEat, bread)
		s.captureMUDcastMoveBlocked(p, "n", game.MoveBlockedNoWay)
		s.captureMUDcastPurchase(p, 1, bread)
		s.captureMUDcastShopList(p, []*game.ObjectInstance{bread})
		s.captureMUDcastAutoLoot(p, bread)
		return collectMUDcastOutput(t, hub, 150*time.Millisecond)
	}
	all := everydayOfferLines[:len(everydayOfferLines)-len("You get a loaf of bread.\r\n")] +
		"For sale:\r\n1)  a loaf of bread\r\nYou get a loaf of bread.\r\n"

	// Control: granted, own body, public room, no mask.
	if got := offer(s.player); got != all {
		t.Fatalf("control: the captures did not reach the stream: %q", got)
	}

	// Another body: a foreign player's acts are never this stream's,
	// however they were made, and neither are nobody's.
	if got := offer(game.NewPlayer(2, "Foreign", 1001)); got != "" {
		t.Errorf("foreign body: the stream carried %q", got)
	}
	if got := offer(nil); got != "" {
		t.Errorf("no body: the stream carried %q", got)
	}

	// Switched into a mobile: the session's own character is not what it plays.
	switched := func(on bool) {
		s.manager.mu.Lock()
		s.isSwitched, s.switchedOriginal = on, s.player
		if !on {
			s.switchedOriginal = nil
		}
		s.manager.mu.Unlock()
	}
	switched(true)
	if got := offer(s.player); got != "" {
		t.Errorf("switched session: the stream carried %q", got)
	}
	switched(false)
	if got := offer(s.player); got != all {
		t.Fatalf("control after switching back: %q", got)
	}

	// A private room: withheld there, and only there.
	if !s.manager.world.SetRoomFlagBit(1002, privateRoomBit()) {
		t.Fatal("setup: room 1002 could not be flagged private")
	}
	frames := mudcastFramesBeforeFence(t, s, hub, func() {
		s.player.SetRoom(1002)
		s.captureMUDcastConsume(s.player, game.ConsumeEat, bread)
		s.captureMUDcastMoveBlocked(s.player, "n", game.MoveBlockedNoWay)
		s.captureMUDcastPurchase(s.player, 1, bread)
		s.captureMUDcastAutoLoot(s.player, bread)
	})
	assertFramesWithheld(t, frames, "You eat", "Alas", "You now have", "You get")
	s.player.SetRoom(1001)
	if got := offer(s.player); got != all {
		t.Fatalf("control after leaving the private room: %q", got)
	}

	// The masks. Under map the hub's ack clears the local suppress gate;
	// under blackout it stays engaged, which is the point of blackout.
	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	waitUntilMUDcast(t, "map mask confirmed", func() bool { return s.mudcastMask() == mudcast.MaskMap && !s.mudcast.suppress.Load() })
	if got := offer(s.player); got != "" {
		t.Errorf("under the map mask: the stream carried %q", got)
	}
	s.HandleGMCP("MUDcast.Mask", `{"mode":"blackout"}`)
	waitUntilMUDcast(t, "blackout confirmed", func() bool { return s.mudcastMask() == mudcast.MaskBlackout })
	if got := offer(s.player); got != "" {
		t.Errorf("under blackout: the stream carried %q", got)
	}
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	waitUntilMUDcast(t, "no mask confirmed", func() bool { return s.mudcastMask() == mudcast.MaskNone && !s.mudcast.suppress.Load() })
	if got := offer(s.player); got != all {
		t.Fatalf("control after the masks: %q", got)
	}

	// Panic: a local blackout at once. Nothing more is published.
	s.HandleGMCP("MUDcast.Panic", `{}`)
	if got := offer(s.player); got != "" {
		t.Errorf("after panic: the stream carried %q", got)
	}
}

func privateRoomBit() int {
	return bits.TrailingZeros64(game.RoomPrivate)
}

// TestMUDcastEverydayCommandedIsNotStreamed: an act run through a server
// alias, or while the character is otherwise commanded, is not the
// broadcaster's own, and none of its lanes offer it. The game still runs it.
func TestMUDcastEverydayCommandedIsNotStreamed(t *testing.T) {
	s, _ := newEverydaySession(t)
	bread := carryEveryday(t, s, 3001)
	hub := liveEveryday(t, s, grantEverydayAll)

	// A server alias: the expansion is dispatched marked.
	s.player.Aliases = []game.Alias{{Alias: "nosh", Replacement: " eat bread"}}
	if shown := run(t, s, "nosh"); !strings.Contains(shown, "You eat a loaf of bread.") {
		t.Fatalf("fixture: the alias did not reach the eat command: %q", shown)
	}
	if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != "" {
		t.Errorf("an aliased eat reached the stream: %q", got)
	}

	// Held mark: every lane withholds, with the game untouched.
	release := markMUDcastCommanded(s.player)
	s.captureMUDcastConsume(s.player, game.ConsumeEat, bread)
	s.captureMUDcastMoveBlocked(s.player, "n", game.MoveBlockedNoWay)
	s.captureMUDcastPurchase(s.player, 1, bread)
	s.captureMUDcastShopList(s.player, []*game.ObjectInstance{bread})
	s.captureMUDcastAutoLoot(s.player, bread)
	release()
	if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != "" {
		t.Errorf("a commanded character's acts reached the stream: %q", got)
	}

	// The control: the same command typed is the player's own.
	carryEveryday(t, s, 3001)
	if shown := run(t, s, "eat", "bread"); !strings.Contains(shown, "You eat a loaf of bread.") {
		t.Fatalf("fixture: the typed eat did not reach the player: %q", shown)
	}
	if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != streamLine("You eat a loaf of bread.") {
		t.Errorf("the typed eat streamed %q", got)
	}
}

// TestMUDcastEverydayTypedTextIsNeverEchoed: nothing the broadcaster typed
// is streamed, for any lane. The game echoes a typed word back on some
// refusals (eat names the word it could not find); the stream does not. A
// direction with text after it, even a line break and a forged consume
// line, streams only the door's own line.
func TestMUDcastEverydayTypedTextIsNeverEchoed(t *testing.T) {
	s, keeper := newEverydaySession(t)
	stockEverydayShop(t, s, keeper)
	typed := "MARKER-TYPED"
	script := []everydayCommand{
		{"eat <typed>", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "eat", typed) }},
		{"west <typed>", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "west", typed) }},
		{"east <typed, a line break, a forged consume line>", func(t *testing.T, s *Session, _ *game.MobInstance) string {
			return run(t, s, "east", typed+"\r\nYou eat a loaf of bread.")
		}},
		{"list <typed>", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "list", typed) }},
		{"buy <typed>", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "buy", typed) }},
		{"get <typed> corpse", func(t *testing.T, s *Session, _ *game.MobInstance) string { return run(t, s, "get", typed, "corpse") }},
	}
	// Only the two moves are this lane's, each as the game's own line for
	// the direction and nothing of what followed it.
	want := []string{
		"",
		streamLine("west: Alas, you cannot go that way..."),
		streamLine("east: the door seems to be closed."),
		"",
		"",
		"",
	}

	plain := playEveryday(t, s, keeper, nil, script)
	s, keeper = newEverydaySession(t)
	stockEverydayShop(t, s, keeper)
	hub := liveEveryday(t, s, grantEverydayAll)
	live := playEveryday(t, s, keeper, hub, script)
	assertEverydayScript(t, plain, live, want, script)

	// Reach: the game echoed the typed word to the player, the keeper spoke,
	// and the two moves met what they met.
	assertReachesPlayer(t, script, live, []string{
		"You don't seem to have a marker-typed.",
		"Alas, you cannot go that way...",
		"The MARKERDOOR seems to be closed.",
		"Presently, none of those are for sale",
		"No such item",
		"You don't have a corpse.",
	})
	if !strings.Contains(live.player[0], "marker-typed") {
		t.Fatalf("fixture: the game did not echo the typed word, so this step proves nothing:\n%s", live.player[0])
	}
	for i, text := range live.stream {
		if strings.Contains(strings.ToLower(text), "marker-typed") || (i != 2 && strings.Contains(text, "You eat")) {
			t.Errorf("%s: typed text reached the stream: %q", script[i].name, text)
		}
	}
}

// TestMUDcastEverydayUnknownInputsAreDropped: an act, reason, state or
// direction this lane has no words for is dropped, never guessed at.
func TestMUDcastEverydayUnknownInputsAreDropped(t *testing.T) {
	s, _ := newEverydaySession(t)
	bread := carryEveryday(t, s, 3001)
	hub := liveEveryday(t, s, grantEverydayAll)
	offer := func() {
		s.captureMUDcastConsume(s.player, game.ConsumeEat, bread)
	}
	// Control between refusals, so an empty capture cannot come from a
	// dead stream.
	control := func(when string) {
		t.Helper()
		offer()
		if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != streamLine("You eat a loaf of bread.") {
			t.Fatalf("control %s: %q", when, got)
		}
	}
	control("to start")

	for _, act := range []string{"", "quaff", "EAT", "eat\r\nYou drink the beer."} {
		s.captureMUDcastConsume(s.player, act, bread)
	}
	s.captureMUDcastConsume(s.player, game.ConsumeEat, nil)
	for _, reason := range []string{"", "tunnel", "NOWAY", "noway\r\nx"} {
		s.captureMUDcastMoveBlocked(s.player, "n", reason)
	}
	for _, dir := range []string{"", "x", "north", "n "} {
		s.captureMUDcastMoveBlocked(s.player, dir, game.MoveBlockedNoWay)
	}
	for _, state := range []string{"", "ajar", "CLOSED", "open\r\nx"} {
		s.captureMUDcastDoor(s.player, 1001, "e", state)
	}
	for _, dir := range []string{"x", "north", "e "} {
		s.captureMUDcastDoor(s.player, 1001, dir, game.DoorStateClosed)
	}
	// A door report for a room the player is no longer in.
	s.captureMUDcastDoor(s.player, 1002, "e", game.DoorStateClosed)
	s.captureMUDcastPurchase(s.player, 0, bread)
	s.captureMUDcastPurchase(s.player, -1, bread)
	s.captureMUDcastPurchase(s.player, 1, nil)
	s.captureMUDcastShopList(s.player, nil)
	s.captureMUDcastShopList(s.player, []*game.ObjectInstance{nil})
	s.captureMUDcastAutoLoot(s.player, nil)
	if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != "" {
		t.Errorf("an input without words of its own reached the stream: %q", got)
	}
	control("at the end")
}

// TestMUDcastEverydayNotReadWhenNotGranted: with a category off, the default,
// no item is so much as named for it. The name is consulted only for the
// session's own, uncommanded character, on a stream granted the category.
func TestMUDcastEverydayNotReadWhenGranted(t *testing.T) {
	s, _ := newEverydaySession(t)
	bread := carryEveryday(t, s, 3001)
	hub := liveEveryday(t, s, func(sh *MUDcastSharing) { sh.Consume = true })

	var named int
	prev := mudcastEverydayItemNameOf
	mudcastEverydayItemNameOf = func(item *game.ObjectInstance) string {
		named++
		return prev(item)
	}
	t.Cleanup(func() { mudcastEverydayItemNameOf = prev })

	// Not granted: the movement, trade and autoloot lanes do not name the item.
	s.captureMUDcastMoveBlocked(s.player, "n", game.MoveBlockedNoWay)
	s.captureMUDcastPurchase(s.player, 1, bread)
	s.captureMUDcastShopList(s.player, []*game.ObjectInstance{bread})
	s.captureMUDcastAutoLoot(s.player, bread)
	// Granted, but for another body, nobody's, a switched session's and a
	// commanded character's.
	s.captureMUDcastConsume(game.NewPlayer(2, "Foreign", 1001), game.ConsumeEat, bread)
	s.captureMUDcastConsume(nil, game.ConsumeEat, bread)
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = true, s.player
	s.manager.mu.Unlock()
	s.captureMUDcastConsume(s.player, game.ConsumeEat, bread)
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = false, nil
	s.manager.mu.Unlock()
	release := markMUDcastCommanded(s.player)
	s.captureMUDcastConsume(s.player, game.ConsumeEat, bread)
	release()
	if named != 0 {
		t.Fatalf("not granted, or not the stream's own uncommanded character: the item was named %d time(s)", named)
	}
	if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != "" {
		t.Errorf("the stream carried %q", got)
	}

	// Granted, own body: named once, and streamed.
	s.captureMUDcastConsume(s.player, game.ConsumeEat, bread)
	if named != 1 {
		t.Fatalf("granted: the item was named %d time(s), want once", named)
	}
	if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != streamLine("You eat a loaf of bread.") {
		t.Errorf("the stream carried %q", got)
	}
}

// TestMUDcastEverydayDoorThroughTheObserver: the game's own DoorMet report,
// as gmcpObserver receives it, feeds the door lane by direction and state.
// DoorShown, the GMCP mirror's report, is not this lane's: with the door's
// name on it, it reaches the player's own client and leaves the stream
// alone.
func TestMUDcastEverydayDoorThroughTheObserver(t *testing.T) {
	s, _ := newEverydaySession(t)
	hub := liveEveryday(t, s, func(sh *MUDcastSharing) { sh.Movement = true })
	s.EnableGMCP()
	drainQueued(t, s)
	o := gmcpObserver{m: s.manager}

	// The GMCP mirror's report: named, to the player's own client only.
	o.DoorShown(s.player, 1001, "e", "MARKERDOOR gate", game.DoorStateClosed)
	if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != "" {
		t.Errorf("the GMCP mirror's door report reached the stream: %q", got)
	}
	mirror := false
	for _, q := range drainQueued(t, s) {
		if q.kind == MsgGMCP && q.pkg == "Room.Door" && strings.Contains(q.payload, "MARKERDOOR gate") {
			mirror = true
		}
	}
	if !mirror {
		t.Error("fixture: the player's own GMCP mirror did not receive the door's name")
	}

	// This lane's report: the state, by direction, and no name.
	o.DoorMet(s.player, 1001, "e", game.DoorStateClosed)
	if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != streamLine("east: the door seems to be closed.") {
		t.Errorf("stream = %q", got)
	}
	if queued := drainQueued(t, s); len(queued) != 0 {
		t.Errorf("this lane's report sent the player's client something: %+v", queued)
	}

	// Another session's player: no report for this stream.
	o.DoorMet(game.NewPlayer(2, "Foreign", 1001), 1001, "e", game.DoorStateClosed)
	if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != "" {
		t.Errorf("another body's door reached the stream: %q", got)
	}
	// The everyday reports take a nil player as no report.
	o.ItemConsumed(nil, game.ConsumeEat, nil)
	o.MoveBlocked(nil, "n", game.MoveBlockedNoWay)
	o.ItemAutoLooted(nil, nil)
	o.DoorMet(nil, 1001, "e", game.DoorStateClosed)
	if got := collectMUDcastOutput(t, hub, 150*time.Millisecond); got != "" {
		t.Errorf("a report for nobody reached the stream: %q", got)
	}
}
