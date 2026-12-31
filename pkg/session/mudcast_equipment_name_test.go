package session

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// The name the equipment stream gives a worn item (mudcast_stats.go,
// mudcastStatsEquipmentName). The player's equipment names an item by the
// instance's short description as it stands, and the game rewrites that field
// at run time with text the stream has no category for: the mold skill (an
// immortal's command) writes the player's own words into it, an item takes its
// wearer's name, and money, corpses and mail are made without a prototype.
// The stream names an item by its prototype's short description, and only
// while nothing has rewritten the instance's name — the inventory stream's
// rule — and names nothing else.
//
// Everything here is invented. Every name the stream must not carry begins
// with "MARKER-" or is listed in nameMarkers, so one scan of a frame finds any
// that leaked; each is made by the game's own code for it (the mold and wear
// commands, NameEquippedObject, SetLiveShortDesc, CreateMailObject) or in the
// shape that code makes it; and each is first shown to be on the player's own
// equipment, so a test cannot pass because the fixture never held it.

// Extra-flag and wear-flag bits of word zero, as pkg/game names them
// (ITEM_GLOW, ITEM_INVISIBLE, ITEM_TAKE_NAME; ITEM_WEAR_TAKE and one wear
// position each). They dress fixtures only; every assertion has the player's
// own equipment as its control.
const (
	nameFlagGlow      = 1 << 0
	nameFlagInvisible = 1 << 5
	nameFlagTakeName  = 1 << 17

	nameWearTake  = 1 << 0
	nameWearBody  = 1 << 3
	nameWearWield = 1 << 13
	nameRoomDark  = 0 // ROOM_DARK, the first room bit
)

// nameMarkers are never on the stream: the names the game wrote at run time,
// the objects made without a prototype, and the prototype names of items
// whose name was rewritten (the stream falls back to neither).
var nameMarkers = []string{
	"MARKER-MOLD",   // the mold skill wrote the player's words into the name
	"MARKER-WEARER", // the player whose name an item took when it was worn
	"Walker's",      // the broadcaster's own name, on the item that took it
	"MARKER-STAFF",  // the builder's string command
	"MARKER-SCRIPT", // a script's table_to_obj
	"MARKER-PLAYER", // the character a corpse and a severed head are named after
	"MARKER-BLANK",  // the instance's name, on an item whose prototype has none
	"MARKER-2ND",    // the second line of a stored name
	"MARKER-MAIL",   // the text of a mail
	"MARKER-HIDDEN", // the prototype name of an item the player cannot see

	"a piece of mail",  // a mail: made without a prototype
	"gold coins",       // money: made without a prototype, and wealth is score_full's
	"the corpse of",    // a corpse: made without a prototype
	"a generic object", // what the game calls a nameless object: not a world name

	// The prototypes' names of items whose name was rewritten.
	"a signet ring", "a silent glove", "a leather vambrace", "a pale head", "a longsword",
}

// nameWorldItem is an item of an invented prototype: the stored short
// description byte for byte, the keywords and the flags.
func nameWorldItem(vnum int, short, keywords string, extra, wear int) *game.ObjectInstance {
	return game.NewObjectInstance(&parser.Obj{
		VNum: vnum, Keywords: keywords, ShortDesc: short, Weight: 1,
		ExtraFlags: [4]int{extra}, WearFlags: [4]int{wear},
	}, -1)
}

// nameSession is a session playing in the world, in a room that is lit
// whatever the game clock says, so the player's own command output can be
// read back (playerText) and what the player can see does not depend on
// when the test runs.
func nameSession(t *testing.T) *Session {
	t.Helper()
	s := newGMCPSession(t)
	registerInWorld(t, s)
	room := s.manager.world.GetRoomInWorld(1001)
	if room == nil {
		t.Fatal("fixture room 1001 is missing")
	}
	room.Sector = game.SECT_INSIDE
	// Ordinary stats. A new character's are zero, and the game answers a
	// zeroed one on every equip with check_for_bad_stats' line, and a zeroed
	// strength with "It is too heavy for you to use."
	for _, stat := range []string{"STR", "DEX", "INT", "WIS", "CON", "CHA"} {
		s.player.SetStat(stat, 14)
	}
	s.player.AffectTotal()
	s.player.Inventory.SetCapacity(18, 0, 18, 10)
	return s
}

