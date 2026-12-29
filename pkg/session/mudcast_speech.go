package session

import (
	"strings"
	"sync"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/game"
)

// Typed speech sources for a MUDcast stream: the broadcaster's own say and
// the stock socials the broadcaster performs. Nothing here reads output.
// The game reports each line a player's own character just authored
// (game.AuthoredLineObserver), and this file turns the broadcaster's lines
// into stream text through the policy gate. Every other spoken line in the
// game — another player's say, mobile speech, freeform emotes and thoughts,
// tells, replies, whispers, asks, group, clan and quest chat, and the public
// channels — has no lane here and is never forwarded.
//
// say_other and channels stay blocked until a speaker's permission can be
// established reliably (BROADCAST-DEFAULTS: offer "everyone" only with
// speaker attribution and notice). No such mechanism exists, so there is no
// source for them: not a gate that could be opened by a policy change, but
// no call at all.

// MUDcast event categories this file produces. They are the policy's exact
// strings; say_other and channels are deliberately absent.
const (
	mudcastCategorySaySelf = MUDcastEventSaySelf
	mudcastCategorySocials = MUDcastEventSocials
)

// A character that is forced or ordered did not author what it then says or
// does: the words are the commander's, who never consented to this stream.
// Every dispatch that runs a command on another's behalf, and every alias
// expansion (its author is unknown), marks the character for as long as it
// runs, and a marked character offers no speech or social.
// The mark is a depth, because a commanded command can command again. It
// does not say which goroutine holds it, so a line the player types while
// marked is dropped as well: the error is on the side of silence.
var mudcastCommanded = struct {
	mu    sync.Mutex
	depth map[*game.Player]int
}{depth: map[*game.Player]int{}}

// markMUDcastCommanded marks p until the returned function is called. The
// command itself runs exactly as it would unmarked.
func markMUDcastCommanded(p *game.Player) (release func()) {
	mudcastCommanded.mu.Lock()
	defer mudcastCommanded.mu.Unlock()
	mudcastCommanded.depth[p]++
	return func() {
		mudcastCommanded.mu.Lock()
		defer mudcastCommanded.mu.Unlock()
		if mudcastCommanded.depth[p]--; mudcastCommanded.depth[p] <= 0 {
			delete(mudcastCommanded.depth, p)
		}
	}
}

func isMUDcastCommanded(p *game.Player) bool {
	mudcastCommanded.mu.Lock()
	defer mudcastCommanded.mu.Unlock()
	return mudcastCommanded.depth[p] > 0
}

// mudcastSpeechGate is the policy gate every typed speech line passes
// through: captureMUDcastEvent, which applies the stream's frozen scope,
// sanitizes, paints and enqueues (or drops) the line. It is a variable so
// the source can be tested against a recorder, without a stream scope.
var mudcastSpeechGate = (*Session).captureMUDcastEvent

// mudcastSpeechSession is the session that plays player, when it has a live
// stream: the only session a line for player could ever be streamed from.
func (o gmcpObserver) mudcastSpeechSession(p *game.Player) (*Session, bool) {
	if p == nil {
		return nil, false
	}
	s, ok := o.m.bodySessionByName(p.Name)
	if !ok || s == nil || !s.mudcast.active.Load() {
		return nil, false
	}
	o.m.mu.RLock()
	matches := s.player == p
	o.m.mu.RUnlock()
	return s, matches
}

// AuthoredLine makes the manager's out-of-band observer the typed speech
// source for MUDcast (game.AuthoredLineObserver). A line is considered only
// for the session that plays its author, and only that session's own
// character can put text on that session's stream.
func (o gmcpObserver) AuthoredLine(p *game.Player, kind, line string) {
	category, ok := mudcastSpeechCategories[kind]
	if !ok {
		return
	}
	s, ok := o.mudcastSpeechSession(p)
	if !ok {
		return
	}
	s.captureMUDcastSpeech(p, category, line)
}

var mudcastSpeechCategories = map[string]string{
	"say":    mudcastCategorySaySelf,
	"social": mudcastCategorySocials,
}

// captureMUDcastSpeech offers one line the broadcaster's own character just
// authored to the policy gate. It is a no-op unless a stream is live, the
// session is playing its own (non-switched) character, the line is that
// character's, and the mask permits text. Map and blackout stop speech here,
// at the source, as they stop room output; the gate and the emit funnel
// check again. The text is the line the game sent the broadcaster, sanitized
// and with its line ending normalized, and nothing else: no command input,
// no prompt, no colour of its own.
func (s *Session) captureMUDcastSpeech(player *game.Player, category, line string) {
	if s == nil || player == nil || !s.mudcast.active.Load() {
		return
	}
	// The two categories this source has. Anything else — say_other and
	// channels in particular — has no lane here, whatever called this.
	switch category {
	case mudcastCategorySaySelf, mudcastCategorySocials:
	default:
		return
	}
	body := s.mudcastBodySnapshot()
	if !body.playing || body.switched || player != body.owner || isMUDcastCommanded(player) {
		return
	}
	if mask := s.mudcastMask(); mask == mudcast.MaskMap || mask == mudcast.MaskBlackout {
		return
	}
	// A line spoken in a private room stays in it (mudcast_location.go).
	if s.mudcastPrivateLocation(player) {
		return
	}
	text := mudcastSpeechText(line)
	if text != "" {
		mudcastSpeechGate(s, player, category, text)
	}
}

// mudcastSpeechText is one delivered speech line as the stream may carry it:
// surrounding whitespace dropped, line breaks normalized to CRLF, everything
// a terminal can act on removed (mudcastSanitize), and the CRLF the game's
// own lines end with put back. An author can put any byte in a say, so the
// line is untrusted until sanitized; a stock social is world text, but gets
// the same treatment. The result carries no escape sequence.
func mudcastSpeechText(line string) string {
	text := mudcastSanitize(strings.TrimSpace(line))
	if text == "" {
		return ""
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	return text + "\r\n"
}
