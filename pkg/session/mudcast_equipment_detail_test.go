package session

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// Glow on the stream's equipment lines (mudcast_stats.go): the annotations
// show_obj_to_char appends to a visible item — (blue glow), (yellow glow),
// (glowing) — follow the item's name as they do on the player's screen, by
// the same rule. The other annotations stay off the stream, and an item the
// player cannot see is "Something." and nothing more. Every fixture is
// invented.

// Extra-flag bits of word zero, as pkg/game's itemExtra* name them
// (ITEM_GLOW, ITEM_HUM, ITEM_INVISIBLE, ITEM_MAGIC, ITEM_BLESS). They dress
// fixtures only; every assertion has the player's own line as its control.
const (
	detailFlagGlow      = 0
	detailFlagHum       = 1
	detailFlagInvisible = 5
	detailFlagMagic     = 6
	detailFlagBless     = 8
)

// detailItem is an item with the given extra flags, or none.
func detailItem(vnum int, short string, flags ...int) *game.ObjectInstance {
	mask := 0
	for _, flag := range flags {
		mask |= 1 << uint(flag)
	}
	return game.NewObjectInstance(&parser.Obj{VNum: vnum, Keywords: "trinket", ShortDesc: short, ExtraFlags: [4]int{mask}}, -1)
}

// detailEquipmentFixture is scoreFixture's character, put in the world so
// the equipment command's write reaches a sink. The sink returns every byte
// the game has written to the character since it was last asked.
func detailEquipmentFixture(t *testing.T, m *Manager) (s *Session, playerText func() string) {
	t.Helper()
	s = scoreFixture(t, m)
	if err := m.world.AddPlayer(s.player); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}
	var own strings.Builder
	m.world.MessageSink = func(_ string, message []byte) { own.Write(message) }
	return s, func() string {
		defer own.Reset()
		return own.String()
	}
}

// detailWithheldAnnotations are show_obj_to_char's annotations no stream
// lane has been granted: they state an extra flag, or how the item is worn.
var detailWithheldAnnotations = []string{" (invisible)", " (humming)", " (covered)"}

