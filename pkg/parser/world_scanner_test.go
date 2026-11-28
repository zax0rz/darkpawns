package parser

import (
	"os"
	"path/filepath"
	"testing"
)

// A world line that is only a carriage return. C's fgets reads it as "\r\n"
// and fread_string keeps it as CR CRLF (src/db.c:2699, :2711-2716): one line
// break on a terminal. bufio.ScanLines hands back an empty line for it, and
// the readers trimmed the CR besides, so the port stored a bare line break.
// 32 loaded world strings hold such a line.
func TestWorldStringsKeepACarriageReturnLine(t *testing.T) {
	const cr = "\r"
	write := func(t *testing.T, name, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return path
	}

	t.Run("room description and extra description", func(t *testing.T) {
		path := write(t, "lone.wld", "#100\nA room~\n"+cr+"\nText of the description.\n~\n0 0 0 0 0 0\n"+
			"E\nsign~\n"+cr+"\nText of the sign.\n~\nS\n$\n")
		rooms, err := ParseWldFile(path)
		if err != nil {
			t.Fatalf("ParseWldFile: %v", err)
		}
		// A line break is LF, except after a line that ends in a carriage
		// return, which keeps C's CRLF (tildeLineBreak).
		if got := rooms[0].Description; got != "\r\r\nText of the description.\n" {
			t.Errorf("description = %q, want %q", got, "\r\r\nText of the description.\n")
		}
		if got := rooms[0].ExtraDescs[0].Description; got != "\r\r\nText of the sign.\n" {
			t.Errorf("extra description = %q, want %q", got, "\r\r\nText of the sign.\n")
		}
	})

	t.Run("object action and extra description", func(t *testing.T) {
		path := write(t, "lone.obj", "#100\na thing~\na thing~\nA thing lies here.~\n"+cr+"\nAction text.\n~\n"+
			"0 0 0 0 0 0 0 0 0\n0 0 0 0\n1 0 100.00\nE\nthing~\n"+cr+"\nExtra text.\n~\n#99999\n$~\n")
		objs, err := ParseObjFile(path)
		if err != nil {
			t.Fatalf("ParseObjFile: %v", err)
		}
		// The action description is stored in C's bytes, as this parser always
		// has; the extra description in the LF spelling of the room reader.
		if got := objs[0].ActionDesc; got != "\r\r\nAction text.\r\n" {
			t.Errorf("action description = %q, want %q", got, "\r\r\nAction text.\r\n")
		}
		if got := objs[0].ExtraDescs[0].Description; got != "\r\r\nExtra text.\n" {
			t.Errorf("extra description = %q, want %q", got, "\r\r\nExtra text.\n")
		}
	})

	t.Run("mobile detailed description", func(t *testing.T) {
		path := write(t, "lone.mob", "#100\nmob thing~\na thing~\nA thing stands here.\n~\n"+cr+"\nDetailed text.\n~\n"+
			"0 0 0 0 0 0 0 0 0 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 8 1\n")
		mobs, err := ParseMobFile(path)
		if err != nil {
			t.Fatalf("ParseMobFile: %v", err)
		}
		if got := mobs[0].DetailedDesc; got != "\r\r\nDetailed text.\n" {
			t.Errorf("detailed description = %q, want %q", got, "\r\r\nDetailed text.\n")
		}
	})
}

// fread_string ends a string at the first '~' of a line and drops the rest of
// that line, which fgets has already read (src/db.c:2706-2710). The room
// reader ended it only where a '~' ended the line.
func TestReadTildeStringEndsAtTheFirstTilde(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tilde.wld")
	// The description's line carries text after the tilde.
	content := "#100\nA room~\nText~ discarded\n0 0 0 0 0 0\nS\n$\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write tilde.wld: %v", err)
	}
	rooms, err := ParseWldFile(path)
	if err != nil {
		t.Fatalf("ParseWldFile: %v", err)
	}
	if got := rooms[0].Description; got != "Text" {
		t.Errorf("description = %q, want %q", got, "Text")
	}
}
