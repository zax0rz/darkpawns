package oraclediff

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// startFakePulseServer simulates a DP_CLOCK engine over loopback TCP handling
// an initial "look" (establishing a playing "> " prompt) followed by
// "~dpclock pulse N" and the empty-line "<ENTER>" barrier. pulseDelay controls
// how long pumping N pulses takes before pulseText, asyncPrompt, and the
// pulse-boundary marker are written; if deferUntilBarrier is true, pulseText is
// held back until "<ENTER>" is read.
func startFakePulseServer(t *testing.T, pulseDelay time.Duration, pulseText string, emitAsyncPrompt bool, deferUntilBarrier bool) *TCPConn {
	return startFakePulseServerWithState(t, pulseDelay, pulseText, emitAsyncPrompt, deferUntilBarrier, "DP_CLOCK_STATE=NOT_CON_MENU")
}

func startFakePulseServerWithState(t *testing.T, pulseDelay time.Duration, pulseText string, emitAsyncPrompt bool, deferUntilBarrier bool, state string) *TCPConn {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		server, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = server.Close() }()
		r := bufio.NewReader(server)

		// Initial command ("look") puts the connection at a playing prompt.
		if _, readErr := r.ReadString('\n'); readErr != nil {
			return
		}
		_, _ = server.Write([]byte("Training Room\r\n[ Exits: north ]\r\n\r\n22H 100M 85V > "))

		// Step 1: "~dpclock pulse N"
		if _, readErr := r.ReadString('\n'); readErr != nil {
			return
		}
		if pulseDelay > 0 {
			time.Sleep(pulseDelay)
		}
		if !deferUntilBarrier && (pulseText != "" || emitAsyncPrompt) {
			out := "\r\n" + pulseText
			if emitAsyncPrompt {
				out += "\r\n22H 100M 85V > "
			}
			_, _ = server.Write([]byte(out))
		}

		_, _ = server.Write([]byte("\r\n" + state + "\r\nDP_CLOCK_STATE_ACK\r\n"))

		// Step 2: "<ENTER>" ("") barrier
		if state != "DP_CLOCK_STATE=CON_MENU" {
			barrier, readErr := r.ReadString('\n')
			if readErr != nil || strings.TrimSpace(barrier) != "" {
				return
			}
		}
		if deferUntilBarrier && pulseText != "" {
			out := "\r\n" + pulseText
			if emitAsyncPrompt {
				out += "\r\n22H 100M 85V > "
			}
			_, _ = server.Write([]byte(out))
		}
		_, _ = server.Write([]byte("22H 100M 85V > "))
		// Keep connection open until client closes, matching a live engine.
		_, _ = io.Copy(io.Discard, r)
	}()

	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	conn := NewTCPConn(client)
	conn.SetFirstByteWait(100 * time.Millisecond)
	if err := conn.Send("look"); err != nil {
		t.Fatalf("Send(look): %v", err)
	}
	if _, err := conn.ReadUntilPrompt(25*time.Millisecond, time.Second, "> ", 1); err != nil {
		t.Fatalf("ReadUntilPrompt(look): %v", err)
	}
	return conn
}

func TestRunPulseWithBarrierSkipsBlankWhenStateSaysAccountMenu(t *testing.T) {
	conn := startFakePulseServerWithState(t, 10*time.Millisecond, "", false, false, "DP_CLOCK_STATE=CON_MENU")
	pulse, barrier, err := RunPulseWithBarrier(conn, 1, 25*time.Millisecond, false)
	if err != nil {
		t.Fatalf("RunPulseWithBarrier: %v", err)
	}
	if barrier != nil || pulse.PulseBarrier {
		t.Fatalf("account-menu state sent a blank barrier: barrier=%#v pulse=%#v", barrier, pulse)
	}
	if strings.Contains(pulse.Output, "DP_CLOCK_STATE") {
		t.Fatalf("internal state marker leaked into transcript: %q", pulse.Output)
	}
}

