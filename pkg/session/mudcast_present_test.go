package session

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// Combat and prompt presentation (mudcast_present.go) held against the bytes
// a full-colour telnet player receives for the same invented fight. The
// comparison is per printed character: its byte, the colour in force when it
// prints, and every CR and LF. Where an escape sits relative to a CRLF is the
// one thing normalized away, because the game resets after it and the stream
// before it.

type presentCell struct {
	char byte
	sgr  string // "" for no colour; always "" for CR and LF
}

func presentCells(t *testing.T, text string) []presentCell {
	t.Helper()
	var cells []presentCell
	sgr := ""
	for i := 0; i < len(text); {
		if text[i] == mudcastESC {
			n := mudcastEscSeqLen(text[i:])
			seq := text[i : i+n]
			switch seq {
			case "\x1b[0m":
				sgr = ""
			case "\x1b[31m", "\x1b[32m", "\x1b[33m":
				sgr = seq
			default:
				t.Fatalf("escape %q is outside the combat palette in %q", seq, text)
			}
			i += n
			continue
		}
		cell := presentCell{char: text[i], sgr: sgr}
		if cell.char == '\r' || cell.char == '\n' {
			cell.sgr = ""
		}
		cells = append(cells, cell)
		i++
	}
	if sgr != "" {
		t.Fatalf("text leaves colour %q open: %q", sgr, text)
	}
	return cells
}

func assertSamePresentation(t *testing.T, label, stream, gameplay string) {
	t.Helper()
	got, want := presentCells(t, stream), presentCells(t, gameplay)
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Fatalf("%s: character %d is %q in %q, the game has %q in %q\nstream   %q\ngameplay %q",
				label, i, got[i].char, got[i].sgr, want[i].char, want[i].sgr, stream, gameplay)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%s: %d characters, the game has %d\nstream   %q\ngameplay %q", label, len(got), len(want), stream, gameplay)
	}
}

// presentRecorder is the production observer with each combat narration kept.
type presentRecorder struct {
	gmcpObserver
	lines map[*game.Player][]game.CombatNarration
}

func (r *presentRecorder) CombatLine(p *game.Player, n game.CombatNarration) {
	r.lines[p] = append(r.lines[p], n)
}

func (r *presentRecorder) take(p *game.Player) []game.CombatNarration {
	lines := r.lines[p]
	delete(r.lines, p)
	return lines
}

// presentFight is an attacker, a victim and a watcher in one room, each with
// full colour and every prompt field on, over the real combat callbacks.
func presentFight(t *testing.T) (rec *presentRecorder, attacker, victim, watcher *Session) {
	t.Helper()
	rec, seats := presentFightSeats(t)
	return rec, seats[0], seats[1], seats[2]
}

// presentFightSeats is presentFight with a fourth body, a second watcher. The
// seats at the given indexes play compact (PRF_COMPACT), so the same rounds
// show what the frame of a flush looks like with and without process_output's
// blank line.
func presentFightSeats(t *testing.T, compact ...int) (*presentRecorder, []*Session) {
	t.Helper()
	old := combat.GetCallbacks()
	t.Cleanup(func() { combat.SetCallbacks(old) })
	m := makeTestManagerWithVoidRooms(t)
	m.world.StopAITicker()
	sessions := make([]*Session, 0, 4)
	for i, name := range []string{"Synthia", "Mockert", "Watchet", "Compactia"} {
		s := makeTestSession(t, m, name, 1001, true)
		s.player = game.NewPlayer(i+1, name, 1001)
		p := s.player
		p.SetLevel(10)
		p.MaxHealth, p.MaxMana, p.MaxMove = 100, 100, 100
		p.SetHP(100)
		p.Mana, p.Move = 50, 10
		for _, flag := range []int{game.PrfColor1, game.PrfColor2, game.PrfDisphp, game.PrfDispmmana, game.PrfDispmove, game.PrfDispTarget, game.PrfDispTank} {
			p.SetPlrFlag(flag, true)
		}
		registerTestSession(t, m, s, name)
		sessions = append(sessions, s)
	}
	for _, i := range compact {
		sessions[i].player.SetPlrFlag(game.PrfCompact, true)
	}
	m.WireCombatCallbacks()
	if err := m.SetCombatMessageFunc(); err != nil {
		t.Fatalf("SetCombatMessageFunc: %v", err)
	}
	rec := &presentRecorder{gmcpObserver{m: m}, map[*game.Player][]game.CombatNarration{}}
	m.world.OutOfBand = rec
	attacker, victim := sessions[0], sessions[1]
	attacker.player.SetFightingBody(victim.player)
	victim.player.SetFightingBody(attacker.player)
	for _, s := range sessions {
		captureWire(s)
	}
	return rec, sessions
}

