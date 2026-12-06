package game

import (
	"strings"
	"unicode/utf8"
)

// narrowTermMaxCols is the upper bound (exclusive) for opt-in prose wrapping.
// World descriptions are hard-wrapped at ~72 columns; only clients that
// explicitly report 0 < cols < narrowTermMaxCols get word-boundary wrapping.
const narrowTermMaxCols = 76

// WrapProseANSI wraps individual lines whose visible width exceeds cols at
// word boundaries while preserving ANSI CSI escape sequences and never joining
// lines. Lines that already fit within cols (including ASCII maps, signs, and
// blank lines) are kept byte-for-byte unchanged.
//
// When cols <= 0 or cols >= narrowTermMaxCols, text is returned unchanged.
func WrapProseANSI(text string, cols int) string {
	if cols <= 0 || cols >= narrowTermMaxCols || text == "" {
		return text
	}

	// Preserve trailing line ending and any trailing space (e.g. do_description's
	// trailing space after the final CRLF when a room has extra descriptions).
	trailingSpace := false
	work := text
	if strings.HasSuffix(work, "\r\n ") {
		work = work[:len(work)-1]
		trailingSpace = true
	} else if strings.HasSuffix(work, "\n ") {
		work = work[:len(work)-1]
		trailingSpace = true
	}

	lineEnding := "\n"
	if strings.Contains(work, "\r\n") {
		lineEnding = "\r\n"
	}
	hadTrailingNewline := strings.HasSuffix(work, "\r\n") || strings.HasSuffix(work, "\n")

	normalized := strings.ReplaceAll(work, "\r\n", "\n")
	rawLines := strings.Split(normalized, "\n")
	if hadTrailingNewline && len(rawLines) > 0 && rawLines[len(rawLines)-1] == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}

	outLines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if visibleWidthANSI(line) <= cols {
			outLines = append(outLines, line)
			continue
		}
		outLines = append(outLines, wrapLineANSI(line, cols)...)
	}

	result := strings.Join(outLines, lineEnding)
	if hadTrailingNewline {
		result += lineEnding
	}
	if trailingSpace {
		result += " "
	}
	return result
}

// wrapLineANSI wraps a single over-wide line to cols visible columns at
// whitespace boundaries, preserving leading indentation on its first output
// segment and keeping ANSI CSI escape sequences attached to their words.
func wrapLineANSI(line string, cols int) []string {
	indentLen := 0
	for indentLen < len(line) && line[indentLen] == ' ' {
		indentLen++
	}
	indent := line[:indentLen]
	if indentLen >= cols-4 {
		indent = ""
		indentLen = 0
	}

	type token struct {
		text    string
		isSpace bool
		width   int
	}
	src := strings.TrimRight(line[indentLen:], " \t")
	var tokens []token
	i := 0
	for i < len(src) {
		if src[i] == ' ' || src[i] == '\t' {
			start := i
			for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
				i++
			}
			tokens = append(tokens, token{text: src[start:i], isSpace: true, width: i - start})
			continue
		}
		start := i
		vis := 0
		for i < len(src) && src[i] != ' ' && src[i] != '\t' {
			if src[i] == '\x1b' {
				if end := skipANSICSI(src, i); end > i {
					i = end
					continue
				}
			}
			_, sz := utf8.DecodeRuneInString(src[i:])
			if sz <= 0 {
				sz = 1
			}
			i += sz
			vis++
		}
		tokens = append(tokens, token{text: src[start:i], isSpace: false, width: vis})
	}

	var result []string
	var cur strings.Builder
	curWidth := 0
	if indent != "" {
		cur.WriteString(indent)
		curWidth = indentLen
	}
	var pendingSpace token
	hasPendingSpace := false

	for _, tok := range tokens {
		if tok.isSpace {
			if curWidth > 0 && (len(result) > 0 || curWidth != indentLen) {
				pendingSpace = tok
				hasPendingSpace = true
			}
			continue
		}
		if tok.width == 0 {
			if hasPendingSpace {
				cur.WriteString(pendingSpace.text)
				curWidth += pendingSpace.width
				hasPendingSpace = false
			}
			cur.WriteString(tok.text)
			continue
		}
		needed := tok.width
		if hasPendingSpace {
			needed += pendingSpace.width
		}
		lineHasContent := curWidth > 0 && (len(result) > 0 || curWidth != indentLen)
		if lineHasContent && curWidth+needed > cols {
			result = append(result, cur.String())
			cur.Reset()
			curWidth = 0
			hasPendingSpace = false
		}
		if hasPendingSpace {
			cur.WriteString(pendingSpace.text)
			curWidth += pendingSpace.width
			hasPendingSpace = false
		}
		cur.WriteString(tok.text)
		curWidth += tok.width
	}

	if cur.Len() > 0 || len(result) == 0 {
		result = append(result, cur.String())
	}
	return result
}

func visibleWidthANSI(s string) int {
	width := 0
	for i := 0; i < len(s); {
		if s[i] == '\x1b' {
			if end := skipANSICSI(s, i); end > i {
				i = end
				continue
			}
		}
		_, sz := utf8.DecodeRuneInString(s[i:])
		if sz <= 0 {
			sz = 1
		}
		i += sz
		width++
	}
	return width
}

func skipANSICSI(s string, start int) int {
	if start+1 >= len(s) || s[start] != '\x1b' || s[start+1] != '[' {
		return start
	}
	i := start + 2
	for i < len(s) {
		b := s[i]
		i++
		if b >= 0x40 && b <= 0x7e {
			return i
		}
	}
	return start
}

func stripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\x1b' {
			if end := skipANSICSI(s, i); end > i {
				i = end
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
