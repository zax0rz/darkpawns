package oraclediff

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/zax0rz/darkpawns/internal/dpclock"
)

// Conn is the transport surface used by the scenario driver.
type Conn interface {
	Send(line string) error
	ReadUntilQuiescent(d time.Duration) (string, error)
	Close() error
}

// connUnwrapper unwraps decorator connections (ReloginConn, RestartConn,
// CrashConn) to reach transport-specific state on the active inner connection.
type connUnwrapper interface {
	UnderlyingConn() Conn
}

func unwrapConn(c Conn) Conn {
	for c != nil {
		u, ok := c.(connUnwrapper)
		if !ok {
			return c
		}
		next := u.UnderlyingConn()
		if next == nil || next == c {
			return c
		}
		c = next
	}
	return nil
}

// CommandPromptReporter reports whether a connection's most recent read ended
// at an in-game command prompt ("> ").
type CommandPromptReporter interface {
	AtCommandPrompt() bool
}

func connAtCommandPrompt(c Conn) bool {
	if r, ok := unwrapConn(c).(CommandPromptReporter); ok {
		return r.AtCommandPrompt()
	}
	return false
}

const accountMenuPrompt = "Make your choice: "

// connAtAccountMenu checks the last prompt through any transport wrappers.
func connAtAccountMenu(c Conn) bool {
	reporter, ok := unwrapConn(c).(interface{ AtAccountMenu() bool })
	return ok && reporter.AtAccountMenu()
}

// CloseReporter is implemented by transports that can report whether the
// server closed the connection. A scenario that declares the `compare-close`
// fixture renders CloseMarker into the block whose read observed the close, so
// a server-initiated disconnect is part of the compared transcript instead of
// an invisible end-of-data.
type CloseReporter interface {
	ObservedClose() bool
}

// CloseMarker is the canonical transcript line for a server-closed connection.
// It cannot be produced by either game engine's own output, so a block that
// carries it and a block that does not can never be a false match.
const CloseMarker = "<CLOSE>"

// connObservedClose reports whether a connection (or a wrapper around one) has
// observed the server closing its transport.
func connObservedClose(c Conn) bool {
	if reporter, ok := c.(CloseReporter); ok {
		return reporter.ObservedClose()
	}
	return false
}

// TCPConn drives either server over its telnet TCP listener.
type TCPConn struct {
	conn   net.Conn
	reader *bufio.Reader
	// closed records a server-side EOF seen by ReadUntilQuiescent. It is only
	// read after the read that set it, so the harness's single-threaded
	// per-connection driving needs no lock.
	closed           bool
	firstByteWait    time.Duration
	awaitingResponse bool
	atCommandPrompt  bool
	atAccountMenu    bool
}

func NewTCPConn(conn net.Conn) *TCPConn {
	return &TCPConn{conn: conn, reader: bufio.NewReader(conn)}
}

// AtCommandPrompt reports whether the previous read ended at a playing "> " prompt.
func (c *TCPConn) AtCommandPrompt() bool { return c.atCommandPrompt }

// AtAccountMenu reports whether the previous read ended at the account menu.
func (c *TCPConn) AtAccountMenu() bool { return c.atAccountMenu }

// FirstByteWaiter is implemented by transports that separate first-response
// latency from trailing quiescence.
type FirstByteWaiter interface {
	FirstByteWait() time.Duration
	SetFirstByteWait(d time.Duration)
}

func connFirstByteWait(c Conn) time.Duration {
	if w, ok := c.(FirstByteWaiter); ok {
		return w.FirstByteWait()
	}
	return 0
}

func setConnFirstByteWait(c Conn, d time.Duration) {
	if w, ok := c.(FirstByteWaiter); ok {
		w.SetFirstByteWait(d)
	}
}

// PromptWaiter is implemented by transports that wait until a target prompt
// suffix has appeared at least minCount times (after stripping ANSI escapes)
// before switching from maxWait to the trailing quiescence window. Used for
// multi-pulse steps (such as complex aliases that enter and exit the string
// editor across multiple MUD pulses) whose inter-pulse gaps can exceed the
// global quiescence window under load (DP-1592).
type PromptWaiter interface {
	ReadUntilPrompt(quiescence, maxWait time.Duration, suffix string, minCount int) (string, error)
}

