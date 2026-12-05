package telnet

import (
	"io"
	"net"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/session"
)

// Use the real telnet writeLoop on a pipe, with the writer ready before output.

func TestHeartbeatOutputTelnetOrderlyBoundary(t *testing.T) {
	world, err := game.NewWorld(&parser.World{Rooms: []parser.Room{{VNum: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	defer world.StopAITicker()
	m := session.NewManager(world, nil)
	defer m.Stop()
	s := m.NewSession()
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	s.SetCloseFunc(func() { _ = server.Close() })
	tc := &telnetConn{Conn: server, sess: s, wmu: make(chan struct{}, 1), manager: m}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		writeLoop(tc, s)
	}()
	transcript := make(chan []byte, 1)
	go func() { out, _ := io.ReadAll(client); transcript <- out }()
	m.BeginHeartbeatOutput()
	s.Send("Goodbye.\r\n")
	s.CloseSend()
	s.Close()
	m.EndHeartbeatOutput()
	<-done
	if got := string(<-transcript); got != "Goodbye.\r\n" {
		t.Fatalf("telnet lost goodbye: %q", got)
	}
}

// TestHeartbeatOutputTelnetDrainDeadlineNotArmedEarly reproduces the s00099
// menu-timeout failure over a real telnet writeLoop + net.Pipe: when a session
// queues CloseAfterSend during an active heartbeat turn that stays open longer
// than the drain write deadline, the deadline must only be armed after
// EndHeartbeatOutput delivers the staged goodbye and closes s.send.
func TestHeartbeatOutputTelnetDrainDeadlineNotArmedEarly(t *testing.T) {
	world, err := game.NewWorld(&parser.World{Rooms: []parser.Room{{VNum: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	defer world.StopAITicker()
	m := session.NewManager(world, nil)
	defer m.Stop()
	s := m.NewSession()
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	s.SetCloseFunc(func() { _ = server.Close() })
	tc := &telnetConn{Conn: server, sess: s, wmu: make(chan struct{}, 1), manager: m}
	done := make(chan struct{})
	go func() {
		defer close(done)
		writeLoop(tc, s)
	}()
	// Mirror handleConnection's SetDrainBeforeCloseFunc with a short 25ms write
	// deadline so a 60ms heartbeat burst would expire it if armed early.
	s.SetDrainBeforeCloseFunc(func() {
		_ = server.SetWriteDeadline(time.Now().Add(25 * time.Millisecond))
		<-done
	})
	transcript := make(chan []byte, 1)
	go func() { out, _ := io.ReadAll(client); transcript <- out }()

	m.BeginHeartbeatOutput()
	s.Send("\r\nTimed out... goodbye.\r\n")
	s.CloseAfterSend()
	// Simulate remaining pulses in PumpPulses taking longer than the drain deadline.
	time.Sleep(60 * time.Millisecond)
	m.EndHeartbeatOutput()

	<-done
	if got := string(<-transcript); got != "\r\nTimed out... goodbye.\r\n" {
		t.Fatalf("telnet dropped goodbye across long heartbeat: got %q, want %q", got, "\r\nTimed out... goodbye.\r\n")
	}
}
