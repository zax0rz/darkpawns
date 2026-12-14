package mudclient

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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

	stateMu sync.RWMutex
	state   StateSnapshot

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
// afterSeq == 0).
func (c *Client) SendCommand(ctx context.Context, command string, afterSeq uint64, waitTimeout time.Duration) (CommandResult, error) {
	if !c.isConnected() {
		return CommandResult{}, errors.New("session is disconnected")
	}
	cleanCmd := strings.ReplaceAll(strings.ReplaceAll(command, "\r", ""), "\n", "")
	before := c.State()
	if afterSeq == 0 {
		afterSeq = c.buf.LatestSeq()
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
	text, eventPrompt := collectTextAndPrompt(events)
	promptSeen = promptSeen || eventPrompt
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
	// Wait briefly for the initial greeting / name prompt.
	c.waitForText(ctx, 2*time.Second, "name", "by what name", "character")
	if err := c.writeRaw([]byte(username + "\r\n")); err != nil {
		return fmt.Errorf("send username: %w", err)
	}
	if password != "" {
		c.waitForText(ctx, 2*time.Second, "password")
		if err := c.writeRaw([]byte(password + "\r\n")); err != nil {
			return fmt.Errorf("send password: %w", err)
		}
	}
	// Handle CircleMUD MOTD / menu ("PRESS RETURN" + "1" to enter the game).
	c.waitForText(ctx, 2*time.Second, "press return", "enter the game", "menu", ">")
	latest := c.buf.RecentTranscript(10)
	low := strings.ToLower(latest)
	if strings.Contains(low, "press return") {
		if err := c.writeRaw([]byte("\r\n")); err != nil {
			return fmt.Errorf("acknowledge motd: %w", err)
		}
		c.waitForText(ctx, 2*time.Second, "enter the game", "make your choice", ">")
		low = strings.ToLower(c.buf.RecentTranscript(10))
	}
	if strings.Contains(low, "enter the game") || strings.Contains(low, "make your choice") {
		if err := c.writeRaw([]byte("1\r\n")); err != nil {
			return fmt.Errorf("enter game menu: %w", err)
		}
		c.waitForPrompt(ctx, 2*time.Second)
	}
	return nil
}

func (c *Client) waitForText(ctx context.Context, timeout time.Duration, needles ...string) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		low := strings.ToLower(c.buf.RecentTranscript(8))
		for _, needle := range needles {
			if strings.Contains(low, needle) {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-c.doneCh:
			return
		case <-deadline.C:
			return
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
			_ = c.writeRaw(encodeGMCP("Core.Supports.Set", `["Char 1","Room 1","Comm.Channel 1","Group 1","World 1"]`))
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
	c.buf.Append(Event{Kind: EventText, Text: text})

	// R4 / Astra #3: when the server renders darkness or blindness, it
	// intentionally suppresses Room.Info and Room.Entities. Invalidate any
	// cached room data immediately so the agent never sees stale room mobs.
	low := strings.ToLower(text)
	if strings.Contains(low, "it is pitch black") || strings.Contains(low, "you can't see a damned thing, you're blind") {
		c.invalidateRoomUnknown()
	}
}

func (c *Client) handlePrompt() {
	c.buf.Append(Event{Kind: EventPrompt})
	select {
	case c.promptCh <- struct{}{}:
	default:
	}
}

func (c *Client) handleGMCP(pkg, payload string) {
	seq := c.buf.Append(Event{Kind: EventGMCP, Package: pkg})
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
	case "Room.Info":
		var r RoomInfo
		if json.Unmarshal([]byte(payload), &r) == nil {
			c.state.Room = Tracked[RoomInfo]{Known: true, Fresh: true, Seq: seq, Value: r}
			if c.state.Entities.Known && c.state.Entities.Value.Num != r.Num {
				c.state.Entities = Tracked[RoomEntities]{}
			}
		}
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

func (c *Client) markRoomStale() {
	c.stateMu.Lock()
	c.state.Room.Fresh = false
	c.state.Entities.Fresh = false
	c.stateMu.Unlock()
}

func (c *Client) invalidateRoomUnknown() {
	c.stateMu.Lock()
	c.state.Room = Tracked[RoomInfo]{}
	c.state.Entities = Tracked[RoomEntities]{}
	c.stateMu.Unlock()
}

func mayChangeRoomView(cmd string) bool {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(cmd)))
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "n", "north", "e", "east", "s", "south", "w", "west", "u", "up", "d", "down",
		"l", "look", "flee", "recall", "enter", "leave", "goto", "teleport":
		return true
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
