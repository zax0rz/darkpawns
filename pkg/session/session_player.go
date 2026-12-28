// Package session manages WebSocket connections and player sessions.
package session

import (
	"context"
	"time"

	"github.com/zax0rz/darkpawns/pkg/auth"
	"github.com/zax0rz/darkpawns/pkg/game"
	"golang.org/x/time/rate"
)

func (s *Session) GetPlayer() *game.Player {
	return s.player
}

// SendMessage sends a message to the client.
// Routes through Session.send (which writePump reads) — not through Player.Send.
func (s *Session) MarkDirty(vars ...string) {
	s.markDirty(vars...)
}

// GetManager returns the session manager (needed for some admin commands)
func (s *Session) GetManager() any {
	return s.manager
}

// GetWorld returns the game world.
func (s *Session) GetWorld() *game.World {
	return s.manager.world
}

// GetCombatEngine returns the combat engine.
func (s *Session) GetCombatEngine() any {
	return s.manager.combatEngine
}

// GetPlayerName returns the name of the player associated with this session
func (s *Session) GetPlayerName() string {
	if s.player != nil {
		return s.player.Name
	}
	return s.playerName
}

// IsAuthenticated returns whether the session is authenticated
func (s *Session) IsAuthenticated() bool {
	return s.authenticated
}

// GetPlayerRoomVNum returns the room VNum where the player is located
func (s *Session) GetPlayerRoomVNum() int {
	if s.player != nil {
		return s.player.GetRoomVNum()
	}
	return 0
}

// HasPlayer returns true if the session has a player associated with it
func (s *Session) HasPlayer() bool {
	return s.player != nil
}

// GetPlayerLevel returns the player's level (0 if no player).
func (s *Session) GetPlayerLevel() int {
	if s.player != nil {
		return s.player.Level
	}
	return 0
}

// NewSession creates a bare session not associated with any WebSocket (for telnet/embed use).
func (m *Manager) NewSession() *Session {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{
		manager:          m,
		send:             make(chan []byte, 256),
		limiter:          rate.NewLimiter(rate.Limit(10), 10),
		subscribedVars:   make(map[string]bool),
		dirtyVars:        make(map[string]bool),
		connectedAt:      time.Now(),
		sessionCtx:       ctx,
		cancelFunc:       cancel,
		transportDone:    make(chan struct{}),
		connectionNumber: m.allocateConnectionNumber(),
	}
	m.trackDescriptor(s)
	return s
}

// Manager returns the session manager that owns this session.
func (s *Session) Manager() *Manager {
	return s.manager
}

// PlayerName returns the player name associated with this session.
func (s *Session) PlayerName() string {
	return s.playerName
}

// CloseSend closes the session's outgoing message channel.
func (s *Session) CloseSend() {
	s.closeMUDcast()
	s.releaseEntryName()
	if s.queueHeartbeatClose() {
		return
	}
	s.closeSendNow()
}

// CloseAfterSend lets a transport writer flush everything already queued
// before its connection is closed. Reconnect notices are queued immediately
// before a duplicate descriptor is retired, so closing the socket first loses
// those bytes. When called during an active heartbeat output turn, the send
// close and transport drain/close are both deferred until EndHeartbeatOutput
// finishes delivering staged frames.
func (s *Session) CloseAfterSend() {
	s.releaseEntryName()
	if s.queueHeartbeatCloseAfterSend() {
		return
	}
	s.closeSendNow()
	s.drainAndCloseTransport()
}

func (s *Session) drainAndCloseTransport() {
	if s.drainBeforeCloseFunc != nil {
		s.drainBeforeCloseFunc()
	} else if s.writerDone != nil {
		<-s.writerDone
	}
	s.Close()
}

func (s *Session) closeSendNow() {
	s.closeMUDcast()
	s.releaseEntryName()
	if s.manager != nil {
		s.manager.untrackDescriptor(s)
	}
	if s.send == nil {
		return
	}
	// Hold the exclusive lock so no SendMessage is mid-send when we close, and
	// flip sendClosed so subsequent sends become no-ops instead of panicking.
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	s.sendOnce.Do(func() {
		s.sendClosed = true
		close(s.send)
	})
}

// SendClosed reports whether the session's outgoing message channel has been
// closed. Transport layers (telnet, WebSocket) check this after login to detect
// that handleLogin rejected the client, so they can flush pending error
// messages before closing the raw connection (DP-591 race).
func (s *Session) SendClosed() bool {
	s.sendMu.RLock()
	defer s.sendMu.RUnlock()
	return s.sendClosed
}

// SendChannel returns the session's outgoing message channel (for telnet/embed).
func (s *Session) SendChannel() <-chan []byte {
	return s.send
}

// Close closes the session
func (s *Session) Close() {
	s.closeMUDcast()
	if s.orderlyTransportDrain() {
		return
	}
	// Close the connection only; channel close is handled by Unregister()
	if s.conn != nil {
		_ = s.conn.Close()
	}
	if s.closeFunc != nil {
		s.closeFunc()
	}
}

