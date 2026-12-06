package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
)

// The terminal: what a line-oriented client sees and how its input lines are
// routed. Telnet and the browser client both drive a session through it, so a
// player sees the same bytes whichever way they connect (R1). The transports
// keep only their framing: telnet's IAC negotiation, the browser's JSON
// envelope.

// GreetingsLogo is C's login greeting (lib/text/greetings), checked against
// the oracle's bytes by TestGreetingsLogoMatchesCFixture.
const GreetingsLogo = "\r\n\r\n" +
	"         (_____)           (_)    (_____)\r\n" +
	"   _     /  __ \\           | |    |  __ \\                            _\r\n" +
	"  ;*;   /| |  | | __ _ _ __| | __ | |__) |_ _(_      _)_ __ (___)   ;*;\r\n" +
	"   =    /| |  | |/ _` | '__| |/ / |  ___/ _` \\ \\ /\\ / / '_ \\/ __|    =\r\n" +
	" .***.  /| |__| | (_| | |  |   <  | |  | (_| |\\ V  V /| | | \\__ \\  .***.\r\n" +
	" ~~~~~  /|_____/ \\__,_|_|  |_|\\_\\ |||   \\__,_| \\_/\\_/ |_| |_|___/  ~~~~~\r\n" +
	"                                  |||\r\n" +
	"                                  |||\r\n" +
	"                                  `.'\r\n\r\n" +
	"             Based on CircleMUD 3.0 created by J. Elson and\r\n" +
	"            DikuMUD Gamma 0.0 created by K. Nyboe, T. Madsen,\r\n" +
	"                H. Staerfeldt, M. Seifert, and S. Hammer\r\n\r\n" +
	"   As of 10-17-2008 there has been a pwipe.  Enjoy your new adventures!\r\n" +
	"\r\n\r\n"

// CompactGreetingsLogo is the narrow-screen (40-column) login greeting sent
// only when a browser terminal explicitly reports 0 < cols < 76.
const CompactGreetingsLogo = "\r\n" +
	" .***.                            .***.\r\n" +
	" ~~~~~      D A R K  P A W N S    ~~~~~\r\n\r\n" +
	"  Based on CircleMUD 3.0 created by J.\r\n" +
	" Elson and DikuMUD Gamma 0.0 created by\r\n" +
	" K. Nyboe, T. Madsen, H. Staerfeldt, M.\r\n" +
	"         Seifert, and S. Hammer\r\n\r\n" +
	"As of 10-17-2008 there has been a pwipe.\r\n" +
	"Enjoy your new adventures!\r\n\r\n"

// operatorVersion stores the version passed to SetOperatorGreeting so
// CompactTerminalGreeting can render the same production banner at narrow width.
var operatorVersion atomic.Pointer[string]

// operatorGreeting is configured once at startup. Nil retains the C greeting.
var operatorGreeting atomic.Pointer[string]

// SetOperatorGreeting enables the explicitly selected operator overlay. Empty
// version restores C's greeting. Only the dated pwipe line in src/config.c:253
// is replaceable; logo, attribution, spacing and terminal prompt stay intact.
// greetingCreditCenter is the shared midpoint column of the three credit
// lines in C's GREETINGS.
const greetingCreditCenter = 36

func SetOperatorGreeting(version string) {
	if version == "" {
		operatorGreeting.Store(nil)
		operatorVersion.Store(nil)
		return
	}
	trimmed := strings.TrimPrefix(version, "v")
	operatorVersion.Store(&trimmed)
	text := "Dark Pawns MUD v" + trimmed + " - https://darkpawns.org"
	// Center under the CircleMUD/DikuMUD credit lines above it, whose
	// midpoints sit at column 36 (src/config.c:248-250).
	pad := (2*greetingCreditCenter - len(text) + 1) / 2
	if pad < 0 {
		pad = 0
	}
	line := strings.Repeat(" ", pad) + text
	greeting := strings.Replace(GreetingsLogo, "   As of 10-17-2008 there has been a pwipe.  Enjoy your new adventures!", line, 1)
	operatorGreeting.Store(&greeting)
}

