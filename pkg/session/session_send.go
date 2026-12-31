// Package session manages WebSocket connections and player sessions.
package session

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
)

func (s *Session) sendWelcome(token string) {
	roomVNum := s.player.GetRoom()
	room, ok := s.manager.world.GetRoom(roomVNum)
	if !ok || room == nil {
		roomVNum = game.MortalStartRoom
		room, ok = s.manager.world.GetRoom(roomVNum)
		if !ok || room == nil {
			slog.Error("sendWelcome: mortal start room not found", "vnum", roomVNum)
			return
		}
	}

	// A GMCP client learns who it is before the entry look reports the room.
	s.reofferGMCPClientGUI()
	s.gmcpSync()

	// Welcome text — matches C WELC_MESSG (config.c:256).
	welcomeMsg, err := json.Marshal(ServerMessage{
		Type: MsgEvent,
		Data: EventData{
			Type: "text",
			Text: "\r\nWelcome to Dark Pawns! May your visit here be... Interesting.\r\n\r\n",
		},
	})
	if err == nil {
		s.sendGuarded(welcomeMsg)
	}

	// The canonical room result now supplies both C-faithful text and the
	// unchanged structured "you're in the world" state signal.
	s.sendRoomObservation(roomVNum, false, token)
	// C's first CON_PLAYING game-loop pass prints a prompt after the welcome
	// and entry look. No command has arrived yet to trigger TerminalLine's
	// ordinary SendPrompt path (comm.c:637-642).
	s.SendPrompt()
}

// sendError sends an error message to the player.
// Safe to call after session takeover — the guarded send no-ops on a closed
// channel.
func (s *Session) sendError(text string) {
	msg, err := json.Marshal(ServerMessage{
		Type: MsgError,
		Data: ErrorData{Message: text},
	})
	if err != nil {
		slog.Error("json.Marshal error", "error", err)
		return
	}
	s.sendGuarded(msg)
}

// sendErrorWithState sends an error message, then re-sends the current expected prompt.
// This is the SEEP (State-Echo Error Protocol) implementation.
// Agents receive deterministic state recovery after every error.
// Humans see the same error + prompt they already see — no behavioral change.
func (s *Session) sendErrorWithState(err error) {
	if s.SendClosed() {
		return
	}
	s.sendError(err.Error())

	// Re-broadcast the current expected input, derived from server state.
	switch {
	case s.menuActive:
		s.resendCurrentMenuPrompt()
	case s.charCreating:
		s.resendCurrentCharPrompt()
	case !s.authenticated:
		// Not in char creation, not authenticated — prompt for login
		s.sendCharCreatePrompt("login", "Send a login message to begin.",
			charOpts("login", "{type:'login', data:{player_name, password, new_char}}"))
	case s.authenticated && s.player != nil:
		// Already in the world — re-send room state
		s.sendCurrentRoomState()
	}
}

// resendCurrentCharPrompt dispatches the correct char creation prompt based on s.charStage.
// Pure lookup — no DB access, no side effects.
func (s *Session) resendCurrentCharPrompt() {
	switch s.charStage {
	case "get_name":
		s.sendCharCreatePrompt("get_name", "Name: ", nil)
	case "confirm_name":
		s.sendCharCreatePrompt("confirm_name", fmt.Sprintf("Did I get that right, %s (Y/N)? ", s.charName), nil)
	case "login_password":
		s.sendCharCreatePromptWithSecret("login_password", "Password: ", nil, true)
	case "create_password":
		s.sendCharCreatePromptWithSecret("create_password", "Password: ", nil, true)
	case "confirm_password":
		s.sendCharCreatePromptWithSecret("confirm_password", "\r\nPlease retype password: ", nil, true)
	case "color":
		s.sendCharCreatePrompt("color", "Do you want ANSI color (Y/N)? ", nil)
	case "sex":
		s.sendCharCreatePrompt("sex", "What is your sex (M/F)? ", nil)
	case "race":
		s.sendCharCreatePrompt("race", RaceMenuText+"\r\nRace: ", s.getRaceOptions())
	case "class":
		menu := ClassMenuText
		if s.charRace == game.RaceHuman {
			menu = HumanClassMenuText
		}
		s.sendCharCreatePrompt("class", menu+"\r\nClass: ", s.getClassOptions(s.charRace))
	case "hometown":
		s.sendCharCreatePrompt("hometown", HometownMenuText+"\r\nSelect: ",
			charOpts("K", "Kir Drax'in", "O", "Kir-Oshi", "A", "Alaozar"))
	case "stats_roll":
		s.sendStatsRollPrompt()
	default:
		// Unknown stage — fall back to login prompt
		s.sendCharCreatePrompt("login", "Send a login message to begin.",
			charOpts("login", "{type:'login', data:{player_name, password, new_char}}"))
	}
}