// pulseBarrierPrompt is the internal sentinel suffix used by DrainPulseBarrier
// and RunPulseWithBarrier to recognize any interactive prompt C's game loop or
// nanny can emit once all queued DP_CLOCK pulses and the trailing empty-line
// barrier have been processed:
//   - "> "                 CON_PLAYING prompt (src/comm.c:1156, 1265)
//   - "] "                 d->str string editor prompt (src/comm.c:1105)
//   - " ]"                 d->showstr_count pager prompt (src/comm.c:1109-1121)
//   - "Make your choice: " CON_MENU after death or extraction (src/handler.c:1173-1174, src/config.c:219)
const (
	pulseBarrierPrompt  = "\x00pulse-barrier"
	pulseStateAckPrompt = "\x00pulse-state-ack"
)

func promptSatisfied(raw, suffix string, minCount int) bool {
	if suffix == "" || minCount <= 0 {
		return true
	}
	clean := ansiEscape.ReplaceAllString(raw, "")
	if suffix == pulseBarrierPrompt {
		for _, candidate := range []string{"> ", "] ", " ]", accountMenuPrompt} {
			if strings.HasSuffix(clean, candidate) {
				return true
			}
		}
		return false
	}
	if suffix == pulseStateAckPrompt {
		return strings.Count(clean, dpclock.PulseStateAck) >= minCount
	}
	return strings.HasSuffix(clean, suffix) && strings.Count(clean, suffix) >= minCount
}

func readConnUntilPrompt(c Conn, quiescence, maxWait time.Duration, suffix string, minCount int) (string, error) {
	if pw, ok := c.(PromptWaiter); ok {
		return pw.ReadUntilPrompt(quiescence, maxWait, suffix, minCount)
	}
	return c.ReadUntilQuiescent(quiescence)
}

// PulseDrainTimeout returns the maximum wait for a frozen-clock pulse barrier
// of n pulses on a live world. The allowance is intentionally generous because
// the query is a completion acknowledgement, not a first-byte guess.
func PulseDrainTimeout(pulses int) time.Duration {
	wait := time.Duration(pulses) * 2 * time.Second
	if wait < 15*time.Second {
		wait = 15 * time.Second
	}
	if wait > 30*time.Minute {
		wait = 30 * time.Minute
	}
	return wait
}

// DrainPulseBarrier proves that an engine has drained every queued DP_CLOCK
// pulse by sending an empty line ("", recorded in scenarios as "<ENTER>") and
// waiting for the barrier prompt. At the account menu it drains passively so
// the timeout output can flush before any new input.
//
// NOTE on C side effects: process_dpclock_control (src/comm.c:1899-1920) only
// accepts "~dpclock pulse <count>" (1 <= count <= DP_CLOCK_MAX_PENDING) and
// emits no reply. Every other input line, including "", goes through
// process_descriptor_command (src/comm.c:475-492), which resets
// d->character->char_specials.timer = 0, pulls an idle character back from the
// void with act("$n has returned."), and clears d->has_prompt (cf. check_idling
// at src/limits.c:419-427, IDLE_TO_VOID = 8 at src/utils.h:131). Any live
// lockstep session that sends this barrier MUST therefore record "<ENTER>" as
// a real probe step in its output scenario so census replay executes the exact
// same timeline.
func DrainPulseBarrier(c Conn, pulses int, quiescence time.Duration) (string, error) {
	if connObservedClose(c) {
		return "", nil
	}
	if !connAtAccountMenu(c) {
		if err := c.Send(""); err != nil {
			return "", err
		}
	}
	out, err := readConnUntilPrompt(c, quiescence, PulseDrainTimeout(pulses), pulseBarrierPrompt, 1)
	if err != nil && errors.Is(err, io.EOF) {
		return out, nil
	}
	return out, err
}

