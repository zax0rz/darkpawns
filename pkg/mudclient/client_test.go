package mudclient

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// startFakeMUD starts an in-process TCP telnet+GMCP+EOR server for testing.
func startFakeMUD(t *testing.T) (host string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFakeConn(conn)
		}
	}()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", tcpAddr.Port
}

func serveFakeConn(conn net.Conn) {
	defer conn.Close()
	// Advertise GMCP and EOR.
	_, _ = conn.Write([]byte{iac, will, optGMCP, iac, will, optEOR})
	_, _ = conn.Write([]byte("By what name do you wish to be known? "))

	reader := bufio.NewReader(conn)
	readLine := func() (string, error) {
		line, err := reader.ReadString('\n')
		if err != nil {
			return "", err
		}
		// Strip any leading telnet negotiation bytes from the line.
		var clean strings.Builder
		for i := 0; i < len(line); i++ {
			b := line[i]
			if b == iac && i+1 < len(line) {
				cmd := line[i+1]
				if cmd == sb {
					for i < len(line)-1 && (line[i] != iac || line[i+1] != se) {
						i++
					}
					i++
					continue
				}
				i += 2
				continue
			}
			if b != '\r' && b != '\n' {
				clean.WriteByte(b)
			}
		}
		return strings.TrimSpace(clean.String()), nil
	}

	// Name -> Password -> Menu -> Game
	if _, err := readLine(); err != nil {
		return
	}
	_, _ = conn.Write([]byte("Password: "))
	pw, err := readLine()
	if err != nil {
		return
	}
	if pw == "wrong" {
		_, _ = conn.Write([]byte("Wrong password.\r\n"))
		return
	}
	_, _ = conn.Write([]byte("PRESS RETURN: "))
	if _, err := readLine(); err != nil {
		return
	}
	_, _ = conn.Write([]byte("1) Enter the game.\r\nMake your choice: "))
	if _, err := readLine(); err != nil {
		return
	}

	// Initial room 3001 (well-lit with 2 mobs) + vitals + prompt EOR.
	_, _ = conn.Write(encodeGMCP("Char.Vitals", `{"hp":21,"maxhp":21,"mp":10,"maxmp":10,"mv":50,"maxmv":50}`))
	_, _ = conn.Write(encodeGMCP("Room.Info", `{"num":3001,"name":"Temple Square","area":"Kir Drax'in","environment":"City","exits":{"n":3002}}`))
	_, _ = conn.Write(encodeGMCP("Room.Entities", `{"num":3001,"players":[],"mobs":[{"name":"a cityguard","target":"cityguard","fighting":false}],"items":[]}`))
	_, _ = conn.Write([]byte("Temple Square\r\n<21hp 10m 50mv> "))
	_, _ = conn.Write([]byte{iac, eor})

	for {
		cmd, err := readLine()
		if err != nil {
			return
		}
		switch cmd {
		case "help fi":
			_, _ = conn.Write([]byte("Visible fill instructions.\r\n"))
			_, _ = conn.Write(encodeGMCP("Help.Topic", `{"topic":"FILL","text":"Visible fill instructions.\r\n","more":false}`))
			_, _ = conn.Write([]byte{iac, eor})
		case "n":
			// Move into darkness: server emits C's real darkness text and suppresses Room.Info/Entities (R4).
			_, _ = conn.Write([]byte("Darkness\r\n\r\nIt is too dark here to see much of anything...\r\n<21hp 10m 49mv> "))
			_, _ = conn.Write(encodeGMCP("Char.Vitals", `{"hp":21,"maxhp":21,"mp":10,"maxmp":10,"mv":49,"maxmv":50}`))
			_, _ = conn.Write([]byte{iac, eor})
		case "s":
			_, _ = conn.Write(encodeGMCP("Room.Info", `{"num":3001,"name":"Temple Square","area":"Kir Drax'in","environment":"City","exits":{"n":3002}}`))
			_, _ = conn.Write(encodeGMCP("Room.Entities", `{"num":3001,"players":[],"mobs":[{"name":"a cityguard","target":"cityguard","fighting":false}],"items":[]}`))
			_, _ = conn.Write([]byte("Temple Square\r\n<21hp 10m 48mv> "))
			_, _ = conn.Write([]byte{iac, eor})
		case "tell bob secret":
			_, _ = conn.Write(encodeGMCP("Comm.Channel.Text", `{"channel":"tell","talker":"Bob","text":"Bob tells you, 'meet at dawn'"}`))
			_, _ = conn.Write([]byte("You tell Bob, 'secret'\r\nBob tells you, 'meet at dawn'\r\n<21hp 10m 48mv> "))
			_, _ = conn.Write([]byte{iac, eor})
		case "quit":
			_, _ = conn.Write([]byte("Goodbye!\r\n"))
			return
		default:
			_, _ = conn.Write([]byte("You did: " + cmd + "\r\n<21hp 10m 48mv> "))
			_, _ = conn.Write([]byte{iac, eor})
		}
	}
}

