package game

import (
	"reflect"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// Everyday reports (out_of_band_everyday.go). Everything here is invented.
// Each test first shows the moment on the player's own screen: a report that
// was never made because the fixture never reached the site must not pass as
// "withheld", and a withheld one is shown to have reached the player.

// everydayRecorder is an OutOfBandObserver and an EverydayObserver that
// records every report with the player's text as it stood at that moment.
type everydayRecorder struct {
	text   func() string
	shown  []doorNotice // DoorShown: the GMCP mirror's report, with the name
	met    []doorMet    // DoorMet: this lane's, without it
	acts   []everydayAct
	moves  []moveRecord
	looted []everydayAct
}

type everydayAct struct {
	player string
	act    string
	item   *ObjectInstance
	seen   string
}

type moveRecord struct {
	player string
	dir    string
	reason string
}

type doorMet struct {
	player string
	room   int
	dir    string
	state  string
}

func (r *everydayRecorder) RoomShown(*Player, int)                      {}
func (r *everydayRecorder) ChannelLine(*Player, string, string, string) {}
func (r *everydayRecorder) PointUpdated()                               {}
func (r *everydayRecorder) DoorShown(p *Player, roomVNum int, dir, name, state string) {
	r.shown = append(r.shown, doorNotice{viewer: p, dir: dirIndex(dir), name: name, state: state})
}

func (r *everydayRecorder) DoorMet(p *Player, roomVNum int, dir, state string) {
	r.met = append(r.met, doorMet{p.Name, roomVNum, dir, state})
}

func (r *everydayRecorder) ItemConsumed(p *Player, act string, item *ObjectInstance) {
	r.acts = append(r.acts, everydayAct{p.Name, act, item, r.text()})
}

func (r *everydayRecorder) MoveBlocked(p *Player, dir, reason string) {
	r.moves = append(r.moves, moveRecord{p.Name, dir, reason})
}

func (r *everydayRecorder) ItemAutoLooted(p *Player, item *ObjectInstance) {
	r.looted = append(r.looted, everydayAct{p.Name, "", item, r.text()})
}

// dirIndex is the exit key as an index into dirs, the way doorNotice keeps it.
func dirIndex(key string) int {
	for i, d := range dirs {
		if d[:1] == key {
			return i
		}
	}
	return -1
}

func newEverydayWorld(t *testing.T) (*World, *Player) {
	t.Helper()
	w, err := NewWorld(&parser.World{
		Zones: []parser.Zone{{Number: 1, Name: "Proving Grounds", TopRoom: 1099}},
		Rooms: []parser.Room{
			{VNum: 1001, Name: "Crossing", Zone: 1, Sector: SECT_INSIDE, Exits: map[string]parser.Exit{
				"north": {Direction: "north", ToRoom: 1002},
				"east":  {Direction: "east", ToRoom: 1002, Keywords: "gate iron", ExitInfo: parser.ExitIsDoor | parser.ExitClosed},
				"south": {Direction: "south", ToRoom: 1002, ExitInfo: parser.ExitIsDoor | parser.ExitClosed},
				"west":  {Direction: "west", ToRoom: 1002, Keywords: "secret hatch", ExitInfo: parser.ExitIsDoor | parser.ExitClosed},
				"up":    {Direction: "up", ToRoom: 1003},
			}},
			{VNum: 1002, Name: "Beyond", Zone: 1, Sector: SECT_INSIDE},
			{VNum: 1003, Name: "Far Water", Zone: 1, Sector: SECT_WATER_NOSWIM},
		},
		Objs: []parser.Obj{
			{VNum: 3001, Keywords: "bread loaf", ShortDesc: "a loaf of bread", TypeFlag: ITEM_FOOD, Values: [4]int{3, 0, 0, 0}, WearFlags: [4]int{1}, Weight: 1},
			{VNum: 3002, Keywords: "berry tainted", ShortDesc: "a tainted berry", TypeFlag: ITEM_FOOD, Values: [4]int{1, 0, 0, 1}, WearFlags: [4]int{1}, Weight: 1},
			{VNum: 3003, Keywords: "pitcher small", ShortDesc: "a small pitcher", TypeFlag: ITEM_DRINKCON, Values: [4]int{10, 5, LiqBeer, 0}, WearFlags: [4]int{1}, Weight: 1},
			{VNum: 3004, Keywords: "manual field", ShortDesc: "a field manual", WearFlags: [4]int{1}, Weight: 1},
			{VNum: 3005, Keywords: "longsword", ShortDesc: "a longsword", TypeFlag: ITEM_WEAPON, WearFlags: [4]int{1}, Weight: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)
	p := NewPlayer(1, "Eater", 1001)
	p.Stats = CharStats{Str: 10, Int: 10, Wis: 10, Dex: 10, Con: 10, Cha: 10}
	p.CopyBaseAttributes()
	// Hungry, thirsty and rested enough that every command below is
	// attempted; the refusals the script reaches are the ones it means.
	p.SetMove(100)
	p.SetCondition(CondFull, 5)
	p.SetCondition(CondThirst, 5)
	if err := w.AddPlayer(p); err != nil {
		t.Fatal(err)
	}
	return w, p
}

// observeEveryday installs the recorder and returns what the player has been
// sent so far.
func observeEveryday(w *World, r *everydayRecorder) func() string {
	var out strings.Builder
	w.MessageSink = func(_ string, msg []byte) { out.Write(msg) }
	r.text = func() string { return out.String() }
	w.OutOfBand = r
	return r.text
}

func carryEverydayItem(t *testing.T, w *World, p *Player, vnum int) {
	t.Helper()
	item, err := w.SpawnObject(vnum, -1)
	if err != nil {
		t.Fatalf("spawn %d: %v", vnum, err)
	}
	if err := w.MoveObjectToPlayerInventory(item, p); err != nil {
		t.Fatalf("carry %d: %v", vnum, err)
	}
}

// everydayScript is the sequence of acts both text worlds run. moved is
// whether its one unobstructed move happened.
func everydayScript(t *testing.T, w *World, p *Player) (moved bool) {
	t.Helper()
	// An eaten loaf is gone whole (do_eat extracts it), so the taste needs
	// its own. The drink's draw is fixed so both text worlds pour alike.
	carryEverydayItem(t, w, p, 3001)
	prev := consumableNumber
	consumableNumber = func(from, _ int) int { return from }
	t.Cleanup(func() { consumableNumber = prev })
	for _, vnum := range []int{3001, 3002, 3003, 3004} {
		carryEverydayItem(t, w, p, vnum)
	}
	w.DoEat(p, nil, "eat", "bread", scmdEat)
	w.DoEat(p, nil, "taste", "bread", scmdTaste)
	// A sip does not drain the pitcher; a whole drink may, and an empty one
	// loses the liquid's keyword (name_from_drinkcon), so it comes last.
	w.DoDrink(p, nil, "sip", "pitcher", scmdSip)
	w.DoDrink(p, nil, "drink", "pitcher", scmdDrink)
	w.DoEat(p, nil, "eat", "manual", scmdEat)
	w.DoEat(p, nil, "eat", "berry", scmdEat)
	moved = w.DoMove(p, "north").Success
	p.SetRoom(1001)
	w.DoMove(p, "east")
	w.DoMove(p, "south")
	w.DoMove(p, "west")
	w.DoMove(p, "down")
	w.DoMove(p, "up")
	p.SetMove(0)
	w.DoMove(p, "north")
	return moved
}

func TestEverydayReportsFollowThePlayersText(t *testing.T) {
	w, p := newEverydayWorld(t)
	r := &everydayRecorder{}
	text := observeEveryday(w, r)
	if !everydayScript(t, w, p) {
		t.Fatal("fixture: the unobstructed move north did not happen")
	}

	// Each consumable report came after the player's own line for it, and
	// the refused bite (not food) is no consumption.
	var acts []string
	for _, c := range r.acts {
		acts = append(acts, c.act+":"+c.item.GetShortDesc())
		if c.player != p.Name {
			t.Errorf("reported for %q, want %q", c.player, p.Name)
		}
	}
	wantActs := []string{
		"eat:a loaf of bread", "taste:a loaf of bread", "sip:a small pitcher", "drink:a small pitcher", "eat:a tainted berry",
	}
	if !reflect.DeepEqual(acts, wantActs) {
		t.Errorf("consumed = %v, want %v", acts, wantActs)
	}
	seenLine := []string{
		"You eat a loaf of bread.", "You nibble a little bit of a loaf of bread.",
		"It tastes like beer.", "You drink the beer.", "You eat a tainted berry.",
	}
	for i, want := range seenLine {
		if i >= len(r.acts) || !strings.Contains(r.acts[i].seen, want) {
			t.Errorf("report %d was made before the player was sent %q\n%s", i, want, orAt(r.acts, i))
		}
	}
	if !strings.Contains(text(), "You can't eat THAT!") || strings.Contains(strings.Join(acts, ","), "manual") {
		t.Errorf("a refused eat reached the player but was reported, or never reached them: %v\n%s", acts, text())
	}

	// A door met is the door report's, never a blocked move's, and it
	// carries no name: the GMCP mirror's report beside it still does.
	// The concealed one and a missing exit are "no way"; water needs a
	// boat; no move left is exhaustion. The move that happened reports
	// nothing.
	var moves []string
	for _, m := range r.moves {
		moves = append(moves, m.dir+":"+m.reason)
		if m.player != p.Name {
			t.Errorf("reported for %q, want %q", m.player, p.Name)
		}
	}
	if want := []string{"w:" + MoveBlockedNoWay, "d:" + MoveBlockedNoWay, "u:" + MoveBlockedBoat, "n:" + MoveBlockedExhausted}; !reflect.DeepEqual(moves, want) {
		t.Errorf("blocked moves = %v, want %v", moves, want)
	}
	var doors []string
	for _, d := range r.met {
		doors = append(doors, d.dir+":"+d.state)
		if d.player != p.Name || d.room != 1001 {
			t.Errorf("reported %+v, want %q in room 1001", d, p.Name)
		}
	}
	if want := []string{"e:" + DoorStateClosed, "s:" + DoorStateClosed}; !reflect.DeepEqual(doors, want) {
		t.Errorf("doors met = %v, want %v", doors, want)
	}
	var shown []string
	for _, d := range r.shown {
		shown = append(shown, dirs[d.dir][:1]+":"+d.name+":"+d.state)
	}
	// The GMCP mirror's own report, untouched: it names the door.
	if want := []string{"e:gate:" + DoorStateClosed, "s::" + DoorStateClosed}; !reflect.DeepEqual(shown, want) {
		t.Errorf("doors shown = %v, want %v", shown, want)
	}
	for _, want := range []string{
		"The gate seems to be closed.", "It seems to be closed.", "Alas, you cannot go that way...",
		"You need a boat to go there.", "You are too exhausted.",
	} {
		if !strings.Contains(text(), want) {
			t.Errorf("the player was not told %q:\n%s", want, text())
		}
	}
	if strings.Contains(text(), "hatch") {
		t.Errorf("fixture: the concealed door's name reached the player:\n%s", text())
	}
}

func orAt(acts []everydayAct, i int) string {
	if i < len(acts) {
		return acts[i].seen
	}
	return "(no such report)"
}

func TestEverydayReportsLeaveTheTextUnchanged(t *testing.T) {
	w, p := newEverydayWorld(t)
	var plain strings.Builder
	w.MessageSink = func(_ string, msg []byte) { plain.Write(msg) }
	everydayScript(t, w, p)

	w2, p2 := newEverydayWorld(t)
	observed := observeEveryday(w2, &everydayRecorder{})
	everydayScript(t, w2, p2)

	if observed() != plain.String() {
		t.Fatalf("the reports changed the player's bytes\n--- with observer ---\n%s\n--- without ---\n%s", observed(), plain.String())
	}
}

// A get the player typed is never reported; the auto-loot tail is, once per
// item and never for money.
func TestEverydayAutoLootIsReportedOnlyForTheTail(t *testing.T) {
	w, p := newEverydayWorld(t)
	r := &everydayRecorder{}
	text := observeEveryday(w, r)

	// Nothing to take from: the tail is the typed get here too, and reports
	// nothing.
	w.DoGetAutoLoot(p)
	if len(r.looted) != 0 || !strings.Contains(text(), "corpse") {
		t.Fatalf("an auto-loot with no corpse reported %+v; text:\n%s", r.looted, text())
	}

	newCorpse := func(moneyVNum, coins int) (*ObjectInstance, *ObjectInstance) {
		t.Helper()
		sword, err := w.SpawnObject(3005, -1)
		if err != nil {
			t.Fatal(err)
		}
		money := newMoneyItem(moneyVNum, coins)
		registerTransferObject(w, money)
		corpse := w.makeCorpse("MARKER-PLAYER", SexMale, []*ObjectInstance{sword, money}, nil, 1001, combat.TYPE_UNDEFINED, 0, false, 175)
		if err := w.MoveObjectToRoomFront(corpse, 1001); err != nil {
			t.Fatal(err)
		}
		return corpse, sword
	}
	_, firstSword := newCorpse(3099, 5)

	// The typed get: the items, the text, and no report.
	w.DoGet(p, "all corpse")
	if len(r.looted) != 0 {
		t.Fatalf("a typed get was reported as auto-loot: %+v", r.looted)
	}
	typed := text()
	for _, want := range []string{"You get a longsword from the corpse of MARKER-PLAYER.", "You get a pile of gold coins from the corpse of MARKER-PLAYER.", "There were 5 coins."} {
		if !strings.Contains(typed, want) {
			t.Fatalf("fixture: the typed get did not reach the player: %q missing from\n%s", want, typed)
		}
	}
	if firstSword.Location.Kind != ObjInInventory {
		t.Fatalf("fixture: the typed get did not take the sword: %+v", firstSword.Location)
	}

	// The auto-loot tail on a second corpse holding the same things.
	_, secondSword := newCorpse(3098, 7)
	before := len(text())
	w.DoGetAutoLoot(p)
	after := text()[before:]
	// Money is taken and announced to the player as for a typed get; it is
	// only the report that leaves it out.
	want := "You get a longsword from the corpse of MARKER-PLAYER.\r\nYou get a pile of gold coins from the corpse of MARKER-PLAYER.\r\nThere were 7 coins.\r\n"
	if after != want {
		t.Fatalf("auto-loot transcript = %q, want the typed get's own bytes %q", after, want)
	}
	if len(r.looted) != 1 || r.looted[0].item != secondSword || r.looted[0].player != p.Name {
		t.Fatalf("auto-loot reported %+v, want once for the sword only", r.looted)
	}
	if !strings.Contains(r.looted[0].seen, "You get a longsword from the corpse of MARKER-PLAYER.") {
		t.Errorf("the auto-loot report was made before the player's line:\n%s", r.looted[0].seen)
	}
	if got := len(r.looted); got != 1 {
		t.Fatalf("reports = %d, want the one for the sword", got)
	}
}

// The kill path runs the tail: a mob that dies to a player with auto-loot on
// reports what the tail took, once per item.
func TestEverydayAutoLootRunsFromTheKillPath(t *testing.T) {
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Arena", Zone: 1}},
		Mobs:  []parser.Mob{{VNum: 4209, Keywords: "dummy", ShortDesc: "a training dummy", Level: 5, HP: parser.DiceRoll{Num: 1, Sides: 10, Plus: 20}}},
		Objs: []parser.Obj{
			{VNum: 8037, Keywords: "sword", ShortDesc: "a short sword", TypeFlag: ITEM_WEAPON, WearFlags: [4]int{1}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)
	killer := NewPlayer(1, "Victor", 1001)
	killer.Stats = CharStats{Str: 10, Int: 10, Wis: 10, Dex: 10, Con: 10, Cha: 10}
	killer.CopyBaseAttributes()
	killer.SetPlrFlag(PrfAutoLoot, true)
	if err := w.AddPlayer(killer); err != nil {
		t.Fatal(err)
	}
	victim, err := w.SpawnMob(4209, 1001)
	if err != nil {
		t.Fatal(err)
	}
	sword, err := w.SpawnObject(8037, -1)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.MoveObjectToMobInventoryFront(sword, victim); err != nil {
		t.Fatal(err)
	}
	r := &everydayRecorder{}
	text := observeEveryday(w, r)

	// Lethal damage: the death guard lets a body at HP >= 0 stand.
	victim.CurrentHP = -1
	w.HandleDeath(victim, killer, combat.TYPE_UNDEFINED)

	if len(r.looted) != 1 || r.looted[0].item != sword {
		t.Fatalf("the kill path reported %+v, want the sword once", r.looted)
	}
	if got := text(); !strings.Contains(got, "You get a short sword from the corpse of ") {
		t.Fatalf("fixture: the auto-loot line did not reach the killer:\n%s", got)
	}
}

func TestEverydayWithoutObserverChangesNothing(t *testing.T) {
	// An observer that is not an EverydayObserver, and none at all, run
	// every site without a nil dereference.
	w, p := newEverydayWorld(t)
	w.OutOfBand = plainObserver{}
	everydayScript(t, w, p)
	w.OutOfBand = nil
	everydayScript(t, w, p)
	w.DoGetAutoLoot(p)
}

// The failures that are about someone else, or about a relationship, reach
// the player and are not reported: they have no reason on purpose
// (MoveBlockReason). The same move, once it can happen, reports nothing
// either: a move that happens is the room view's, not this lane's.
func TestEverydayBlockedMovesAboutOthersAreNotReported(t *testing.T) {
	w, p := newEverydayWorld(t)
	r := &everydayRecorder{}
	text := observeEveryday(w, r)

	// Another player in the next room, which only one character may enter.
	other := NewPlayer(2, "MARKER-OTHER", 1002)
	if err := w.AddPlayer(other); err != nil {
		t.Fatal(err)
	}
	if !w.SetRoomFlagBit(1002, roomFlagTunnel) {
		t.Fatal("setup: room 1002 could not be made a tunnel")
	}
	w.DoMove(p, "north")

	// A charmed character whose master stands beside them.
	other.SetRoom(1001)
	p.SetAffect(affCharm, true)
	p.SetFollowing(other.Name)
	w.DoMove(p, "north")

	// The control: the same move, unobstructed, happens.
	p.SetAffect(affCharm, false)
	p.SetFollowing("")
	if !w.DoMove(p, "north").Success || p.GetRoom() != 1002 {
		t.Fatal("fixture: the unobstructed move north did not happen")
	}

	for _, want := range []string{"There isn't enough room there!", "The thought of leaving your master makes you weep."} {
		if !strings.Contains(text(), want) {
			t.Errorf("fixture: the player was not told %q:\n%s", want, text())
		}
	}
	if len(r.moves) != 0 || len(r.met) != 0 {
		t.Errorf("reported %+v and %+v, want nothing", r.moves, r.met)
	}
}

// A flee attempt, a follower's step, and the exit enter and leave pick
// choose the direction for the character. The player's line for one of
// those names no direction, because the player typed none, so nothing is
// reported for it: a stream line that led with a direction would say what
// the player was never told. Each blocked move reaches the player first.
// The GMCP mirror's door report (DoorShown) is not this lane's, and is
// made as before.
func TestEverydayMovesTheGamePickedAreNotReported(t *testing.T) {
	w, p := newEverydayWorld(t)
	r := &everydayRecorder{}
	text := observeEveryday(w, r)
	told := func(step string, want ...string) {
		t.Helper()
		for _, line := range want {
			if !strings.Contains(text(), line) {
				t.Errorf("fixture: %s did not reach the player: %q\n%s", step, line, text())
			}
		}
		if len(r.moves) != 0 || len(r.met) != 0 {
			t.Fatalf("%s: the game's own choice of direction was reported: moves %+v, doors %+v", step, r.moves, r.met)
		}
	}
	told("to start")

	// Flee: the leg do_flee runs, for the two ways its move can fail here.
	w.DoFleeMove(p, "up")
	told("flee into water", "You need a boat to go there.")
	p.SetMove(0)
	w.DoFleeMove(p, "north")
	told("flee with no move left", "You are too exhausted.")
	// And do_flee itself, from a fighting position: north and up are its
	// only open exits here, and both fail for this player. The stream is
	// fixed so one of its six draws is bound to pick one of them.
	p.SetPosition(combat.PosFighting)
	dprng.ResetStream(1)
	at := len(text())
	w.DoFlee(p)
	fled := text()[at:]
	if !strings.Contains(fled, "You are too exhausted.") && !strings.Contains(fled, "You need a boat to go there.") {
		t.Fatalf("fixture: do_flee chose no open exit, so its leg never ran:\n%s", fled)
	}
	told("do_flee")
	p.SetPosition(combat.PosStanding)

	// A follower's step: the leader moves, the follower has no move left.
	leader := NewPlayer(2, "MARKER-LEADER", 1001)
	leader.SetMove(100)
	if err := w.AddPlayer(leader); err != nil {
		t.Fatal(err)
	}
	p.SetFollowing(leader.Name)
	if !w.DoMove(leader, "north").Success {
		t.Fatal("fixture: the leader did not move")
	}
	told("a follower's step", "You follow ", "You are too exhausted to follow.")
	p.SetFollowing("")

	// The step a follower takes into a door that closed behind the leader:
	// perform_move with the specials flag, as the follower loop calls it.
	performMoveResult(w, p, dirIndex("e"), true, nil)
	told("a follower's step into a closed door", "The gate seems to be closed.")
	if len(r.shown) != 1 || r.shown[0].name != "gate" {
		t.Errorf("the GMCP mirror's door report changed: %+v", r.shown)
	}

	// enter by a door's name, and leave: both pick the exit themselves.
	room := w.GetRoomInWorld(1001)
	up := room.Exits["up"]
	up.Keywords, up.ExitInfo = "gate", parser.ExitIsDoor
	room.Exits["up"] = up
	p.SetMove(100)
	w.DoEnter(p, "gate")
	told("enter by a door's name", "You need a boat to go there.")
	// Leave takes the first open exit out of an indoor room: north, to
	// water now.
	if !w.SetRoomFlagBit(1001, roomFlagIndoors) {
		t.Fatal("setup: room 1001 could not be flagged indoors")
	}
	w.GetRoomInWorld(1002).Sector = SECT_WATER_NOSWIM
	w.DoLeave(p)
	told("leave", "You need a boat to go there.")

	// The control: the same player typing the same direction is reported.
	before := len(r.moves)
	w.DoMove(p, "north")
	if len(r.moves) != before+1 || r.moves[before].dir != "n" || r.moves[before].reason != MoveBlockedBoat {
		t.Errorf("a typed move was not reported: %+v", r.moves[before:])
	}
}
