package telnet

import (
	"bufio"
	"bytes"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/session"
)

// fuzzTelnetConn is an in-memory net.Conn for fuzzing: reads come from a fixed
// byte stream and writes accumulate in a buffer. net.Pipe, which the listener
// tests use for scripted conversations, cannot serve here because a telnet read
// may answer a negotiation before the peer has finished sending, and a pipe
// write blocks until someone reads it.
type fuzzTelnetConn struct {
	r     *bytes.Reader
	wrote bytes.Buffer
}

func (c *fuzzTelnetConn) Read(p []byte) (int, error)       { return c.r.Read(p) }
func (c *fuzzTelnetConn) Write(p []byte) (int, error)      { return c.wrote.Write(p) }
func (c *fuzzTelnetConn) Close() error                     { return nil }
func (c *fuzzTelnetConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *fuzzTelnetConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *fuzzTelnetConn) SetDeadline(time.Time) error      { return nil }
func (c *fuzzTelnetConn) SetReadDeadline(time.Time) error  { return nil }
func (c *fuzzTelnetConn) SetWriteDeadline(time.Time) error { return nil }

// fuzzTelnetManager builds the manager a telnetConn answers provisioning
// subnegotiations from (MSSP reads the world for its counts). It is built once
// per fuzz run, not once per input.
func fuzzTelnetManager(f *testing.F) *session.Manager {
	// A read of an over-long line warns on every exec, and the fuzzer's worker
	// stderr is a pipe its coordinator drains lazily: the warnings throttle the
	// run instead of being read. The target asserts on parsing, not on logs.
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	f.Cleanup(func() { slog.SetDefault(previous) })

	world, err := game.NewWorld(&parser.World{})
	if err != nil {
		f.Fatalf("NewWorld: %v", err)
	}
	manager := session.NewManager(world, nil)
	f.Cleanup(manager.Stop)
	return manager
}

type fuzzReadResult struct {
	line string
	ok   bool
}

// fuzzRead runs one line read against a fresh in-memory conn over input,
// failing the test if the read has not returned after readBound. A read that
// never returns would otherwise hang the whole fuzz process.
func fuzzRead(t *testing.T, read func(*telnetConn) (string, bool), input []byte, manager *session.Manager) (fuzzReadResult, *fuzzTelnetConn) {
	t.Helper()
	const readBound = 3 * time.Second
	conn := &fuzzTelnetConn{r: bytes.NewReader(input)}
	tc := &telnetConn{
		Conn:    conn,
		br:      bufio.NewReader(conn),
		wmu:     make(chan struct{}, 1),
		manager: manager,
	}
	done := make(chan fuzzReadResult, 1)
	go func() {
		line, ok := read(tc)
		done <- fuzzReadResult{line: line, ok: ok}
	}()
	select {
	case res := <-done:
		return res, conn
	case <-time.After(readBound):
		t.Fatalf("read did not return within %v for %d input bytes", readBound, len(input))
		return fuzzReadResult{}, nil
	}
}

