package session

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// Room styling tests (mudcast_capture.go). The stream's room text carries
// three of the game's colours. These tests hold it to four properties:
//
//   - the palette is a fixed set of safe SGR sequences, the game's own;
//   - styling and layout add no text: with those sequences removed, and
//     padding and the game's object order set aside, the lines are v1.0.4's
//     wherever v1.0.4's sanitizer left no control byte behind;
//   - no escape or control byte from a RoomView field reaches the stream;
//   - the styled text rides the one masked lane, so a mask suppresses it.

// trustedInk lists every escape sequence the stream may carry.
func trustedInk() []string {
	return []string{
		mudcastInkSGR[mudcastInkRoom],
		mudcastInkSGR[mudcastInkOccupant],
		mudcastInkSGR[mudcastInkItem],
		mudcastInkReset,
	}
}

// withoutInk removes exactly those sequences and nothing else, so any other
// escape left in the result is a failure.
func withoutInk(s string) string {
	for _, seq := range trustedInk() {
		s = strings.ReplaceAll(s, seq, "")
	}
	return s
}

// assertStreamTextIsClean fails on any byte a terminal could act on. The
// allowed set is stated here independently of the sanitizer: tab, line feed,
// carriage return, printable ASCII and every byte from 0xA0 up.
func assertStreamTextIsClean(t *testing.T, label, got string) {
	t.Helper()
	for i := 0; i < len(got); i++ {
		if c := got[i]; c != '\t' && c != '\n' && c != '\r' && (c < 0x20 || (c >= 0x7f && c <= 0x9f)) {
			t.Fatalf("%s carries control byte %#02x at %d: %q", label, c, i, got)
		}
	}
}

// v104StripANSI and plainRoomText are v1.0.4's mudcastStripANSI and
// mudcastRoomText (tag v1.0.4), verbatim apart from the strip function
// being a parameter: with v104StripANSI the body yields the text v1.0.4
// streamed, and with mudcastSanitize the plain text of the current
// sanitizer.
var v104ANSIRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func v104StripANSI(s string) string {
	return v104ANSIRe.ReplaceAllString(s, "")
}

func plainRoomText(view *game.RoomView, strip func(string) string) string {
	if view == nil {
		return ""
	}
	var b strings.Builder
	if name := strings.TrimSpace(strip(view.Name)); name != "" {
		b.WriteString(name)
		b.WriteString("\r\n")
	}
	if desc := strings.TrimRight(strip(view.Description), "\r\n"); desc != "" {
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(desc, "\r\n", "\n"), "\n", "\r\n"))
		b.WriteString("\r\n")
	}
	for _, line := range view.Players {
		if line = strings.TrimSpace(strip(line)); line != "" {
			b.WriteString(line)
			b.WriteString("\r\n")
		}
	}
	for _, line := range view.Mobs {
		if line = strings.TrimSpace(strip(line)); line != "" {
			b.WriteString(line)
			b.WriteString("\r\n")
		}
	}
	for _, line := range view.Items {
		if line = strings.TrimSpace(strip(line)); line != "" {
			b.WriteString(line)
			b.WriteString("\r\n")
		}
	}
	return b.String()
}

func v104RoomText(view *game.RoomView) string {
	return plainRoomText(view, v104StripANSI)
}

