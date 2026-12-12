package session

import (
	"fmt"
	"time"

	"github.com/zax0rz/darkpawns/pkg/game"
)

// performDupeCheck ports perform_dupe_check (interpreter.c:1528-1659), which
// CON_PASSWORD runs as soon as a returning character's password is accepted
// (interpreter.c:1914-1916). When another session already holds the
// character in the game, this session takes over that live body instead of
// the one just read from the store, and play resumes where it was: fighting,
// affects and position included. It returns true when the login became a
// reconnect, so the caller must not continue to the MOTD and menu.
//
// C's three modes, checked in its order (an old session in an OLC editor is
// not CON_PLAYING, so it is disconnected and the login is a RECON):
//   - UNSWITCH: the old session is an immortal switched into another body
//     (k->original). It is disconnected, and the new session takes the
//     immortal's own body with "Reconnecting to unswitched char.".
//   - USURP: the old session still has a connection. It is told the body was
//     usurped and disconnected, and the room sees the new spirit take over.
//   - RECON: the old session is linkdead (DP-1323). "Reconnecting." to the
//     player and "$n has reconnected." to the room.
//
// A session that is not playing (at the menu, say) is simply disconnected
// with "Multiple login detected", as C does for any other descriptor on the
// same character, and the login continues normally.
func (s *Session) performDupeCheck() bool {
	if s == nil || s.player == nil || s.manager == nil {
		return false
	}
	m := s.manager
	// The descriptorless interval inside retirement is not a reconnect target.
	// C cannot interleave nanny with close_socket (src/comm.c:2086-2156).
	m.playerLifecycleMu.Lock()
	defer m.playerLifecycleMu.Unlock()
	name := s.player.Name

	m.mu.Lock()
	old, ok := m.sessions[name]
	if !ok || old == s || old.player == nil {
		m.mu.Unlock()
		return false
	}
	// Only active switching enters this branch. Ordinary RECON/USURP retains
	// main's lookup and decisions exactly.
	var switched *Session
	unswitchOriginal := false
	if old.activePCSwitch() && old.switchedOriginal.GetID() == s.player.GetID() {
		switched, unswitchOriginal = old, true
	} else if attached := m.attachedBodyLocked(old.player); attached != nil && attached.activePCSwitch() {
		switched = attached
	}
	if switched != nil {
		m.mu.Unlock()
		return s.reconnectSwitched(old, switched, unswitchOriginal)
	}
	if old.menuActive || old.charCreating {
		m.mu.Unlock()
		// Not CON_PLAYING: disconnected, and no target (interpreter.c:1561-1571).
		old.Send("\r\nMultiple login detected -- disconnecting.\r\n")
		// perform_dupe_check cleared k->character before CON_CLOSE
		// (src/interpreter.c:1573-1576), so close_socket finds no character.
		old.LoseDescriptorWithoutChar()
		m.unregister(name)
		// CloseAfterSend can wait for the telnet writer's deadline. This call is
		// outside m.mu and any world lock; keep socket draining out of those locks.
		old.CloseAfterSend()
		return false
	}
	unswitch := old.isSwitched
	connected := old.hasTransport() && !old.SendClosed()
	// C usurps only a CON_PLAYING descriptor. One in an OLC editor state is
	// just disconnected, and the login then finds the body descriptor-less
	// and reconnects to it (interpreter.c:1552-1571, 1590-1604).
	editing := !unswitch && connected && old.inOLCEditorState()
	usurp := !unswitch && connected && !editing
	// The old session's transport teardown must not treat the body as its own
	// any more: it neither goes linkdead nor unregisters the new session.
	old.superseded.Store(true)
	old.endObservation("disconnected")
	m.sessions[name] = s
	m.mu.Unlock()

	// Every CloseAfterSend below is outside m.mu and any world lock. The
	// transport drain may wait until its write deadline, so keep it outside both.
	switch {
	case unswitch:
		old.Send("\r\nMultiple login detected -- disconnecting.\r\n")
		// The character is cleared before CON_CLOSE (interpreter.c:1552-1556),
		// so close_socket has none to name.
		old.LoseDescriptorWithoutChar()
		old.CloseAfterSend()
	case usurp:
		old.Send("\r\nThis body has been usurped!\r\n")
		old.Send("\r\nMultiple login detected -- disconnecting.\r\n")
		old.LoseDescriptorWithoutChar()
		old.CloseAfterSend()
	case editing:
		old.Send("\r\nMultiple login detected -- disconnecting.\r\n")
		// close_socket's cleanup_olc frees the editor, and with d->character
		// already NULL it neither clears WRITING nor tells the room
		// (olc.c cleanup_olc); superseded makes olcActor nil for the same.
		old.cancelTextEdit()
		old.cancelRoomEdit()
		old.cancelMedit()
		old.cancelOedit()
		old.cancelSedit()
		// The editor's character is cleared for the same reason (interpreter.c:1573).
		old.LoseDescriptorWithoutChar()
		old.CloseAfterSend()
	default:
		// A linkdead session's pumps have already exited; release what is left.
		old.CloseSend()
		if old.cancelFunc != nil {
			old.cancelFunc()
		}
	}

	// Free only the loaded candidate before adopting the live body. The
	// candidate is not registered, and its location names overlap the target.
	if s.player != old.player {
		m.world.DiscardLoadedPlayerObjects(s.player)
	}

	return s.finishDupeCheck(old.player, name, old.olcZone, unswitch, usurp)
}