// sendCurrentRoomState re-sends the player's current room state.
// Used by SEEP when an authenticated player sends an unrecognizable message.
func (s *Session) sendCurrentRoomState() {
	if s.player == nil {
		return
	}
	roomVNum := s.player.GetRoom()
	if room, ok := s.manager.world.GetRoom(roomVNum); !ok || room == nil {
		return
	}
	s.sendRoomObservation(roomVNum, false, "")
}

func (s *Session) SendMessage(message string) error { return s.sendTextMessage(message, false) }

// sendLiteralText preserves C bytes while retaining text bookkeeping and snoop.
func (s *Session) sendLiteralText(message string) { _ = s.sendTextMessage(message, true) }

func (s *Session) sendTextMessage(message string, literal bool) error {
	eventType := "text"
	if literal {
		eventType = "raw"
	}
	msg, err := json.Marshal(ServerMessage{
		Type: MsgEvent,
		Data: EventData{
			Type: eventType,
			Text: message,
		},
	})
	if err != nil {
		return fmt.Errorf("marshal error: %w", err)
	}
	if s.stageHeartbeatText(msg, message, true, literal) {
		return nil
	}
	s.forwardSnoopText(message, literal)
	s.notePlayerOutput()
	// RLock lets concurrent sends proceed but blocks the exclusive close, so we
	// never send on a closed channel (which panics even inside a select). If the
	// channel is already closed, drop silently — the client is gone.
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.sendClosed {
		return nil
	}
	select {
	case s.send <- msg:
	default:
		slog.Warn("session send channel full — dropping message", "player", s.playerName)
	}
	return nil
}

// offerSend queues msg without waiting. It reports false only when the queue is
// full, so the caller can log what it dropped. A closed session drops silently:
// the client is gone. Sending on a closed channel panics even inside a select,
// which on a telnet input goroutine would stop the server.
func (s *Session) offerSend(msg []byte) bool {
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.sendClosed {
		return true
	}
	select {
	case s.send <- msg:
		return true
	default:
		return false
	}
}

// sendGuarded delivers a pre-marshaled message under the same
// sendMu/sendClosed discipline as SendMessage. A bare blocking send parked on
// a full channel is woken by CloseSend (the link-dead takeover) into a "send
// on closed channel" panic — fatal on the recover-less telnet input
// goroutine. Drops when full (SendMessage's backpressure policy) and no-ops
// when closed.
func (s *Session) sendGuarded(message []byte) {
	if s.stageHeartbeat(message, "", false) {
		return
	}
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.sendClosed {
		return
	}
	select {
	case s.send <- message:
		if text, ok := promptableMessageText(message); ok && text != "" {
			s.notePlayerOutput()
		}
	default:
		slog.Warn("session send channel full — dropping message", "player", s.playerName)
	}
}

// promptableMessageText recognizes the output that C process_output would
// append a prompt to (src/comm.c:1634-1635). Raw control events manage their
// own prompt state; structured state and entry frames contain no playing text.
func promptableMessageText(message []byte) (string, bool) {
	frame, ok := RenderTerminalFrame(message)
	if !ok || frame.Kind != FrameText {
		return "", false
	}
	var sm struct {
		Data struct {
			Type string `json:"type"`
		} `json:"data"`
	}
	if json.Unmarshal(message, &sm) != nil || sm.Data.Type == "raw" {
		return "", false
	}
	return frame.Text, true
}