func TestClientDarknessInvalidatesStaleRoomAndRecordsPrivacy(t *testing.T) {
	host, port := startFakeMUD(t)
	recDir := t.TempDir()

	mgr := NewManager(ManagerConfig{
		Profiles: map[string]Profile{
			"stink": {Host: host, Port: port, Username: "Stink", Password: "pw"},
			"stank": {Host: host, Port: port, Username: "Stank", Password: "pw"},
		},
		RecordDir:           recDir,
		IncludePrivateComms: false,
		Mode:                ModeNative,
	})
	defer mgr.CloseAll()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Multiplay: connect two named sessions.
	stink, err := mgr.Connect(ctx, ConnectRequest{Profile: "stink"})
	if err != nil {
		t.Fatalf("connect stink: %v", err)
	}
	if _, err := mgr.Connect(ctx, ConnectRequest{Profile: "stank"}); err != nil {
		t.Fatalf("connect stank: %v", err)
	}
	if ids := mgr.SessionIDs(); len(ids) != 2 || ids[0] != "stank" || ids[1] != "stink" {
		t.Fatalf("SessionIDs = %v, want [stank stink]", ids)
	}

	// Initial state in lit room 3001 has Known+Fresh room and 1 mob.
	obs := stink.Observe(0)
	if !obs.State.GMCP || !obs.State.EOR {
		t.Fatalf("expected GMCP and EOR enabled, got gmcp=%v eor=%v", obs.State.GMCP, obs.State.EOR)
	}
	if !obs.State.Room.Known || !obs.State.Room.Fresh || obs.State.Room.Value.Num != 3001 {
		t.Fatalf("initial room = %+v, want known+fresh 3001", obs.State.Room)
	}
	if !obs.State.Entities.Known || len(obs.State.Entities.Value.Mobs) != 1 {
		t.Fatalf("initial entities = %+v, want 1 mob", obs.State.Entities)
	}

	// Astra #3 proof: moving into darkness must invalidate Room and Entities
	// so the previous room's cityguard is NEVER presented as current.
	darkRes, err := stink.SendCommand(ctx, "n", obs.Seq, 2*time.Second)
	if err != nil {
		t.Fatalf("send n: %v", err)
	}
	if !darkRes.PromptReceived {
		t.Fatal("expected EOR prompt after n")
	}
	if darkRes.State.Room.Known || darkRes.State.Room.Fresh {
		t.Fatalf("room must be unknown/stale in darkness, got %+v", darkRes.State.Room)
	}
	if darkRes.State.Entities.Known || darkRes.State.Entities.Fresh || len(darkRes.State.Entities.Value.Mobs) != 0 {
		t.Fatalf("entities must be invalidated in darkness, got %+v", darkRes.State.Entities)
	}

	// Moving back south restores known+fresh room and entities.
	litRes, err := stink.SendCommand(ctx, "s", darkRes.Seq, 2*time.Second)
	if err != nil {
		t.Fatalf("send s: %v", err)
	}
	if !litRes.State.Room.Known || !litRes.State.Room.Fresh || litRes.State.Room.Value.Num != 3001 {
		t.Fatalf("returned room = %+v, want known+fresh 3001", litRes.State.Room)
	}

	// Private tell command + incoming tell channel must be redacted in trajectory.
	if _, err := stink.SendCommand(ctx, "tell bob secret", litRes.Seq, 2*time.Second); err != nil {
		t.Fatalf("send tell: %v", err)
	}
	if err := mgr.Disconnect(ctx, "stink", true); err != nil {
		t.Fatalf("disconnect stink: %v", err)
	}

	rawRec, err := os.ReadFile(filepath.Join(recDir, "stink.jsonl"))
	if err != nil {
		t.Fatalf("read trajectory: %v", err)
	}
	body := string(rawRec)
	if strings.Contains(body, "meet at dawn") || strings.Contains(body, "tell bob secret") {
		t.Fatalf("private comm leaked into trajectory:\n%s", body)
	}
	if !strings.Contains(body, `[redacted-private-comm]`) {
		t.Fatalf("expected redacted private comm marker in trajectory:\n%s", body)
	}
	// Verify every line is valid JSON.
	for line := range strings.SplitSeq(strings.TrimSpace(body), "\n") {
		var rec TrajectoryRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("invalid JSONL row %q: %v", line, err)
		}
	}
}