// nameImmortalSession is nameSession for an immortal. mold is an immortal's
// command (LVL_IMMORT in C's table, src/interpreter.c:551; a mortal who types
// it reads "Huh?!?"), so it is the body the mold path needs.
func nameImmortalSession(t *testing.T) *Session {
	t.Helper()
	s := nameSession(t)
	s.player.Level = game.LVL_IMMORT
	return s
}

// nameCarry puts an item in p's hands.
func nameCarry(t *testing.T, p *game.Player, item *game.ObjectInstance, what string) {
	t.Helper()
	if err := p.Inventory.AddItem(item); err != nil {
		t.Fatalf("carry %s: %v", what, err)
	}
}

// nameCommand is a line the player types.
func nameCommand(t *testing.T, s *Session, line string) {
	t.Helper()
	if err := ExecuteCommand(s, line, nil); err != nil {
		t.Fatalf("%s: %v", line, err)
	}
}

// nameWornIn fails unless item is what s's player wears in slot.
func nameWornIn(t *testing.T, s *Session, slot game.EquipmentSlot, item *game.ObjectInstance, what string) {
	t.Helper()
	if worn, ok := s.player.Equipment.GetItemInSlot(slot); !ok || worn != item {
		t.Fatalf("fixture: %q is not worn in slot %d", what, slot)
	}
}

// nameMolded is an item an immortal molded and then wore, by the two
// commands: the mold skill makes the description the item's name and the new
// word a keyword (game.DoMold), and wear equips it.
func nameMolded(t *testing.T, s *Session, slot game.EquipmentSlot, word, desc string, wear int) *game.ObjectInstance {
	t.Helper()
	if s.player.Level < game.LVL_IMMORT {
		t.Fatal("fixture: a mortal cannot type mold; use nameImmortalSession")
	}
	clay := nameWorldItem(93999, "a lump of clay", "lump clay", 0, nameWearTake|wear)
	nameCarry(t, s.player, clay, "clay")
	nameCommand(t, s, "mold clay "+word+" "+desc)
	if got := clay.GetShortDesc(); got != desc {
		t.Fatalf("fixture: the mold left the name %q, want %q", got, desc)
	}
	nameCommand(t, s, "wear "+word)
	nameWornIn(t, s, slot, clay, word)
	return clay
}

// nameTaken is an item with ITEM_TAKE_NAME that the player wore by the wear
// command, so it carries the player's name (game.NameEquippedObject).
func nameTaken(t *testing.T, s *Session, slot game.EquipmentSlot, word string, wear int) *game.ObjectInstance {
	t.Helper()
	// Wielding needs a strength: the fixture's is 14 after AffectTotal.
	if s.player.MaxWieldWeight() < 1 {
		t.Fatalf("fixture: the player cannot wield a weight-1 item (max %d)", s.player.MaxWieldWeight())
	}
	item := nameWorldItem(93998, "a "+word, word, nameFlagTakeName, nameWearTake|wear)
	nameCarry(t, s.player, item, word)
	nameCommand(t, s, "wear "+word)
	nameWornIn(t, s, slot, item, word)
	return item
}

// assertNameStreamCarriesNoMarker fails if any marker is in streamText.
func assertNameStreamCarriesNoMarker(t *testing.T, streamText, what string) {
	t.Helper()
	plain := mudcastSanitize(streamText)
	for _, marker := range nameMarkers {
		if strings.Contains(plain, marker) {
			t.Errorf("%s: the stream carries %q:\n%s", what, marker, plain)
		}
	}
}

// nameWorn is one item the player wears.
type nameWorn struct {
	slot game.EquipmentSlot
	item *game.ObjectInstance
}

