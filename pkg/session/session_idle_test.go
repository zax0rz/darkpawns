package session

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/db"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/testutil"
	"golang.org/x/crypto/bcrypt"
)

func TestManager_SessionCount(t *testing.T) {
	m := makeTestManager(t)
	if got := m.SessionCount(); got != 0 {
		t.Errorf("SessionCount on empty manager = %d, want 0", got)
	}

	s1 := makeTestSession(t, m, "Alice", 1001, true)
	m.mu.Lock()
	m.sessions["alice"] = s1
	m.mu.Unlock()

	if got := m.SessionCount(); got != 1 {
		t.Errorf("SessionCount after 1 session = %d, want 1", got)
	}

	s2 := makeTestSession(t, m, "Bob", 1001, true)
	m.mu.Lock()
	m.sessions["bob"] = s2
	m.mu.Unlock()

	if got := m.SessionCount(); got != 2 {
		t.Errorf("SessionCount after 2 sessions = %d, want 2", got)
	}
}

func TestManager_CountSessions(t *testing.T) {
	m := makeTestManager(t)

	connected, playing := m.CountSessions()
	if connected != 0 || playing != 0 {
		t.Errorf("empty manager: connected=%d playing=%d, want 0,0", connected, playing)
	}

	s1 := makeTestSession(t, m, "Alice", 1001, true)     // authenticated + has player
	s2 := makeTestSession(t, m, "Bob", 1001, true)       // authenticated + has player
	s3 := makeTestSession(t, m, "Guest", 1001, false)    // not authenticated
	s4 := makeTestSession(t, m, "NoPlayer", 1001, false) // not authenticated

	m.mu.Lock()
	m.sessions["alice"] = s1
	m.sessions["bob"] = s2
	m.sessions["guest"] = s3
	m.sessions["noplayer"] = s4
	m.mu.Unlock()

	connected, playing = m.CountSessions()
	if connected != 4 {
		t.Errorf("connected = %d, want 4", connected)
	}
	if playing != 2 {
		t.Errorf("playing = %d, want 2 (Alice and Bob authenticated with players)", playing)
	}
}

func TestManager_GetShopManager(t *testing.T) {
	m := makeTestManager(t)
	sm := m.GetShopManager()
	if sm == nil {
		t.Error("GetShopManager should return a non-nil ShopManager")
	}
}

func TestManager_GetBanManager(t *testing.T) {
	m := makeTestManager(t)
	bm := m.GetBanManager()
	if bm == nil {
		t.Error("GetBanManager should return a non-nil BanManager")
	}
}

func TestManager_GetCombatEngine(t *testing.T) {
	m := makeTestManager(t)
	ce := m.GetCombatEngine()
	if ce == nil {
		t.Error("GetCombatEngine should return a non-nil CombatEngine")
	}
}

func TestCheckIdlePasswordsMenuSession(t *testing.T) {
	m := makeTestManager(t)
	s := makeTestSession(t, m, "MenuIdler", 1001, true)
	closed := false
	s.SetCloseFunc(func() { closed = true })
	s.showMainMenu()
	drainSendChannel(t, s)

	m.mu.Lock()
	m.sessions["menuidler"] = s
	m.mu.Unlock()

	// First 15s tic sets idleTicsSet without disconnecting.
	m.CheckIdlePasswords()
	if closed || !s.idleTicsSet {
		t.Fatalf("after 1st tic: closed=%v idleTicsSet=%v, want false/true", closed, s.idleTicsSet)
	}

	// Second 15s tic emits "\r\nTimed out... goodbye.\r\n", closes, and unregisters.
	m.CheckIdlePasswords()
	if !closed {
		t.Fatal("after 2nd tic: expected session to close")
	}
	if !s.SendClosed() {
		t.Fatal("after 2nd tic: expected send channel to close")
	}
	if _, ok := m.sessions["menuidler"]; ok {
		t.Fatal("after 2nd tic: expected session to be removed from manager")
	}
	var got string
	for msg := range s.send {
		if f, ok := RenderTerminalFrame(msg); ok {
			got += f.Text
		}
	}
	if got != "\r\nTimed out... goodbye.\r\n" {
		t.Fatalf("timeout bytes = %q, want %q", got, "\r\nTimed out... goodbye.\r\n")
	}
}

