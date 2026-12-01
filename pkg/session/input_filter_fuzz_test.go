package session

import (
	"strings"
	"testing"
)

// FuzzCTruncateInputLine pins C's over-long line rule (src/comm.c:1969-1999):
// whatever bytes a client sends, the framed line stays inside C's 255-byte
// budget, contains only the bytes process_input would copy, and either fits
// (coming back unchanged) or reports the truncation it performed. Seeds are
// real client lines, a real world-file description line, and a line that is
// long enough to be cut.
func FuzzCTruncateInputLine(f *testing.F) {
	for _, seed := range []string{
		"look",
		"say Hello there!",
		"tell Bob I'll be right back.",
		"kill rabbit",
		"get sword from corpse",
		"cast 'cure light' self",
		"The air here near the middle of the large, dark forest is heavy and rank.   The enchanted trees growing around here look old and hearty.   A thick, grey fog swirls and turns in the thick, foul-smelling air in this area.   These evil woods seem to stretch to the horizon all around you.",
		// 300 printable bytes: C keeps the 255-byte prefix and reports it.
		strings.Repeat("abcdefghij", 30),
		// '$' costs two budget bytes because C doubles it in the buffer.
		strings.Repeat("$", 200),
		// The cut lands before a backspace, which C never applies because its
		// loop stops at the exhausted budget (src/comm.c:1969-1982).
		strings.Repeat("$", 128) + "\b",
		strings.Repeat("$", 60) + strings.Repeat("0", 200) + "\b",
		// Control bytes, a telnet IAC and backspaces take the slow path.
		"say a\x1b[2Jb\xffc\bd",
		"",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, line string) {
		run, notice := cTruncateInputLine(line)

		// The kept text never exceeds C's budget, and it holds only the
		// bytes process_input copies (isascii() && isprint()).
		if len(run) > maxCInputLine {
			t.Fatalf("cTruncateInputLine(%q) kept %d bytes, want at most %d", line, len(run), maxCInputLine)
		}
		for i := 0; i < len(run); i++ {
			if run[i] < 0x20 || run[i] > 0x7e {
				t.Fatalf("cTruncateInputLine(%q) kept byte %#x at %d, want 0x20-0x7e", line, run[i], i)
			}
		}

		// Truncation happens where C's loop runs out of budget. C stops
		// there ((space_left > 0) && (ptr < nl_pos), src/comm.c:1969), so a
		// backspace later in the line is never applied: the kept text is the
		// buffer at the cut, not a prefix of the fully processed line. When
		// nothing is cut, both loops see every byte and must agree exactly.
		full := cInputLine(line)

		// A line that fits budget without being cut keeps every byte and
		// produces no notice: cost is 1 per byte and 2 per '$'.
		if cost, printable := cInputCost(line); printable && cost <= maxCInputLine {
			if run != line {
				t.Fatalf("cTruncateInputLine(%q) = %q for a line inside the budget", line, run)
			}
			if notice != "" {
				t.Fatalf("cTruncateInputLine(%q) sent a notice for a line inside the budget: %q", line, notice)
			}
			return
		}

		if notice == "" {
			// No notice means no cut (and no '$' doubling): the framing loop
			// and cInputLine processed the same bytes, so they agree, and a
			// second pass is a no-op.
			if run != full {
				t.Fatalf("cTruncateInputLine(%q) = %q, want cInputLine's %q", line, run, full)
			}
			again, againNotice := cTruncateInputLine(run)
			if again != run || againNotice != "" {
				t.Fatalf("cTruncateInputLine(%q) = %q, %q is not idempotent", run, again, againNotice)
			}
			return
		}

		// The notice shows C's buffer, which holds every '$' twice.
		var doubled strings.Builder
		for i := 0; i < len(run); i++ {
			c := run[i]
			doubled.WriteByte(c)
			if c == '$' {
				doubled.WriteByte('$')
			}
		}
		want := "Line too long.  Truncated to:\r\n" + doubled.String() + "\r\n"
		if notice != want {
			t.Fatalf("cTruncateInputLine(%q) notice = %q, want %q", line, notice, want)
		}
	})
}

// cInputCost reports what line costs against C's 255-byte process_input
// budget: 1 for each printable byte, 2 for each '$'. printable is false when
// the line holds a byte process_input would drop, which makes the line's
// framed form differ from its input regardless of budget.
func cInputCost(line string) (cost int, printable bool) {
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c < 0x20 || c > 0x7e {
			return 0, false
		}
		if c == '$' {
			cost += 2
			continue
		}
		cost++
	}
	return cost, true
}
