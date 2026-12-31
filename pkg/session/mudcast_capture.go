package session

import (
	"log/slog"
	"slices"
	"strings"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// Structural MUDcast capture: stream output is built only from typed,
// viewer-resolved observations and GMCP payloads — never from raw player
// text. A room observation reaches the game layer already filtered for
// darkness, blindness, brief mode and per-viewer visibility (see
// game.observeRoom/buildRoomView), so restating its fields cannot reveal
// more than the broadcaster was just shown. Everything else — tells,
// whispers, party and clan chat, wiznet, notes and mail, auth and character
// creation, snoop feeds, and output rendered for a switched mobile — has
// no typed lane here and is never forwarded.
//
// The room text is plain text in three of the game's colours (see
// mudcastInk). The only escape sequences it can carry are those constants:
// every string a RoomView supplies goes through mudcastSanitize first.

// mudcastVitalsProjection is the only Char.Vitals shape a stream may carry:
// the six vitals plus the mana/maxmana aliases MUDcast consumers expect.
type mudcastVitalsProjection struct {
	HP      int `json:"hp"`
	MaxHP   int `json:"maxhp"`
	MP      int `json:"mp"`
	MaxMP   int `json:"maxmp"`
	MV      int `json:"mv"`
	MaxMV   int `json:"maxmv"`
	Mana    int `json:"mana"`
	MaxMana int `json:"maxmana"`
}

// mudcastStatusProjection carries public identity only. Gold is excluded.
type mudcastStatusProjection struct {
	Name  string `json:"name"`
	Level int    `json:"level"`
	Race  string `json:"race"`
	Class string `json:"class"`
}

// mudcastRoomProjection is Room.Info plus the zone alias of area.
type mudcastRoomProjection struct {
	Num         int            `json:"num"`
	Name        string         `json:"name"`
	Area        string         `json:"area"`
	Zone        string         `json:"zone"`
	Environment string         `json:"environment"`
	Exits       map[string]int `json:"exits"`
}

// mudcastMask returns the session's current stream mask under mu. The emit
// loop updates it after the hub accepts a mask/panic frame, so a capture in
// the brief window before that update still sees the previous mask; the
// panic path drains the emit queue in that window (see REPORT.md).
func (s *Session) mudcastMask() string {
	s.mudcast.mu.Lock()
	defer s.mudcast.mu.Unlock()
	return s.mudcast.mask
}

// captureMUDcastRoomView enqueues stream text synthesized from a typed room
// observation. It is a no-op unless a stream is live, the session is playing
// its own (non-switched) character, the observation was built for that
// character, and the mask permits room output. Map and blackout suppress
// room output here, at the source, rather than sending it for the hub to
// hide. So does a private room: the one the view shows, or the one the
// broadcaster stands in (mudcast_location.go).
func (s *Session) captureMUDcastRoomView(player *game.Player, view *game.RoomView) {
	if s == nil || player == nil || view == nil || !s.mudcast.active.Load() {
		return
	}
	if body := s.mudcastBodySnapshot(); !body.playing || body.switched || player != body.owner {
		return
	}
	if mask := s.mudcastMask(); mask == mudcast.MaskMap || mask == mudcast.MaskBlackout {
		return
	}
	// A private room, whether the one shown or the broadcaster's own, is
	// not restated (mudcast_location.go).
	if s.mudcastPrivateRoomView(player, view) {
		return
	}
	text := mudcastRoomText(view)
	if text == "" {
		return
	}
	// The last-point check every styled lane passes (mudcastTrustedStreamText):
	// the room's renderers can only make the palette's own tokens, so this
	// withholds nothing they write, and a colour or control byte from any
	// other source withholds the whole view instead of reaching a viewer.
	if !mudcastTrustedStreamText(text) {
		slog.Warn("MUDcast room view dropped: an escape sequence or control byte outside the stream palette", "player", s.playerName)
		return
	}
	s.enqueueMUDcast(mudcastEmitItem{kind: mudcastEmitText, text: text})
}

// mudcastInk is one of the three things the stream paints, and the only way
// to reach a colour: mudcastInkLine takes a slot, never a string, so nothing
// from a RoomView can name an escape sequence.
type mudcastInk uint8

const (
	mudcastInkRoom     mudcastInk = iota + 1
	mudcastInkOccupant            // players and mobiles, one list in the game
	mudcastInkItem
)

// mudcastInkSGR and mudcastInkReset are look_at_room's colours for those
// three things (src/act.informative.c:765-833): CCCYN/CCNRM around the room
// name, CCGRN before the object list, CCYEL before the character list. The
// bytes are C's own, from src/screen.h:32-38 by way of pkg/screen, so the
// stream cannot drift from the game's palette.
//
// The game gates them on the broadcaster's colour level (clr()); the stream
// paints them unconditionally, because the pane is the viewer's and a viewer
// has no Dark Pawns preference to ask. SGR 30-37 and 0 only: no intensity,
// background, 256-colour or true-colour parameters, which viewers differ on.
var mudcastInkSGR = [...]string{
	mudcastInkRoom:     screen.KCYN,
	mudcastInkOccupant: screen.KYEL,
	mudcastInkItem:     screen.KGRN,
}

const mudcastInkReset = screen.KNRM

// mudcastInkLine paints one already-sanitized line and closes the colour
// before the line break, as the room name's own CCCYN ... CCNRM does
// (src/act.informative.c:765, 811).
//
// Each line opens and resets its own colour instead of bracketing a whole
// list the way look_at_room does with CCGRN/CCYEL/CCNRM (:823-833). A viewer
// may render lines independently (the reference MUDcast player does), and a
// colour opened before a list would then reach only the list's first line.
func mudcastInkLine(ink mudcastInk, text string) string {
	return mudcastInkSGR[ink] + text + mudcastInkReset
}

// mudcastRoomText renders a RoomView as stream-pane text in look_at_room's
// order (src/act.informative.c:805-833): name, description, the exit line
// when the game wrote one, objects, then occupants, each listed mobile
// followed by the sanctuary line the game sent after it. The view's Exits
// and Doors are never read: they list every exit with a destination, a
// closed one included, whatever the viewer's preference. Exits come only
// from RoomView.AutoExits, which view generation fills with do_auto_exits'
// own selection, for this viewer, only when the viewer's autoexit
// preference is on. Every string comes from the
// view's typed fields and is sanitized before the palette touches it, so
// the escape sequences in the result are mudcastInkSGR and mudcastInkReset
// and no others. The name, exit line, objects and occupants are painted;
// the description is not, because the game does not paint it either.
//
// Objects are listed last-found first, as list_obj_to_char's oc_add_front
// shows them (src/oc.c:47-51), and padded as it pads them. The view holds one
// ungrouped long description per object, so no "[ 2]" stack counts or object
// flag lines are drawn. Occupants keep the view's players-then-mobiles split:
// the game's single list order is not in the view.
//
// Only a line the view says is world text is restated (RoomView.ItemSource,
// game.ItemTextWorld: the prototype's long description, nothing written on
// the instance). A line the game wrote on the object at run time is left
// out whole, as list_obj_to_char leaves out an object the viewer cannot see
// (src/act.informative.c:252): a corpse's line names who died, a money
// pile's is an amount, and a mold's or a string's is somebody's own words.
// The viewer is told nothing in its place, and an entry whose source the
// view did not record is left out the same way.
func mudcastRoomText(view *game.RoomView) string {
	if view == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(mudcastRoomBlock(mudcastInkRoom, view.Name, 0))
	if desc := strings.TrimRight(mudcastSanitize(view.Description), "\r\n"); desc != "" {
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(desc, "\r\n", "\n"), "\n", "\r\n"))
		b.WriteString("\r\n")
	}
	if view.AutoExits != nil {
		b.WriteString(mudcastRoomBlock(mudcastInkRoom, mudcastAutoExitsText(view.AutoExits.Exits), 0))
	}
	for i, text := range slices.Backward(view.Items) {
		if view.ItemSource(i) != game.ItemTextWorld {
			continue
		}
		b.WriteString(mudcastRoomBlock(mudcastInkItem, text, mudcastRoomObjectWidth))
	}
	for _, text := range view.Players {
		b.WriteString(mudcastRoomBlock(mudcastInkOccupant, text, 0))
	}
	for mob, text := range view.Mobs {
		// A mobile the view lists is painted, and only then its sanctuary
		// line: the game sends the line after the mobile's own, never alone.
		if block := mudcastRoomBlock(mudcastInkOccupant, text, 0); block != "" {
			b.WriteString(block)
			b.WriteString(mudcastSanctuaryAuras(view, mob))
		}
	}
	return b.String()
}