func TestMUDcastRoomInkIsSafeSGR(t *testing.T) {
	want := map[mudcastInk]string{
		mudcastInkRoom:     "\x1b[36m",
		mudcastInkOccupant: "\x1b[33m",
		mudcastInkItem:     "\x1b[32m",
	}
	for ink, seq := range want {
		if got := mudcastInkSGR[ink]; got != seq {
			t.Errorf("ink %d = %q, want %q", ink, got, seq)
		}
	}
	if mudcastInkReset != "\x1b[0m" {
		t.Errorf("reset = %q, want %q", mudcastInkReset, "\x1b[0m")
	}
	// The game's own bytes (src/screen.h:32-38), not look-alikes.
	if mudcastInkSGR[mudcastInkRoom] != screen.KCYN || mudcastInkSGR[mudcastInkOccupant] != screen.KYEL ||
		mudcastInkSGR[mudcastInkItem] != screen.KGRN || mudcastInkReset != screen.KNRM {
		t.Error("stream ink is not pkg/screen's KCYN, KYEL, KGRN and KNRM")
	}
	// Safe SGR only: a plain CSI, numeric parameters, final byte m, and
	// nothing but a reset or one of the eight basic foreground colours.
	safe := regexp.MustCompile(`^\x1b\[([0-9;]*)m$`)
	for _, seq := range trustedInk() {
		m := safe.FindStringSubmatch(seq)
		if m == nil {
			t.Errorf("%q is not a plain SGR sequence", seq)
			continue
		}
		for p := range strings.SplitSeq(m[1], ";") {
			if p != "0" && (len(p) != 2 || p[0] != '3' || p[1] < '0' || p[1] > '7') {
				t.Errorf("%q carries parameter %q: not a reset or basic foreground colour", seq, p)
			}
		}
	}
	if ink := mudcastInkLine(mudcastInkItem, "x"); ink != "\x1b[32mx\x1b[0m" {
		t.Errorf("ink line = %q", ink)
	}
}

func TestMUDcastRoomTextPaintsTitleOccupantsItems(t *testing.T) {
	if got := mudcastRoomText(nil); got != "" {
		t.Fatalf("nil view = %q, want empty", got)
	}
	if got := mudcastRoomText(&game.RoomView{}); got != "" {
		t.Fatalf("empty view = %q, want empty", got)
	}

	view := syntheticRoomView()
	want := "\x1b[36mSynthetic Hall\x1b[0m\r\n" +
		"A synthetic room.\r\nSecond line.\r\n" +
		"\x1b[32m" + padded("a sword") + "\x1b[0m\r\n" +
		"\x1b[33mAlice\x1b[0m\r\n" +
		"\x1b[33ma rat\x1b[0m\r\n"
	if got := mudcastRoomText(view); got != want {
		t.Fatalf("room text = %q, want %q", got, want)
	}

	// Brief mode (no description), an empty room, and a view whose every
	// field is control bytes only: no bare colour is ever emitted for them.
	brief := &game.RoomView{Name: "Hall", Players: []string{"Alice"}, Items: []string{"a sword"}, ItemSources: worldItemTexts(1)}
	if got, want := mudcastRoomText(brief), "\x1b[36mHall\x1b[0m\r\n\x1b[32m"+padded("a sword")+"\x1b[0m\r\n\x1b[33mAlice\x1b[0m\r\n"; got != want {
		t.Fatalf("brief room text = %q, want %q", got, want)
	}
	empty := &game.RoomView{Name: "Hall", Description: "Plain.", Players: []string{"", " \t"}, Mobs: []string{""}, Items: nil}
	if got, want := mudcastRoomText(empty), "\x1b[36mHall\x1b[0m\r\nPlain.\r\n"; got != want {
		t.Fatalf("empty room text = %q, want %q", got, want)
	}
	controls := &game.RoomView{
		Name:        "\x1b[31m\x07",
		Description: "\x1b[2J",
		Players:     []string{"\x00"},
		Mobs:        []string{"\x1b]0;x\x07"},
		Items:       []string{"\x9b"},
		ItemSources: worldItemTexts(1),
	}
	if got := mudcastRoomText(controls); got != "" {
		t.Fatalf("control-only view = %q, want empty", got)
	}
}

