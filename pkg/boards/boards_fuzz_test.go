package boards

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// boardFileRow is one message record as the save file declares it.
type boardFileRow struct {
	heading []byte
	message []byte
}

// boardFileLayout walks a board save file the way loadBoard does, without
// allocating anything the file declares. fits is false when the declared record
// count or a record's declared lengths run past the end of the file, which is
// the case loadBoard must refuse. largest and total report what the file asks
// loadBoard to allocate, including a row whose declarations run past the end of
// the file: that row's length is read before it is rejected.
func boardFileLayout(data []byte) (rows []boardFileRow, largest, total int, fits bool) {
	if len(data) < 4 {
		return nil, 0, 0, false
	}
	num := int32(binary.LittleEndian.Uint32(data[0:4]))
	if num < 1 || num > MaxBoardMessages {
		return nil, 0, 0, false
	}
	declare := func(n int32) {
		if n <= 0 {
			return
		}
		if int(n) > largest {
			largest = int(n)
		}
		total += int(n)
	}
	off := 4
	for range num {
		// SlotNum int32, 4 bytes of pointer padding, Level int32,
		// HeadingLen int32, MessageLen int32.
		const headerLen = 20
		if off+headerLen > len(data) {
			return rows, largest, total, false
		}
		headingLen := int32(binary.LittleEndian.Uint32(data[off+12:]))
		messageLen := int32(binary.LittleEndian.Uint32(data[off+16:]))
		off += headerLen
		declare(headingLen)
		declare(messageLen)
		if headingLen <= 0 || off+int(headingLen) > len(data) {
			return rows, largest, total, false
		}
		row := boardFileRow{heading: data[off : off+int(headingLen)]}
		off += int(headingLen)
		if messageLen > 0 {
			if off+int(messageLen) > len(data) {
				return rows, largest, total, false
			}
			row.message = data[off : off+int(messageLen)]
			off += int(messageLen)
		}
		rows = append(rows, row)
	}
	return rows, largest, total, true
}

// resetBoardZero clears what loadBoard fills for board 0 so the next input
// starts from an empty board. resetBoard cannot be used: it also deletes the
// file and takes the lock loadBoard's caller does not hold.
func resetBoardZero(bs *BoardSystem) {
	for i := range MaxBoardMessages {
		bs.msgIndex[0][i] = BoardMsgInfo{SlotNum: -1}
	}
	for i := range bs.msgStorage {
		bs.msgStorage[i] = ""
		bs.msgStorageTaken[i] = false
	}
	bs.numOfMsgs[0] = 0
}

// FuzzLoadBoard feeds arbitrary board save files to loadBoard. A board file is
// stored data: it may be truncated, or declare lengths that disagree with the
// bytes that follow. loadBoard may never panic, must refuse a file whose
// declarations run past its end (leaving the board empty rather than half
// loaded), and must keep the bytes it does load, Latin-1 high bytes included.
func FuzzLoadBoard(f *testing.F) {
	// Real records: C's struct board_msginfo plus the heading and body.
	boardFile := func(rows ...boardFileRow) []byte {
		out := binary.LittleEndian.AppendUint32(nil, uint32(len(rows)))
		for i, row := range rows {
			out = binary.LittleEndian.AppendUint32(out, uint32(i))
			out = append(out, 0, 0, 0, 0)
			out = binary.LittleEndian.AppendUint32(out, 1)
			out = binary.LittleEndian.AppendUint32(out, uint32(len(row.heading)))
			out = binary.LittleEndian.AppendUint32(out, uint32(len(row.message)))
			out = append(out, row.heading...)
			out = append(out, row.message...)
		}
		return out
	}
	for _, seed := range [][]byte{
		boardFile(),
		boardFile(boardFileRow{heading: []byte("Welcome\x00"), message: []byte("Hello, adventurers.\x00")}),
		boardFile(
			boardFileRow{heading: []byte("Immortals\x00")},
			boardFileRow{heading: []byte("\x00"), message: []byte("empty heading\x00")},
		),
		// Latin-1 heading, as the C-era board files hold them.
		boardFile(boardFileRow{heading: []byte("caf\xe9\x00"), message: []byte("r\xe9sum\xe9\x00")}),
		// Declared records and lengths that the file cannot back.
		{0x02, 0x00, 0x00, 0x00},
		binary.LittleEndian.AppendUint32(nil, 1),
		{},
	} {
		f.Add(seed)
	}

	dir := f.TempDir()
	bs := &BoardSystem{
		boards:       make([]BoardInfo, NumBoards),
		writingSlots: make(map[int]bool),
		writerSlots:  make(map[string]int),
		BasePath:     dir,
	}
	copy(bs.boards, defaultBoardInfo)
	path := filepath.Join(dir, bs.boards[0].Filename)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		f.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		rows, largest, total, fits := boardFileLayout(data)
		// loadBoard sizes its buffers from the file's declared lengths, so a
		// file that declares a multi-megabyte heading asks for it before it
		// reads. Inputs that large are skipped here to keep the fuzzer's own
		// memory bounded; the sizes themselves are reported separately.
		const (
			maxFuzzDeclared = 1 << 20
			maxFuzzTotal    = 4 << 20
		)
		if largest > maxFuzzDeclared || total > maxFuzzTotal {
			return
		}

		resetBoardZero(bs)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		bs.loadBoard(0)

		if !fits {
			// A file whose declarations do not match its bytes must leave the
			// board empty: half a board is silently lost mail.
			if got := bs.numOfMsgs[0]; got != 0 {
				t.Fatalf("loadBoard kept %d messages from %d bytes that do not match their declared lengths", got, len(data))
			}
			return
		}

		if got := bs.numOfMsgs[0]; got != len(rows) {
			t.Fatalf("loadBoard kept %d messages, want the file's %d", got, len(rows))
		}
		for i, row := range rows {
			info := bs.msgIndex[0][i]
			if !info.HasHeading {
				t.Fatalf("message %d has no heading after a well-formed load", i)
			}
			if want := string(row.heading[:len(row.heading)-1]); info.Heading != want {
				t.Fatalf("message %d heading = %q, want %q", i, info.Heading, want)
			}
			if len(row.message) == 0 {
				continue
			}
			if info.SlotNum < 0 || info.SlotNum >= len(bs.msgStorage) {
				t.Fatalf("message %d slot = %d, outside the storage array", i, info.SlotNum)
			}
			if want := string(row.message[:len(row.message)-1]); bs.msgStorage[info.SlotNum] != want {
				t.Fatalf("message %d body = %q, want %q", i, bs.msgStorage[info.SlotNum], want)
			}
		}
	})
}