const (
	mudcastESC = '\x1b'
	mudcastBEL = '\x07'
)

// mudcastSanitize removes everything a terminal can act on, so that no byte
// of a stored world string, a mobile's presence line or a player's name can
// become a control function in the stream pane. The stream is Latin-1
// (Term.SourceEncoding), so this is a byte scan and not a rune one.
//
// Removed are escape sequences of every kind (CSI, the string sequences OSC,
// DCS, SOS, PM and APC with their contents, and the shorter forms), a lone
// ESC, the C0 controls other than tab, line feed and carriage return, DEL,
// and the C1 range. Bytes 0x7F-0x9F are DEL and the C1 controls in Latin-1,
// not text; the reference player drops them too. Everything else is kept as
// it is.
func mudcastSanitize(s string) string {
	clean := true
	for i := 0; i < len(s) && clean; i++ {
		clean = !mudcastControlByte(s[i])
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == mudcastESC {
			i += mudcastEscSeqLen(s[i:])
			continue
		}
		if c := s[i]; !mudcastControlByte(c) {
			b.WriteByte(c)
		}
		i++
	}
	return b.String()
}

// mudcastControlByte reports a byte removed on its own: a C0 control other
// than tab, line feed and carriage return (ESC among them; the scanner
// handles the sequence it may introduce), DEL, or a C1 byte.
func mudcastControlByte(c byte) bool {
	if c == '\t' || c == '\n' || c == '\r' {
		return false
	}
	return c < 0x20 || (c >= 0x7f && c <= 0x9f)
}