// presentFramed reports whether a prompt pass of s puts process_output's
// blank line before the prompt: everything but a compact player gets it.
func presentFramed(s *Session) bool {
	return s.player.GetFlags()&(1<<uint(game.PrfCompact)) == 0
}

// presentRound renders one flush of s for the stream: the combat lines the
// game just delivered to s, each as its own narration says it was coloured,
// then the prompt. The test supplies no colour and no role: which copy of a
// line s received is the narration's typed tone, or the comparison is blind.
func presentRound(rec *presentRecorder, s *Session) string {
	var b strings.Builder
	for _, n := range rec.take(s.player) {
		b.WriteString(mudcastStyleCombat(mudcastCombatToneOf(n), n.Text).text)
	}
	b.WriteString(mudcastStatsPromptStyled(s.player, presentFramed(s)).text)
	return b.String()
}

func TestMUDcastPresentationMatchesGameplay(t *testing.T) {
	rec, seats := presentFightSeats(t, 3)
	attacker, victim, watcher, compact := seats[0], seats[1], seats[2], seats[3]
	type seat struct {
		label string
		s     *Session
	}
	players := []seat{{"attacker", attacker}, {"victim", victim}, {"watcher", watcher}, {"compact watcher", compact}}
	stream, wire := map[string]string{}, map[string]string{}
	flush := func() {
		for _, p := range players {
			p.s.sendPromptNow()
			wire[p.label] += captureWire(p.s)
			stream[p.label] += presentRound(rec, p.s)
		}
	}

	// Round one: a hit and a miss.
	combat.DamMessage(12, attacker.player, victim.player, 0)
	combat.DamMessage(0, attacker.player, victim.player, 0)
	flush()

	// Round two: a wounding hit, with the victim's wounded-band line.
	victim.player.SetHP(20)
	combat.DamMessage(24, attacker.player, victim.player, 0)
	combat.ApplySurvivingVictimDefaultArm(attacker.player, victim.player, 1, combat.PosFighting)
	flush()

	// Round three: the lines the game sends without colour, delivered and
	// reported as World.sendNarrated does.
	for _, n := range []game.CombatNarration{
		{Kind: game.CombatNarrationDeath, Text: "An invented rat is dead!  R.I.P.\r\n"},
		{Kind: game.CombatNarrationXP, Text: "You receive 3 experience points.\r\n"},
		{Kind: game.CombatNarrationLoot, Text: "You loot 5 gold from the corpse.\r\n"},
		{Kind: game.CombatNarrationLevel, Text: "You rise a level!\r\n"},
	} {
		for _, p := range players {
			p.s.player.SendMessage(n.Text)
			rec.CombatLine(p.s.player, n)
		}
	}
	flush()

	for _, p := range players {
		// The game's last prompt is still waiting for the CRLF its next
		// output would send.
		assertSamePresentation(t, p.label, stream[p.label], wire[p.label]+"\r\n")
		// The frame of each of the three flushes: a blank line before the
		// prompt for everyone but the compact player, whose screen has none.
		want := 3
		if p.s == compact {
			want = 0
		}
		if got := strings.Count(mudcastSanitize(stream[p.label]), "\r\n\r\n"); got != want {
			t.Errorf("%s: %d blank lines over three rounds, want %d: %q", p.label, got, want, stream[p.label])
		}
	}

	// The fixture must reach every colour and both frames, or the comparison
	// proves less than it says.
	for label, spans := range map[string][]string{
		"attacker": {"\x1b[33mYou hit Mockert very hard.\x1b[0m\r\n", "\x1b[31mMockert:(pretty hurt)\x1b[0m ", "\x1b[32m100\x1b[0mH \x1b[33m50\x1b[0mM \x1b[31m10\x1b[0mV "},
		"victim":   {"\x1b[31mSynthia hits you very hard.\x1b[0m\r\n", "\x1b[31mYou wish that your wounds would stop BLEEDING so much!\x1b[0m\r\n", "\x1b[31m20\x1b[0mH "},
		"watcher":  {"\r\n\r\n\x1b[32m100\x1b[0mH ", "Synthia hits Mockert very hard.\r\n", "An invented rat is dead!  R.I.P.\r\nYou receive 3 experience points.\r\nYou loot 5 gold from the corpse.\r\nYou rise a level!\r\n\r\n"},
		// The compact watcher's prompt comes straight after the last line:
		// no blank line, and no target, as the watcher fights nobody.
		"compact watcher": {"deadly hit!!\r\n\x1b[32m100\x1b[0mH \x1b[33m50\x1b[0mM \x1b[31m10\x1b[0mV > \r\nAn invented rat is dead!"},
	} {
		for _, span := range spans {
			if !strings.Contains(stream[label], span) {
				t.Errorf("%s stream lacks %q: %q", label, span, stream[label])
			}
		}
	}
}