// RunPulseWithBarrier executes a "~dpclock pulse N" wait and skips the paired
// "<ENTER>" ("") barrier when a post-pulse state acknowledgement reports
// that the descriptor is in the account menu:
//
//  1. Send "~dpclock pulse N".
//  2. Wait until the server process has read that control line out of its
//     socket receive buffer (awaitPulseControlRead). In C's game_loop
//     (src/comm.c:655, 670, 736, 2188), process_input stops calling read() once
//     a newline is seen, queues dp_pending_pulses += N, passes an empty
//     dp_command_phase(0), and runs all N pulses in while(dp_seam_take())
//     before the next game_loop pass reads "". Without this handoff, "" arriving
//     in the same read() would be popped by dp_command_phase(0) ahead of the N
//     pulses.
//  3. Send a second, out-of-band state query only after the first control line
//     has left the server's TCP receive queue. The control is processed after
//     the pulse batch, so its acknowledgement reports the pulse-boundary
//     descriptor state. Do not infer that state from whether output happened
//     to arrive within a wall-clock window.
//  4. If the acknowledgement says CON_MENU, omit the blank; otherwise send
//     the blank barrier and read through its prompt.
//
// Combining the pulse-only read with any barrier read keeps late pulse bytes in
// one block. Batch replay retains an empty barrier block for stable scenario
// step indices; lockstep records the blank only when a barrier was actually
// needed. A pager still needs a blank to continue; at CON_MENU the blank is
// omitted because it would be a real menu choice rather than a transport
// barrier.
func RunPulseWithBarrier(c Conn, pulses int, quiescence time.Duration, _ bool) (AudienceProbeBlock, *AudienceProbeBlock, error) {
	startedAtCmd := connAtCommandPrompt(c)
	stepLine := pulseControl + strconv.Itoa(pulses)
	if err := c.Send(stepLine); err != nil {
		return AudienceProbeBlock{}, nil, fmt.Errorf("send %q: %w", stepLine, err)
	}
	drainBound := PulseDrainTimeout(pulses)
	if err := awaitPulseControlRead(c, 30*time.Second); err != nil {
		return AudienceProbeBlock{}, nil, fmt.Errorf("synchronize pulse control %q: %w", stepLine, err)
	}
	if err := c.Send(dpclock.PulseStateControl); err != nil {
		return AudienceProbeBlock{}, nil, fmt.Errorf("send post-pulse state query after %q: %w", stepLine, err)
	}
	pulseOut, pulseErr := readConnUntilPrompt(c, quiescence, drainBound, pulseStateAckPrompt, 1)
	if pulseErr != nil && !errors.Is(pulseErr, io.EOF) {
		return AudienceProbeBlock{}, nil, fmt.Errorf("read pulse state after %q: %w\noutput so far:\n%s", stepLine, pulseErr, pulseOut)
	}
	if !strings.Contains(pulseOut, dpclock.PulseStateAck) && !connObservedClose(c) {
		return AudienceProbeBlock{}, nil, fmt.Errorf("pulse state acknowledgement missing after %q\noutput so far:\n%s", stepLine, pulseOut)
	}

	menuAtBoundary := strings.Contains(pulseOut, dpclock.PulseStateMenu)
	otherAtBoundary := strings.Contains(pulseOut, dpclock.PulseStateOther)
	if !connObservedClose(c) && menuAtBoundary == otherAtBoundary {
		return AudienceProbeBlock{}, nil, fmt.Errorf("pulse state acknowledgement did not identify exactly one descriptor state after %q\noutput so far:\n%s", stepLine, pulseOut)
	}
	barrierSent := !connObservedClose(c) && !menuAtBoundary
	pulseOut = stripPulseStateMarkers(pulseOut)
	out := pulseOut
	if barrierSent {
		if err := c.Send(""); err != nil {
			return AudienceProbeBlock{}, nil, fmt.Errorf("send barrier after %q: %w", stepLine, err)
		}
		barrierOut, barrierErr := readConnUntilPrompt(c, quiescence, drainBound, pulseBarrierPrompt, 1)
		if barrierErr != nil && !errors.Is(barrierErr, io.EOF) {
			return AudienceProbeBlock{}, nil, fmt.Errorf("read pulse barrier after %q: %w\noutput so far:\n%s", stepLine, barrierErr, out+barrierOut)
		}
		out += barrierOut
	}

	closed := connObservedClose(c)
	trimmedOut, preBarrierPrompt := trimDuplicateBarrierPrompt(out)
	pulseBlk := AudienceProbeBlock{
		Command:                   stepLine,
		Audience:                  "actor",
		Output:                    trimmedOut,
		Closed:                    closed,
		PulseBarrier:              barrierSent,
		StartedAtCommandPrompt:    startedAtCmd,
		PreBarrierPromptConfirmed: preBarrierPrompt || promptSatisfied(pulseOut, "> ", 1),
	}
	var barrierBlk *AudienceProbeBlock
	if barrierSent {
		barrierBlk = &AudienceProbeBlock{
			Command:  "",
			Audience: "actor",
			Output:   "",
			Closed:   closed,
		}
	}
	return pulseBlk, barrierBlk, nil
}