// TestRunPulseWithBarrierLatePulseOutputDoesNotSplit reproduces the pre-flight
// 630-pulse stop: on origin/main, pulses=100 raises firstByteWait to
// 100*12ms = 1200ms, so a Go server that emits NPC movement at 1350ms misses
// the first read and lands its bytes in the barrier block while C's bytes land
// in the pulse block.
func TestRunPulseWithBarrierLatePulseOutputDoesNotSplit(t *testing.T) {
	oracleConn := startFakePulseServer(t, 20*time.Millisecond, "The instructor leaves north.\r\n", true, false)
	goConn := startFakePulseServer(t, 1350*time.Millisecond, "The instructor leaves north.\r\n", true, false)

	// Wrap Go in ReloginConn (#3095) to ensure wrapper forwarding works too.
	wrappedGo := NewReloginConn(goConn, nil, nil, nil)

	type res struct {
		pulse   AudienceProbeBlock
		barrier *AudienceProbeBlock
		err     error
	}
	oracleCh := make(chan res, 1)
	goCh := make(chan res, 1)

	go func() {
		p, b, err := RunPulseWithBarrier(oracleConn, 100, 25*time.Millisecond, false)
		oracleCh <- res{p, b, err}
	}()
	go func() {
		p, b, err := RunPulseWithBarrier(wrappedGo, 100, 25*time.Millisecond, false)
		goCh <- res{p, b, err}
	}()

	oRes := <-oracleCh
	gRes := <-goCh
	if oRes.err != nil {
		t.Fatalf("oracle RunPulseWithBarrier: %v", oRes.err)
	}
	if gRes.err != nil {
		t.Fatalf("go RunPulseWithBarrier: %v", gRes.err)
	}

	scenario := Scenario{Name: "late-pulse-race"}
	cmp := CompareProbeBlock(scenario, oRes.pulse, gRes.pulse, true, nil)
	if cmp.Verdict != VerdictSame {
		t.Fatalf("late pulse output split caused false divergence:\n%s", cmp.Diff.Diff)
	}
	if oRes.barrier != nil || gRes.barrier != nil {
		var ob, gb AudienceProbeBlock
		if oRes.barrier != nil {
			ob = *oRes.barrier
		}
		if gRes.barrier != nil {
			gb = *gRes.barrier
		}
		bCmp := CompareProbeBlock(scenario, ob, gb, gRes.barrier != nil, nil)
		if bCmp.Verdict != VerdictSame {
			t.Fatalf("barrier block diverged:\n%s", bCmp.Diff.Diff)
		}
	}
}

func TestBatchAudienceProbePulseFollowedByEnterDoesNotSplit(t *testing.T) {
	oracleConn := startFakePulseServer(t, 20*time.Millisecond, "A cityguard leaves north.\r\n", true, false)
	goConn := startFakePulseServer(t, 1350*time.Millisecond, "A cityguard leaves north.\r\n", true, false)

	probe := []string{"~dpclock pulse 100", ""}
	type res struct {
		blocks []AudienceProbeBlock
		err    error
	}
	oCh := make(chan res, 1)
	gCh := make(chan res, 1)
	go func() {
		b, err := RunAudienceProbeWithOptions(oracleConn, nil, probe, 25*time.Millisecond, ProbeOptions{})
		oCh <- res{b, err}
	}()
	go func() {
		b, err := RunAudienceProbeWithOptions(goConn, nil, probe, 25*time.Millisecond, ProbeOptions{})
		gCh <- res{b, err}
	}()
	oRes, gRes := <-oCh, <-gCh
	if oRes.err != nil || gRes.err != nil {
		t.Fatalf("RunAudienceProbeWithOptions errors: oracle=%v go=%v", oRes.err, gRes.err)
	}
	if len(oRes.blocks) != 2 || len(gRes.blocks) != 2 {
		t.Fatalf("block counts: oracle=%d go=%d, want 2 each", len(oRes.blocks), len(gRes.blocks))
	}
	scenario := Scenario{Name: "batch-late-pulse-race"}
	for i := range oRes.blocks {
		cmp := CompareProbeBlock(scenario, oRes.blocks[i], gRes.blocks[i], true, nil)
		if cmp.Verdict != VerdictSame {
			t.Fatalf("step %d (%q) diverged:\n%s", i+1, oRes.blocks[i].Command, cmp.Diff.Diff)
		}
	}
}

func TestRunPulseWithBarrierQuiet630WaitDoesNotPayFirstByteTimeout(t *testing.T) {
	conn := startFakePulseServer(t, 10*time.Millisecond, "", false, false)
	start := time.Now()
	_, _, err := RunPulseWithBarrier(conn, 630, 25*time.Millisecond, false)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("RunPulseWithBarrier: %v", err)
	}
	if elapsed >= time.Second {
		t.Fatalf("quiet 630-pulse wait took %v (paid old 7.56s first-byte timeout); want < 1s", elapsed)
	}
}