// CompactTerminalGreeting is the narrow-width greeting paired with the same
// name prompt as TerminalGreeting.
func CompactTerminalGreeting() string {
	greeting := CompactGreetingsLogo
	if ver := operatorVersion.Load(); ver != nil {
		banner := "Dark Pawns MUD v" + *ver + "\r\nhttps://darkpawns.org"
		greeting = strings.Replace(
			greeting,
			"As of 10-17-2008 there has been a pwipe.\r\nEnjoy your new adventures!",
			banner,
			1,
		)
	}
	return "\r\n" + NormalizeCRLF(greeting) + NormalizeCRLF("\r\nBy what name do you wish to be known? ")
}

// TerminalGreeting is what a terminal client receives on connect: the
// greeting, then the name prompt. C emits one visible line break at the
// ident-to-name boundary; it is sent as a well-formed CRLF rather than C's
// legacy LFCR. The leading CRLF is C's too: a connection is accepted after
// the game loop's fd sets are built, so the prompt loop marks the fresh
// descriptor before its first flush and process_output sends that first
// flush with its prepended interruption CRLF (comm.c:645-648, 1621, 1641).
func TerminalGreeting() string {
	greeting := GreetingsLogo
	if overlay := operatorGreeting.Load(); overlay != nil {
		greeting = *overlay
	}
	return "\r\n" + NormalizeCRLF(greeting) + NormalizeCRLF("\r\nBy what name do you wish to be known? ")
}

// TerminalFrameKind says how a transport frames rendered output.
type TerminalFrameKind int

const (
	// FrameText is ordinary output, written as is.
	FrameText TerminalFrameKind = iota
	// FramePrompt is the command prompt (telnet marks it with IAC EOR).
	FramePrompt
	// FrameEntryPrompt is a login or character-creation prompt. Secret asks
	// the client to stop echoing input (a password).
	FrameEntryPrompt
	// FrameGMCP is out-of-band data for clients that asked for it.
	FrameGMCP
	// FrameInputMark is the internal line-read marker (ClearPromptShown); a
	// writer applies it to the prompt state and writes nothing.
	FrameInputMark
	// FrameAliasedInputMark is the marker for a line taken from an alias
	// expansion, which leaves the prompt state set.
	FrameAliasedInputMark
	// FrameOutOfBand is a harness-only control marker written verbatim to the
	// transport without mutating prompt state or adding line endings.
	FrameOutOfBand
)

// TerminalFrame is one queued session message rendered for a terminal.
type TerminalFrame struct {
	Kind        TerminalFrameKind
	Text        string
	Secret      bool
	GMCPPackage string
	GMCPPayload string
}

