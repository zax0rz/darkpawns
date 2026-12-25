package mudclient

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ConnectConfig holds the connection and login settings for one character
// session. Password is kept strictly in memory and never logged or serialized.
type ConnectConfig struct {
	SessionID string
	Host      string
	Port      int
	TLS       bool
	Username  string
	Password  string
	Mode      Mode
	Recorder  *Recorder
}

// Client is a single ordinary mortal connection to a Dark Pawns server.
type Client struct {
	sessionID string
	mode      Mode
	recorder  *Recorder

	conn    net.Conn
	writeMu sync.Mutex
	cmdMu   sync.Mutex

	stateMu  sync.RWMutex
	state    StateSnapshot
	darkTail string
	lineTail string // text after the last newline, for trackDepartures

	buf       *EventBuffer
	promptCh  chan struct{}
	doneCh    chan struct{}
	closeOnce sync.Once
}

// Dial connects to a Dark Pawns server over TCP (or TLS when cfg.TLS is true),
// negotiates GMCP and EOR, and performs the character login handshake when
// cfg.Username is provided.
func Dial(ctx context.Context, cfg ConnectConfig) (*Client, error) {
	if cfg.Host == "" {
		cfg.Host = "darkpawns.org"
	}
	if cfg.Port <= 0 {
		if cfg.TLS {
			cfg.Port = 7778
		} else {
			cfg.Port = 7777
		}
	}
	if cfg.SessionID == "" {
		cfg.SessionID = "default"
	}
	if cfg.Mode == "" {
		cfg.Mode = ModeNative
	}

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var (
		conn net.Conn
		err  error
	)
	if cfg.TLS {
		tlsDialer := &tls.Dialer{
			NetDialer: dialer,
			Config:    &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12},
		}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}

	c := &Client{
		sessionID: cfg.SessionID,
		mode:      cfg.Mode,
		recorder:  cfg.Recorder,
		conn:      conn,
		state:     StateSnapshot{Connected: true},
		buf:       NewEventBuffer(defaultBufferCap),
		promptCh:  make(chan struct{}, 16),
		doneCh:    make(chan struct{}),
	}
	go c.readLoop()

	if cfg.Username != "" {
		if err := c.login(ctx, cfg.Username, cfg.Password); err != nil {
			_ = c.Close()
			return nil, err
		}
	}
	return c, nil
}

// State returns a snapshot of the current freshness-annotated GMCP state.
func (c *Client) State() StateSnapshot {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.state
}

// RecentTranscript returns recent rendered text from the session buffer.
func (c *Client) RecentTranscript(limit int) string { return c.buf.RecentTranscript(limit) }

// Observe returns all events since afterSeq and the current state snapshot
// without sending any command to the server.
func (c *Client) Observe(afterSeq uint64) ObserveResult {
	before := c.State()
	events, seq := c.buf.Since(afterSeq)
	text, promptSeen := collectTextAndPrompt(events)
	res := ObserveResult{
		SessionID:      c.sessionID,
		Seq:            seq,
		Text:           text,
		State:          c.State(),
		Events:         events,
		PromptReceived: promptSeen,
	}
	if c.recorder != nil {
		_ = c.recorder.Record(TrajectoryRecord{
			source:         c.buf,
			SessionID:      c.sessionID,
			Mode:           c.mode,
			Timestamp:      time.Now().UTC(),
			Seq:            seq,
			Action:         "observe",
			Text:           text,
			StateBefore:    before,
			StateAfter:     res.State,
			Events:         events,
			PromptReceived: promptSeen,
		})
	}
	return res
}

// Wait pauses up to d (or until ctx is canceled) to collect asynchronous game
// events such as combat rounds, regeneration ticks, or room arrivals.
func (c *Client) Wait(ctx context.Context, d time.Duration, afterSeq uint64) ObserveResult {
	before := c.State()
	if d > 0 {
		timer := time.NewTimer(d)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-c.doneCh:
			timer.Stop()
		case <-timer.C:
		}
	}
	events, seq := c.buf.Since(afterSeq)
	text, promptSeen := collectTextAndPrompt(events)
	res := ObserveResult{
		SessionID:      c.sessionID,
		Seq:            seq,
		Text:           text,
		State:          c.State(),
		Events:         events,
		PromptReceived: promptSeen,
	}
	if c.recorder != nil {
		_ = c.recorder.Record(TrajectoryRecord{
			source:         c.buf,
			SessionID:      c.sessionID,
			Mode:           c.mode,
			Timestamp:      time.Now().UTC(),
			Seq:            seq,
			Action:         "wait",
			Text:           text,
			StateBefore:    before,
			StateAfter:     res.State,
			Events:         events,
			PromptReceived: promptSeen,
		})
	}
	return res
}