// sendPlayerText queues one player-facing text frame with the same envelope,
// heartbeat staging and snoop forwarding the world MessageSink uses for a
// registered session (MsgEvent type "text"). Crash_load's equip checks run
// before the character has a world reference or a session-registry entry
// (src/interpreter.c:2184-2189), so the entry path hands its bytes to the
// descriptor that owns them — C's send_to_char writes ch->desc — instead of
// resolving the player by name.
func (s *Session) sendPlayerText(text string) {
	if s == nil || text == "" {
		return
	}
	msg, err := json.Marshal(ServerMessage{
		Type: MsgEvent,
		Data: EventData{Type: "text", Text: text},
	})
	if err != nil {
		slog.Error("json.Marshal error in sendPlayerText", "error", err)
		return
	}
	if s.stageHeartbeat(msg, text, true) {
		return
	}
	s.notePlayerOutput()
	s.forwardSnoopOutput(text)
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.sendClosed {
		return
	}
	select {
	case s.send <- msg:
	default:
		slog.Warn("session sendPlayerText channel full — dropping message", "player", s.playerName)
	}
}

// forwardSnoopOutput mirrors comm.c:1646-1651. C forwards the target's
// flushed descriptor output to its snooper with a percent delimiter; the
// session transport has no shared descriptor buffer, so each player-facing
// message is the smallest faithful flush unit available here.
func (s *Session) forwardSnoopOutput(message string) { s.forwardSnoopText(message, false) }

func (s *Session) forwardSnoopText(message string, literal bool) {
	if s == nil || s.manager == nil || message == "" {
		return
	}
	s.manager.snoopMu.RLock()
	snooper := s.snoopBy
	s.manager.snoopMu.RUnlock()
	if snooper != nil && snooper != s {
		_ = snooper.sendTextMessage("% "+message+"%%", literal)
	}
}

// forwardSnoopInput mirrors comm.c:1992-1998 for descriptor-backed player
// input. It is called before command/editor routing so snooping observes the
// original line rather than a rewritten command.
func (s *Session) forwardSnoopInput(command, rawArgs string, args []string) {
	if s == nil || s.manager == nil || s.player == nil || command == "" {
		return
	}
	s.manager.snoopMu.RLock()
	snooper := s.snoopBy
	s.manager.snoopMu.RUnlock()
	if snooper == nil || snooper == s {
		return
	}
	if rawArgs == "" && len(args) > 0 {
		rawArgs = strings.Join(args, " ")
	}
	line := command
	if rawArgs != "" {
		line += " " + rawArgs
	}
	snooper.Send("% " + line + "\r\n")
}

// Send sends a text message to the client (alternative method name).
// Routes through Session.send directly — not through Player.Send.
func (s *Session) Send(message string) {
	_ = s.SendMessage(message)
}

// sendRawEvent sends a transport event without the telnet adapter appending a
// line ending. C's infobar writes VT100 control bytes directly to the
// descriptor and the following command text begins immediately afterward.
func (s *Session) sendRawEvent(message string) {
	msg, err := json.Marshal(ServerMessage{
		Type: MsgEvent,
		Data: EventData{Type: "raw", Text: message},
	})
	if err != nil {
		slog.Error("json.Marshal error", "error", err)
		return
	}
	if s.stageHeartbeat(msg, "", false) {
		return
	}
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.sendClosed {
		return
	}
	select {
	case s.send <- msg:
	default:
		slog.Warn("session sendRawEvent channel full — dropping message", "player", s.playerName)
	}
}

// sendOutOfBand writes a harness-only control marker strictly in FIFO order
// behind already-queued output without touching outputSincePrompt or TrackPrompt.
func (s *Session) sendOutOfBand(message string) {
	msg, err := json.Marshal(ServerMessage{
		Type: MsgOutOfBand,
		Data: EventData{Type: "raw", Text: message},
	})
	if err != nil {
		slog.Error("json.Marshal error", "error", err)
		return
	}
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.sendClosed || s.send == nil {
		return
	}
	select {
	case s.send <- msg:
	default:
		slog.Warn("session sendOutOfBand channel full — dropping message", "player", s.playerName)
	}
}