// RenderTerminalFrame renders one message from a session's send channel as
// the bytes a terminal shows. ok is false for messages a terminal does not
// display (structured state and vars).
func RenderTerminalFrame(msg []byte) (TerminalFrame, bool) {
	var sm ServerMessage
	if err := json.Unmarshal(msg, &sm); err != nil {
		return TerminalFrame{}, false
	}
	data, _ := sm.Data.(map[string]any)
	switch sm.Type {
	case MsgOutOfBand:
		text, ok := data["text"].(string)
		if !ok {
			return TerminalFrame{}, false
		}
		return TerminalFrame{Kind: FrameOutOfBand, Text: text}, true
	case MsgEvent:
		text, ok := data["text"].(string)
		if !ok {
			return TerminalFrame{}, false
		}
		// A raw event carries control bytes that must reach the terminal
		// untouched (C's infobar), with no line ending added.
		if eventType, _ := data["type"].(string); eventType == "raw" {
			return TerminalFrame{Kind: FrameText, Text: text}, true
		}
		return TerminalFrame{Kind: FrameText, Text: NormalizeCRLF(ensureLineEnded(text))}, true
	case MsgError:
		message, ok := data["message"].(string)
		if !ok {
			return TerminalFrame{}, false
		}
		return TerminalFrame{Kind: FrameText, Text: NormalizeCRLF(fmt.Sprintf("\r\n!! %s\r\n", message))}, true
	case MsgText:
		text, ok := data["text"].(string)
		if !ok {
			return TerminalFrame{}, false
		}
		// C's send_to_char writes the string verbatim (src/comm.c:2335 →
		// write_to_output :1348) and process_output adds exactly one
		// noncompact frame (:1630-1632). The unconditional append emitted a
		// second terminator for already-terminated values — three CRLFs
		// before the prompt where C prints two (PR #1923 review). Same rule
		// as the text event: append only what is missing.
		return TerminalFrame{Kind: FrameText, Text: NormalizeCRLF(ensureLineEnded(text))}, true
	case MsgPrompt:
		// The prompt travels through the send channel so it is written only
		// after the command's queued output (C: comm.c:637-642 flush output,
		// then prompt).
		prompt := "> "
		if text, ok := data["text"].(string); ok && text != "" {
			prompt = text
		}
		if raw, _ := data["raw"].(bool); raw {
			return TerminalFrame{Kind: FramePrompt, Text: prompt}, true
		}
		return TerminalFrame{Kind: FramePrompt, Text: NormalizeCRLF(prompt)}, true
	case MsgCharCreate:
		// Nanny prompts are already byte-exact C strings. MENU contains mixed
		// LF/CR ordering on purpose, so they bypass the newline normalizer.
		secret, _ := data["secret"].(bool)
		prompt, _ := data["prompt"].(string)
		return TerminalFrame{Kind: FrameEntryPrompt, Text: prompt, Secret: secret}, true
	case "gmcp":
		pkg, _ := data["package"].(string)
		payload, _ := data["json"].(string)
		if pkg == "" {
			return TerminalFrame{}, false
		}
		return TerminalFrame{Kind: FrameGMCP, GMCPPackage: pkg, GMCPPayload: payload}, true
	case "input_mark":
		if aliased, _ := data["aliased"].(bool); aliased {
			return TerminalFrame{Kind: FrameAliasedInputMark}, true
		}
		return TerminalFrame{Kind: FrameInputMark}, true
	case MsgState, MsgVars, MsgTokenRefresh:
		// Structured client data and credentials; the text stream carries
		// everything a terminal shows. (A rotated token used to fall through
		// to the default case and print its JSON envelope at the player.)
		return TerminalFrame{}, false
	default:
		return TerminalFrame{Kind: FrameText, Text: NormalizeCRLF(fmt.Sprintf("[%s]\r\n", string(msg)))}, true
	}
}

// TrackPrompt applies C's has_prompt to a frame on its way to the player
// (comm.c:1620-1643). A written playing prompt marks the prompt as showing;
// text that then arrives before the player sends a line interrupts it, so
// process_output writes it with a leading CR LF. Reading a line clears the
// state (ClearPromptShown), so a command's own output starts on the line the
// player typed. Both transport writers call this in write order.
func (s *Session) TrackPrompt(f TerminalFrame) TerminalFrame {
	switch f.Kind {
	case FrameInputMark:
		s.promptShown.Store(false)
	case FrameAliasedInputMark:
		s.promptShown.Store(true)
	case FramePrompt:
		s.promptShown.Store(true)
	case FrameText:
		if f.Text != "" && s.promptShown.Swap(false) {
			f.Text = "\r\n" + f.Text
		}
	}
	return f
}

// inputMarkFrame is an internal frame that travels the send channel in order
// with the output. It carries nothing to the player; the writer uses it to
// clear the prompt state at exactly the point in the stream where the line was
// read. Clearing it from the reading goroutine instead would race the writer:
// a typed-ahead line could be read before the previous prompt was written.
var inputMarkFrame = []byte(`{"type":"input_mark"}`)