// nameWornFixture puts on s's player one item of every kind of name a worn
// item can have, and returns them in the order the equipment lists them.
func nameWornFixture(t *testing.T, s *Session) []nameWorn {
	t.Helper()
	p, w := s.player, s.manager.world
	var worn []nameWorn
	put := func(slot game.EquipmentSlot, item *game.ObjectInstance, what string) {
		t.Helper()
		if err := p.Equipment.SetSlot(slot, item); err != nil {
			t.Fatalf("put on %s: %v", what, err)
		}
		worn = append(worn, nameWorn{slot, item})
	}

	// Two the player put on by the commands: the mold skill's text (an
	// immortal's: mold is LVL_IMMORT), and the name an item takes from the
	// player who wears it.
	molded := nameMolded(t, s, game.SlotBody, "dragon", "MARKER-MOLD a tiny dragon", nameWearBody)
	taken := nameTaken(t, s, game.SlotWield, "longsword", nameWearWield)

	// An item carrying the name NameEquippedObject writes for the player who
	// wore it, here put straight into the slot so it keeps that player's name.
	// Worn by a command it would take the broadcaster's own, as the longsword
	// below does; a carried one keeps its first owner's until it is worn again.
	ring := nameWorldItem(93002, "a signet ring", "ring signet", nameFlagTakeName|nameFlagGlow, 0)
	game.NameEquippedObject(game.NewPlayer(2, "MARKER-WEARER", 1001), ring)

	// An item whose prototype has no name, given one on the instance.
	blank := nameWorldItem(93003, " \t ", "pendant", 0, 0)
	blank.Runtime.ShortDesc = "MARKER-BLANK pendant"

	// A severed head, as performBehead makes it (pkg/game/skill_special.go):
	// from a prototype, with its name rewritten as it is made.
	head := nameWorldItem(93004, "a pale head", "head", 0, 0)
	head.Runtime.Keywords = "head"
	head.Runtime.ShortDesc = "a bloody head ripped from the corpse of MARKER-PLAYER"

	// An object with neither a prototype nor a name.
	bare := &game.ObjectInstance{}

	// A delivered mail, made by the game without a prototype.
	mail := w.CreateMailObject(p, "MARKER-MAIL meet me at midnight")

	// The builder's string command on a live instance.
	glove := nameWorldItem(93006, "a silent glove", "glove silent", nameFlagGlow, 0)
	glove.SetLiveShortDesc("MARKER-STAFF glove")

	// A script's table_to_obj writes this field (pkg/game/world_bridge.go).
	vambrace := nameWorldItem(93007, "a leather vambrace", "vambrace", 0, 0)
	vambrace.Runtime.ShortDescOverride = "MARKER-SCRIPT vambrace"

	// A world name that would not stay on one line as it is stored.
	shield := nameWorldItem(93008, "a round shield\r\nMARKER-2ND LINE", "shield round", 0, 0)

	// A world name the file stores with a trailing space.
	cloak := nameWorldItem(93009, "a grey cloak ", "cloak grey", nameFlagGlow, 0)

	// A world name the file stores with a line break at its end: the player
	// reads it on a line of its own and an empty one after.
	greave := nameWorldItem(93010, "a felt greave\r\n", "greave", 0, 0)

	// A money pile, in the shape createMoneyObject makes it
	// (pkg/game/death.go): no prototype, and a name that says how much.
	money := &game.ObjectInstance{VNum: -1, CustomData: map[string]any{"is_money": true, "money_amount": 4242}}
	money.Runtime.Name, money.Runtime.Keywords = "coins gold", "coins gold"
	money.Runtime.ShortDesc = "a big pile of gold coins"

	// A corpse, in the shape makeCorpse makes it (pkg/game/death.go).
	corpse := &game.ObjectInstance{VNum: -1}
	corpse.Runtime.Keywords = "MARKER-PLAYER corpse"
	corpse.Runtime.ShortDesc = "the corpse of MARKER-PLAYER"

	// An ordinary item the player cannot see.
	veil := nameWorldItem(93013, "a MARKER-HIDDEN veil", "veil", nameFlagInvisible|nameFlagGlow, 0)

	put(game.SlotLight, nameWorldItem(93001, "a brass lantern", "lantern brass", nameFlagGlow, 0), "lantern")
	put(game.SlotFingerR, ring, "ring")
	put(game.SlotNeck1, blank, "pendant")
	worn = append(worn, nameWorn{game.SlotBody, molded})
	put(game.SlotHead, head, "head")
	put(game.SlotLegs, bare, "nameless object")
	put(game.SlotFeet, mail, "mail")
	put(game.SlotHands, glove, "glove")
	put(game.SlotArms, vambrace, "vambrace")
	put(game.SlotShield, shield, "shield")
	put(game.SlotAbout, cloak, "cloak")
	put(game.SlotWristR, money, "money")
	worn = append(worn, nameWorn{game.SlotWield, taken})
	put(game.SlotHold, corpse, "corpse")
	put(game.SlotAblegs, greave, "greave")
	put(game.SlotFace, veil, "veil")

	// One item per slot, in the order the equipment lists them.
	for i := 1; i < len(worn); i++ {
		if worn[i-1].slot >= worn[i].slot {
			t.Fatalf("fixture: slot %d repeats or follows slot %d", worn[i].slot, worn[i-1].slot)
		}
	}
	return worn
}