// mudcastEscSeqLen returns the length of the escape sequence that starts at
// s[0] == ESC: every byte a terminal would consume as part of it, and no
// byte it would print. The forms are ECMA-48's.
func mudcastEscSeqLen(s string) int {
	if len(s) == 1 {
		return 1
	}
	switch n := s[1]; {
	case n == '[': // CSI: parameter bytes, then intermediate bytes, then one final byte
		i := 2
		for i < len(s) && s[i] >= 0x30 && s[i] <= 0x3f {
			i++
		}
		for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
			i++
		}
		if i < len(s) && s[i] >= 0x40 && s[i] <= 0x7e {
			i++
		}
		return i
	case n == ']' || n == 'P' || n == 'X' || n == '^' || n == '_':
		// OSC, DCS, SOS, PM and APC carry a string that ends at BEL or ESC \.
		// Without either a terminal is still waiting for the string when the
		// field ends, so none of what follows is text.
		for i := 2; i < len(s); i++ {
			if s[i] == mudcastBEL {
				return i + 1
			}
			if s[i] == mudcastESC && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	case n >= 0x20 && n <= 0x2f: // nF: intermediate bytes, then one final byte
		i := 1
		for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
			i++
		}
		if i < len(s) && s[i] >= 0x30 && s[i] <= 0x7e {
			i++
		}
		return i
	case n >= 0x30 && n <= 0x7e: // Fs and Fp: ESC and one byte (RIS, DECSC, charset selection, ...)
		return 2
	}
	return 1
}
