package game

import (
	"strings"
	"unicode/utf8"
)

// narrowTermMaxCols is the upper bound (exclusive) for opt-in prose wrapping.
// World descriptions are hard-wrapped at ~72 columns; only clients that
// explicitly report 0 < cols < narrowTermMaxCols get word-boundary re-wrapping.
const narrowTermMaxCols = 76

// WrapProseANSI re-wraps hard-wrapped world prose to cols visible columns at
// word boundaries while preserving ANSI CSI escape sequences, paragraph breaks
// (blank lines), and leading indentation on the first line of each paragraph.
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

	// Group into paragraphs separated by blank lines (lines containing only spaces/tabs).
	var outLines []string
	var paraLines []string
	flushPara := func() {
		if len(paraLines) == 0 {
			return
		}
		outLines = append(outLines, wrapParagraphANSI(paraLines, cols)...)
		paraLines = paraLines[:0]
	}

	for _, line := range rawLines {
		if strings.TrimSpace(stripANSI(line)) == "" {
			flushPara()
			outLines = append(outLines, "")
			continue
		}
		paraLines = append(paraLines, line)
	}
	flushPara()

	result := strings.Join(outLines, lineEnding)
	if hadTrailingNewline {
		result += lineEnding
	}
	if trailingSpace {
		result += " "
	}
	return result
}

// wrapParagraphANSI joins hard-wrapped lines of one paragraph and wraps them to
// cols visible columns at whitespace boundaries, preserving leading indentation
// on the first line and keeping ANSI escape sequences attached to their words.
func wrapParagraphANSI(lines []string, cols int) []string {
	// Capture leading spaces on the first line (e.g., CircleMUD's 3-space room indent).
	first := lines[0]
	indentLen := 0
	for indentLen < len(first) && first[indentLen] == ' ' {
		indentLen++
	}
	indent := first[:indentLen]
	// Never let leading indent consume the whole line width.
	if indentLen >= cols-4 {
		indent = ""
		indentLen = 0
	}

	// Join lines with a single space, trimming trailing spaces from wrapped lines
	// and leading spaces from continuation lines.
	var joined strings.Builder
	joined.WriteString(strings.TrimRight(first[indentLen:], " \t"))
	for _, l := range lines[1:] {
		trimmed := strings.Trim(l, " \t")
		if trimmed == "" {
			continue
		}
		if joined.Len() > 0 {
			joined.WriteByte(' ')
		}
		joined.WriteString(trimmed)
	}

	// Tokenize into alternating runs of whitespace and non-whitespace, treating
	// ANSI CSI sequences as zero-width parts of the adjacent token.
	type token struct {
		text    string
		isSpace bool
		width   int
	}
	src := joined.String()
	var tokens []token
	i := 0
	for i < len(src) {
		if src[i] == ' ' || src[i] == '\t' {
			start := i
			for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
				i++
			}
			w := i - start
			tokens = append(tokens, token{text: src[start:i], isSpace: true, width: w})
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
		// Zero-width token (pure ANSI escape): attach to current line without wrapping.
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