// nameStreamText is nameWornFixture as the stream lists it: C's WEAR_ order,
// the two items with a world name named as the world file stores them, with
// their glow, and every other item "Something." — fourteen of them.
const nameStreamText = "You are using:\r\n" +
	"<used as light>      a brass lantern (glowing)\r\n" +
	"<worn on finger>     Something.\r\n" +
	"<worn around neck>   Something.\r\n" +
	"<worn on body>       Something.\r\n" +
	"<worn on head>       Something.\r\n" +
	"<worn on legs>       Something.\r\n" +
	"<worn on feet>       Something.\r\n" +
	"<worn on hands>      Something.\r\n" +
	"<worn on arms>       Something.\r\n" +
	"<worn as shield>     Something.\r\n" +
	"<worn about body>    a grey cloak  (glowing)\r\n" +
	"<worn around wrist>  Something.\r\n" +
	"<wielded>            Something.\r\n" +
	"<held>               Something.\r\n" +
	"<worn about legs>    Something.\r\n" +
	"<worn on face>       Something.\r\n"

// TestMUDcastStatsEquipmentNamesOnlyThePrototype: the player's equipment
// shows every name — the mold skill's text, a wearer's name, a mail, a
// corpse — and the stream shows only the two world names, exactly as the
// world file stores them and with their glow; every other item is
// "Something.". The broadcaster is an immortal, since mold is one's command.
func TestMUDcastStatsEquipmentNamesOnlyThePrototype(t *testing.T) {
	s := nameImmortalSession(t)
	p := s.player
	worn := nameWornFixture(t, s)
	if len(worn) != 16 {
		t.Fatalf("fixture: %d items worn, want 16", len(worn))
	}

	// Where the fixture has to reach: the player's own equipment, printed by
	// the equipment command. Each item is there under its label, by the name
	// the game gives it, in the order above.
	playerText(t, s) // the mold and wear messages
	nameCommand(t, s, "equipment")
	player := playerText(t, s)
	last := -1
	for _, one := range worn {
		label := mudcastStatsWearWhere[one.slot]
		shown := one.item.GetShortDesc()
		if !game.ChCanSeeObj(p, one.item) {
			shown = "Something."
		}
		if !strings.Contains(player, label+shown) {
			t.Errorf("fixture does not reach the player's equipment: %q is missing from\n%s", label+shown, player)
		}
		if at := strings.Index(player, label); at < last {
			t.Errorf("fixture: slot %d comes before the last item on the player's list:\n%s", one.slot, player)
		} else {
			last = at
		}
	}
	for _, custom := range []string{
		"MARKER-MOLD a tiny dragon", "MARKER-WEARER's ring signet", "Walker's longsword",
		"MARKER-STAFF glove", "MARKER-SCRIPT vambrace", "MARKER-BLANK pendant", "MARKER-2ND LINE",
		"corpse of MARKER-PLAYER", "a piece of mail", "a big pile of gold coins", "a generic object",
		"<worn about legs>    a felt greave\r\n\r\n", // the stored line break, on the player's screen
	} {
		if !strings.Contains(player, custom) {
			t.Errorf("fixture: the player's equipment does not show the custom name %q:\n%s", custom, player)
		}
	}

	// The stream: the whole listing, exactly.
	if got, want := mudcastStatsEquipmentText(p), nameStreamText; got != want {
		t.Fatalf("equipment text = %q, want %q", got, want)
	}
	// Five items glow; the stream says so for the two it names, and every
	// other line is "Something.".
	if got, want := strings.Count(nameStreamText, "Something."), len(worn)-2; got != want {
		t.Fatalf("fixture: %d unnamed lines, want %d", got, want)
	}
	if got, want := strings.Count(nameStreamText, "(glowing)"), 2; got != want {
		t.Fatalf("stream carries %d glows, want %d: %q", got, want, nameStreamText)
	}
	assertNameStreamCarriesNoMarker(t, nameStreamText, "equipment text")

	frame, ok := mudcastEventText(MUDcastEventEquipment, mudcastStatsEquipmentText(p))
	if !ok {
		t.Fatal("the equipment text did not fit one frame")
	}
	assertNameStreamCarriesNoMarker(t, frame, "equipment frame")
	assertStreamTextIsClean(t, "equipment frame", withoutInk(frame))
}