// SendCommand transmits one ordinary mortal command (never automatically
// retried), waits up to waitTimeout for an EOR prompt boundary, and returns
// all events observed since afterSeq (or since immediately before sending when
// afterSeq == 0). Concurrent calls on the same Client are serialized across
// the full send-and-observe transaction.
func (c *Client) SendCommand(ctx context.Context, command string, afterSeq uint64, waitTimeout time.Duration) (CommandResult, error) {
	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()

	if !c.isConnected() {
		return CommandResult{}, errors.New("session is disconnected")
	}
	cleanCmd := strings.ReplaceAll(strings.ReplaceAll(command, "\r", ""), "\n", "")
	before := c.State()
	sendSeq := c.buf.LatestSeq()
	if afterSeq == 0 {
		afterSeq = sendSeq
	}
	if waitTimeout <= 0 {
		waitTimeout = 600 * time.Millisecond
	}

	// Mark room/entities stale before sending movement/look/recall commands so
	// an agent cannot mistake cached data for a fresh observation if the next
	// room is dark or the player is blind.
	if mayChangeRoomView(cleanCmd) {
		c.markRoomStale()
	}

	c.drainPromptCh()
	if err := c.writeRaw([]byte(cleanCmd + "\r\n")); err != nil {
		return CommandResult{}, fmt.Errorf("send command: %w", err)
	}

	promptSeen := c.waitForPrompt(ctx, waitTimeout)
	// Brief settle window so trailing GMCP frames sent alongside EOR land.
	if promptSeen {
		settle := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			settle.Stop()
		case <-c.doneCh:
			settle.Stop()
		case <-settle.C:
		}
	}

	events, seq := c.buf.Since(afterSeq)
	text, _ := collectTextAndPrompt(events)
	// Only count prompts that arrived AFTER this command was sent (Seq > sendSeq),
	// never an older prompt still sitting in the buffer before SendCommand ran.
	if !promptSeen {
		for _, ev := range events {
			if ev.Kind == EventPrompt && ev.Seq > sendSeq {
				promptSeen = true
				break
			}
		}
	}
	after := c.State()

	res := CommandResult{
		SessionID:      c.sessionID,
		Command:        cleanCmd,
		Seq:            seq,
		Text:           text,
		State:          after,
		Events:         events,
		PromptReceived: promptSeen,
	}
	if c.recorder != nil {
		_ = c.recorder.Record(TrajectoryRecord{
			source:         c.buf,
			SessionID:      c.sessionID,
			Mode:           c.mode,
			Timestamp:      time.Now().UTC(),
			Seq:            seq,
			Action:         "command",
			Command:        cleanCmd,
			Text:           text,
			StateBefore:    before,
			StateAfter:     after,
			Events:         events,
			PromptReceived: promptSeen,
		})
	}
	return res, nil
}

// Disconnect optionally sends "quit" before closing the underlying socket.
func (c *Client) Disconnect(ctx context.Context, sendQuit bool) error {
	if sendQuit && c.isConnected() {
		_, _ = c.SendCommand(ctx, "quit", 0, 400*time.Millisecond)
	}
	return c.Close()
}

// Close closes the underlying network connection.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.stateMu.Lock()
		c.state.Connected = false
		c.stateMu.Unlock()
		if c.conn != nil {
			err = c.conn.Close()
		}
	})
	return err
}

func (c *Client) isConnected() bool {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.state.Connected
}