func TestPulseDrainTimeoutAllowsSlowLongPulseBatches(t *testing.T) {
	if got := PulseDrainTimeout(630); got < 20*time.Minute {
		t.Fatalf("630-pulse completion bound = %v, want at least 20m", got)
	}
	if got := PulseDrainTimeout(1_000); got != 30*time.Minute {
		t.Fatalf("large pulse completion bound = %v, want 30m cap", got)
	}
}

// TestRunPulseWithBarrierCatchesDeferredGoFlushAndMissingAsyncPrompt verifies
// that merging pulse + "<ENTER>" into a single read does NOT hide a real
// divergence where Go either holds pulse output until "<ENTER>" is read or
// drops DP-1307's async prompt at the end of PumpPulsesFrom.
func TestRunPulseWithBarrierCatchesDeferredGoFlushAndMissingAsyncPrompt(t *testing.T) {
	t.Run("deferred_until_barrier", func(t *testing.T) {
		oracleConn := startFakePulseServer(t, 10*time.Millisecond, "The instructor leaves north.\r\n", true, false)
		// Buggy Go holds pulse output until "<ENTER>" arrives, emitting only 1 prompt.
		goConn := startFakePulseServer(t, 10*time.Millisecond, "The instructor leaves north.\r\n", false, true)

		oPulse, _, err := RunPulseWithBarrier(oracleConn, 100, 25*time.Millisecond, false)
		if err != nil {
			t.Fatalf("oracle: %v", err)
		}
		gPulse, _, err := RunPulseWithBarrier(goConn, 100, 25*time.Millisecond, false)
		if err != nil {
			t.Fatalf("go: %v", err)
		}
		cmp := CompareProbeBlock(Scenario{Name: "deferred-flush"}, oPulse, gPulse, true, nil)
		if cmp.Verdict != VerdictDiverged || !strings.Contains(cmp.Diff.Diff, DeferredPulseFlushMarker) {
			t.Fatalf("expected deferred Go pulse flush to diverge with %s; got verdict=%q diff:\n%s",
				DeferredPulseFlushMarker, cmp.Verdict, cmp.Diff.Diff)
		}
	})

	t.Run("missing_dp1307_async_prompt", func(t *testing.T) {
		oracleConn := startFakePulseServer(t, 10*time.Millisecond, "The instructor leaves north.\r\n", true, false)
		// Buggy Go flushes pulse text during PumpPulsesFrom without an async prompt.
		goConn := startFakePulseServer(t, 10*time.Millisecond, "The instructor leaves north.\r\n", false, false)

		oPulse, _, err := RunPulseWithBarrier(oracleConn, 100, 25*time.Millisecond, false)
		if err != nil {
			t.Fatalf("oracle: %v", err)
		}
		gPulse, _, err := RunPulseWithBarrier(goConn, 100, 25*time.Millisecond, false)
		if err != nil {
			t.Fatalf("go: %v", err)
		}
		cmp := CompareProbeBlock(Scenario{Name: "missing-async-prompt"}, oPulse, gPulse, true, nil)
		if cmp.Verdict != VerdictDiverged || !strings.Contains(cmp.Diff.Diff, DeferredPulseFlushMarker) {
			t.Fatalf("expected missing DP-1307 async prompt to diverge with %s; got verdict=%q diff:\n%s",
				DeferredPulseFlushMarker, cmp.Verdict, cmp.Diff.Diff)
		}
	})
}

func TestDeferredPulseFlushIgnoresNegativeVitalsPromptButKeepsProseGuard(t *testing.T) {
	tests := []struct {
		name        string
		output      string
		wantVerdict BlockVerdict
		wantMarker  bool
	}{
		{
			name:        "negative vitals prompt alone",
			output:      "-2H 100M 85V > ",
			wantVerdict: VerdictSame,
		},
		{
			name:        "pulse prose before negative vitals prompt",
			output:      "A new recruit barely hits you.\r\n-2H 100M 85V > ",
			wantVerdict: VerdictDiverged,
			wantMarker:  true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			block := AudienceProbeBlock{
				Command:                   "~dpclock pulse 20",
				Output:                    tc.output,
				PulseBarrier:              true,
				StartedAtCommandPrompt:    true,
				PreBarrierPromptConfirmed: false,
			}
			cmp := CompareProbeBlock(Scenario{Name: "deferred-pulse-negative-vitals"}, block, block, true, nil)
			if cmp.Verdict != tc.wantVerdict {
				t.Fatalf("verdict = %q, want %q; diff:\n%s", cmp.Verdict, tc.wantVerdict, cmp.Diff.Diff)
			}
			gotMarker := strings.Contains(cmp.Diff.Diff, DeferredPulseFlushMarker)
			if gotMarker != tc.wantMarker {
				t.Fatalf("deferred flush marker present = %v, want %v; diff:\n%s", gotMarker, tc.wantMarker, cmp.Diff.Diff)
			}
		})
	}
}