// TestMUDcastStatsEquipmentUnseenItemsAreSomething: an item the player cannot
// see is "Something." on the stream, whatever its name would have been — the
// prototype's own, the mold skill's text, a wearer's name — and its glow does
// not follow. The rule is the game's own visibility, so it holds for an
// invisible item, for a blind player and for a dark room alike; and once the
// player can see the items, each is named or left unnamed by the same rule
// as before.
func TestMUDcastStatsEquipmentUnseenItemsAreSomething(t *testing.T) {
	s := nameSession(t)
	p, w := s.player, s.manager.world

	ordinary := nameWorldItem(93021, "a MARKER-HIDDEN lantern", "lantern", nameFlagInvisible|nameFlagGlow, 0)
	// Molded while it could be seen, then made invisible, as a spell or a
	// builder would (the function behind the immortal's mold command).
	molded := nameWorldItem(93022, "a lump of clay", "lump clay", 0, 0)
	nameCarry(t, p, molded, "clay")
	if res := game.DoMold(p, "clay", "dragon", "MARKER-MOLD dragon"); !res.Success {
		t.Fatalf("mold: %s", res.MessageToCh)
	}
	molded.SetExtraFlag(0, 5) // ITEM_INVISIBLE
	taken := nameWorldItem(93023, "a longsword", "longsword", nameFlagInvisible|nameFlagTakeName, 0)
	game.NameEquippedObject(game.NewPlayer(2, "MARKER-WEARER", 1001), taken)
	mail := w.CreateMailObject(p, "MARKER-MAIL text")
	mail.SetExtraFlag(0, 5) // ITEM_INVISIBLE
	items := []nameWorn{
		{game.SlotLight, ordinary},
		{game.SlotFingerR, taken},
		{game.SlotBody, molded},
		{game.SlotFeet, mail},
	}
	for _, one := range items {
		if err := p.Equipment.SetSlot(one.slot, one.item); err != nil {
			t.Fatalf("equip slot %d: %v", one.slot, err)
		}
	}

	const unnamed = "You are using:\r\n" +
		"<used as light>      Something.\r\n" +
		"<worn on finger>     Something.\r\n" +
		"<worn on body>       Something.\r\n" +
		"<worn on feet>       Something.\r\n"

	// allUnseen fails unless the game keeps all four from the player and the
	// stream names none of them.
	allUnseen := func(why string) {
		t.Helper()
		for _, one := range items {
			if game.ChCanSeeObj(p, one.item) {
				t.Fatalf("fixture: %s, the player can see %q", why, one.item.GetShortDesc())
			}
		}
		if got := mudcastStatsEquipmentText(p); got != unnamed {
			t.Fatalf("%s: equipment text = %q, want %q", why, got, unnamed)
		}
	}

	// Invisible, and not detected.
	allUnseen("invisible")
	nameCommand(t, s, "equipment")
	if player := playerText(t, s); strings.Count(player, "Something.") != len(items) {
		t.Fatalf("fixture: the player's own equipment does not say \"Something.\" four times:\n%s", player)
	}

	// The player detects the invisible: the lantern is named, with its glow;
	// the other three are seen and still not named, because a seen item is
	// named by its prototype and only while nothing rewrote the name.
	p.SetAffect(game.AffDetectInvisible, true)
	for _, one := range items {
		if !game.ChCanSeeObj(p, one.item) {
			t.Fatalf("fixture: under detect invisible the player cannot see %q", one.item.GetShortDesc())
		}
	}
	if got, want := mudcastStatsEquipmentText(p),
		"You are using:\r\n"+
			"<used as light>      a MARKER-HIDDEN lantern (glowing)\r\n"+
			"<worn on finger>     Something.\r\n"+
			"<worn on body>       Something.\r\n"+
			"<worn on feet>       Something.\r\n"; got != want {
		t.Fatalf("seen: equipment text = %q, want %q", got, want)
	}
	nameCommand(t, s, "equipment")
	if player := playerText(t, s); !strings.Contains(player, "MARKER-MOLD dragon") || !strings.Contains(player, "MARKER-WEARER's longsword") {
		t.Fatalf("fixture: the player's equipment does not show the custom names:\n%s", player)
	}

	// Blinded, the player sees none of them again; so does the stream.
	p.SetAffect(game.AffBlind, true)
	allUnseen("blind")
	p.SetAffect(game.AffBlind, false)

	// A dark room: the game's LIGHT_OK, and the stream's rule with it.
	if !w.SetRoomFlagBit(1001, nameRoomDark) {
		t.Fatal("setup: room 1001 could not be made dark")
	}
	allUnseen("dark room")
}

