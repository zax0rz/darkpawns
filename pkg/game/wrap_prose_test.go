package game

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/parser"
)

func TestWrapProseANSIUnchangedWhenUnsetOrWide(t *testing.T) {
	src := "   This busy square lies in the heart of the city.  Travelers come from\r\nmiles around to drink from the magical \x1b[0;1mfountain\x1b[0m here and explore the\r\nsplendors of the surrounding streets.\r\n "
	for _, cols := range []int{0, -1, 76, 80, 120} {
		if got := WrapProseANSI(src, cols); got != src {
			t.Fatalf("WrapProseANSI(cols=%d) mutated text:\ngot:  %q\nwant: %q", cols, got, src)
		}
	}
}

func TestWrapProseANSIWrapsAtWordBoundariesPreservingANSI(t *testing.T) {
	src := "   This busy square lies in the heart of the city.  Travelers come from\r\nmiles around to drink from the magical \x1b[0;1mfountain\x1b[0m here and explore the\r\nsplendors of the surrounding streets.\r\n "
	got := WrapProseANSI(src, 46)

	if !strings.HasSuffix(got, "\r\n ") {
		t.Fatalf("expected trailing CRLF+space preserved, got %q", got)
	}
	if !strings.Contains(got, "\x1b[0;1mfountain\x1b[0m") {
		t.Fatalf("expected ANSI bold sequence preserved intact, got %q", got)
	}

	body := strings.TrimSuffix(got, "\r\n ")
	lines := strings.Split(body, "\r\n")
	if len(lines) < 4 {
		t.Fatalf("expected wrapped lines at 46 cols, got %d lines: %q", len(lines), lines)
	}
	if !strings.HasPrefix(lines[0], "   This busy") {
		t.Fatalf("expected leading 3-space indent preserved, got %q", lines[0])
	}
	for i, line := range lines {
		plain := stripANSI(line)
		if len(plain) > 46 {
			t.Errorf("line %d exceeds 46 visible cols (%d): %q", i, len(plain), plain)
		}
	}
}

func TestWrapProseANSIPreservesParagraphBreaks(t *testing.T) {
	src := "First paragraph with enough words to wrap cleanly across two lines at forty-six columns.\r\n\r\nSecond paragraph also wraps cleanly at forty-six columns.\r\n"
	got := WrapProseANSI(src, 46)
	if !strings.Contains(got, "\r\n\r\n") {
		t.Fatalf("expected blank paragraph separator preserved, got %q", got)
	}
	for i, line := range strings.Split(strings.TrimSuffix(got, "\r\n"), "\r\n") {
		if len(stripANSI(line)) > 46 {
			t.Errorf("line %d exceeds 46 cols: %q", i, line)
		}
	}
}

func TestWrapProseANSIPreservesZone183Map(t *testing.T) {
	// Real 40-column ASCII map from lib/world/wld/183.wld (#18300 extra desc "map").
	// Wrapping must never join lines or scramble ASCII maps/signs.
	zone183Map := "\r\n" +
		"    F----F----F----F----F----F----F----F\r\n" +
		"    |    |    |    |    |    |    |    |\r\n" +
		"    |    |    |    |    |    |    |    |\r\n" +
		"    F----F----F----F----F----F----F----F\r\n" +
		"    |    |    |    |    |    |    |    |\r\n" +
		"    |    |    |    |    |    |    |    |\r\n" +
		"    F----F----F----F----F----F----F----F---F\r\n" +
		"    |    |    |    |    |    |    |    |\r\n" +
		"    |    |    |    |    |    |    |    |\r\n" +
		"    F----F----F----F----F----F----F----F\r\n\r\n" +
		"Map brought to you by Orodreth.\r\n"

	// At 46 columns (phone width), every line fits and must be byte-for-byte identical.
	if got := WrapProseANSI(zone183Map, 46); got != zone183Map {
		t.Fatalf("zone 183 map was modified at 46 cols:\ngot:\n%s\nwant:\n%s", got, zone183Map)
	}

	// At 40 columns, the 40-column grid rows stay intact and lines are never joined.
	got40 := WrapProseANSI(zone183Map, 40)
	gotLines := strings.Split(strings.TrimSuffix(got40, "\r\n"), "\r\n")
	wantLines := strings.Split(strings.TrimSuffix(zone183Map, "\r\n"), "\r\n")
	if len(gotLines) != len(wantLines) {
		t.Fatalf("zone 183 map line count changed at 40 cols: got %d, want %d\n%s", len(gotLines), len(wantLines), got40)
	}
	for i := range wantLines {
		if gotLines[i] != wantLines[i] {
			t.Errorf("zone 183 map line %d changed at 40 cols:\ngot:  %q\nwant: %q", i, gotLines[i], wantLines[i])
		}
	}
}

func TestLookRoomDescriptionOptInWidthParity(t *testing.T) {
	room := &parser.Room{
		VNum: 8046,
		Name: "Market Square",
		Description: "   This busy square lies in the heart of the city.  Travelers come from\n" +
			"miles around to drink from the magical fountain here and explore the\n" +
			"splendors of the surrounding streets.\n",
		ExtraDescs: []parser.ExtraDesc{
			{
				Keywords:    "fountain",
				Description: "A tall marble fountain spills cool sparkling water into a wide stone basin in the center of the square.\n",
			},
		},
	}
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{*room},
	})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)

	p := NewPlayer(1, "Vesper", 8046)
	p.SetPlrFlag(PrfColor1, true)
	if err := w.AddPlayer(p); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}

	baseline := w.DoLookRoom(p, true)

	// Explicit 0 and 80 must be byte-for-byte identical to unset callback.
	for _, cols := range []int{0, 76, 80} {
		w.PlayerTermCols = func(*Player) int { return cols }
		got := w.DoLookRoom(p, true)
		if len(got.Messages) != len(baseline.Messages) {
			t.Fatalf("cols=%d: message count %d != %d", cols, len(got.Messages), len(baseline.Messages))
		}
		for i := range baseline.Messages {
			if got.Messages[i].Format != baseline.Messages[i].Format {
				t.Fatalf("cols=%d: message[%d] drifted:\ngot:  %q\nwant: %q", cols, i, got.Messages[i].Format, baseline.Messages[i].Format)
			}
		}
	}

	// Narrow 46-col viewport wraps room description and extra description.
	w.PlayerTermCols = func(*Player) int { return 46 }
	narrow := w.DoLookRoom(p, true)
	var descText string
	for _, m := range narrow.Messages {
		if strings.Contains(m.Format, "busy square") {
			descText = m.Format
		}
	}
	if descText == "" {
		t.Fatalf("expected room description in narrow look output")
	}
	for line := range strings.SplitSeq(strings.TrimRight(descText, "\r\n "), "\r\n") {
		if len(stripANSI(line)) > 46 {
			t.Errorf("narrow room description line exceeds 46 cols (%d): %q", len(stripANSI(line)), stripANSI(line))
		}
	}

	extra := w.DoLookTarget(p, "fountain")
	if len(extra.Messages) == 0 {
		t.Fatalf("expected extra description message")
	}
	for line := range strings.SplitSeq(strings.TrimRight(extra.Messages[0].Format, "\r\n"), "\r\n") {
		if len(stripANSI(line)) > 46 {
			t.Errorf("narrow extra description line exceeds 46 cols (%d): %q", len(stripANSI(line)), stripANSI(line))
		}
	}
}