// SetCloseFunc sets an optional transport-specific close callback. Telnet uses
// this so that the linkdead reaper can force-close the raw TCP connection
// (DP-928).
func (s *Session) SetCloseFunc(fn func()) {
	s.closeFunc = fn
}

// SetDrainBeforeCloseFunc installs a transport-specific wait for queued output
// to finish. Telnet uses this to join its writer before the raw connection is
// closed; WebSocket sessions use writerDone.
func (s *Session) SetDrainBeforeCloseFunc(fn func()) {
	s.drainBeforeCloseFunc = fn
}

// DetachTransport stops the transport writer while leaving the authenticated
// session and player registered for C-style linkdead handling. Telnet EOF is
// not an orderly quit: close_socket() keeps the playing character in the
// world with a NULL descriptor so tell can report the linkless state.
func (s *Session) DetachTransport() {
	s.closeMUDcast()
	if s.manager != nil {
		s.manager.untrackDescriptor(s)
	}
	s.transportOnce.Do(func() {
		close(s.transportDone)
	})
}

// TransportDone is closed when a transport disappears but the session remains
// registered as linkdead. It is consumed by transport-specific writer loops.
func (s *Session) TransportDone() <-chan struct{} {
	return s.transportDone
}

func (s *Session) hasTransport() bool {
	if s.transportDone == nil {
		return true
	}
	select {
	case <-s.transportDone:
		return false
	default:
		return true
	}
}

// IsPlaying reports whether the descriptor is a playing one: authenticated and
// past every login prompt, menu and character creation included. C attaches no
// transport idle timeout to these — a silent player is check_idling's business
// (src/limits.c:419-454), not the transport's (DP-1385).
func (s *Session) IsPlaying() bool {
	if s.manager != nil {
		s.manager.mu.RLock()
		defer s.manager.mu.RUnlock()
	}
	return s.authenticated && !s.menuActive && !s.charCreating
}

// isConPlaying matches C's descriptor gate `!d->connected` (CON_PLAYING).
// Keep this separate from IsPlaying: the telnet idle timeout and descriptor
// lifecycle use that helper for intentionally different purposes. Editor
// connection state is separate from PLR_WRITING/PLR_MAILING, which C keeps in
// CON_PLAYING for note, mail, and live-string input.
func (s *Session) isConPlaying() bool {
	if s == nil {
		return false
	}
	if s.manager == nil {
		return s.isConPlayingLocked()
	}
	s.manager.mu.RLock()
	defer s.manager.mu.RUnlock()
	return s.isConPlayingLocked()
}

// isConPlayingLocked matches the C descriptor gate while Manager.mu protects
// the session's body and login/menu state. Callers that already hold Manager.mu
// use this form so switch and menu transitions remain race-free.
func (s *Session) isConPlayingLocked() bool {
	return s != nil && s.player != nil && s.authenticated && !s.charCreating &&
		!s.creationSaved && !s.menuActive && !s.conEditorActive.Load() &&
		!s.superseded.Load() && s.hasTransport() && !s.SendClosed()
}

// markConEditorState mirrors an already-established OLC/TEDIT connection
// state for lock-free descriptor fan-out. It does not change command input or
// editor lifecycle; those remain owned by the editor handlers.
func (s *Session) markConEditorState(active bool) {
	if s != nil {
		s.conEditorActive.Store(active)
	}
}

// hasDescriptor reports whether this session still represents a descriptor
// that C would include in descriptor_list. Linkless retained characters have
// no descriptor and must not appear in descriptor-list commands such as users.
func (s *Session) hasDescriptor() bool {
	return s != nil && !s.superseded.Load() && s.hasTransport()
}

// IsCharCreating returns whether the session is currently in character creation.
func (s *Session) IsCharCreating() bool {
	return s.charCreating
}

// IsMenuActive reports whether the session is waiting at the post-MOTD menu.
func (s *Session) IsMenuActive() bool {
	return s.menuActive
}

// RemoteIP extracts the client IP address from request (WS) or directly (Telnet).
func (s *Session) RemoteIP() string {
	if s.request != nil {
		return auth.GetIPFromRequest(s.request)
	}
	if s.remoteIP != "" {
		return s.remoteIP
	}
	return "127.0.0.1" // fallback
}

// SetRemoteIP explicitly sets the IP address for non-HTTP sessions (e.g. Telnet).
func (s *Session) SetRemoteIP(ip string) {
	s.remoteIP = ip
}

// SetBanLevel stores the site ban level for this session (game.BanNew or game.BanSelect).
// Called after connection is accepted to enforce restrictions at login/char-creation time.
func (s *Session) SetBanLevel(level int) {
	s.banLevel = level
}

// SetBanHosts retains connection-time host identity without repeating DNS at entry.
func (s *Session) SetBanHosts(hosts []string) {
	s.banHosts = append([]string(nil), hosts...)
}