// TestMUDcastStatsEquipmentNameRule: the gate itself, one item per way a
// name can be anything but world text, each made the way the game makes it.
// It is the inventory stream's gate and the game's visibility, nothing else;
// and a world name is given as the world file stores it.
func TestMUDcastStatsEquipmentNameRule(t *testing.T) {
	w := makeTestManager(t).world
	seer := game.NewPlayer(1, "Seer", 1001)
	byProto := func(short string) *game.ObjectInstance { return nameWorldItem(1, short, "trinket", 0, 0) }

	// The real mold skill, the function behind the immortal's mold command, on
	// a carried lump of clay.
	molder := game.NewPlayer(1, "Molder", 1001)
	molder.Inventory.SetCapacity(18, 0, 18, 10)
	clay := nameWorldItem(2, "a lump of clay", "lump clay", 0, 0)
	nameCarry(t, molder, clay, "clay")
	if res := game.DoMold(molder, "clay", "dragon", "MARKER-MOLD dragon"); !res.Success {
		t.Fatalf("mold: %s", res.MessageToCh)
	}
	// The real name-taker, for another player's worn item.
	taken := nameWorldItem(3, "a longsword", "longsword", nameFlagTakeName, 0)
	game.NameEquippedObject(game.NewPlayer(2, "MARKER-WEARER", 1001), taken)
	// The builder's string command on a live instance.
	retitled := nameWorldItem(4, "a longsword", "longsword", 0, 0)
	retitled.SetLiveShortDesc("MARKER-STAFF sword")
	// A script's table_to_obj (pkg/game/world_bridge.go) writes this field.
	scripted := nameWorldItem(5, "a longsword", "longsword", 0, 0)
	scripted.Runtime.ShortDescOverride = "MARKER-SCRIPT sword"
	// Synthetic objects, as pkg/game/death.go and mail.go make them.
	mail := w.CreateMailObject(game.NewPlayer(3, "Reader", 1001), "MARKER-MAIL text")
	money := &game.ObjectInstance{VNum: -1}
	money.Runtime.ShortDesc = "a big pile of gold coins"
	corpse := &game.ObjectInstance{VNum: -1}
	corpse.Runtime.ShortDesc = "the corpse of MARKER-PLAYER"
	// An item the seer cannot see.
	invisible := nameWorldItem(6, "a lantern", "lantern", nameFlagInvisible, 0)

	for name, tc := range map[string]struct {
		item *game.ObjectInstance
		want string
		ok   bool
	}{
		"nil item":                  {nil, "", false},
		"no prototype, no name":     {&game.ObjectInstance{}, "", false},
		"no prototype, mail":        {mail, "", false},
		"no prototype, money":       {money, "", false},
		"no prototype, corpse":      {corpse, "", false},
		"unnamed prototype":         {byProto(""), "", false},
		"blank prototype":           {byProto(" \t "), "", false},
		"prototype name":            {byProto("a loaf of bread"), "a loaf of bread", true},
		"stored as the file has it": {byProto("  a loaf of bread "), "  a loaf of bread ", true},
		"stored with tabs":          {byProto("a\tbread\t"), "a\tbread\t", true},
		"stored line feed after":    {byProto("a loaf of bread\n"), "", false},
		"stored line feed before":   {byProto("\na loaf of bread"), "", false},
		"stored carriage return":    {byProto("a loaf of bread\r"), "", false},
		"stored form feed":          {byProto("a loaf of bread\f"), "", false},
		"two lines":                 {byProto("a bread\r\nMARKER second line"), "", false},
		"escape sequence":           {byProto("a bread\x1b[31m"), "", false},
		"NUL":                       {byProto("a bread\x00"), "", false},
		"DEL":                       {byProto("a bread\x7f"), "", false},
		"C1 byte":                   {byProto("a bread\x9b"), "", false},
		"molded":                    {clay, "", false},
		"took a wearer's name":      {taken, "", false},
		"staff string command":      {retitled, "", false},
		"script name":               {scripted, "", false},
		"invisible, not detected":   {invisible, "", false},
	} {
		got, ok := mudcastStatsEquipmentName(seer, tc.item)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: mudcastStatsEquipmentName = %q, %v; want %q, %v", name, got, ok, tc.want, tc.ok)
		}
		// It is the inventory stream's name rule under the game's visibility,
		// and nothing of its own but the one line a name must stay on: whatever
		// it names is the prototype's name, as stored.
		_, world := mudcastInventoryName(tc.item)
		seen := game.ChCanSeeObj(seer, tc.item)
		oneLine := tc.item != nil && tc.item.Prototype != nil && !mudcastMultiline(tc.item.Prototype.ShortDesc)
		if ok != (world && seen && oneLine) || (ok && strings.TrimSpace(got) != strings.TrimSpace(tc.item.Prototype.ShortDesc)) {
			t.Errorf("%s: not the inventory rule under visibility (inventory name %v, seen %v, got %q)", name, world, seen, got)
		}
	}
	// Each rewritten item has a name all the same, and it is not its
	// prototype's: that is why the stream does not restate the field.
	for name, item := range map[string]*game.ObjectInstance{
		"molded": clay, "took a wearer's name": taken, "staff string command": retitled, "script name": scripted,
	} {
		if shown := item.GetShortDesc(); shown == "" || shown == item.Prototype.ShortDesc {
			t.Errorf("fixture %q does not rewrite the name: %q", name, shown)
		}
	}

	// No player: no name.
	if _, ok := mudcastStatsEquipmentName(nil, byProto("a loaf of bread")); ok {
		t.Error("no player: an item was named")
	}
	// Seeing the invisible, by the game's rule: named.
	seer.SetAffect(game.AffDetectInvisible, true)
	if got, ok := mudcastStatsEquipmentName(seer, invisible); !ok || got != "a lantern" {
		t.Errorf("under detect invisible: mudcastStatsEquipmentName = %q, %v; want %q, true", got, ok, "a lantern")
	}
	// A blind player: nothing, not even what a moment ago was named.
	seer.SetAffect(game.AffBlind, true)
	for _, item := range []*game.ObjectInstance{invisible, byProto("a loaf of bread")} {
		if _, ok := mudcastStatsEquipmentName(seer, item); ok {
			t.Errorf("a blind player was given the name of %q", item.GetShortDesc())
		}
	}
}