func stripPulseStateMarkers(raw string) string {
	for _, state := range []string{dpclock.PulseStateMenu, dpclock.PulseStateOther} {
		raw = strings.ReplaceAll(raw, "\r\n"+state+"\r\n", "")
	}
	return strings.ReplaceAll(raw, dpclock.PulseStateAck+"\r\n", "")
}

// trimDuplicateBarrierPrompt detects when a pulse+barrier read ends with two
// consecutive playing prompts ("...P" + "P" where P ends in "> ", e.g. Go's
// PumpPulsesFrom async prompt followed on the same line by TerminalLine("")'s
// barrier prompt). It strips the duplicate second prompt so Normalize never sees
// "<PROMPT> <PROMPT> " on one line, and reports preBarrierConfirmed=true so
// CompareProbeBlock can still catch a Go regression that omitted the first prompt.
func trimDuplicateBarrierPrompt(raw string) (trimmed string, preBarrierConfirmed bool) {
	withoutInfobar := decSaveRestoreCursor.ReplaceAllString(raw, "")
	clean := ansiEscape.ReplaceAllString(withoutInfobar, "")
	if !hasRepeatedTrailingCommandPrompt(clean) {
		return raw, false
	}
	// Strip the final prompt (everything after the second-to-last "> " on the
	// trailing prompt run, keeping any trailing infobar cursor block intact).
	lastGT := strings.LastIndex(withoutInfobar, "> ")
	if lastGT <= 0 {
		return raw, true
	}
	prevGT := strings.LastIndex(withoutInfobar[:lastGT], "> ")
	if prevGT < 0 {
		return raw, true
	}
	cutEnd := prevGT + len("> ")
	// Preserve an ANSI SGR reset immediately attached to "> " if present.
	if strings.HasPrefix(withoutInfobar[cutEnd:], "\x1b[0m") {
		cutEnd += len("\x1b[0m")
	}
	return withoutInfobar[:cutEnd], true
}

// awaitPulseControlRead waits until the server process on the other end of a
// loopback TCP connection has read the preceding "~dpclock pulse N\r\n" bytes
// from its kernel receive buffer (client tx_queue == 0 and server rx_queue == 0
// in /proc/net/tcp{,6}), or until maxWait elapses.
func awaitPulseControlRead(c Conn, maxWait time.Duration) error {
	inner := unwrapConn(c)
	if _, isWS := inner.(*WSConn); isWS {
		// WebSocket frames are dispatched sequentially, and handling the pulse
		// frame pumps synchronously before the next frame is dispatched.
		return nil
	}
	tc, ok := inner.(*TCPConn)
	if !ok || tc == nil || tc.conn == nil {
		return fmt.Errorf("unsupported connection type %T", inner)
	}
	tcpConn, ok := tc.conn.(*net.TCPConn)
	if !ok {
		// net.Pipe writes block until the receiver has read the bytes.
		return nil
	}
	laddr, lOK := tcpConn.LocalAddr().(*net.TCPAddr)
	raddr, rOK := tcpConn.RemoteAddr().(*net.TCPAddr)
	if !lOK || !rOK || !laddr.IP.IsLoopback() || !raddr.IP.IsLoopback() {
		return fmt.Errorf("cannot confirm that a non-loopback TCP peer read the pulse control")
	}

	deadline := time.Now().Add(maxWait)
	sleepDur := 500 * time.Microsecond
	for time.Now().Before(deadline) {
		drained, supported := loopbackControlDrained(laddr.Port, raddr.Port)
		if !supported {
			return fmt.Errorf("kernel TCP queue inspection is unavailable; pulse boundary cannot be synchronized")
		}
		if drained {
			return nil
		}
		time.Sleep(sleepDur)
		if sleepDur < 2*time.Millisecond {
			sleepDur *= 2
		}
	}
	return fmt.Errorf("server did not read the pulse control within %s", maxWait)
}

