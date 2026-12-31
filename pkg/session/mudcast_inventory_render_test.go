package session

import (
	"strings"
	"testing"
)

// Layout of the stream's inventory (mudcast_inventory_render.go). This is
// the rendering lane's test: what the list looks like. What is on the list
// is the privacy lane's, and is held to account in mudcast_inventory_test.go.

func TestMUDcastInventoryTextLayout(t *testing.T) {
	// Nothing carried is the inventory command's own wording for it
	// (list_obj_to_char, src/act.informative.c:286).
	for name, entries := range map[string][]mudcastInventoryEntry{"nil": nil, "empty": {}} {
		if got, want := mudcastInventoryText(entries), "You are carrying:\r\nNothing.\r\n"; got != want {
			t.Errorf("%s list = %q, want %q", name, got, want)
		}
	}

	// The command's opening line, then one line per entry: C's Num column
	// (" %2d   ": the count right-aligned in two, as wide as it needs to be
	// past that), the name after it, each line closed with CRLF.
	entries := []mudcastInventoryEntry{
		{Name: "a loaf of bread", Count: 2},
		{Name: "a red potion", Count: 1},
		{Name: mudcastInventoryUnnamed, Count: 1},
		{Name: "a copper coin", Count: 137},
	}
	want := "You are carrying:\r\n" +
		"  2   a loaf of bread\r\n" +
		"  1   a red potion\r\n" +
		"  1   Something.\r\n" +
		" 137   a copper coin\r\n"
	got := mudcastInventoryText(entries)
	if got != want {
		t.Errorf("layout = %q, want %q", got, want)
	}

	// The layout adds nothing a terminal acts on: no escape and no bell,
	// and every line break is CRLF.
	if strings.ContainsAny(got, "\x1b\x07") || strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Errorf("layout carries a control byte: %q", got)
	}

	// A line cannot stand for nothing: a count the projection would never
	// make still names one item.
	if got, want := mudcastInventoryText([]mudcastInventoryEntry{{Name: "a red potion"}}), "You are carrying:\r\n  1   a red potion\r\n"; got != want {
		t.Errorf("zero count laid out as %q, want %q", got, want)
	}
}