// TestMUDcastStatsEquipmentMoldIsAnImmortalsCommand: which bodies can put
// their own words into a worn item's name. mold is LVL_IMMORT in C's table
// (src/interpreter.c:551): a mortal who types it reads "Huh?!?" and the clay
// keeps its world name; an immortal's mold is the path the fixtures above
// use. (pkg/session's commands_test.go pins the gate itself.)
func TestMUDcastStatsEquipmentMoldIsAnImmortalsCommand(t *testing.T) {
	const line = "mold clay dragon MARKER-MOLD a tiny dragon"
	const carried = "a lump of clay"

	mortal := nameSession(t)
	clay := nameWorldItem(93999, carried, "lump clay", 0, 0)
	nameCarry(t, mortal.player, clay, "clay")
	nameCommand(t, mortal, line)
	if player := playerText(t, mortal); player != "Huh?!?\r\n" {
		t.Fatalf("a mortal typed mold and read %q", player)
	}
	if got, ok := mudcastStatsEquipmentName(mortal.player, clay); !ok || got != carried {
		t.Fatalf("after a mortal's mold: name = %q, %v; want %q, true", got, ok, carried)
	}

	immortal := nameImmortalSession(t)
	clay = nameWorldItem(93999, carried, "lump clay", 0, 0)
	nameCarry(t, immortal.player, clay, "clay")
	nameCommand(t, immortal, line)
	if player := playerText(t, immortal); !strings.Contains(player, "The material magically hardens when you create MARKER-MOLD a tiny dragon.") {
		t.Fatalf("an immortal typed mold and read %q", player)
	}
	if _, ok := mudcastStatsEquipmentName(immortal.player, clay); ok {
		t.Fatalf("the mold's text is the stream's name for %q", clay.GetShortDesc())
	}
}