// TestCheckIdlePasswordsMenuBadChoiceDoesNotResetIdleTics pins C's
// check_idle_passwords / CON_MENU behavior (src/comm.c:2170-2186,
// src/interpreter.c:1795): redrawing the menu after an invalid choice must not
// clear idleTicsSet, so the second 15s idle check still disconnects.
func TestCheckIdlePasswordsMenuBadChoiceDoesNotResetIdleTics(t *testing.T) {
	m := makeTestManager(t)
	s := makeTestSession(t, m, "MenuBadChoice", 1001, true)
	closed := false
	s.SetCloseFunc(func() { closed = true })
	s.showMainMenu()
	drainSendChannel(t, s)

	m.mu.Lock()
	m.sessions["menubadchoice"] = s
	m.mu.Unlock()

	// First 15s tic marks idleTicsSet without disconnecting.
	m.CheckIdlePasswords()
	if closed || !s.idleTicsSet {
		t.Fatalf("after 1st tic: closed=%v idleTicsSet=%v, want false/true", closed, s.idleTicsSet)
	}

	// An invalid menu choice redraws CON_MENU via showMainMenu; C never resets
	// d->idle_tics in CON_MENU.
	rawChoice, err := json.Marshal(CharInputData{Choice: "east"})
	if err != nil {
		t.Fatalf("marshal choice: %v", err)
	}
	if err := s.handleMenuInput(rawChoice); err != nil {
		t.Fatalf("handleMenuInput: %v", err)
	}
	drainSendChannel(t, s)
	if !s.idleTicsSet {
		t.Fatal("invalid menu choice cleared idleTicsSet; C CON_MENU never resets d->idle_tics")
	}

	// Second 15s tic must still time out and close the session.
	m.CheckIdlePasswords()
	if !closed {
		t.Fatal("after 2nd tic: expected session to close")
	}
	var got string
	for msg := range s.send {
		if f, ok := RenderTerminalFrame(msg); ok {
			got += f.Text
		}
	}
	if got != "\r\nTimed out... goodbye.\r\n" {
		t.Fatalf("timeout bytes = %q, want %q", got, "\r\nTimed out... goodbye.\r\n")
	}
}

// TestCheckIdlePasswordsPasswordEntryResetsIdleTics pins src/interpreter.c:1795:
// transitioning from CON_GET_NAME to CON_PASSWORD resets d->idle_tics = 0, so a
// session that already ticked once at the name prompt gets a fresh two-tic
// window at the password prompt.
func TestCheckIdlePasswordsPasswordEntryResetsIdleTics(t *testing.T) {
	database := testutil.NewMockDatabase()
	world := testutil.NewTestWorld()
	t.Cleanup(world.StopAITicker)
	m := newTestManager(t, world, database)

	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	if err := database.CreatePlayer(&db.PlayerRecord{
		Name:      "Returner",
		Password:  string(hash),
		RoomVNum:  game.MortalStartRoom,
		Level:     1,
		Health:    20,
		MaxHealth: 20,
		Mana:      20,
		MaxMana:   20,
		Move:      100,
		MaxMove:   100,
		Class:     game.ClassWarrior,
		Race:      game.RaceHuman,
		StatStr:   10,
		StatInt:   10,
		StatWis:   10,
		StatDex:   10,
		StatCon:   10,
		StatCha:   10,
		Inventory: []byte("[]"),
		Equipment: []byte("{}"),
	}); err != nil {
		t.Fatalf("CreatePlayer: %v", err)
	}

	s := makeCharSession(t, m)
	closed := false
	s.SetCloseFunc(func() { closed = true })

	m.mu.Lock()
	m.sessions["prelogin-1"] = s
	m.mu.Unlock()

	// First 15s tic at CON_GET_NAME sets idleTicsSet.
	m.CheckIdlePasswords()
	if closed || !s.idleTicsSet {
		t.Fatalf("after name-prompt tic: closed=%v idleTicsSet=%v, want false/true", closed, s.idleTicsSet)
	}

	// Submitting an existing character name enters CON_PASSWORD and resets idleTicsSet.
	if err := s.handleLogin(loginMsg("Returner", "")); err != nil {
		t.Fatalf("handleLogin: %v", err)
	}
	drainSendChannel(t, s)
	if s.charStage != "login_password" {
		t.Fatalf("charStage = %q, want login_password", s.charStage)
	}
	if s.idleTicsSet {
		t.Fatal("entering CON_PASSWORD left idleTicsSet=true; src/interpreter.c:1795 resets d->idle_tics = 0")
	}

	// First 15s tic at CON_PASSWORD must NOT disconnect (only re-arms idleTicsSet).
	m.CheckIdlePasswords()
	if closed || !s.idleTicsSet {
		t.Fatalf("after 1st password-prompt tic: closed=%v idleTicsSet=%v, want false/true", closed, s.idleTicsSet)
	}

	// Second 15s tic at CON_PASSWORD disconnects.
	m.CheckIdlePasswords()
	if !closed {
		t.Fatal("after 2nd password-prompt tic: expected session to close")
	}
}

