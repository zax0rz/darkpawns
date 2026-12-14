package mudclient

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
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
	if _, err := readLine(); err != nil {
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
		case "n":
			// Move into darkness: server intentionally suppresses Room.Info and Room.Entities (R4).
			_, _ = conn.Write([]byte("It is pitch black...\r\n<21hp 10m 49mv> "))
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