// TestRunPulseWithBarrierKeepsBlankAfterPlayingPrompt verifies that a playing
// prompt does not suppress the synchronization barrier.
func TestRunPulseWithBarrierKeepsBlankAfterPlayingPrompt(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	firstReadCh := make(chan string, 1)
	barrierReadCh := make(chan bool, 1)
	go func() {
		server, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = server.Close() }()

		// Drain initial "look\r\n"
		initBuf := make([]byte, 64)
		_, _ = server.Read(initBuf)
		_, _ = server.Write([]byte("Room\r\n\r\n20H 100M 85V > "))

		// Simulate a delayed engine read. The marker must arrive with the
		// completed pulse control, without a second state-query input line.
		time.Sleep(180 * time.Millisecond)
		buf := make([]byte, 256)
		n, readErr := server.Read(buf)
		if readErr != nil {
			return
		}
		firstReadCh <- string(buf[:n])
		_, _ = server.Write([]byte("\r\n20H 100M 85V > \r\nDP_CLOCK_STATE=NOT_CON_MENU\r\nDP_CLOCK_STATE_ACK\r\n"))
		barrier, readErr := bufio.NewReader(server).ReadString('\n')
		barrierReadCh <- readErr == nil && strings.TrimSpace(barrier) == ""
		if readErr == nil && strings.TrimSpace(barrier) == "" {
			_, _ = server.Write([]byte("20H 100M 85V > "))
		}
	}()

	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	conn := NewTCPConn(client)
	if err := conn.Send("look"); err != nil {
		t.Fatalf("Send(look): %v", err)
	}
	if _, err := conn.ReadUntilPrompt(25*time.Millisecond, time.Second, "> ", 1); err != nil {
		t.Fatalf("ReadUntilPrompt(look): %v", err)
	}

	if _, _, err := RunPulseWithBarrier(conn, 40, 25*time.Millisecond, false); err != nil {
		t.Fatalf("RunPulseWithBarrier: %v", err)
	}

	gotFirst := <-firstReadCh
	if gotFirst != "~dpclock pulse 40\r\n" {
		t.Fatalf("first server read = %q, want pulse control only", gotFirst)
	}
	if !<-barrierReadCh {
		t.Fatal("did not send the blank barrier after a playing prompt")
	}
}

// TestRunPulseWithBarrierDeathMenuPromptCompletesImmediately verifies that a
// pulse that reaches CON_MENU does not receive an extra blank that the port
// could process as a menu choice before C drains its queued input.
func TestRunPulseWithBarrierDeathMenuPromptCompletesImmediately(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	barrierReadCh := make(chan bool, 1)

	go func() {
		server, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = server.Close() }()
		r := bufio.NewReader(server)
		_, _ = r.ReadString('\n')          // "~dpclock pulse 20"
		time.Sleep(400 * time.Millisecond) // longer than the removed 250 ms preflight
		_, _ = server.Write([]byte("\r\nYou are dead!  Sorry...\r\n\r\nWelcome to Dark Pawns!\r\n   Make your choice: \r\nDP_CLOCK_STATE=CON_MENU\r\nDP_CLOCK_STATE_ACK\r\n"))
		_ = server.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		_, readErr := r.ReadString('\n')
		barrierReadCh <- readErr == nil
	}()

	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	conn := NewTCPConn(client)
	conn.SetFirstByteWait(time.Second)
	start := time.Now()
	blk, _, err := RunPulseWithBarrier(conn, 20, 25*time.Millisecond, false)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("RunPulseWithBarrier: %v", err)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("CON_MENU state ack stalled for %v; want < 2s", elapsed)
	}
	if !strings.Contains(blk.Output, "You are dead!") || !strings.Contains(blk.Output, "Make your choice: ") {
		t.Fatalf("unexpected death+menu output: %q", blk.Output)
	}
	if <-barrierReadCh {
		t.Fatal("synthetic blank reached the account menu after the pulse-boundary state ack")
	}
}