// detailEquipmentLines is the player's equipment, line by line, with the
// withheld annotations taken out: what the stream's lines should be.
func detailEquipmentLines(playerText string) (lines []string) {
	for line := range strings.SplitSeq(playerText, "\r\n") {
		for _, withheld := range detailWithheldAnnotations {
			line = strings.ReplaceAll(line, withheld, "")
		}
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// The stream's equipment is the player's equipment, line for line, with the
// glow in the player's place and order, whatever the player's detects: the
// two detect-gated glows appear as the player's own affects reveal them,
// and (invisible), (humming) and (covered) never appear at all.
func TestMUDcastStatsEquipmentGlowMatchesPlayerEquipment(t *testing.T) {
	m := makeTestManager(t)
	s, playerSink := detailEquipmentFixture(t, m)
	p := s.player
	for slot, item := range map[game.EquipmentSlot]*game.ObjectInstance{
		game.SlotBody:  detailItem(99021, "a felt vest", detailFlagMagic),
		game.SlotHead:  detailItem(99022, "a blue cap", detailFlagBless),
		game.SlotHands: detailItem(99023, "a silent glove", detailFlagGlow, detailFlagBless, detailFlagMagic),
		game.SlotFeet:  detailItem(99024, "a wet sock", detailFlagHum),
		game.SlotWield: detailItem(99025, "a pale sword", detailFlagGlow),
		game.SlotLegs:  detailItem(99026, "a shadow greave", detailFlagInvisible, detailFlagGlow),
		game.SlotAbout: detailItem(99027, "a grey cloak"),
	} {
		if err := p.Equipment.SetSlot(slot, item); err != nil {
			t.Fatalf("equip slot %d: %v", slot, err)
		}
	}

	compare := func(step string) (playerText, stream string) {
		t.Helper()
		if err := cmdEquipment(s, nil); err != nil {
			t.Fatal(err)
		}
		playerText = playerSink()
		stream, ok := mudcastEventText(mudcastStatsEquipmentText(p))
		if !ok {
			t.Fatalf("%s: the equipment text did not fit one frame", step)
		}
		var got []string
		for line := range strings.SplitSeq(withoutInk(stream), "\r\n") {
			if line = strings.TrimSpace(line); line != "" {
				got = append(got, line)
			}
		}
		if want := detailEquipmentLines(playerText); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: stream lines are not the player's less the withheld annotations\n--- stream ---\n%s\n--- player ---\n%s", step,
				strings.Join(got, "\n"), playerText)
		}
		for _, withheld := range detailWithheldAnnotations {
			if strings.Contains(stream, strings.TrimSpace(withheld)) {
				t.Fatalf("%s: stream carries %q: %q", step, withheld, stream)
			}
		}
		return playerText, stream
	}

	// No detect: only the ungated glow, and the invisible greave unseen.
	playerText, stream := compare("no detect")
	for _, side := range []struct{ text, want string }{
		{stream, "<wielded>            a pale sword (glowing)"},
		{playerText, "<worn on feet>       a wet sock (humming)"},
	} {
		if !strings.Contains(side.text, side.want) {
			t.Fatalf("no detect: %q lacks %q", side.text, side.want)
		}
	}
	// The covered body: the player reads it, the stream does not.
	if want := "<worn on body>       a felt vest (covered)"; !strings.Contains(playerText, want) {
		t.Fatalf("fixture: the player's equipment lacks %q: %q", want, playerText)
	}
	if !strings.Contains(playerText, "<worn on legs>       Something.") || !strings.Contains(stream, "<worn on legs>       Something.") {
		t.Fatalf("an unseen item is not \"Something.\" on both: player %q, stream %q", playerText, stream)
	}

	// Detect alignment: the blessing glows blue, where the player reads it.
	p.SetAffect(detailAffDetectAlign, true)
	playerText, stream = compare("detect alignment")
	for _, side := range []struct{ text, want string }{
		{playerText, "<worn on head>       a blue cap (blue glow)"},
		{stream, "<worn on hands>      a silent glove (blue glow) (glowing)"},
	} {
		if !strings.Contains(side.text, side.want) {
			t.Fatalf("detect alignment: %q lacks %q", side.text, side.want)
		}
	}

	// Detect magic too: all three glows, in C's order.
	p.SetAffect(detailAffDetectMagic, true)
	playerText, stream = compare("both detects")
	const glove = "<worn on hands>      a silent glove (blue glow) (yellow glow) (glowing)"
	if !strings.Contains(playerText, glove) || !strings.Contains(stream, glove) {
		t.Fatalf("both detects: the glove's line is not on both: player %q, stream %q", playerText, stream)
	}
	if want := "<worn on body>       a felt vest (yellow glow) (covered)"; !strings.Contains(playerText, want) {
		t.Fatalf("both detects: the player's equipment lacks %q: %q", want, playerText)
	}
	if want := "<worn on body>       a felt vest (yellow glow)"; !strings.Contains(stream, want) {
		t.Fatalf("both detects: the stream lacks %q: %q", want, stream)
	}

	// Seeing the invisible: the greave is named, and its glow with it; its
	// invisibility is the player's to read.
	p.SetAffect(game.AffDetectInvisible, true)
	playerText, stream = compare("detect invisible")
	if want := "<worn on legs>       a shadow greave (invisible) (glowing)"; !strings.Contains(playerText, want) {
		t.Fatalf("detect invisible: the player's equipment lacks %q: %q", want, playerText)
	}
	if want := "<worn on legs>       a shadow greave (glowing)"; !strings.Contains(stream, want) {
		t.Fatalf("detect invisible: the stream lacks %q: %q", want, stream)
	}
	if got, want := strings.Count(stream, "(glowing)"), 3; got != want {
		t.Fatalf("stream carries %d glows, want %d (the sword, the glove, the greave): %q", got, want, stream)
	}
}

