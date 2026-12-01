package parser

import (
	"bufio"
	"bytes"
	"errors"
	"strings"
	"testing"
)

// FuzzScanLine checks the split function the world-file readers use in place of
// bufio.ScanLines (src/db.c:2699). Whatever bytes arrive, it must either take a
// line, end the scan, or ask for more data -- never fail to make progress at
// EOF, which is how a SplitFunc hangs bufio.Scanner. The token must be the
// file's own bytes, Latin-1 and all: the world text is Latin-1 and the parser
// may not rewrite it (R1).
func FuzzScanLine(f *testing.F) {
	for _, seed := range [][]byte{
		[]byte("#1\n"),
		[]byte("Puff~\n"),
		[]byte("Puff the Fractal Dragon is here, contemplating a higher reality.\n"),
		[]byte("It's Puff!\n"),
		// A line that is only a carriage return, which fread_string keeps
		// (src/db.c:2711-2716).
		[]byte("\r\n"),
		[]byte("A line that ends in a carriage return.\r\n"),
		// Latin-1 high bytes, the encoding of the shipped world text.
		{0x4c, 0x65, 0x20, 0x63, 0x61, 0x66, 0xe9, 0x20, 0x72, 0xe9, 0x65, 0x6c, '\n'},
		[]byte("no terminator"),
		[]byte("~"),
		{},
	} {
		f.Add(seed, false)
		f.Add(seed, true)
	}

	f.Fuzz(func(t *testing.T, data []byte, atEOF bool) {
		advance, token, err := scanLine(data, atEOF)
		if err != nil {
			t.Fatalf("scanLine(%q, atEOF=%v) = error %v; want no error", data, atEOF, err)
		}
		if advance < 0 || advance > len(data) {
			t.Fatalf("scanLine(%q, atEOF=%v) advanced %d, outside [0, %d]", data, atEOF, advance, len(data))
		}

		if advance == 0 {
			// The zero advance asks bufio for more data. At EOF with bytes
			// still buffered that never resolves, and the scanner spins.
			if token != nil {
				t.Fatalf("scanLine(%q, atEOF=%v) asked for more data and returned token %q", data, atEOF, token)
			}
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				t.Fatalf("scanLine(%q, atEOF=%v) asked for more data with a newline at %d", data, atEOF, i)
			}
			if atEOF && len(data) > 0 {
				t.Fatalf("scanLine(%q, atEOF=true) asked for more data; the scan would never finish", data)
			}
			return
		}

		// A returned token is a slice of the input's own bytes: no CR removal,
		// no UTF-8 rewriting, so a Latin-1 line survives intact.
		if len(token) > len(data) || !bytes.Equal(token, data[:len(token)]) {
			t.Fatalf("scanLine(%q, atEOF=%v) returned token %q that is not the input's bytes", data, atEOF, token)
		}
		if i := bytes.IndexByte(token, '\n'); i >= 0 {
			t.Fatalf("scanLine(%q, atEOF=%v) returned token %q holding a newline at %d", data, atEOF, token, i)
		}

		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			// The line ends at the first newline, which is consumed.
			if advance != i+1 || len(token) != i {
				t.Fatalf("scanLine(%q, atEOF=%v) = advance %d, token %q; want advance %d, token %q",
					data, atEOF, advance, token, i+1, data[:i])
			}
			return
		}

		// No newline: only EOF can end the line, and then the whole remainder
		// is one token.
		if !atEOF {
			t.Fatalf("scanLine(%q, atEOF=false) returned a token with no newline in the data", data)
		}
		if advance != len(data) || len(token) != len(data) {
			t.Fatalf("scanLine(%q, atEOF=true) = advance %d, token %q; want the whole remainder", data, advance, token)
		}
	})
}

// FuzzWorldScannerLines drives the scanner the world parsers read files with.
// Whatever the file holds, scanning terminates, no token carries a newline, and
// the tokens put the file back together byte for byte.
func FuzzWorldScannerLines(f *testing.F) {
	for _, seed := range [][]byte{
		[]byte("#1\nPuff~\nPuff~\nPuff the Fractal Dragon is here.\n~\nIt's Puff!\n"),
		[]byte("#3\nA quick brown fox~\nA quick brown fox is here.~\n~\n0 -1 0 0 0 0 0 0\n"),
		[]byte("\r\n\r\n"),
		[]byte("trailing line with no newline"),
		{},
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var tokens []string
		scanner := newWorldScanner(bytes.NewReader(data))
		for scanner.Scan() {
			tokens = append(tokens, scanner.Text())
		}
		if err := scanner.Err(); err != nil {
			if !errors.Is(err, bufio.ErrTooLong) {
				t.Fatalf("scanning %d bytes: %v", len(data), err)
			}
			// The token buffer filled up; the tokens read so far are still
			// whole lines at the head of the file.
			if !strings.HasPrefix(string(data), strings.Join(tokens, "\n")) {
				t.Fatalf("tokens read before the size error do not start %q", data)
			}
			return
		}
		for _, token := range tokens {
			if strings.Contains(token, "\n") {
				t.Fatalf("token %q holds a newline", token)
			}
		}
		// Every token but the last is followed by the newline it ended at; the
		// last is followed by one only if the file ends with one.
		rebuilt := strings.Join(tokens, "\n")
		if rebuilt != string(data) && rebuilt+"\n" != string(data) {
			t.Fatalf("tokens %q rejoin to %q, not to %q", tokens, rebuilt, data)
		}
	})
}