// TestMUDcastStatsEquipmentNameStreamsThroughTheLane: on the path a player
// types, a stream granted equipment receives one frame that says
// "Something." where the player reads the mold skill's text, a wearer's name
// and a mail, and the world name where the player reads one; no frame of any
// kind carries a custom name. The player's own equipment bytes are the same
// with the stream live as without it, and the same command is silent without
// the grant. The broadcaster is an immortal, since mold is one's command.
func TestMUDcastStatsEquipmentNameStreamsThroughTheLane(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	s := nameImmortalSession(t)
	t.Cleanup(s.closeMUDcast)
	p := s.player
	nameMolded(t, s, game.SlotBody, "dragon", "MARKER-MOLD a tiny dragon", nameWearBody)
	nameTaken(t, s, game.SlotWield, "longsword", nameWearWield)
	dress := func(slot game.EquipmentSlot, item *game.ObjectInstance, what string) {
		t.Helper()
		if err := p.Equipment.SetSlot(slot, item); err != nil {
			t.Fatalf("put on %s: %v", what, err)
		}
	}
	dress(game.SlotFeet, s.manager.world.CreateMailObject(p, "MARKER-MAIL meet me at midnight"), "mail")
	dress(game.SlotFace, nameWorldItem(93031, "a MARKER-HIDDEN veil", "veil", nameFlagInvisible, 0), "veil")
	dress(game.SlotLight, nameWorldItem(93032, "a brass lantern", "lantern brass", nameFlagGlow, 0), "lantern")

	// The player's equipment with no stream live.
	playerText(t, s) // the mold and wear messages
	nameCommand(t, s, "equipment")
	before := playerText(t, s)
	for _, custom := range []string{"MARKER-MOLD a tiny dragon", "Walker's longsword", "a piece of mail", "Something."} {
		if !strings.Contains(before, custom) {
			t.Fatalf("fixture does not reach the player's equipment: %q is missing from\n%s", custom, before)
		}
	}

	if status := pairMUDcastSession(t, hub, s, policyTestSharing); !strings.Contains(status, `"equipment":true`) {
		t.Fatalf("stream not granted equipment: %s", status)
	}

	// The same command, the same bytes to the player, and one frame to the
	// stream.
	nameCommand(t, s, "equipment")
	if after := playerText(t, s); after != before {
		t.Fatalf("the player's equipment bytes changed under a live stream\n--- with stream ---\n%s\n--- without ---\n%s", after, before)
	}
	const want = "\x1b[32mYou are using:\x1b[0m\r\n" +
		"\x1b[32m<used as light>      a brass lantern (glowing)\x1b[0m\r\n" +
		"\x1b[32m<worn on body>       Something.\x1b[0m\r\n" +
		"\x1b[32m<worn on feet>       Something.\x1b[0m\r\n" +
		"\x1b[32m<wielded>            Something.\x1b[0m\r\n" +
		"\x1b[32m<worn on face>       Something.\x1b[0m\r\n"
	frame := waitMUDcastOutput(t, hub)
	if frame != want {
		t.Fatalf("equipment frame = %q, want %q", frame, want)
	}
	assertStreamTextIsClean(t, "equipment frame", withoutInk(frame))
	assertNoMUDcastOutput(t, hub, "one command is one frame")

	// No frame of any kind, from the pairing to now, carries a custom name.
	for _, f := range hub.framesSnapshot() {
		assertNameStreamCarriesNoMarker(t, string(f.Data), "frame "+f.Code)
	}

	// Without the grant the same command reaches the player and not the stream.
	s.mudcast.mu.Lock()
	s.mudcast.sharing = MUDcastSharing{}
	s.mudcast.mu.Unlock()
	nameCommand(t, s, "equipment")
	if after := playerText(t, s); after != before {
		t.Fatalf("without the grant the player's equipment bytes changed:\n%s", after)
	}
	assertNoMUDcastOutput(t, hub, "without the grant")
}