// The wounded line's colour is the narration's typed tone, delivered with it
// by the engine whatever the player's own colour level: a player with colour
// off is sent the plain words, and the stream still paints them as the game
// paints the wound.
func TestMUDcastWoundedToneComesTypedAndIgnoresColourLevel(t *testing.T) {
	rec, attacker, victim, _ := presentFight(t)
	p := victim.player
	for _, on := range []bool{true, false} {
		p.SetPlrFlag(game.PrfColor1, on)
		p.SetPlrFlag(game.PrfColor2, on)
		p.SetHP(20)
		if got, want := combat.BleedLine(p), screen.KRED+"You wish that your wounds would stop BLEEDING so much!"+screen.KNRM+"\r\n"; on && got != want {
			t.Fatalf("fixture: colour on, BleedLine = %q, want %q", got, want)
		}
		if got, want := combat.BleedLine(p), "You wish that your wounds would stop BLEEDING so much!\r\n"; !on && got != want {
			t.Fatalf("fixture: colour off, BleedLine = %q, want %q", got, want)
		}
		rec.take(p)
		combat.ApplySurvivingVictimDefaultArm(attacker.player, p, 1, combat.PosFighting)
		lines := rec.take(p)
		if len(lines) != 1 {
			t.Fatalf("colour %t: %d lines reported for the wound, want 1: %+v", on, len(lines), lines)
		}
		if lines[0].Kind != game.CombatNarrationCondition || lines[0].Tone != combat.CombatToneWounded {
			t.Fatalf("colour %t: the wound was reported %+v, want the condition kind and the wounded tone", on, lines[0])
		}
		if got, want := mudcastStyleCombat(mudcastCombatToneOf(lines[0]), lines[0].Text).text,
			"\x1b[31mYou wish that your wounds would stop BLEEDING so much!\x1b[0m\r\n"; got != want {
			t.Fatalf("colour %t: wound renders %q, want %q", on, got, want)
		}
	}
}