// loopbackControlDrained inspects /proc/net/tcp and /proc/net/tcp6 for the
// loopback connection clientPort <-> serverPort. It returns (true, true) once
// the client socket's tx_queue is 0 and the server socket has either closed or
// drained its rx_queue to 0 (meaning the server's read() copied the control
// line into userspace). It returns (false, false) when /proc/net/tcp is not
// available on the host.
func loopbackControlDrained(clientPort, serverPort int) (drained, supported bool) {
	var sawTable, sawClient, sawServer bool
	var clientTx, serverRx int64
	serverEstablished := false

	for _, table := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join("/proc/net", table)) // #nosec G304 -- fixed procfs paths
		if err != nil {
			continue
		}
		sawTable = true
		sc := bufio.NewScanner(f)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			if lineNo == 1 {
				continue
			}
			fields := strings.Fields(sc.Text())
			if len(fields) < 5 {
				continue
			}
			lip, lport, lok := parseProcAddr(fields[1])
			rip, rport, rok := parseProcAddr(fields[2])
			if !lok || !rok || !isLoopbackProcIP(lip) || !isLoopbackProcIP(rip) {
				continue
			}
			tx, rx, qok := parseProcQueues(fields[4])
			if !qok {
				continue
			}
			if lport == clientPort && rport == serverPort {
				sawClient = true
				clientTx = tx
			} else if lport == serverPort && rport == clientPort {
				sawServer = true
				serverEstablished = fields[3] == "01"
				serverRx = rx
			}
		}
		_ = f.Close()
	}
	if !sawTable {
		return false, false
	}
	if !sawClient {
		// Connection already torn down.
		return true, true
	}
	if clientTx > 0 {
		return false, true
	}
	if !sawServer || !serverEstablished {
		return true, true
	}
	return serverRx == 0, true
}

func parseProcAddr(s string) (hexIP string, port int, ok bool) {
	ipPart, portPart, found := strings.Cut(s, ":")
	if !found {
		return "", 0, false
	}
	p, err := strconv.ParseInt(portPart, 16, 32)
	if err != nil {
		return "", 0, false
	}
	return ipPart, int(p), true
}

func isLoopbackProcIP(hexIP string) bool {
	switch strings.ToUpper(hexIP) {
	case "0100007F", // 127.0.0.1 (little-endian IPv4)
		"7F000001",                         // 127.0.0.1 (big-endian IPv4)
		"0000000000000000FFFF00000100007F", // ::ffff:127.0.0.1 (little-endian words)
		"00000000000000000000FFFF7F000001", // ::ffff:127.0.0.1 (big-endian)
		"00000000000000000000000001000000", // ::1 (little-endian words)
		"00000000000000000000000000000001": // ::1 (big-endian)
		return true
	}
	// Any 127.0.0.0/8 little-endian ends in "7F".
	return len(hexIP) == 8 && strings.HasSuffix(strings.ToUpper(hexIP), "7F")
}

func parseProcQueues(s string) (tx, rx int64, ok bool) {
	txHex, rxHex, found := strings.Cut(s, ":")
	if !found {
		return 0, 0, false
	}
	var err error
	tx, err = strconv.ParseInt(txHex, 16, 64)
	if err != nil {
		return 0, 0, false
	}
	rx, err = strconv.ParseInt(rxHex, 16, 64)
	if err != nil {
		return 0, 0, false
	}
	return tx, rx, true
}