func (s *Session) finishDupeCheck(p *game.Player, name string, olcZone int, unswitch, usurp bool) bool {
	m := s.manager
	// Connect this descriptor to the live body (src/interpreter.c:1625-1631).
	m.mu.Lock()
	s.player = p
	s.playerName = name
	s.authenticated = true
	s.olcZone = olcZone
	m.mu.Unlock()
	m.mu.Lock()
	s.charCreating = false
	m.mu.Unlock()
	s.charStage = ""
	s.charPassword = ""
	s.clearMenuState()
	s.releaseEntryName()
	s.lastActive.Store(time.Now().UnixNano())
	p.SetLinkless(false)
	s.beginObservation("reconnect")
	p.SetIdleTimer(0)
	p.SetPlrFlag(game.PlrMailing, false)
	p.SetPlrFlag(game.PlrWriting, false)
	game.CancelNoteWrite(p)

	// CON_PASSWORD's echo_on() comes before everything else: IAC WONT ECHO and
	// then CR LF (comm.c:954-967). The empty non-secret entry frame is the
	// WONT ECHO, and takes a browser out of password mode; the CR LF follows.
	// Without it a telnet client would stay silent after reconnecting.
	s.sendCharCreatePrompt("reconnect", "", nil)
	s.Send("\r\n")

	w := m.world
	switch {
	case unswitch:
		// No line ending in C (interpreter.c:1650); the prompt follows.
		s.sendRawEvent("Reconnecting to unswitched char.")
		game.MudLog(fmt.Sprintf("%s [%s] has reconnected.", name, s.MudHost()), game.MudlogNormal, max(game.LVL_IMMORT, p.GetInvisLevel()), true)
	case usurp:
		s.Send("You take over your own body, already in use!\r\n")
		game.Act(w, true, p, nil, nil, nil,
			"$n suddenly keels over in pain, surrounded by a white aura...\r\n"+
				"$n's body has been taken over by a new spirit!", "", game.ToRoom)
		game.MudLog(fmt.Sprintf("%s has re-logged in ... disconnecting old socket.", name), game.MudlogNormal, max(game.LVL_IMMORT, p.GetInvisLevel()), true)
	default:
		s.Send("Reconnecting.\r\n")
		if game.HasMail(int(p.GetID())) {
			s.Send("You have mail waiting.\r\n")
		}
		game.Act(w, true, p, nil, nil, nil, "$n has reconnected.", "", game.ToRoom)
		game.MudLog(fmt.Sprintf("%s [%s] has reconnected.", name, s.MudHost()), game.MudlogNormal, max(game.LVL_IMMORT, p.GetInvisLevel()), true)
	}

	// A GMCP client learns who it is again; the text bytes above are C's.
	s.gmcpSync()
	if s.wantsStructuredData {
		s.sendFullVarDump()
	}
	// C's next game-loop pass prints the prompt (comm.c:637-642).
	s.SendPrompt()
	return true
}

// olcActor is the character an OLC cleanup may name: nil once a new login
// has taken the body (C's perform_dupe_check sets d->character = NULL before
// close_socket runs cleanup_olc, so no "stops using OLC" line is sent).
func (s *Session) olcActor() *game.Player {
	if s.superseded.Load() {
		return nil
	}
	return s.player
}

// inOLCEditorState reports whether an editor owns the descriptor in a CON_*
// state other than CON_PLAYING: redit, medit, oedit, zedit, sedit, or a
// tedit/luaedit buffer (do_string's editor stays in CON_PLAYING).
func (s *Session) inOLCEditorState() bool {
	if s.isRoomEditing() || s.isMobEditing() || s.isObjEditing() || s.isZoneEditing() || s.isSeditEditing() {
		return true
	}
	editing, playing := s.editorPromptState()
	return editing && !playing
}

// reconnectSwitched requires playerLifecycleMu, without m.mu. C prioritizes
// original identity (UNSWITCH), then attached identity (USURP).
func (s *Session) reconnectSwitched(owner, descriptor *Session, unswitch bool) bool {
	m := s.manager
	original, body := descriptor.switchedOriginal, descriptor.switchedPlayer
	candidate := s.player
	target := body
	if unswitch {
		target = original
	} else {
		descriptor.Send("\r\nThis body has been usurped!\r\n")
	}
	descriptor.Send("\r\nMultiple login detected -- disconnecting.\r\n")
	m.detachPCSwitch(descriptor, false)
	descriptor.superseded.Store(true)
	var retained *Session
	if !unswitch {
		// Preserve original's world lifecycle after its descriptor is stolen.
		retained = m.NewSession()
		retained.player, retained.playerName = original, descriptor.playerName
		retained.authenticated = true
		retained.olcZone = descriptor.olcZone
		retained.DetachTransport()
	}
	m.mu.Lock()
	if retained != nil {
		for key, old := range m.sessions {
			if old == descriptor {
				m.sessions[key] = retained
			}
		}
	}
	name := s.player.Name
	for key, old := range m.sessions {
		if old == owner || (unswitch && old == descriptor) {
			delete(m.sessions, key)
		}
	}
	s.player = target // publish the concrete attachment with its registry entry
	m.sessions[name] = s
	m.mu.Unlock()
	if owner != descriptor {
		owner.superseded.Store(true)
		owner.CloseSend()
	}
	descriptor.CloseSend()
	descriptor.Close()
	if candidate != target {
		m.world.DiscardLoadedPlayerObjects(candidate)
	}
	return s.finishDupeCheck(target, name, owner.olcZone, unswitch, !unswitch)
}
