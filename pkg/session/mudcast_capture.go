package session

import (
	"strings"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/game"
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
// hide.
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
	text := mudcastRoomText(view)
	if text == "" {
		return
	}
	s.enqueueMUDcast(mudcastEmitItem{kind: mudcastEmitText, text: text})
}

// mudcastRoomText renders a RoomView as plain stream-pane text: name,
// description, then one line per visible occupant or item. Exits are omitted:
// RoomView.Exits lists closed and concealed exits too, and ignores autoexit.
// The stream gets exits only from the filtered Room.Info projection. Every
// string comes from the view's typed fields; ANSI is stripped so stored
// world text cannot inject terminal escapes into the stream pane.
func mudcastRoomText(view *game.RoomView) string {
	if view == nil {
		return ""
	}
	var b strings.Builder
	if name := strings.TrimSpace(mudcastStripANSI(view.Name)); name != "" {
		b.WriteString(name)
		b.WriteString("\r\n")
	}
	if desc := strings.TrimRight(mudcastStripANSI(view.Description), "\r\n"); desc != "" {
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(desc, "\r\n", "\n"), "\n", "\r\n"))
		b.WriteString("\r\n")
	}
	for _, line := range view.Players {
		if line = strings.TrimSpace(mudcastStripANSI(line)); line != "" {
			b.WriteString(line)
			b.WriteString("\r\n")
		}
	}
	for _, line := range view.Mobs {
		if line = strings.TrimSpace(mudcastStripANSI(line)); line != "" {
			b.WriteString(line)
			b.WriteString("\r\n")
		}
	}
	for _, line := range view.Items {
		if line = strings.TrimSpace(mudcastStripANSI(line)); line != "" {
			b.WriteString(line)
			b.WriteString("\r\n")
		}
	}
	return b.String()
}

func mudcastStripANSI(s string) string {
	return mudcastANSIRe.ReplaceAllString(s, "")
}
