package parser

import (
	"bufio"
	"bytes"
	"io"
	"strings"
)

// newWorldScanner reads a world file a line at a time the way C's fgets does
// (src/db.c:2699): a line ends at '\n', and every byte before it belongs to
// the line, a carriage return included.
//
// bufio.ScanLines would take a "\r\n" ending off the end of the line, which
// turns a line that is only a carriage return into an empty one. fread_string
// keeps such a line as CR CRLF (src/db.c:2711-2716): 32 loaded world strings
// begin with one, or are only that.
func newWorldScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Split(scanLine)
	return scanner
}

// scanLine is bufio.ScanLines without its dropCR.
func scanLine(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[0:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// tildeLineBreak is the line break readTildeString and readMobTildeString
// store after a line that carries no '~'. They store a break as LF, where
// fread_string stores CRLF, except after a line that ends in a carriage
// return: that one keeps C's CRLF. The game package turns the stored form back
// into C's bytes (CStoredForm, pkg/game/look.go) by reading CR LF as a line
// break and any other CR as a byte of the text, so after a bare LF the CR that
// ends such a line would be read as half of the line break and be lost.
func tildeLineBreak(line string) string {
	if strings.HasSuffix(line, "\r") {
		return "\r\n"
	}
	return "\n"
}