// notePlayerOutput records player-bound output since the last prompt. C's
// process_output appends "\r\n" plus the prompt to every output flush
// (comm.c:1624-1640), so the session needs to know whether a flush happened
// to reproduce that trailing framing.
func (s *Session) notePlayerOutput() {
	s.outputSincePrompt.Add(1)
}

// SendPrompt enqueues a prompt marker on the session's outgoing channel so the
// transport writes the prompt only after all earlier output (FIFO ordering).
// Telnet renders it as the "> " command prompt; WebSocket clients may ignore
// it. Sharing the channel with command output guarantees C's game-loop order
// (comm.c:637-642): output is flushed first, the prompt is written after.
// When player output was flushed since the previous prompt, C's flush frame
// is "\r\n" + prompt (non-compact process_output); without pending output the
// bare game-loop prompt pass writes the prompt alone.
// Safe to call when the channel is closed — the send is dropped like SendMessage.
func (s *Session) SendPrompt() {
	if s.deferHeartbeatPrompt() {
		return
	}
	s.sendPromptNow()
}

func (s *Session) sendPromptNow() {
	deferredRepaint := s.infoBarRepaintPending.Swap(false)
	// Every prompt pass consumes the stream trigger, including the pager and
	// editor passes below, so it never outlives the flush it belongs to.
	streamPrompt := s.takeMUDcastPromptArm()
	if s.IsPaging() {
		flags := s.player.GetFlags()
		color := hasCompleteColor(flags)
		text := pagerPrompt(s.pagerPage, s.pagerCount, color)
		if s.outputSincePrompt.Swap(0) > 0 && flags&(1<<uint(game.PrfCompact)) == 0 {
			text = "\r\n" + text
		}
		// C make_prompt starts with a lone carriage return and has no
		// trailing newline. Preserve it through the terminal renderer.
		s.sendPromptTextRaw(text)
		return
	}
	// CON_REDIT and CON_MEDIT menus own their trailing prompt. The telnet
	// loop still calls SendPrompt after every line, but C's descriptor
	// state does not append the ordinary playing prompt while an OLC menu
	// owns the input. While the descriptor string editor runs (d->str set),
	// C's make_prompt writes "] ".
	if s.isRoomEditing() || s.isMobEditing() || s.isObjEditing() || s.isZoneEditing() || s.isSeditEditing() {
		// This flush is the prompt pass for the pending output, even when the
		// OLC menu owns the prompt; otherwise every later sweep would prompt
		// again (DP-1307).
		s.outputSincePrompt.Store(0)
		if s.isTextEditing() {
			s.sendPromptText("] ")
		}
		return
	}
	// C's repaint is only observable on the bare-prompt path (DP-1539): a
	// normal prompt pass consumes changed values without emitting them, and
	// the empty-input pass defers them to the flush after this prompt.
	if !deferredRepaint {
		s.noteInfoBarPrompt()
	}
	// GMCP state rides ahead of the prompt it describes.
	s.gmcpSync()
	editing, playing := s.editorPromptState()
	text := s.promptText()
	// C's process_output appends "\r\n" whenever the descriptor is playing
	// normally and the player is not compact (comm.c:1630-1632). Editors that
	// own a CON_* state (tedit/luaedit and the OLC string fields) take their
	// flush without that frame; do_string's editor stays in CON_PLAYING, so its
	// "New field." / "Ok." flushes do get it — that blank line before "] " is
	// real player-facing output. Compact players never get the frame, on any
	// playing flush (PF-063: the missing !PRF_COMPACT gate printed a blank
	// line before every prompt a compact player received).
	var flags uint64
	if s.player != nil {
		flags = s.player.GetFlags()
	}
	// Whether this flush carried output, and so whether the player gets the
	// frame above: the one decision the stream prompt is framed by too.
	flushed := s.outputSincePrompt.Swap(0) > 0
	blankLine := flushed && (!editing || playing) &&
		flags&(1<<uint(game.PrfCompact)) == 0
	if blankLine {
		text = "\r\n" + text
	}
	s.sendPromptText(text)
	if deferredRepaint {
		cmdInfoBarUpdate(s)
	}
	// Structural MUDcast capture: vitals and combat condition as one line,
	// only for a prompt the player was actually shown after output that
	// included something the stream carried, and never from an editor's
	// prompt; framed as the game framed it, blank line only when the player
	// got one. A stream with a scope that withheld the prompt gets that blank
	// line alone (mudcast_stats.go); a legacy room-only stream gets nothing.
	// The player's bytes above are unchanged.
	if streamPrompt && flushed && !editing {
		s.captureMUDcastPromptFlush(s.player, blankLine)
	}
}