// FuzzTelnetReadLine feeds arbitrary bytes, including IAC sequences, partial
// negotiations and embedded NULs, through readLine, readLineBody and
// readLinePreAuth on an in-memory connection. None of them may panic, hang,
// return more than C's line budget, or disagree with each other about what the
// line was.
func FuzzTelnetReadLine(f *testing.F) {
	manager := fuzzTelnetManager(f)
	str := func(s string) []byte { return []byte(s) }
	for _, seed := range [][]byte{
		str("look\r\n"),
		str("say hello\n"),
		str("kill rabbit\r"),
		str("bob\r\n"),
		// A returning player's GMCP handshake, as clients send it.
		str("\xff\xfb\xc9\xff\xfa\xc9Core.Hello {\"client\":\"Mudlet\"}\xff\xf0"),
		// Client will-negotiations for the options the server supports.
		{IAC, WILL, OPT_GMCP},
		{IAC, WILL, OPT_SGA, IAC, WILL, OPT_ECHO},
		{IAC, DO, OPT_EOR, IAC, DO, OPT_MSSP, IAC, DO, OPT_COMPRESS2},
		// A literal 0xFF in data arrives doubled.
		{IAC, IAC, 'x', '\r', '\n'},
		// Partial negotiation: the stream ends inside an IAC command.
		{IAC},
		{IAC, SB, OPT_GMCP, 'C'},
		// Every byte value once, terminated.
		allBytesLine(),
		// Over C's line budget: the tail is discarded.
		append(bytes.Repeat([]byte{'a'}, maxInputLen+64), '\r', '\n'),
		{},
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		res, conn := fuzzRead(t, (*telnetConn).readLine, input, manager)

		// A returned line is capped at maxInputLen and can never hold more
		// bytes than arrived; a failed read returns no line at all.
		if len(res.line) > maxInputLen {
			t.Fatalf("readLine kept %d bytes, want at most %d", len(res.line), maxInputLen)
		}
		if len(res.line) > len(input) {
			t.Fatalf("readLine returned %d bytes from %d input bytes", len(res.line), len(input))
		}
		if !res.ok && res.line != "" {
			t.Fatalf("readLine returned %q with ok=false, want no line on EOF", res.line)
		}

		// Every response the read wrote is telnet framing of at most three
		// bytes per command (plus the fixed MSSP frame), so output stays
		// bounded by the input.
		if wrote := conn.wrote.Len(); wrote > 8*len(input)+4096 {
			t.Fatalf("readLine wrote %d bytes for %d input bytes", wrote, len(input))
		}

		// Without telnet commands there is nothing to negotiate: the line is
		// exactly the bytes before the first CR or LF.
		if bytes.IndexByte(input, IAC) < 0 {
			end := bytes.IndexAny(input, "\r\n")
			if end < 0 {
				if res.ok || res.line != "" {
					t.Fatalf("unterminated input %q returned %q, ok=%v; want EOF", input, res.line, res.ok)
				}
				return
			}
			want := string(input[:min(end, maxInputLen)])
			if !res.ok || res.line != want {
				t.Fatalf("input %q returned %q, ok=%v; want %q, true", input, res.line, res.ok, want)
			}
			return
		}

		// The three readers share one parser, so they must agree byte for
		// byte: readLine only clears the deadline readLinePreAuth arms.
		body, _ := fuzzRead(t, (*telnetConn).readLineBody, input, manager)
		preAuth, _ := fuzzRead(t, (*telnetConn).readLinePreAuth, input, manager)
		if body.line != res.line || body.ok != res.ok {
			t.Fatalf("readLineBody(%q) = %q, %v; readLine said %q, %v", input, body.line, body.ok, res.line, res.ok)
		}
		if preAuth.line != res.line || preAuth.ok != res.ok {
			t.Fatalf("readLinePreAuth(%q) = %q, %v; readLine said %q, %v", input, preAuth.line, preAuth.ok, res.line, res.ok)
		}
	})
}

// allBytesLine returns every byte value once, terminated by a newline. The
// IAC at 0xFF starts a negotiation whose operand is whatever follows.
func allBytesLine() []byte {
	line := make([]byte, 0, 258)
	for i := range 256 {
		line = append(line, byte(i))
	}
	return append(line, '\n')
}

// FuzzAppendIACEscaped checks the outbound escaping of GMCP data: an IAC byte
// in the payload must be doubled, and unescaping the result must give back the
// input exactly (RFC 854).
func FuzzAppendIACEscaped(f *testing.F) {
	for _, seed := range []string{
		"Core.Hello {\"client\":\"Mudlet\"}",
		"",
		"\xff",
		"a\xffb\xffc",
		"Char.Vitals {\"hp\":\"20\"}",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		out := appendIACEscaped(nil, text)

		// Escaping only ever doubles an IAC: every 0xFF byte in the output is
		// followed by another 0xFF.
		for i := 0; i < len(out); i++ {
			if out[i] == IAC {
				if i+1 >= len(out) || out[i+1] != IAC {
					t.Fatalf("appendIACEscaped(%q) left an unescaped IAC at %d: %q", text, i, out)
				}
				i++
			}
		}
		if want := len(text) + strings.Count(text, string([]byte{IAC})); len(out) != want {
			t.Fatalf("appendIACEscaped(%q) grew to %d bytes, want %d", text, len(out), want)
		}

		// Unescaping the frame body round-trips.
		var back bytes.Buffer
		for i := 0; i < len(out); i++ {
			back.WriteByte(out[i])
			if out[i] == IAC && i+1 < len(out) && out[i+1] == IAC {
				i++
			}
		}
		if back.String() != text {
			t.Fatalf("unescaping appendIACEscaped(%q) gave %q", text, back.String())
		}
	})
}