// inputMarkAliasedFrame marks a line taken from an alias expansion. C sets
// has_prompt = 1 for such a line in the playing branch (comm.c:621-623,
// "to prevent recursive aliases"), so its output carries the interruption
// CR LF.
var inputMarkAliasedFrame = []byte(`{"type":"input_mark","data":{"aliased":true}}`)

// ClearPromptShown is C's d->has_prompt = 0 when a line is taken from the
// descriptor's input queue (comm.c:613), placed in the output stream.
func (s *Session) ClearPromptShown() {
	if s.stageHeartbeat(inputMarkFrame, "", false) {
		return
	}
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.sendClosed || s.send == nil {
		return
	}
	select {
	case s.send <- inputMarkFrame:
	default:
	}
}

// MarkAliasedInput is ClearPromptShown for a line taken from an alias
// expansion: C leaves has_prompt set for it (comm.c:621-623).
func (s *Session) MarkAliasedInput() {
	if s.stageHeartbeat(inputMarkAliasedFrame, "", false) {
		return
	}
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.sendClosed || s.send == nil {
		return
	}
	select {
	case s.send <- inputMarkAliasedFrame:
	default:
	}
}

// IsInputMarkFrame reports whether a queued message is one of the internal
// line-read markers, which no client ever receives.
func IsInputMarkFrame(msg []byte) bool {
	return bytes.Equal(msg, inputMarkFrame) || bytes.Equal(msg, inputMarkAliasedFrame)
}