// The tone is read from the narration, never from the words: the wound's
// words without the wound's tone are not painted, a tone paints whatever it
// is attached to, and a tone the stream does not know paints nothing.
func TestMUDcastCombatToneIsTheNarrationsNotTheWording(t *testing.T) {
	_, _, victim, _ := presentFight(t)
	wound := mudcastSanitize(combat.BleedLine(victim.player))
	for _, tc := range []struct {
		name string
		n    game.CombatNarration
		want string
	}{
		{"the wound's words, untoned", game.CombatNarration{Kind: game.CombatNarrationCondition, Text: wound}, wound},
		{"another condition line", game.CombatNarration{Kind: game.CombatNarrationCondition, Text: "That really did HURT!\r\n"}, "That really did HURT!\r\n"},
		{"the wound's kind and tone, other words", game.CombatNarration{Kind: game.CombatNarrationCondition, Tone: combat.CombatToneWounded, Text: "An invented line.\r\n"}, "\x1b[31mAn invented line.\x1b[0m\r\n"},
		{"the wound's words under another kind, wounded", game.CombatNarration{Kind: game.CombatNarrationXP, Tone: combat.CombatToneWounded, Text: wound}, "\x1b[31m" + strings.TrimSuffix(wound, "\r\n") + "\x1b[0m\r\n"},
		{"outgoing", game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneOutgoing, Text: "You hit.\r\n"}, "\x1b[33mYou hit.\x1b[0m\r\n"},
		{"incoming", game.CombatNarration{Kind: game.CombatNarrationMiss, Tone: combat.CombatToneIncoming, Text: "A rat misses you.\r\n"}, "\x1b[31mA rat misses you.\x1b[0m\r\n"},
		{"a tone the stream does not know", game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatLineTone(200), Text: "You hit.\r\n"}, "You hit.\r\n"},
	} {
		tone := mudcastCombatToneOf(tc.n)
		if got := mudcastStyleCombat(tone, tc.n.Text).text; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMUDcastStyleCombatText(t *testing.T) {
	for _, tc := range []struct {
		name string
		tone mudcastCombatTone
		in   string
		want string
	}{
		{"act line without its CRLF", mudcastToneOutgoing, "You hit.", "\x1b[33mYou hit.\x1b[0m\r\n"},
		{"C's reversed ending", mudcastToneIncoming, "A rat hits you.\n\r", "\x1b[31mA rat hits you.\x1b[0m\r\n"},
		{"neutral has no reset", mudcastToneNeutral, "A rat is dead!\r\n", "A rat is dead!\r\n"},
		{"spaces and inner blank line kept", mudcastToneIncoming, "  one\r\n\r\ntwo  three\r\n", "\x1b[31m  one\x1b[0m\r\n\r\n\x1b[31mtwo  three\x1b[0m\r\n"},
		{"leading blank line kept", mudcastToneIncoming, "\r\none\r\n", "\r\n\x1b[31mone\x1b[0m\r\n"},
		{"a line of spaces is not painted", mudcastToneIncoming, "one\r\n  \r\ntwo\r\n", "\x1b[31mone\x1b[0m\r\n  \r\n\x1b[31mtwo\x1b[0m\r\n"},
		{"wounded is the game's red", mudcastToneWounded, "You wish.\r\n", "\x1b[31mYou wish.\x1b[0m\r\n"},
		{"empty", mudcastToneIncoming, "", ""},
		{"blank", mudcastToneIncoming, " \t\r\n", ""},
		{"only line breaks", mudcastToneIncoming, "\r\n\r\n", ""},
		{"controls only", mudcastToneIncoming, "\x1b[44m\x07", ""},
	} {
		if got := mudcastStyleCombat(tc.tone, tc.in).text; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	for _, p := range styleInjectPayloads {
		text := "Before" + p.in
		if !p.atEnd {
			text += "After"
		}
		for tone := range mudcastToneSGR {
			got := mudcastStyleCombat(mudcastCombatTone(tone), text).text
			assertStreamTextIsClean(t, p.name, strings.NewReplacer("\x1b[33m", "", "\x1b[31m", "", "\x1b[0m", "").Replace(got))
			presentCells(t, got)
			// The palette's tokens are the only escapes left, so the frame
			// is one the capture lane publishes (mudcastTrustedStreamText).
			if !mudcastTrustedStreamText(got) {
				t.Errorf("%s: styled text is not trusted stream text: %q", p.name, got)
			}
		}
	}
	// A string sequence opened in the text runs to the end of the text, as
	// it would on a terminal: nothing after it comes back as a second line.
	if got, want := mudcastStyleCombat(mudcastToneIncoming, "one\r\n\x1b]0;open\r\nMARKER two\r\n").text, "\x1b[31mone\x1b[0m\r\n"; got != want {
		t.Errorf("unterminated string sequence: %q, want %q", got, want)
	}
}

// A hostile name cannot add an escape or a line to the prompt.
func TestMUDcastStyledPromptNameIsContained(t *testing.T) {
	_, attacker, victim, _ := presentFight(t)
	victim.player.Name = "\x1b]0;pwn\x07mock\x1b[44mert\r\nSECOND"
	got := mudcastStatsPromptStyled(attacker.player, true).text
	presentCells(t, got)
	if strings.Contains(got, "pwn") || strings.Count(got, "\n") != 2 || !strings.Contains(got, "\x1b[31mMockert:(excellent)\x1b[0m ") {
		t.Fatalf("prompt = %q", got)
	}
	if !mudcastTrustedStreamText(got) {
		t.Fatalf("the styled prompt is not trusted stream text: %q", got)
	}
	if got := mudcastStatsPromptStyled(nil, true).text; got != "" {
		t.Fatalf("nil player prompt = %q, want empty", got)
	}
}

// The prompt's frame is the flush's: the blank line only when the player's
// prompt pass put one there, and nothing else changes between the two.
func TestMUDcastStyledPromptFrameFollowsTheFlush(t *testing.T) {
	_, seats := presentFightSeats(t)
	for _, s := range []*Session{seats[1], seats[3]} {
		framed, bare := mudcastStatsPromptStyled(s.player, true).text, mudcastStatsPromptStyled(s.player, false).text
		if want := "\r\n" + bare; framed != want {
			t.Fatalf("%s: framed prompt = %q, want the bare one behind one CRLF %q", s.playerName, framed, want)
		}
		if strings.HasPrefix(bare, "\r\n") || strings.Contains(bare, "\r\n\r\n") || !strings.HasSuffix(bare, "> \r\n") {
			t.Fatalf("%s: bare prompt = %q, want vitals then \"> \" and one CRLF", s.playerName, bare)
		}
		presentCells(t, framed)
		if !mudcastTrustedStreamText(framed) {
			t.Fatalf("%s: the styled prompt is not trusted stream text: %q", s.playerName, framed)
		}
		// What the player's own prompt pass frames, for the same character.
		want := presentFramed(s)
		s.notePlayerOutput()
		s.sendPromptNow()
		wire := captureWire(s)
		if got := strings.HasPrefix(wire, "\r\n"); got != want {
			t.Fatalf("%s: the player's prompt pass framed = %t, the stream's = %t: %q", s.playerName, got, want, wire)
		}
	}
}