func (c *Client) login(ctx context.Context, username, password string) error {
	// 1. Wait for the initial name prompt.
	if !c.waitForText(ctx, 3*time.Second, "name", "by what name", "character") {
		return errors.New("login failed: did not receive name prompt")
	}
	seqBeforeName := c.buf.LatestSeq()
	if err := c.writeRaw([]byte(username + "\r\n")); err != nil {
		return fmt.Errorf("send username: %w", err)
	}
	if password != "" {
		if !c.waitForTextSince(ctx, seqBeforeName, 3*time.Second, "password") {
			return errors.New("login failed: did not receive password prompt")
		}
		seqBeforePass := c.buf.LatestSeq()
		if err := c.writeRaw([]byte(password + "\r\n")); err != nil {
			return fmt.Errorf("send password: %w", err)
		}
		if !c.waitForTextSince(ctx, seqBeforePass, 3*time.Second,
			"press return", "enter the game", "make your choice", "reconnecting",
			"wrong password", "incorrect", "bad password", "try again") {
			return errors.New("login failed: no response after password")
		}
		afterPass := strings.ToLower(c.textSince(seqBeforePass))
		if strings.Contains(afterPass, "wrong password") || strings.Contains(afterPass, "incorrect") ||
			strings.Contains(afterPass, "bad password") || !c.isConnected() {
			return errors.New("login failed: authentication rejected by server")
		}
	}

	// 2. Step through MOTD ("PRESS RETURN") and main menu ("1) Enter the game").
	seqMenu := c.buf.LatestSeq()
	low := strings.ToLower(c.buf.RecentTranscript(10))
	if strings.Contains(low, "press return") {
		if err := c.writeRaw([]byte("\r\n")); err != nil {
			return fmt.Errorf("acknowledge motd: %w", err)
		}
		c.waitForTextSince(ctx, seqMenu, 3*time.Second, "enter the game", "make your choice", ">")
		low = strings.ToLower(c.buf.RecentTranscript(10))
	}
	if strings.Contains(low, "enter the game") || strings.Contains(low, "make your choice") {
		c.drainPromptCh()
		if err := c.writeRaw([]byte("1\r\n")); err != nil {
			return fmt.Errorf("enter game menu: %w", err)
		}
		c.waitForPrompt(ctx, 3*time.Second)
	}

	// 3. Confirm the character actually entered the game (still connected and
	// received either an EOR prompt or in-game GMCP state). If we reconnected
	// directly into the world (skipping MOTD/menu), wait briefly for the
	// initial in-game prompt before deciding.
	st := c.State()
	_, gotPrompt := collectTextAndPrompt(c.allEvents())
	if c.isConnected() && !gotPrompt && !st.Vitals.Known && !st.Room.Known && !st.Status.Known {
		c.waitForPrompt(ctx, 2*time.Second)
		st = c.State()
		_, gotPrompt = collectTextAndPrompt(c.allEvents())
	}
	if !c.isConnected() {
		return errors.New("login failed: disconnected before entering the game")
	}
	if !gotPrompt && !st.Vitals.Known && !st.Room.Known && !st.Status.Known {
		return errors.New("login failed: character entry into game was not confirmed")
	}
	return nil
}

func (c *Client) allEvents() []Event {
	evs, _ := c.buf.Since(0)
	return evs
}

func (c *Client) textSince(afterSeq uint64) string {
	evs, _ := c.buf.Since(afterSeq)
	text, _ := collectTextAndPrompt(evs)
	return text
}

func (c *Client) waitForText(ctx context.Context, timeout time.Duration, needles ...string) bool {
	return c.waitForTextSince(ctx, 0, timeout, needles...)
}

func (c *Client) waitForTextSince(ctx context.Context, afterSeq uint64, timeout time.Duration, needles ...string) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		low := strings.ToLower(c.textSince(afterSeq))
		for _, needle := range needles {
			if strings.Contains(low, needle) {
				return true
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-c.doneCh:
			return false
		case <-deadline.C:
			return false
		case <-ticker.C:
		}
	}
}

func (c *Client) drainPromptCh() {
	for {
		select {
		case <-c.promptCh:
		default:
			return
		}
	}
}

func (c *Client) waitForPrompt(ctx context.Context, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-c.promptCh:
		return true
	case <-ctx.Done():
		return false
	case <-c.doneCh:
		return false
	case <-timer.C:
		return false
	}
}

func (c *Client) writeRaw(data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.conn == nil {
		return errors.New("connection closed")
	}
	_, err := c.conn.Write(data)
	return err
}

func (c *Client) readLoop() {
	defer func() {
		c.stateMu.Lock()
		c.state.Connected = false
		c.stateMu.Unlock()
		c.buf.Append(Event{Kind: EventDisconnect})
		close(c.doneCh)
	}()

	parser := &telnetParser{
		cb: telnetCallbacks{
			onText:   c.handleText,
			onPrompt: c.handlePrompt,
			onGMCP:   c.handleGMCP,
			onReply:  func(b []byte) { _ = c.writeRaw(b) },
			onEnable: c.handleOptionEnabled,
		},
	}

	tmp := make([]byte, 4096)
	for {
		n, err := c.conn.Read(tmp)
		if n > 0 {
			parser.feed(tmp[:n])
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				_ = c.Close()
			}
			return
		}
	}
}