// SetFirstByteWait separates response latency after Send from trailing silence.
// Reads without a preceding Send (passive peers and drains) keep plain quiescence. A zero
// value preserves the legacy one-window reader for explicit timing controls.
func (c *TCPConn) SetFirstByteWait(d time.Duration) { c.firstByteWait = d }

// FirstByteWait returns the configured first-response wait duration.
func (c *TCPConn) FirstByteWait() time.Duration { return c.firstByteWait }

// ObservedClose reports whether the server closed this transport.
func (c *TCPConn) ObservedClose() bool { return c.closed }

func (c *TCPConn) Send(line string) error {
	if err := c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	_, err := io.WriteString(c.conn, line+"\r\n")
	c.awaitingResponse = err == nil
	return err
}

// ReadUntilQuiescent returns after the server has emitted no bytes for d. Telnet
// negotiation is transport framing, so it is consumed here and never reaches
// the transcript normalizer.
func (c *TCPConn) ReadUntilQuiescent(d time.Duration) (string, error) {
	firstWait := d
	if c.awaitingResponse {
		firstWait = max(d, c.firstByteWait)
	}
	c.awaitingResponse = false
	return c.readLoop(d, firstWait, "", 0)
}

// ReadUntilPrompt waits up to maxWait for suffix to appear at least minCount
// times at the end of output (after stripping ANSI escapes), then switches to
// the trailing quiescence window d so any immediately trailing bytes are still
// captured verbatim.
func (c *TCPConn) ReadUntilPrompt(d, maxWait time.Duration, suffix string, minCount int) (string, error) {
	wait := max(d, maxWait)
	if c.awaitingResponse {
		wait = max(wait, c.firstByteWait)
	}
	c.awaitingResponse = false
	return c.readLoop(d, wait, suffix, minCount)
}

func (c *TCPConn) readLoop(quiescence, maxWait time.Duration, suffix string, minCount int) (string, error) {
	var out []byte
	defer func() {
		if len(out) > 0 {
			clean := ansiEscape.ReplaceAllString(string(out), "")
			c.atCommandPrompt = !c.closed && strings.HasSuffix(clean, "> ")
			c.atAccountMenu = !c.closed && strings.HasSuffix(clean, accountMenuPrompt)
		}
	}()
	waitDeadline := time.Now().Add(maxWait)
	for {
		deadline := waitDeadline
		if len(out) > 0 && promptSatisfied(string(out), suffix, minCount) {
			deadline = time.Now().Add(quiescence)
		}
		if err := c.conn.SetReadDeadline(deadline); err != nil {
			return string(out), err
		}
		b, err := c.reader.ReadByte()
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				return string(out), nil
			}
			if errors.Is(err, io.EOF) {
				// The server closed this transport. Remember it so an opted-in
				// scenario can compare the disconnect itself (CloseMarker).
				c.closed = true
				c.atCommandPrompt = false
				c.atAccountMenu = false
				if len(out) > 0 {
					return string(out), nil
				}
			}
			return string(out), err
		}
		if b == 255 { // IAC
			escaped, err := consumeIAC(c.reader)
			if err != nil {
				return string(out), err
			}
			if escaped {
				out = append(out, 255)
			}
			continue
		}
		out = append(out, b)
	}
}

func (c *TCPConn) Close() error {
	return c.conn.Close()
}

func consumeIAC(r *bufio.Reader) (escaped bool, err error) {
	cmd, err := r.ReadByte()
	if err != nil {
		return false, err
	}
	switch cmd {
	case 255: // IAC IAC - literal 0xFF byte
		return true, nil
	case 251, 252, 253, 254: // WILL, WONT, DO, DONT
		_, err = r.ReadByte()
		return false, err
	case 250: // SB ... IAC SE
		for {
			b, readErr := r.ReadByte()
			if readErr != nil {
				return false, readErr
			}
			if b != 255 {
				continue
			}
			next, readErr := r.ReadByte()
			if readErr != nil {
				return false, readErr
			}
			if next == 240 {
				return false, nil
			}
		}
	default:
		return false, nil
	}
}