func TestMUDcastSanitizeStripsTerminalControls(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain", "plain"},
		{"caf\xe9 table", "caf\xe9 table"},
		{"tab\there\r\nnext\n", "tab\there\r\nnext\n"},
		{"\x1b[36mHall\x1b[0m", "Hall"},
		{"\x1b[1;31;44mx", "x"},
		{"\x1b[mx", "x"},
		{"\x1b[12Hx", "x"},
		{"\x1b[?25l", ""},
		{"\x1b[?1049h", ""},
		{"\x1b[>0q", ""},
		{"\x1b[!p", ""},
		{"\x1b[2 q", ""},
		{"\x1b[6n", ""},
		{"\x1b[2J\x1b[H", ""},
		{"\x1b[31", ""},
		{"\x1b[", ""},
		{"\x1b]0;title\x07Name", "Name"},
		{"\x1b]0;title\x1b\\Name", "Name"},
		{"\x1b]52;c;ZXZpbA==\x1b\\x", "x"},
		{"\x1b]0;open", ""},
		{"\x1bP+q544e\x1b\\Y", "Y"},
		{"\x1bXsos\x07Y", "Y"},
		{"\x1b^pm\x1b\\Y", "Y"},
		{"\x1b_apc\x07Z", "Z"},
		{"\x1bc", ""},
		{"\x1b7\x1b8", ""},
		{"\x1b(B", ""},
		{"\x1b)0", ""},
		{"\x1b#8", ""},
		{"\x1b%G", ""},
		{"\x1b F", ""},
		{"\x1b", ""},
		{"a\x1b\nb", "a\nb"},
		{"a\x07b\x08c\x00d\x7fe", "abcde"},
		{"x\x80y\x9bz\x9f{", "xyz{"},
	} {
		if got := mudcastSanitize(tc.in); got != tc.want {
			t.Errorf("mudcastSanitize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// styleInjectPayloads are the control sequences a stored world string, a
// mobile's presence line or a name could try to carry into the pane.
var styleInjectPayloads = []struct {
	name string
	in   string
	// eatsRest: an unterminated string sequence, which a terminal would
	// still be waiting for when the field ends.
	eatsRest bool
	// atEnd: a prefix that whatever byte follows would complete ("\x1b[31"
	// and "A" make a CSI, a lone ESC and "A" a two-byte escape). It is
	// placed last, as it would sit at the end of a field.
	atEnd bool
}{
	{name: "SGR colour", in: "\x1b[31m"},
	{name: "SGR parameters", in: "\x1b[1;31;44m"},
	{name: "SGR reset", in: "\x1b[0m"},
	{name: "SGR truecolour", in: "\x1b[38;2;1;2;3m"},
	{name: "CSI hide cursor", in: "\x1b[?25l"},
	{name: "CSI alternate screen", in: "\x1b[?1049h"},
	{name: "CSI intermediate", in: "\x1b[2 q"},
	{name: "CSI device query", in: "\x1b[>0q"},
	{name: "CSI soft reset", in: "\x1b[!p"},
	{name: "CSI cursor request", in: "\x1b[6n"},
	{name: "CSI erase display", in: "\x1b[2J"},
	{name: "CSI cursor home", in: "\x1b[H"},
	{name: "CSI unterminated", in: "\x1b[31", atEnd: true},
	{name: "CSI empty", in: "\x1b[", atEnd: true},
	{name: "OSC title BEL", in: "\x1b]0;pwned\x07"},
	{name: "OSC title ST", in: "\x1b]0;pwned\x1b\\"},
	{name: "OSC clipboard", in: "\x1b]52;c;ZXZpbA==\x1b\\"},
	{name: "OSC hyperlink", in: "\x1b]8;;http://evil.example\x1b\\click\x1b]8;;\x1b\\"},
	{name: "OSC unterminated", in: "\x1b]0;open", eatsRest: true},
	{name: "DCS", in: "\x1bP+q544e\x1b\\"},
	{name: "SOS", in: "\x1bXsos\x1b\\"},
	{name: "PM", in: "\x1b^pm\x1b\\"},
	{name: "APC", in: "\x1b_apc\x07"},
	{name: "RIS", in: "\x1bc"},
	{name: "DECSC", in: "\x1b7"},
	{name: "DECRC", in: "\x1b8"},
	{name: "keypad mode", in: "\x1b="},
	{name: "charset", in: "\x1b(B"},
	{name: "charset 96", in: "\x1b)0"},
	{name: "DECALN", in: "\x1b#8"},
	{name: "7-bit control", in: "\x1b%G"},
	{name: "ESC SP F", in: "\x1b F"},
	{name: "lone ESC", in: "\x1b", atEnd: true},
	{name: "ESC before newline", in: "\x1b\n"},
	{name: "NUL", in: "\x00"},
	{name: "BEL", in: "\x07"},
	{name: "backspace", in: "\x08"},
	{name: "vertical tab", in: "\x0b"},
	{name: "form feed", in: "\x0c"},
	{name: "shift out", in: "\x0e"},
	{name: "SUB", in: "\x1a"},
	{name: "DEL", in: "\x7f"},
	{name: "C1 PAD", in: "\x80"},
	{name: "C1 CSI", in: "\x9b"},
	{name: "C1 CSI SGR", in: "\x9b31m"},
	{name: "C1 OSC", in: "\x9d0;pwned\x9c"},
	{name: "C1 DCS", in: "\x90+q\x9c"},
	{name: "C1 PM", in: "\x9e"},
	{name: "C1 APC", in: "\x9f"},
}

// TestMUDcastRoomTextInjectionSafety puts every payload in every typed
// field. What reaches the stream is the field's text and the palette's own
// sequences: nothing a terminal could act on survives, so no field can
// recolour the pane, move or hide the cursor, switch screens, set a title,
// write a clipboard, open a link or query the terminal.
func TestMUDcastRoomTextInjectionSafety(t *testing.T) {
	fields := map[string]func(v *game.RoomView, s string){
		"Name":        func(v *game.RoomView, s string) { v.Name = s },
		"Description": func(v *game.RoomView, s string) { v.Description = s },
		"Players":     func(v *game.RoomView, s string) { v.Players = []string{s} },
		"Mobs":        func(v *game.RoomView, s string) { v.Mobs = []string{s} },
		"Items":       func(v *game.RoomView, s string) { v.Items, v.ItemSources = []string{s}, worldItemTexts(1) },
	}
	for field, set := range fields {
		for _, p := range styleInjectPayloads {
			view := &game.RoomView{Description: "Plain."}
			text := "Before" + p.in
			if !p.atEnd {
				text += "After"
			}
			set(view, text)

			stream := mudcastRoomText(view)
			assertStreamTextIsClean(t, field+" "+p.name, withoutInk(stream))

			// The escape count is two per painted line, an open and its reset,
			// so every ESC in the frame belongs to the palette. Only a name,
			// occupant or item with text left after sanitizing is painted, and
			// each of its non-empty lines is painted on its own.
			painted := 0
			entries := append([]string{view.Name}, view.Players...)
			entries = append(append(entries, view.Mobs...), view.Items...)
			for _, text := range entries {
				text = strings.TrimRight(mudcastSanitize(text), "\r\n")
				if strings.TrimSpace(text) == "" {
					continue
				}
				for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
					if line != "" {
						painted++
					}
				}
			}
			if esc := strings.Count(stream, "\x1b"); esc != 2*painted {
				t.Fatalf("%s %s: %d escapes for %d painted lines: %q", field, p.name, esc, painted, stream)
			}

			// Text is kept: what stood before, and what stood after, except
			// after an unterminated string sequence.
			plain := withoutInk(stream)
			if !strings.Contains(plain, "Before") {
				t.Fatalf("%s %s: lost the text before the payload: %q", field, p.name, plain)
			}
			if !p.atEnd && strings.Contains(plain, "After") == p.eatsRest {
				t.Fatalf("%s %s: text after the payload %s: %q", field, p.name, map[bool]string{true: "survived", false: "was lost"}[p.eatsRest], plain)
			}
		}
	}
}

// styleRng is a deterministic xorshift64*, so a failure names its seed and
// repeats.
type styleRng uint64

func (r *styleRng) next() uint64 {
	*r ^= *r >> 12
	*r ^= *r << 25
	*r ^= *r >> 27
	return uint64(*r) * 0x2545F4914F6CDD1D
}

func (r *styleRng) field(alphabet []string, maxParts int) string {
	var b strings.Builder
	for n := int(r.next() % uint64(maxParts+1)); n > 0; n-- {
		b.WriteString(alphabet[r.next()%uint64(len(alphabet))])
	}
	return b.String()
}

func (r *styleRng) view(alphabet []string) *game.RoomView {
	list := func() []string {
		var out []string
		for n := int(r.next() % 4); n > 0; n-- {
			out = append(out, r.field(alphabet, 5))
		}
		return out
	}
	// A view the game builds records a source per item: every line of this
	// one stands for a prototype's, the case the layout tests are about.
	items := list()
	return &game.RoomView{
		VNum:        1001,
		Name:        r.field(alphabet, 5),
		Description: r.field(alphabet, 10),
		Exits:       []string{"north"},
		Players:     list(),
		Mobs:        list(),
		Items:       items,
		ItemSources: worldItemTexts(len(items)),
	}
}

// styleTextAlphabet is text a RoomView can hold: Latin-1 world text with
// the line breaks a stored description keeps.
var styleTextAlphabet = []string{
	"", "", "Hall", "a rat", "Alice", "a sword", "two words", " lead", "trail ", "x\ty",
	"caf\xe9", "\xa0", "Cost 5\xbd", "\xff\xfe",
	"\r\n", "\n", "\r", "\r\n\r\n", "\n\r", "\t",
}

// styleV104Strips is what v1.0.4's sanitizer removed as well: complete CSI
// sequences spelled with digits and semicolons.
var styleV104Strips = []string{
	"\x1b[0m", "\x1b[36m", "\x1b[1;31m", "\x1b[0;1m", "\x1b[m", "\x1b[12H",
}

func withPayloads(base []string) []string {
	out := append([]string(nil), base...)
	for _, p := range styleInjectPayloads {
		out = append(out, p.in)
	}
	return out
}

// layoutFreeLines is the text's non-blank lines without their surrounding
// white space: what stays the same when only layout changes.
func layoutFreeLines(s string) string {
	var lines []string
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// inGameOrder is view with its lists arranged so that v1.0.4's players,
// mobiles, items walk yields the game's objects-first order.
func inGameOrder(view *game.RoomView) *game.RoomView {
	items := slices.Clone(view.Items)
	slices.Reverse(items)
	return &game.RoomView{
		Name:        view.Name,
		Description: view.Description,
		Players:     append(items, view.Players...),
		Mobs:        view.Mobs,
	}
}

// TestMUDcastRoomTextKeepsV104Content proves styling and layout add no text
// over thousands of generated views.
//
// Over text v1.0.4 left untouched (styleTextAlphabet plus the CSI it already
// stripped), the lines are the ones v1.0.4 streamed, objects first. Over any
// text, they are the lines the current sanitizer leaves, and no control byte
// the palette did not supply.
func TestMUDcastRoomTextKeepsV104Content(t *testing.T) {
	const views = 20000
	clean := append(append([]string(nil), styleTextAlphabet...), styleV104Strips...)
	dirty := withPayloads(styleTextAlphabet)

	rng := styleRng(0x6461726b7061776e) // "darkpawn"
	for i := range views {
		view := rng.view(clean)
		got := layoutFreeLines(withoutInk(mudcastRoomText(view)))
		if want := layoutFreeLines(v104RoomText(inGameOrder(view))); got != want {
			t.Fatalf("view %d: lines = %q, v1.0.4 lines = %q\nview: %#v", i, got, want, *view)
		}
	}
	for i := range views {
		view := rng.view(dirty)
		plain := withoutInk(mudcastRoomText(view))
		assertStreamTextIsClean(t, "generated view", plain)
		want := layoutFreeLines(plainRoomText(inGameOrder(view), mudcastSanitize))
		if got := layoutFreeLines(plain); got != want {
			t.Fatalf("view %d: lines = %q, plain lines = %q\nview: %#v", i, got, want, *view)
		}
	}
}

// TestMUDcastStyledRoomRidesTheMaskedLane: the painted room text has no
// path of its own. It is captured and enqueued through the same gates as
// the plain text was, so the map mask, blackout and an unconfirmed mask
// change each suppress all of it, painted title included.
func TestMUDcastStyledRoomRidesTheMaskedLane(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := startLiveMUDcastPrivacySession(t, hub)

	output := func() string {
		t.Helper()
		var text string
		if err := json.Unmarshal(hub.waitFrameCode(t, mudcast.CodeOutput).Data, &text); err != nil {
			t.Fatalf("decode output frame: %v", err)
		}
		return text
	}
	expectStyledFrame := func(step string) {
		t.Helper()
		s.captureMUDcastRoomView(s.player, syntheticRoomView())
		got := output()
		if want := mudcastRoomText(syntheticRoomView()); got != want {
			t.Fatalf("%s: frame = %q, want %q", step, got, want)
		}
		assertStreamTextIsClean(t, step, withoutInk(got))
	}

	expectStyledFrame("unmasked")

	// Map mask, confirmed by the hub: nothing, from capture or from a
	// direct enqueue.
	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	hub.waitFrameCode(t, mudcast.CodeStatus)
	waitForGMCP(t, s, "MUDcast.Status")
	s.captureMUDcastRoomView(s.player, syntheticRoomView())
	s.enqueueMUDcast(mudcastEmitItem{kind: mudcastEmitText, text: mudcastRoomText(syntheticRoomView())})
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)

	// A mask change the hub has not confirmed yet (the local suppress gate).
	s.mudcast.suppress.Store(true)
	s.captureMUDcastRoomView(s.player, syntheticRoomView())
	s.enqueueMUDcast(mudcastEmitItem{kind: mudcastEmitText, text: mudcastRoomText(syntheticRoomView())})
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
	s.mudcast.suppress.Store(false)

	// Blackout, as a panic leaves it.
	s.mudcast.mu.Lock()
	s.mudcast.mask = mudcast.MaskBlackout
	s.mudcast.maskEpoch++
	s.mudcast.mu.Unlock()
	s.captureMUDcastRoomView(s.player, syntheticRoomView())
	s.enqueueMUDcast(mudcastEmitItem{kind: mudcastEmitText, text: mudcastRoomText(syntheticRoomView())})
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)

	// Unmasked and confirmed: the same bytes flow again.
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	hub.waitFrameCode(t, mudcast.CodeStatus)
	waitForGMCP(t, s, "MUDcast.Status")
	expectStyledFrame("after unmask")
}

// TestMUDcastStreamInkMatchesTheGameLook streams a real look of a room
// that holds a player, a mobile and an object, and reads the same look as
// the player's own terminal bytes. The stream's title line is byte for byte
// the game's, and each painted line opens with the very code the game put
// before that thing's list: look_at_room's CCCYN, CCYEL and CCGRN
// (src/act.informative.c:765-833).
func TestMUDcastStreamInkMatchesTheGameLook(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})

	lit := []string{"0", "0", "0", "0"}
	w, err := game.NewWorld(&parser.World{
		Zones: []parser.Zone{{Number: 1, Name: "Proving Grounds", TopRoom: 1099}},
		Rooms: []parser.Room{
			// Indoors, so game night cannot darken it.
			{
				VNum: 1001, Name: "Room A", Zone: 1, Sector: game.SECT_INSIDE, Flags: lit, Description: "A plain room.",
				Exits: map[string]parser.Exit{"north": {Direction: "north", ToRoom: 1002}},
			},
			{VNum: 1002, Name: "Room B", Zone: 1, Sector: game.SECT_INSIDE, Flags: lit},
		},
		Mobs: []parser.Mob{{
			VNum: 99001, Keywords: "rat", ShortDesc: "a rat", LongDesc: "a rat scurries here\r\n",
			Sex: 0, Position: combat.PosStanding, DefaultPos: combat.PosStanding, HP: parser.DiceRoll{Plus: 10},
		}},
		Objs: []parser.Obj{{VNum: 99002, Keywords: "sword", ShortDesc: "a sword", LongDesc: "a sword lies here"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)
	if _, err := w.SpawnMob(99001, 1001); err != nil {
		t.Fatal(err)
	}
	sword, err := w.SpawnObject(99002, 1001)
	if err != nil {
		t.Fatal(err)
	}
	w.AddItemToRoom(sword, 1001)
	alice := game.NewPlayer(2, "Alice", 1001)
	alice.SetPosition(combat.PosStanding)
	if err := w.AddPlayer(alice); err != nil {
		t.Fatal(err)
	}

	m := newTestManager(t, w, nil)
	s := makeTestSession(t, m, "Walker", 1001, true)
	m.mu.Lock()
	m.sessions["walker"] = s
	m.mu.Unlock()
	t.Cleanup(s.closeMUDcast)
	// In the world, so the look's writes reach a sink; colour normal, so
	// the game paints the room: clr(ch, C_NRM).
	s.player.SetPosition(combat.PosStanding)
	if err := w.AddPlayer(s.player); err != nil {
		t.Fatal(err)
	}
	s.player.SetPlrFlag(game.PrfColor2, true)
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", `{}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	waitForGMCP(t, s, "MUDcast.Status")
	drainQueued(t, s)

	// The game's own look, every byte the look writes to the player's
	// descriptor: framed act() lines through MessageSink, C's send_to_char
	// writes through LiteralMessageSink.
	var terminal strings.Builder
	capture := func(name string, message []byte) {
		if name == s.player.GetName() {
			terminal.Write(message)
		}
	}
	w.MessageSink = capture
	w.LiteralMessageSink = capture
	result := w.DoLookRoomAt(s.player, 1001, true)
	if err := s.sendObservation(result, ""); err != nil {
		t.Fatalf("sendObservation: %v", err)
	}
	var stream string
	if err := json.Unmarshal(hub.waitFrameCode(t, mudcast.CodeOutput).Data, &stream); err != nil {
		t.Fatalf("decode output frame: %v", err)
	}

	// The game's own look: cyan around the room name, green opened before
	// the object list, yellow opened before the character list, with one
	// reset after both (look_at_room). paintedWith reads the colour the
	// way a terminal does, from the last code before the text, so it covers
	// the second character line, which inherits the list's yellow. It
	// ignores the case of the first letter because the game's framed line
	// capitalizes it, where the typed view keeps the stored text.
	title := screen.KCYN + "Room A" + screen.KNRM + "\r\n"
	looked := terminal.String()
	if !strings.Contains(looked, title) {
		t.Fatalf("the game's look lacks the cyan title %q:\n%q", title, looked)
	}
	for _, painted := range []struct{ code, text string }{
		{screen.KGRN, "a sword lies here"},
		{screen.KYEL, "Alice"},
		{screen.KYEL, "a rat scurries here"},
	} {
		if !paintedWith(looked, painted.code, painted.text) {
			t.Fatalf("the game's look does not paint %q in %q:\n%q", painted.text, painted.code, looked)
		}
	}

	// The stream paints each with the same code. Its title line is the
	// game's, byte for byte; its frame is the typed view and nothing else
	// the player's terminal received. The exit line is in the typed view
	// (RoomView.AutoExits) because Walker's autoexit is on, and the game
	// wrote the same line, in the same cyan, after the description.
	wantStream := title +
		"A plain room.\r\n" +
		screen.KCYN + "[ Exits: north ]" + screen.KNRM + "\r\n" +
		screen.KGRN + padded("a sword lies here") + screen.KNRM + "\r\n" +
		screen.KYEL + "Alice" + screen.KNRM + "\r\n" +
		screen.KYEL + "a rat scurries here" + screen.KNRM + "\r\n"
	if !strings.Contains(looked, screen.KCYN+"[ Exits: north ]"+screen.KNRM+"\r\n") {
		t.Fatalf("the game's look lacks the exit line the stream carries:\n%q", looked)
	}
	if result.Room == nil || stream != wantStream || stream != mudcastRoomText(result.Room) {
		t.Fatalf("stream = %q, want %q (typed view %+v)", stream, wantStream, result.Room)
	}
	assertStreamTextIsClean(t, "stream", withoutInk(stream))
	if strings.Contains(stream, "is standing here") {
		t.Fatalf("stream carries the player's text %q: %q", "is standing here", stream)
	}
}

// paintedWith reports whether text sits in terminal with code as the last
// colour opened before it: the colour a terminal would show it in. The
// first letter may differ in case.
func paintedWith(terminal, code, text string) bool {
	for i := 0; ; {
		j := strings.Index(terminal[i:], text[1:])
		if j < 0 {
			return false
		}
		start := i + j - 1 // the first letter; text[1:] matched from the byte after it
		if start >= 0 && strings.EqualFold(terminal[start:start+1], text[:1]) &&
			strings.LastIndex(terminal[:start], code) > strings.LastIndex(terminal[:start], screen.KNRM) {
			return true
		}
		i += j + 1
	}
}