func (c *Client) handleOptionEnabled(opt byte) {
	switch opt {
	case optGMCP:
		c.stateMu.Lock()
		already := c.state.GMCP
		c.state.GMCP = true
		c.stateMu.Unlock()
		if !already {
			_ = c.writeRaw(encodeGMCP("Core.Hello", `{"client":"dp-mudclient","version":"0.1.0"}`))
			_ = c.writeRaw(encodeGMCP("Core.Supports.Set", `["Char 1","Room 1","Comm.Channel 1","Group 1","World 1","Help.Topic 1"]`))
		}
	case optEOR:
		c.stateMu.Lock()
		c.state.EOR = true
		c.stateMu.Unlock()
	}
}

func (c *Client) handleText(text string) {
	if text == "" {
		return
	}
	seq := c.buf.Append(Event{Kind: EventText, Text: text})

	// R4: when Dark Pawns renders darkness or blindness, it intentionally
	// suppresses Room.Info and Room.Entities (src/act.informative.c:691,739,745;
	// pkg/game/look.go:295,364,367). Match against a rolling tail so messages
	// split across TCP reads still invalidate stale room caches immediately.
	c.stateMu.Lock()
	c.darkTail += strings.ToLower(text)
	if len(c.darkTail) > 512 {
		c.darkTail = c.darkTail[len(c.darkTail)-512:]
	}
	tail := c.darkTail
	obscured := strings.Contains(tail, "you see nothing but infinite darkness...") ||
		strings.Contains(tail, "it is too dark here to see much of anything...") ||
		strings.Contains(tail, "you can't see a damned thing, you're blind!")
	if obscured {
		c.state.Room = Tracked[RoomInfo]{}
		c.state.Entities = Tracked[RoomEntities]{}
		c.state.Doors.Fresh = false
		c.darkTail = ""
	}
	c.trackDepartures(seq, text)
	c.stateMu.Unlock()
}

func (c *Client) handlePrompt() {
	c.buf.Append(Event{Kind: EventPrompt})
	select {
	case c.promptCh <- struct{}{}:
	default:
	}
}