// An item the player cannot see is "Something." on the stream with nothing
// after it — not its glow, which would describe it — and a name that ends
// in a space keeps the game's spacing before the glow.
func TestMUDcastStatsEquipmentGlowNegatives(t *testing.T) {
	m := makeTestManager(t)
	s, playerSink := detailEquipmentFixture(t, m)
	p := s.player

	unseen := detailItem(99031, "a shadow lamp", detailFlagInvisible, detailFlagGlow, detailFlagBless)
	if err := p.Equipment.SetSlot(game.SlotLight, unseen); err != nil {
		t.Fatal(err)
	}
	if got, want := mudcastStatsEquipmentText(p),
		"You are using:\r\n<used as light>      Something.\r\n"; got != want {
		t.Fatalf("unseen item: equipment = %q, want %q", got, want)
	}

	// Seen: the same item, by its name and its glow. Under sanctuary-grade
	// detects the blessing shows too; a detect the player lacks shows
	// nothing.
	p.SetAffect(game.AffDetectInvisible, true)
	if got, want := mudcastStatsEquipmentText(p),
		"You are using:\r\n<used as light>      a shadow lamp (glowing)\r\n"; got != want {
		t.Fatalf("seen item: equipment = %q, want %q", got, want)
	}
	p.SetAffect(detailAffDetectMagic, true) // reveals magic, and the lamp has none
	if strings.Contains(mudcastStatsEquipmentText(p), "glow)") {
		t.Fatalf("detect magic put a glow on an item that is not magic: %q", mudcastStatsEquipmentText(p))
	}
	p.SetAffect(detailAffDetectAlign, true)
	if got, want := mudcastStatsEquipmentText(p),
		"You are using:\r\n<used as light>      a shadow lamp (blue glow) (glowing)\r\n"; got != want {
		t.Fatalf("seen item under detect alignment: equipment = %q, want %q", got, want)
	}

	// A stored name that ends in a space: the game writes the glow after
	// it, two spaces in all, and so does the stream.
	ladle := detailItem(99032, "a blue ladle ", detailFlagGlow)
	if err := p.Equipment.SetSlot(game.SlotWield, ladle); err != nil {
		t.Fatal(err)
	}
	if err := cmdEquipment(s, nil); err != nil {
		t.Fatal(err)
	}
	player := playerSink()
	if want := "<wielded>            a blue ladle  (glowing)\r\n"; !strings.Contains(player, want) {
		t.Fatalf("fixture: the player's equipment lacks %q: %q", want, player)
	}
	stream, _ := mudcastEventText(mudcastStatsEquipmentText(p))
	if !strings.Contains(withoutInk(stream), "<wielded>            a blue ladle  (glowing)\r\n") {
		t.Fatalf("stream lacks the ladle's line as the player reads it: %q", stream)
	}
}

// Through the lane: a stream granted equipment receives the glow, painted
// as the game paints it, in one frame with the listing; the same
// capture publishes nothing without the grant.
func TestMUDcastStatsEquipmentGlowStreamsThroughTheLane(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	s := startLiveMUDcastPair(t, hub, 0, `{}`)
	drainQueued(t, s)
	s.mudcast.mu.Lock()
	s.mudcast.sharing = MUDcastSharing{Equipment: true}
	s.mudcast.mu.Unlock()

	if err := s.player.Equipment.SetSlot(game.SlotWield, detailItem(99025, "a pale sword", detailFlagGlow, detailFlagBless)); err != nil {
		t.Fatal(err)
	}
	s.player.SetAffect(detailAffDetectMagic, true)
	s.player.SetAffect(detailAffDetectAlign, true)
	if err := s.player.Equipment.SetSlot(game.SlotBody, detailItem(99021, "a felt vest", detailFlagMagic, detailFlagHum)); err != nil {
		t.Fatal(err)
	}

	s.captureMUDcastStatsEquipment(s.player)
	stream := detailOutput(t, hub)
	want := "You are using:\r\n" +
		"<worn on body>       a felt vest (\x1b[33myellow glow\x1b[0m)\r\n" +
		"<wielded>            a pale sword (\x1b[34mblue glow\x1b[0m) (\x1b[37mglowing\x1b[0m)\r\n"
	if stream != want {
		t.Fatalf("equipment frame = %q, want %q", stream, want)
	}
	assertStreamTextIsClean(t, "equipment frame", withoutGlowInk(stream))

	// Without the grant the same capture is silent.
	s.mudcast.mu.Lock()
	s.mudcast.sharing = MUDcastSharing{}
	s.mudcast.mu.Unlock()
	s.captureMUDcastStatsEquipment(s.player)
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
}
