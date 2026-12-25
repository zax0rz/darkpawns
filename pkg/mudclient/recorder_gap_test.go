package mudclient

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecorderAsyncTellAcrossDefaultSend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	r, err := NewRecorder(path, false)
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := Client{conn: a, buf: NewEventBuffer(32), recorder: r, promptCh: make(chan struct{}, 16), doneCh: make(chan struct{}), state: StateSnapshot{Connected: true}}
	c.handleText("Public room text.\r\n")
	c.Observe(0)
	c.handleText("Jo tells you, '") // arrives while player is deciding
	go func() {
		if _, err := bufio.NewReader(b).ReadString('\n'); err == nil {
			c.handleText("marigoldtest'\r\nPublic score text.\r\n")
			c.handlePrompt()
		}
	}()
	result, err := c.SendCommand(context.Background(), "score", 0, time.Second)
	if err != nil || !result.PromptReceived {
		t.Fatal("command failed", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Public score text.") {
		t.Error("lost public score text")
	}
	if strings.Contains(string(data), "marigoldtest") {
		t.Error("recorded private tell suffix across default send_command cursor")
	}
}

func TestRecorderUnseenPrivatePrefix(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first Event
		next  uint64
	}{
		{"gap", Event{Seq: 1, Kind: EventText, Text: "Public room.\r\n"}, 3},
		{"overflow", Event{Seq: 1, Kind: EventText, Text: "Jo tells you, '" + strings.Repeat("x", maxPartialLineBytes)}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var st sessionLineState
			redactPrivateCommsWithState(TrajectoryRecord{Events: []Event{tc.first}}, &st)
			rec := redactPrivateCommsWithState(TrajectoryRecord{Events: []Event{{Seq: tc.next, Kind: EventText, Text: "private_marker'\r\npublic line\r\n"}}}, &st)
			if strings.Contains(rec.Text, "private_marker") || !strings.Contains(rec.Text, "public line") {
				t.Error("must suppress unknown suffix and preserve next public line")
			}
		})
	}
}