func (c *Client) handleGMCP(pkg, payload string) {
	if pkg == "Help.Topic" {
		// Store a reply event, never sticky state that could answer a later miss.
		var h struct {
			Topic string  `json:"topic"`
			Text  *string `json:"text"`
			More  *bool   `json:"more"`
		}
		if json.Unmarshal([]byte(payload), &h) == nil && strings.TrimSpace(h.Topic) != "" && h.Text != nil && h.More != nil {
			c.buf.Append(Event{Kind: EventGMCP, Package: pkg, Help: &HelpReply{Topic: h.Topic, Text: *h.Text, More: *h.More}})
		}
		return
	}
	seq := c.buf.Append(Event{Kind: EventGMCP, Package: pkg})
	if strings.TrimSpace(payload) == "null" {
		return
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()

	switch pkg {
	case "Char.Vitals":
		var v Vitals
		if json.Unmarshal([]byte(payload), &v) == nil {
			c.state.Vitals = Tracked[Vitals]{Known: true, Fresh: true, Seq: seq, Value: v}
		}
	case "Char.Status":
		var s Status
		if json.Unmarshal([]byte(payload), &s) == nil {
			c.state.Status = Tracked[Status]{Known: true, Fresh: true, Seq: seq, Value: s}
		}
	case "Char.Progression":
		var p Progression
		if json.Unmarshal([]byte(payload), &p) == nil {
			c.state.Progression = Tracked[Progression]{Known: true, Fresh: true, Seq: seq, Value: p}
		}
	case "Char.Affects":
		var a Affects
		if json.Unmarshal([]byte(payload), &a) == nil {
			c.state.Affects = Tracked[Affects]{Known: true, Fresh: true, Seq: seq, Value: a}
		}
	case "Char.Combat":
		var cb Combat
		if json.Unmarshal([]byte(payload), &cb) == nil {
			c.state.Combat = Tracked[Combat]{Known: true, Fresh: true, Seq: seq, Value: cb}
		}
	case "Char.Items.Inv":
		var inv []ItemEntry
		if json.Unmarshal([]byte(payload), &inv) == nil {
			c.state.Inventory = Tracked[[]ItemEntry]{Known: true, Fresh: true, Seq: seq, Value: inv}
		}
	case "Char.Items.Eq":
		var eq map[string]ItemEntry
		if json.Unmarshal([]byte(payload), &eq) == nil {
			c.state.Equipment = Tracked[map[string]ItemEntry]{Known: true, Fresh: true, Seq: seq, Value: eq}
		}
	case "Char.Skills":
		var sk Skills
		if json.Unmarshal([]byte(payload), &sk) == nil && sk.Kind != "" {
			if sk.Skills == nil {
				sk.Skills = []SkillEntry{}
			}
			c.state.Skills = Tracked[Skills]{Known: true, Fresh: true, Seq: seq, Value: sk}
		}
	case "Room.Info":
		var r RoomInfo
		if json.Unmarshal([]byte(payload), &r) == nil {
			c.state.Room = Tracked[RoomInfo]{Known: true, Fresh: true, Seq: seq, Value: r}
			if c.state.Entities.Known && c.state.Entities.Value.Num != r.Num {
				c.state.Entities = Tracked[RoomEntities]{}
			}
			// Doors belong to the room they were reported in.
			if c.state.Doors.Known && c.state.Doors.Value.Num != r.Num {
				c.state.Doors = Tracked[RoomDoors]{}
			}
		}
	case "Room.Door":
		c.applyRoomDoor(seq, payload)
	case "Room.Entities":
		var e RoomEntities
		if json.Unmarshal([]byte(payload), &e) == nil {
			c.state.Entities = Tracked[RoomEntities]{Known: true, Fresh: true, Seq: seq, Value: e}
		}
	case "Group.Info":
		var g GroupInfo
		if json.Unmarshal([]byte(payload), &g) == nil {
			c.state.Group = Tracked[GroupInfo]{Known: true, Fresh: true, Seq: seq, Value: g}
		}
	case "World.Time":
		var w WorldTime
		if json.Unmarshal([]byte(payload), &w) == nil {
			c.state.WorldTime = Tracked[WorldTime]{Known: true, Fresh: true, Seq: seq, Value: w}
		}
	case "Comm.Channel.Text":
		var ch ChannelText
		if json.Unmarshal([]byte(payload), &ch) == nil {
			c.buf.Append(Event{
				Kind:    EventChannel,
				Channel: ch.Channel,
				Talker:  ch.Talker,
				Text:    ch.Text,
			})
		}
	}
}

// applyRoomDoor folds one Room.Door event into the door state of the room the
// client is known to be in. The event is only trusted for that room: one for
// any other num, or a malformed one, changes nothing. An event without a
// direction says some door changed but not which, so the known doors
// are forgotten.
// stateMu must be held.
func (c *Client) applyRoomDoor(seq uint64, payload string) {
	var d RoomDoorEvent
	if json.Unmarshal([]byte(payload), &d) != nil || d.Num <= 0 ||
		!slices.Contains([]string{"", "n", "e", "s", "w", "u", "d"}, d.Dir) ||
		!slices.Contains([]string{"open", "closed", "locked"}, d.State) {
		return
	}
	if !c.state.Room.Known || c.state.Room.Value.Num != d.Num {
		return
	}
	if d.Dir == "" {
		c.state.Doors = Tracked[RoomDoors]{}
		return
	}
	doors := c.state.Doors
	if !doors.Known || doors.Value.Num != d.Num {
		doors = Tracked[RoomDoors]{Known: true, Value: RoomDoors{Num: d.Num, Doors: map[string]RoomDoor{}}}
	}
	// Copy on write: State() hands out the stored value, map included.
	next := make(map[string]RoomDoor, len(doors.Value.Doors)+1)
	for dir, door := range doors.Value.Doors {
		next[dir] = door
	}
	if d.Name == "" {
		d.Name = next[d.Dir].Name // a command's reply names no door; the exit's name has not changed
	}
	next[d.Dir] = RoomDoor{Name: d.Name, State: d.State}
	doors.Value.Doors, doors.Fresh, doors.Seq = next, true, seq
	c.state.Doors = doors
}

func (c *Client) markRoomStale() {
	c.stateMu.Lock()
	c.state.Room.Fresh = false
	c.state.Entities.Fresh = false
	c.state.Doors.Fresh = false
	c.stateMu.Unlock()
}

func mayChangeRoomView(cmd string) bool {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(cmd)))
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "n", "north", "e", "east", "s", "south", "w", "west", "u", "up", "d", "down",
		"flee", "recall", "enter", "leave", "goto", "teleport":
		return true
	case "l", "look":
		return len(fields) == 1 // looking at something sends no new room
	default:
		return false
	}
}

func collectTextAndPrompt(events []Event) (string, bool) {
	var sb strings.Builder
	promptSeen := false
	for _, ev := range events {
		switch ev.Kind {
		case EventText:
			sb.WriteString(ev.Text)
		case EventPrompt:
			promptSeen = true
		}
	}
	return sb.String(), promptSeen
}