// ensureLineEnded appends CRLF only to text that carries no line ending at all.
// A trailing '\r' already ends the line: C's historical LFCR pair ("\n\r") ends
// most handler output, and appending another CRLF after it injects a blank line
// the oracle never wrote whenever one command emits two messages (do_string's
// WARNING/Ok pair is the first vehicle that exposed it — modify.c:632,765).
var trailingTerminalCSI = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]$`)

func ensureLineEnded(text string) string {
	// A trailing color reset follows the line ending in C act/mudlog output.
	// Inspect the visible suffix while preserving every original control byte.
	visible := text
	for {
		loc := trailingTerminalCSI.FindStringIndex(visible)
		if loc == nil {
			break
		}
		visible = visible[:loc[0]]
	}
	if strings.HasSuffix(visible, "\n") || strings.HasSuffix(visible, "\r") {
		return text
	}
	return text + "\r\n"
}

// NormalizeCRLF keeps complete line-ending pairs — "\r\n" and C's historical
// "\n\r" — verbatim and converts lone "\r" and lone "\n" controls to "\r\n".
// Much of the game's text (MOTD, room and help files) is stored with bare
// "\n"; a raw terminal treats a lone LF as line-feed-only and staircases the
// output. Pairs are never rewritten: C's final write path emits the string's
// own spelling untransformed (send_to_char → write_to_output →
// write_to_descriptor, src/comm.c:2335, :1348, :1380), so do_compare's
// "They're the same thing!\n\r" (src/new_cmds.c:1991) must reach the wire as
// LFCR just as C writes it. Idempotent.
func NormalizeCRLF(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\r' && i+1 < len(s) && s[i+1] == '\n',
			c == '\n' && i+1 < len(s) && s[i+1] == '\r':
			b.WriteString(s[i : i+2])
			i++
		case c == '\r', c == '\n':
			b.WriteString("\r\n")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// TerminalNamed reports whether the terminal has accepted a name and handed
// the login to the nanny. Telnet reads the name line with its pre-login
// reader until then.
func (s *Session) TerminalNamed() bool {
	return s.terminalNamed
}

// TerminalLine routes one complete input line from a terminal client to the
// state that owns it, as C's nanny and command interpreter do. It reports
// false when the connection should close.
func (s *Session) TerminalLine(rawLine string) bool {
	// Telnet and the browser terminal both arrive here: apply C's
	// process_input character pass before any consumer sees the line, then
	// C's over-long line rule (src/comm.c:1969-1999): the truncation notice
	// is written before the cut command runs (DP-1528).
	rawLine = cInputLine(rawLine)
	rawLine, notice := cTruncateInputLine(rawLine)
	if notice != "" {
		s.Send(notice)
	}
	// C's seam consumes a DP_CLOCK control before the history step; every
	// other line runs it (src/comm.c:1999-2005).
	if !clockControlLine(strings.TrimSpace(rawLine)) {
		var queued bool
		if rawLine, queued = s.applyInputHistory(rawLine); !queued {
			if !s.SendClosed() {
				s.SendPrompt()
			}
			return true
		}
	}
	line := strings.TrimSpace(rawLine)
	if !s.terminalNamed {
		return s.terminalName(rawLine)
	}

	// The oracle harness control is intercepted before player/session command
	// handling so the trigger itself consumes no command RNG, wait state, or
	// activity state. Only the pumped heartbeats may draw.
	if s.HandleClockControl(line) {
		return true
	}

	// DP-928: any inbound traffic proves the connection is alive, so the
	// linkdead reaper sees it.
	s.OnInboundActivity()

	// C's game loop takes a line off d->input only when the descriptor's
	// character is ready (src/comm.c:597). The nanny's name step loads an
	// existing character with wait = 1 (src/interpreter.c:1766); under the
	// frozen clock only a pulsing pass decrements it, so the password and the
	// lines behind it wait on the queue until a pump, as they do in the oracle.
	if s.holdEntryLine(rawLine) {
		return !s.SendClosed()
	}

	// C's src/comm.c:597 gates non-playing descriptor states (CON_MENU,
	// char creation with a loaded character, and the pager) behind
	// --(d->character->wait) <= 0. Queue here before ClearPromptShown/SendPrompt
	// so held lines emit neither output nor a premature prompt. Descriptor
	// writing states stay ahead of the command queue cap per DP-1400.
	if s.player != nil && (s.IsCharCreating() || s.IsMenuActive() || s.IsPaging()) {
		if s.queueNonPlayingLine(rawLine) {
			return !s.SendClosed()
		}
	}

	// C reads one line per descriptor, then flushes every descriptor's output
	// with its prompt in the same pass (comm.c:626-642). This line's own
	// prompt is queued below; the others its command reached (a say, an
	// attack, a death) get theirs when it is done (DP-1307).
	s.ClearPromptShown()
	s.flushPendingAsync()
	s.inputBusy.Store(true)
	defer func() {
		s.inputBusy.Store(false)
		if s.manager != nil {
			s.manager.flushAsyncPrompts()
		}
	}()

	switch {
	case s.IsCharCreating() || s.IsMenuActive():
		// A blank line is meaningful during character creation (the "PRESS
		// RETURN" step), so it is forwarded, not swallowed.
		s.terminalError(s.terminalCharInput(rawLine))
	case s.IsPaging():
		// Output pager (DP-1195): while paging, every input line, including a
		// bare RETURN (next page), goes to the pager, never the interpreter
		// (C: comm.c:617 showstr_count routing). It sits above the empty-line
		// refresh so RETURN reaches the pager; SendPrompt then selects C's
		// pager or ordinary playing prompt from the resulting state.
		s.terminalError(s.terminalPagerInput(line))
		if !s.SendClosed() {
			s.SendPrompt()
		}
	case s.IsTextEditing():
		// CON_TEDIT owns every complete line, including an empty one: C's
		// string_add appends it to d->str.
		s.terminalError(s.terminalCommand("", nil, rawLine))
		if !s.SendClosed() {
			s.SendPrompt()
		}
	case s.IsRoomEditing() || s.IsMeditEditing() || s.IsOeditEditing() || s.IsZoneEditing() || s.IsSeditEditing():
		// CON_REDIT, CON_MEDIT, CON_OEDIT, CON_ZEDIT and CON_SEDIT own every
		// complete line, including a bare RETURN at a numeric prompt
		// ("Field must be numerical, try again : ").
		s.terminalError(s.terminalCommand("", nil, rawLine))
		if !s.SendClosed() {
			s.SendPrompt()
		}
	case line == "":
		// C's game_loop hands a bare RETURN to command_interpreter like any
		// other dequeued line (comm.c:628). It draws its leading number(0,3)
		// and clears AFF_HIDE, then returns on the empty argument without
		// output (interpreter.c:889-895). The prompt is refreshed after,
		// queued behind the output flush (C: comm.c:633-648). Because the
		// input printed nothing, process_output is skipped and make_prompt
		// queues the infobar repaint into d->output, which the next pass
		// flushes (comm.c:644-649, 1613-1640; DP-1539).
		s.terminalError(s.terminalCommand("", nil, rawLine))
		if !s.SendClosed() {
			s.infoBarRepaintPending.Store(true)
			s.SendPrompt()
		}
	default:
		// C tokenization (interpreter.c:883-907): a non-letter first character
		// is a one-character command, no separating space needed ("'hello").
		cmdWord, cmdArgs := SplitCommandInput(line)
		s.terminalError(s.terminalCommand(cmdWord, cmdArgs, rawLine))
		// Queued after the command so its output drains first, then the
		// prompt, as C flushes before prompting.
		if !s.SendClosed() {
			s.SendPrompt()
		}
	}
	return !s.SendClosed()
}

// terminalName is C's CON_GET_NAME: the connection stays open until it
// receives a usable name, and an empty line ends it.
func (s *Session) terminalName(name string) bool {
	// C creates d->character on the first input at the name prompt, before it
	// even checks for an empty line (src/interpreter.c:1743-1752): from here a
	// close_socket sees a character, whether or not it has a name.
	s.markDescriptorBound()
	s.terminalNamed = true
	data, err := json.Marshal(LoginData{PlayerName: name})
	if err == nil {
		err = s.sendClientMessage(MsgLogin, data)
	}
	if err != nil && !s.SendClosed() {
		s.sendTerminalText(fmt.Sprintf("\r\nLogin failed: %v\r\n", err))
		return false
	}
	// handleLogin rejects bad credentials without an error: it has queued the
	// reason and closed the send channel.
	return !s.SendClosed()
}

func (s *Session) terminalCharInput(choice string) error {
	data, err := json.Marshal(map[string]any{"choice": choice})
	if err != nil {
		return err
	}
	return s.sendClientMessage(MsgCharInput, data)
}

func (s *Session) terminalPagerInput(line string) error {
	data, err := json.Marshal(map[string]any{"choice": line})
	if err != nil {
		return err
	}
	return s.sendClientMessage(MsgPagerInput, data)
}

func (s *Session) terminalCommand(cmd string, args []string, rawLine string) error {
	data, err := json.Marshal(CommandData{
		Command: cmd,
		Args:    args,
		RawLine: rawLine,
		RawArgs: CommandArgumentText(rawLine),
	})
	if err != nil {
		return err
	}
	return s.sendClientMessage(MsgCommand, data)
}

func (s *Session) sendClientMessage(msgType string, data json.RawMessage) error {
	// TerminalLine has already applied cInputLine and cTruncateInputLine;
	// dispatch directly with alreadyFramed=true so the line is never cut or
	// noticed a second time.
	return s.dispatchClientMessage(ClientMessage{Type: msgType, Data: data}, true)
}

// terminalError shows a routing error the way telnet always has.
func (s *Session) terminalError(err error) {
	if err != nil {
		s.sendTerminalText(fmt.Sprintf("Error: %v\r\n", err))
	}
}

// sendTerminalText queues transport text that is not game output (the name
// dialogue, routing errors), normalized like all terminal text.
func (s *Session) sendTerminalText(text string) {
	s.sendRawEvent(NormalizeCRLF(text))
}