// noteInfoBarPrompt records the current vitals as the infobar comparison
// baseline, as make_prompt does on every ordinary pass even when the repaint
// bytes are discarded (src/comm.c:1158-1193).
func (s *Session) noteInfoBarPrompt() {
	if s.isSwitched && s.switchedMob != nil {
		if s.manager == nil || s.manager.world == nil {
			return
		}
		state := s.manager.world.NPCInfoBar()
		if state.Mode != game.InfobarOn {
			return
		}
		mob := s.switchedMob
		state.LastHit = mob.GetHealth()
		state.LastMaxHit = mob.GetMaxHealth()
		state.LastMana = mob.GetMana()
		state.LastMaxMana = mob.GetMaxMana()
		state.LastMove = mob.GetMove()
		state.LastMaxMove = mob.GetMaxMove()
		state.LastExp = mob.GetExp()
		state.LastGold = mob.GetGold()
		s.manager.world.SetNPCInfoBar(state)
		return
	}
	if s.player != nil && s.infobarMode == InfobarOn {
		s.rememberInfobarValues()
	}
}

// editorPromptState reports the descriptor string-editor state in one locked
// pass: whether an editor owns the input (C's d->str != NULL), and whether that
// editor runs in CON_PLAYING (do_string's live-string editor) rather than in a
// CON_* editor state.
func (s *Session) editorPromptState() (editing, playing bool) {
	s.textEditMu.Lock()
	defer s.textEditMu.Unlock()
	if s.textEdit == nil {
		return false, false
	}
	return true, s.textEdit.playingEditor
}

func (s *Session) sendPromptText(text string) {
	s.queuePromptText(text, false)
}

func (s *Session) sendPromptTextRaw(text string) {
	s.queuePromptText(text, true)
}

func (s *Session) queuePromptText(text string, raw bool) {
	data := map[string]interface{}{"text": text}
	if raw {
		data["raw"] = true
	}
	msg, err := json.Marshal(ServerMessage{
		Type: MsgPrompt,
		Data: data,
	})
	if err != nil {
		slog.Error("json.Marshal error", "error", err)
		return
	}
	if s.stageHeartbeat(msg, "", false) {
		return
	}
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	if s.sendClosed {
		return
	}
	select {
	case s.send <- msg:
	default:
		slog.Warn("session send channel full — dropping prompt", "player", s.playerName)
	}
}