func TestEventBufferSinceAndEviction(t *testing.T) {
	b := NewEventBuffer(8)
	for range 12 {
		b.Append(Event{Kind: EventText, Text: "x"})
	}
	if b.LatestSeq() != 12 {
		t.Fatalf("LatestSeq = %d, want 12", b.LatestSeq())
	}
	evs, latest := b.Since(10)
	if latest != 12 || len(evs) != 2 || evs[0].Seq != 11 || evs[1].Seq != 12 {
		t.Fatalf("Since(10) = %+v (latest=%d)", evs, latest)
	}
}

func TestDarknessAndBlindnessExactGameStrings(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
	}{
		{"infinite darkness", []string{"Darkness\r\n\r\nYou see nothing but infinite darkness...\r\n"}},
		{"too dark", []string{"Darkness\r\n\r\nIt is too dark here to see much of anything...\r\n"}},
		{"split across reads", []string{"Darkness\r\n\r\nIt is too dark here ", "to see much of anything...\r\n"}},
		{"blind", []string{"You can't see a damned thing, you're blind!\r\n"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := Client{buf: NewEventBuffer(32)}
			c.handleGMCP("Room.Info", `{"num":1,"name":"Square"}`)
			c.handleGMCP("Room.Entities", `{"num":1,"mobs":[{"name":"a cityguard"}]}`)
			c.markRoomStale()
			for _, chunk := range tc.chunks {
				c.handleText(chunk)
			}
			st := c.State()
			if st.Room.Known || st.Entities.Known || len(st.Entities.Value.Mobs) > 0 {
				t.Fatalf("cached room survived %q: room=%+v entities=%+v", tc.name, st.Room, st.Entities)
			}
		})
	}
}

func TestRedactPrivateCommsAcrossSplitChunks(t *testing.T) {
	r := redactPrivateComms(TrajectoryRecord{
		Text: "ok\r\nJo tells you, 'testonly'\r\n<21hp>",
		Events: []Event{
			{Kind: EventText, Text: "ok\r\nJo tells you, '"},
			{Kind: EventText, Text: "testonly'\r\n<21hp>"},
		},
	})
	if strings.Contains(r.Text, "testonly") {
		t.Fatalf("private tell leaked in Text: %q", r.Text)
	}
	for _, e := range r.Events {
		if strings.Contains(e.Text, "testonly") || strings.Contains(e.Text, "Jo tells you") {
			t.Fatalf("partial private text retained in event: %+v", e)
		}
	}
}

