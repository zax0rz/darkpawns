package session

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/testutil"
)

// A player can leave while someone else's command is sending to them. The send
// must drop, not panic: nothing recovers a panic on a telnet input goroutine, so
// it would stop the whole server.
func TestOutputToAClosedSessionIsDropped(t *testing.T) {
	const room = 8004
	for _, tc := range []struct {
		name string
		send func(t *testing.T, m *Manager, s *Session)
	}{
		{"player message", func(_ *testing.T, m *Manager, s *Session) {
			s.CloseSend()
			m.world.MessageSink(s.playerName, []byte("Someone gives you a coin.\r\n"))
		}},
		{"command reply", func(_ *testing.T, _ *Manager, s *Session) {
			s.CloseSend()
			s.sendText("Ok.\r\n")
		}},
		{"combat message", func(t *testing.T, m *Manager, s *Session) {
			s.transportDone = make(chan struct{}) // combatAudience needs a transport
			if err := m.SetCombatMessageFunc(); err != nil {
				t.Fatal(err)
			}
			rendered := false
			m.combatEngine.Callbacks.BroadcastPerReceiver(room, func(combat.Combatant) string {
				rendered = true
				s.CloseSend() // leaves after the audience was chosen
				return "Someone hits someone.\r\n"
			}, nil)
			if !rendered {
				t.Fatal("the session was not in the combat audience")
			}
		}},
		{"world announcement", func(t *testing.T, m *Manager, s *Session) {
			asked := false
			m.sendToPlaying("The sun rises.\r\n", "outdoor", "test", func(*Session) bool {
				asked = true
				s.CloseSend()
				return true
			})
			if !asked {
				t.Fatal("the session was not among those playing")
			}
		}},
		{"changed variables", func(_ *testing.T, _ *Manager, s *Session) {
			s.wantsStructuredData = true
			s.dirtyVars[VarHealth] = true
			s.CloseSend()
			s.flushDirtyVars()
		}},
		{"all variables", func(_ *testing.T, _ *Manager, s *Session) {
			s.CloseSend()
			s.sendFullVarDump()
		}},
		{"token refresh", func(t *testing.T, _ *Manager, s *Session) {
			t.Setenv("JWT_SECRET", "closed-send-test-secret-at-least-32-bytes")
			s.tokenIssuedAt = time.Now().Add(-jwtEffectiveLifetime)
			issued := s.tokenIssuedAt
			s.CloseSend()
			s.maybeRefreshToken()
			if s.tokenIssuedAt.Equal(issued) {
				t.Fatal("no token was issued, so nothing was sent")
			}
		}},
		{"login timeout", func(_ *testing.T, m *Manager, s *Session) {
			s.authenticated = false
			s.idleTicsSet = true
			s.CloseSend()
			m.CheckIdlePasswords()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			world := testutil.NewTestWorld()
			t.Cleanup(world.StopAITicker)
			m := newTestManager(t, world, nil)
			s := makeTestSession(t, m, "Leaving", room, true)
			registerTestSession(t, m, s, "Leaving")
			tc.send(t, m, s)
			if !s.SendClosed() {
				t.Fatal("the test never closed the session")
			}
		})
	}
}

// Every write to a session's send channel must hold sendMu, which closing it
// also takes. offerSend is the usual way.
func TestEverySendHoldsTheCloseLock(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	sends := 0
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			var writes []token.Pos
			locked := false
			ast.Inspect(decl, func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.SendStmt:
					if channel, ok := node.Chan.(*ast.SelectorExpr); ok && channel.Sel.Name == "send" {
						writes = append(writes, node.Pos())
					}
				case *ast.SelectorExpr:
					if lock, ok := node.X.(*ast.SelectorExpr); ok && lock.Sel.Name == "sendMu" && node.Sel.Name == "RLock" {
						locked = true
					}
				}
				return true
			})
			sends += len(writes)
			if !locked {
				for _, pos := range writes {
					t.Errorf("%s writes to a send channel without holding sendMu; use offerSend", fset.Position(pos))
				}
			}
		}
	}
	if sends == 0 {
		t.Fatal("found no sends; this check no longer reads the code")
	}
}