// promptText returns the state prefixes that C's make_prompt emits after the
// regular display fields. With INFOBAR_OFF, PRF_INACTIVE overwrites PRF_AFK.
// With INFOBAR_ON, only AFK is considered and the invisibility prefix is discarded.
func (s *Session) promptText() string {
	if s.player == nil {
		return "> "
	}
	flags := s.player.GetFlags()
	// C's make_prompt returns a bare "] " immediately while d->str is active
	// (comm.c:1038-1039). That pointer, not PLR_WRITING, is the test: the file,
	// board, mail and OLC editors set both, but do_string sets only d->str
	// because it never routes through string_write. The board, note, and mail
	// editors therefore suppress invisibility and vitals fields as well as the
	// normal AFK/inactive prefixes.
	if editing, _ := s.editorPromptState(); editing || flags&(1<<uint(game.PlrWriting)) != 0 || game.IsWritingNote(s.player) {
		return "] "
	}
	var prefix strings.Builder
	if level := s.player.GetInvisLevel(); level > 0 {
		// C's make_prompt adds the wizinvis marker itself; process_output owns
		// the preceding CRLF when an output buffer is being flushed
		// (comm.c:1062-1065, 1624-1640).
		fmt.Fprintf(&prefix, "i%d ", level)
	}
	// C's make_prompt playing branch renders the vitals fields (HP/mana/move)
	// only when the infobar is off (comm.c:1064-1105); the VT100 infobar owns
	// that data otherwise. src/comm.c:1083-1121 colors each vital at C_CMP.
	color := hasCompleteColor(flags)
	if s.infobarMode != InfobarOn {
		if flags&(1<<uint(game.PrfDisphp)) != 0 {
			prefix.WriteString(promptVital(s.player.GetHP(), s.player.GetMaxHP(), "H", color))
		}
		if flags&(1<<uint(game.PrfDispmmana)) != 0 {
			prefix.WriteString(promptVital(s.player.GetMana(), s.player.GetMaxMana(), "M", color))
		}
		if flags&(1<<uint(game.PrfDispmove)) != 0 {
			prefix.WriteString(promptVital(s.player.GetMove(), s.player.GetMaxMove(), "V", color))
		}
		// src/comm.c:1120-1147: target and tank follow vitals, inside INFOBAR_OFF.
		target := s.player.GetFightingBody()
		if flags&(1<<uint(game.PrfDispTarget)) != 0 && target != nil {
			name, _ := game.OneArgument(game.PersName(target, s.player))
			if len(name) > 0 && name[0] >= 'a' && name[0] <= 'z' {
				name = string(name[0]-'a'+'A') + name[1:]
			}
			prefix.WriteString(promptCombatSegment(name, target, color))
		}
		if flags&(1<<uint(game.PrfDispTank)) != 0 && target != nil {
			if tank := target.GetFightingBody(); tank != nil {
				prefix.WriteString(promptCombatSegment(game.PersName(tank, s.player), tank, color))
			}
		}
		// src/comm.c:1149-1156 overwrites earlier fields; INACTIVE wins.
		if flags&(1<<uint(game.PrfInactive)) != 0 {
			return promptStatusMarker("INACTIVE", color) + "> "
		}
		if flags&(1<<uint(game.PrfAFK)) != 0 {
			return promptStatusMarker("AFK", color) + "> "
		}
	} else {
		// src/comm.c:1194-1201 rebuilds the ON prompt, discarding invisibility.
		// This branch has AFK but no INACTIVE arm.
		if flags&(1<<uint(game.PrfAFK)) != 0 {
			return promptStatusMarker("AFK", color) + "> "
		}
		return "> "
	}
	return prefix.String() + "> "
}

// MarkDirty marks a variable as dirty for agent subscriptions.
// Deprecated: prefer markDirty (unexported) which uses the agent mutex.

// promptVital follows make_prompt's float percentage and C_CMP color gates
// (src/comm.c:1083-1121), including IEEE division for a zero maximum.
func promptVital(current, maximum int, label string, color bool) string {
	if !color {
		return fmt.Sprintf("%d%s ", current, label)
	}
	percent := float32(current) / float32(maximum)
	shade := "\x1b[31m"
	if percent >= 0.75 {
		shade = "\x1b[32m"
	} else if percent >= 0.33 {
		shade = "\x1b[33m"
	}
	return fmt.Sprintf("%s%d\x1b[0m%s ", shade, current, label)
}

// src/comm.c:970-1025 uses integer division truncated toward zero.
func promptCombatSegment(name string, body combat.Combatant, color bool) string {
	percent := -1
	if maximum := body.GetMaxHP(); maximum > 0 {
		percent = 100 * body.GetHP() / maximum
	}
	status := "(nearly dead)"
	switch {
	case percent >= 100:
		status = "(excellent)"
	case percent >= 90:
		status = "(few scratches)"
	case percent >= 75:
		status = "(small wounds)"
	case percent >= 50:
		status = "(quite a few wounds)"
	case percent >= 30:
		status = "(big nasty wounds)"
	case percent >= 15:
		status = "(pretty hurt)"
	case percent >= 0:
		status = "(awful)"
	}
	return promptStatusMarker(name+":"+status, color)
}

func promptStatusMarker(text string, color bool) string {
	if color {
		return "\x1b[31m" + text + "\x1b[0m "
	}
	return text + " "
}
