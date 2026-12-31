package session

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// padded is a room object's text as list_obj_to_char writes it, for ASCII
// fixtures, where Go's rune width and C's byte width agree.
func padded(text string) string { return fmt.Sprintf("%-63s", text) }

// Every fixture here is invented.

func TestMUDcastRoomTextObjectsLastFoundFirst(t *testing.T) {
	got := withoutInk(mudcastRoomText(&game.RoomView{
		Name:  "Glass Orchard",
		Items: []string{"a tin kite rests here.", "a blue ladle hangs here."},
		// Both lines stand for prototype descriptions (world text).
		ItemSources: worldItemTexts(2),
		Players:     []string{"Quillby"},
		Mobs:        []string{"A moth clerk is standing here."},
	}))
	want := "Glass Orchard\r\n" +
		padded("a blue ladle hangs here.") + "\r\n" +
		padded("a tin kite rests here.") + "\r\n" +
		"Quillby\r\n" +
		"A moth clerk is standing here.\r\n"
	if got != want {
		t.Fatalf("room text = %q, want %q", got, want)
	}
}

// C's %-63s counts bytes: two high bytes that happen to form one UTF-8 rune
// still take two columns, and a long text is neither padded nor cut.
func TestMUDcastRoomTextObjectPaddingCountsBytes(t *testing.T) {
	long := strings.Repeat("k", 70)
	got := mudcastRoomText(&game.RoomView{Items: []string{long, "\xc3\xa9"}, ItemSources: worldItemTexts(2)})
	want := mudcastInkLine(mudcastInkItem, "\xc3\xa9"+strings.Repeat(" ", 61)) + "\r\n" +
		mudcastInkLine(mudcastInkItem, long) + "\r\n"
	if got != want {
		t.Fatalf("room text = %q, want %q", got, want)
	}
}

// Stored spaces survive, every line break is CRLF, each physical line carries
// its own colour, and a trailing break adds no blank line.
func TestMUDcastRoomTextSpacingAndLineBreaks(t *testing.T) {
	got := mudcastRoomText(&game.RoomView{
		Name: " Lantern Stair ",
		Mobs: []string{"  A brass newt dozes.\n\n  It hums.\r\n"},
	})
	want := mudcastInkLine(mudcastInkRoom, " Lantern Stair ") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "  A brass newt dozes.") + "\r\n" +
		"\r\n" +
		mudcastInkLine(mudcastInkOccupant, "  It hums.") + "\r\n"
	if got != want {
		t.Fatalf("room text = %q, want %q", got, want)
	}
}

// The helper's bytes are do_equipment's: the label's padding and the game's
// leading space before "Nothing." are kept, and the styled frame
// (mudcastStatsEquipmentStyled) keeps them too instead of trimming line
// ends. A name is the prototype's as the world file stores it, a trailing
// space included; a name the game rewrote on the instance is not named at
// all (the carried-items lane's rule, mudcastInventoryName; the player's own
// equipment command still shows it).
func TestMUDcastStatsEquipmentTextKeepsNameAsStored(t *testing.T) {
	m := makeTestManager(t)
	s := scoreFixture(t, m)
	ladle := game.NewObjectInstance(&parser.Obj{VNum: 1, ShortDesc: "a blue ladle "}, -1)
	if err := s.player.Equipment.SetSlot(game.SlotWield, ladle); err != nil {
		t.Fatalf("equip: %v", err)
	}
	const want = "You are using:\r\n<wielded>            a blue ladle \r\n"
	if got := mudcastStatsEquipmentText(s.player); got != want {
		t.Fatalf("equipment = %q, want %q", got, want)
	}
	if got := mudcastStatsEquipmentStyled(s.player).text; got != equipmentFrame(want) {
		t.Fatalf("equipment frame = %q, want %q", got, equipmentFrame(want))
	}

	rewritten := &game.ObjectInstance{}
	rewritten.Runtime.ShortDesc = "MARKER-REWRTTEN ladle "
	if err := s.player.Equipment.SetSlot(game.SlotHold, rewritten); err != nil {
		t.Fatalf("equip: %v", err)
	}
	if got, want := mudcastStatsEquipmentText(s.player),
		"You are using:\r\n<wielded>            a blue ladle \r\n<held>               Something.\r\n"; got != want {
		t.Fatalf("equipment with a rewritten name = %q, want %q", got, want)
	}
}