// TestStandalonePulseAndPumpPulsesStripBoundaryMarker verifies that standalone
// "~dpclock pulse N" probe steps and PumpPulses consume and strip the
// out-of-band boundary marker without leaking it into compared output or
// clearing TCPConn's prompt tracking.
func TestStandalonePulseAndPumpPulsesStripBoundaryMarker(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		server, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = server.Close() }()
		r := bufio.NewReader(server)
		_, _ = r.ReadString('\n') // PumpPulses "~dpclock pulse 1"
		_, _ = server.Write([]byte("\r\nDP_CLOCK_STATE=NOT_CON_MENU\r\nDP_CLOCK_STATE_ACK\r\n"))
		_, _ = r.ReadString('\n') // standalone "~dpclock pulse 25"
		_, _ = server.Write([]byte("\r\nThe detect magic wears off.\r\n\r\n500H 100M 82V > \r\nDP_CLOCK_STATE=NOT_CON_MENU\r\nDP_CLOCK_STATE_ACK\r\n"))
		_, _ = r.ReadString('\n') // keep open until client closes
	}()

	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	conn := NewTCPConn(client)
	conn.SetFirstByteWait(time.Second)

	settleOut, err := PumpPulses(conn, 1, 25*time.Millisecond)
	if err != nil {
		t.Fatalf("PumpPulses: %v", err)
	}
	if settleOut != "" {
		t.Fatalf("PumpPulses leaked marker bytes: %q", settleOut)
	}

	blocks, err := RunAudienceProbe(conn, nil, []string{"~dpclock pulse 25"}, 25*time.Millisecond)
	if err != nil {
		t.Fatalf("RunAudienceProbe: %v", err)
	}
	if len(blocks) != 1 {
		t.Fatalf("got %d blocks, want 1", len(blocks))
	}
	want := "\r\nThe detect magic wears off.\r\n\r\n500H 100M 82V > "
	if blocks[0].Output != want {
		t.Fatalf("standalone pulse output = %q, want %q", blocks[0].Output, want)
	}
	if !connAtCommandPrompt(conn) {
		t.Fatal("TCPConn lost atCommandPrompt after stripping trailing pulse marker")
	}
}

// TestRunPulseWithBarrierRecognizesPromptBeforeTrailingInfobar verifies that
// when InfoBarUpdate emits a VT100 DEC save/restore cursor block immediately
// after the barrier's "> " prompt (e.g. infobar-pulse-empty-player-depth),
// RunPulseWithBarrier recognizes the prompt immediately instead of stalling
// until PulseDrainTimeout.
func TestRunPulseWithBarrierRecognizesPromptBeforeTrailingInfobar(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		server, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = server.Close() }()
		r := bufio.NewReader(server)
		_, _ = r.ReadString('\n') // "~dpclock pulse 630"
		_, _ = server.Write([]byte("\r\nDP_CLOCK_STATE=NOT_CON_MENU\r\nDP_CLOCK_STATE_ACK\r\n"))
		_, _ = r.ReadString('\n') // "" barrier
		_, _ = server.Write([]byte("500H 100M 82V > \r\n\r\n\x1b7\x1b[24;1HHP:500/500 MN:100/100 MV:82/82\x1b8\r\n"))
		_, _ = r.ReadString('\n') // keep open until client closes
	}()

	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	conn := NewTCPConn(client)
	conn.SetFirstByteWait(time.Second)

	start := time.Now()
	blk, _, err := RunPulseWithBarrier(conn, 630, 25*time.Millisecond, false)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("RunPulseWithBarrier: %v", err)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("barrier with trailing infobar stalled for %v; want < 2s", elapsed)
	}
	if !strings.Contains(blk.Output, "\x1b7") || !strings.Contains(blk.Output, "\x1b8") {
		t.Fatalf("barrier output dropped infobar bytes: %q", blk.Output)
	}
	if !connAtCommandPrompt(conn) {
		t.Fatal("TCPConn lost atCommandPrompt after trailing infobar repaint")
	}
}
