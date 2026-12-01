package telnet

import (
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/session"
)

// FuzzHandleIncomingGMCP feeds arbitrary GMCP subnegotiation payloads, as a
// client can send them inside IAC SB GMCP ... IAC SE, to the handler that hands
// them to the session. A payload is unauthenticated, client-chosen bytes: it
// may be empty, carry no space, carry a NUL or non-UTF-8 bytes, and none of it
// may panic the connection goroutine or fail to return.
func FuzzHandleIncomingGMCP(f *testing.F) {
	world, err := game.NewWorld(&parser.World{})
	if err != nil {
		f.Fatalf("NewWorld: %v", err)
	}
	manager := session.NewManager(world, nil)
	f.Cleanup(manager.Stop)

	// A bare session has no player: the handler must work for a descriptor
	// still at the login screen, which is when clients send their handshake.
	tc := &telnetConn{sess: manager.NewSession()}

	for _, seed := range []string{
		"Core.Hello {\"client\":\"Mudlet\",\"version\":\"4.17\"}",
		"Core.Supports.Set [\"Char 1\", \"Comm 1\", \"Room 1\"]",
		"Core.Supports.Add [\"Char.Vitals 1\"]",
		"Core.Supports.Remove [\"Char\"]",
		"Core.Ping",
		"Core.Ping {}",
		"hello",                  // no space: the whole payload is the package
		" ",                      // a payload that is only the separator
		"Core.Hello {\"client\"", // truncated JSON
		"Core.Supports.Set null", // valid JSON, wrong shape
		"Core.Supports.Set [1, 2]",
		"char.vitals {\"hp\":\"1\"}", // a package the server never sends
		"\x00\xff\xfe",               // NUL and bytes that are not UTF-8
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, payload []byte) {
		const handleBound = 3 * time.Second
		done := make(chan struct{})
		go func() {
			defer close(done)
			tc.handleIncomingGMCP(payload)
			// A client may repeat a handshake; the same payload must be
			// harmless the second time.
			tc.handleIncomingGMCP(payload)
		}()
		select {
		case <-done:
		case <-time.After(handleBound):
			t.Fatalf("handleIncomingGMCP did not return within %v for %d payload bytes", handleBound, len(payload))
		}
	})
}