// TestCheckIdlePasswordsStagedDefersDrainUntilEndHeartbeatOutput verifies that
// when CheckIdlePasswords times out a CON_MENU session during an active
// heartbeat output turn (e.g. PumpPulses), drainBeforeCloseFunc is NOT invoked
// until EndHeartbeatOutput has delivered the staged goodbye and closed s.send.
// Arming the telnet write deadline before EndHeartbeatOutput caused long pulse
// bursts (>5s) to expire the deadline and silently drop "Timed out... goodbye.".
func TestCheckIdlePasswordsStagedDefersDrainUntilEndHeartbeatOutput(t *testing.T) {
	m := makeTestManager(t)
	s := makeTestSession(t, m, "MenuStagedIdler", 1001, true)
	s.showMainMenu()
	drainSendChannel(t, s)

	var drainStarted atomic.Bool
	var drainSawSendClosed atomic.Bool
	var drainSawBatchInactive atomic.Bool
	closedCh := make(chan struct{})
	s.SetDrainBeforeCloseFunc(func() {
		drainStarted.Store(true)
		drainSawSendClosed.Store(s.SendClosed())
		drainSawBatchInactive.Store(!m.heartbeatOutputActive())
	})
	s.SetCloseFunc(func() {
		close(closedCh)
	})

	m.mu.Lock()
	m.sessions["menustagedidler"] = s
	m.mu.Unlock()

	m.BeginHeartbeatOutput()
	m.CheckIdlePasswords()
	m.CheckIdlePasswords()

	// Give any erroneously spawned eager goroutine a chance to run.
	time.Sleep(20 * time.Millisecond)
	if drainStarted.Load() {
		t.Fatal("drainBeforeCloseFunc ran before EndHeartbeatOutput flushed staged goodbye")
	}
	if s.SendClosed() {
		t.Fatal("send channel closed before EndHeartbeatOutput")
	}

	m.EndHeartbeatOutput()

	select {
	case <-closedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for transport close after EndHeartbeatOutput")
	}
	if !drainSawSendClosed.Load() {
		t.Fatal("drainBeforeCloseFunc ran before s.send was closed")
	}
	if !drainSawBatchInactive.Load() {
		t.Fatal("drainBeforeCloseFunc ran while outputBatch was still active")
	}

	var got string
	for msg := range s.send {
		if f, ok := RenderTerminalFrame(msg); ok {
			got += f.Text
		}
	}
	if got != "\r\nTimed out... goodbye.\r\n" {
		t.Fatalf("timeout bytes = %q, want %q", got, "\r\nTimed out... goodbye.\r\n")
	}
}

// TestCloseAfterSendDuringHeartbeatDefersDrainUntilCommit covers the class fix
// (R5c): calling CloseAfterSend while a heartbeat output turn is active must
// not deadlock waiting for the writer or arm drainBeforeCloseFunc early.
func TestCloseAfterSendDuringHeartbeatDefersDrainUntilCommit(t *testing.T) {
	m := makeTestManager(t)
	s := makeTestSession(t, m, "CloseAfterSendActor", 1001, true)
	drainSendChannel(t, s)

	var drainStarted atomic.Bool
	closedCh := make(chan struct{})
	s.SetDrainBeforeCloseFunc(func() {
		drainStarted.Store(true)
		if !s.SendClosed() {
			t.Error("drainBeforeCloseFunc ran before s.send closed")
		}
	})
	s.SetCloseFunc(func() {
		close(closedCh)
	})

	m.BeginHeartbeatOutput()
	s.Send("Goodbye.\r\n")
	s.CloseAfterSend()
	if drainStarted.Load() {
		t.Fatal("CloseAfterSend ran drainBeforeCloseFunc before EndHeartbeatOutput")
	}
	m.EndHeartbeatOutput()

	select {
	case <-closedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for transport close after EndHeartbeatOutput")
	}

	var got string
	for msg := range s.send {
		if f, ok := RenderTerminalFrame(msg); ok {
			got += f.Text
		}
	}
	if got != "Goodbye.\r\n" {
		t.Fatalf("staged bytes = %q, want %q", got, "Goodbye.\r\n")
	}
}