func TestEarlierPromptDoesNotSatisfySilentCommand(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := Client{
		conn:     a,
		buf:      NewEventBuffer(32),
		promptCh: make(chan struct{}, 16),
		doneCh:   make(chan struct{}),
		state:    StateSnapshot{Connected: true},
	}
	c.handleText("previous")
	c.handlePrompt()
	go func() { _, _ = io.Copy(io.Discard, b) }()

	r, err := c.SendCommand(context.Background(), "score", 1, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if r.PromptReceived {
		t.Fatal("old prompt satisfied silent command")
	}
}

func TestProfileCredentialsBoundToEndpoint(t *testing.T) {
	mgr := NewManager(ManagerConfig{
		Profiles: map[string]Profile{
			"stink": {Host: "darkpawns.org", Port: 7778, TLS: true, Username: "Stink", Password: "secret"},
		},
	})
	tlsFalse := false
	for _, req := range []ConnectRequest{
		{Profile: "stink", Host: "evil.example"},
		{Profile: "stink", Port: 9999},
		{Profile: "stink", TLS: &tlsFalse},
	} {
		if _, err := mgr.Connect(context.Background(), req); err == nil {
			t.Fatalf("endpoint override on credentialed profile should fail: %+v", req)
		}
	}
}

func TestLoginRejectsWrongPassword(t *testing.T) {
	host, port := startFakeMUD(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := Dial(ctx, ConnectConfig{
		Host:     host,
		Port:     port,
		Username: "Stink",
		Password: "wrong",
	})
	if err == nil {
		t.Fatal("expected login error on wrong password")
	}
}

func TestConcurrentSendCommandSerialized(t *testing.T) {
	host, port := startFakeMUD(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx, ConnectConfig{Host: host, Port: port, Username: "Stink", Password: "pw"})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for _, cmd := range []string{"look", "score", "who", "time"} {
		wg.Add(1)
		go func(cmd string) {
			defer wg.Done()
			res, err := c.SendCommand(ctx, cmd, 0, 2*time.Second)
			if err != nil {
				errs <- err
				return
			}
			if !res.PromptReceived {
				errs <- io.ErrUnexpectedEOF
			}
		}(cmd)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent SendCommand failed: %v", err)
	}
}

func TestRedactPrivateCommsAcrossObservationBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cross-obs.jsonl")
	r, err := NewRecorder(path, false)
	if err != nil {
		t.Fatal(err)
	}
	c := Client{sessionID: "pippin", buf: NewEventBuffer(64), recorder: r}

	// Case 1: split after "tells you, '" across two Observe() windows.
	c.handleText("Jo tells you, '")
	a := c.Observe(0)
	c.handleText("marigoldtest'\r\n")
	b := c.Observe(a.Seq)

	// Case 2: split inside the marker ("Jo tells y" / "ou, 'lavendersecret'\r\n").
	c.handleText("Jo tells y")
	d := c.Observe(b.Seq)
	c.handleText("ou, 'lavendersecret'\r\n")
	e := c.Observe(d.Seq)

	// Case 3: non-private text split across observations must still be captured.
	c.handleText("The city square ")
	f := c.Observe(e.Seq)
	c.handleText("is bustling.\r\n")
	c.Observe(f.Seq)

	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, forbidden := range []string{"marigoldtest", "lavendersecret", "Jo tells you", "Jo tells y"} {
		if strings.Contains(content, forbidden) {
			t.Fatalf("private tell fragment %q leaked across observation boundaries: %s", forbidden, content)
		}
	}
	if !strings.Contains(content, "The city square is bustling.") {
		t.Fatalf("expected non-private split text to be preserved, got: %s", content)
	}
}

func TestRedactPrivateCommsOverlapThenIncremental(t *testing.T) {
	path := filepath.Join(t.TempDir(), "overlap-inc.jsonl")
	r, err := NewRecorder(path, false)
	if err != nil {
		t.Fatal(err)
	}
	c := Client{sessionID: "pippin", buf: NewEventBuffer(32), recorder: r}
	c.handleText("Public room text.\r\n")
	c.Observe(0)
	c.handleText("Jo tells you, '")
	a := c.Observe(0) // overlapping history + new partial line
	c.handleText("marigoldtest'\r\n")
	c.Observe(a.Seq)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "marigoldtest") {
		t.Fatalf("private tell leaked after switching from overlapping to incremental observe: %s", data)
	}
}

func TestRedactPrivateCommsRetrySameCursor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "retry.jsonl")
	r, err := NewRecorder(path, false)
	if err != nil {
		t.Fatal(err)
	}
	c := Client{sessionID: "pippin", buf: NewEventBuffer(32), recorder: r}
	c.handleText("Public room text.\r\n")
	c.Observe(0)
	c.handleText("Jo tells you, '")
	a := c.Observe(0)
	c.handleText("marigoldtest'\r\n")
	c.Observe(a.Seq)
	c.Observe(a.Seq) // retry same cursor
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "marigoldtest") {
		t.Fatalf("private tell leaked on retry with identical after_seq: %s", data)
	}
}

func TestRedactPrivateCommsReplayMatrix(t *testing.T) {
	const line = "Jo tells you, 'marigoldtest'\r\n"
	for _, mode := range []string{"incremental", "retry", "overlap", "history"} {
		t.Run(mode, func(t *testing.T) {
			for split := 1; split < len(line); split++ {
				all := []Event{
					{Kind: EventText, Seq: 1, Text: "Room.\r\n"},
					{Kind: EventText, Seq: 2, Text: line[:split]},
					{Kind: EventText, Seq: 3, Text: line[split:]},
					{Kind: EventText, Seq: 4, Text: "Public message.\r\n"},
					{Kind: EventPrompt, Seq: 5},
				}
				windows := [][]Event{all[:2], all[2:]}
				switch mode {
				case "retry":
					windows = append(windows, all[2:])
				case "overlap":
					windows = [][]Event{all[:2], all, all[2:]}
				case "history":
					windows = append(windows, all)
				}
				var st sessionLineState
				var output strings.Builder
				for _, events := range windows {
					raw, _ := collectTextAndPrompt(events)
					rec := redactPrivateCommsWithState(TrajectoryRecord{Events: events, Text: raw}, &st)
					if text, _ := collectTextAndPrompt(rec.Events); text != rec.Text {
						t.Fatalf("events/text disagree at split %d", split)
					}
					output.WriteString(rec.Text)
				}
				if strings.Contains(output.String(), "marigoldtest") {
					t.Fatalf("private tell leaked at mode=%s split=%d: %q", mode, split, output.String())
				}
				if !strings.Contains(output.String(), "Public message.") {
					t.Fatalf("lost public message at mode=%s split=%d: %q", mode, split, output.String())
				}
			}
		})
	}
}
