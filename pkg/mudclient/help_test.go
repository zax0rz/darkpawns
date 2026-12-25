package mudclient

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHelpTopicEventAndRecord(t *testing.T) {
	c := Client{buf: NewEventBuffer(16)}
	c.handleText("visible help\r\n")
	c.handleGMCP("Help.Topic", `{"topic":"FILL","text":"visible help\r\n","more":true}`)
	obs := c.Observe(0)
	if len(obs.Events) != 2 || obs.Text != "visible help\r\n" {
		t.Fatalf("duplicate/missing text: %+v", obs)
	}
	ev := obs.Events[1]
	if ev.Kind != EventGMCP || ev.Help == nil || ev.Help.Topic != "FILL" || !ev.Help.More || ev.Help.Text != obs.Text {
		t.Fatalf("bad event: %+v", ev)
	}
	for _, bad := range []string{"null", "{}", `{"topic":"FILL","text":"bad"}`} {
		c.handleGMCP("Help.Topic", bad)
	}
	c.handleText("There is no help on: missing\r\n")
	if next := c.Observe(obs.Seq); len(next.Events) != 1 || next.Events[0].Help != nil {
		t.Fatalf("stale help: %+v", next)
	}
	path := filepath.Join(t.TempDir(), "help.jsonl")
	rec, err := NewRecorder(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = rec.Record(TrajectoryRecord{SessionID: "a", Seq: obs.Seq, Events: obs.Events, source: c.buf}); err != nil {
		t.Fatal(err)
	}
	if err = rec.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "FILL") || strings.Count(string(b), "visible help") != 2 || obs.Events[1] != ev {
		t.Fatalf("record leaked extra copy or changed live event: %s", b)
	}
}

func TestHelpTopicReplyOverTelnet(t *testing.T) {
	host, port := startFakeMUD(t)
	mgr := NewManager(ManagerConfig{Profiles: map[string]Profile{"reader": {Host: host, Port: port, Username: "Reader", Password: "pw"}}, Mode: ModeNative})
	defer mgr.CloseAll()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := mgr.Connect(ctx, ConnectRequest{Profile: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := c.SendCommand(ctx, "help fi", 0, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !result.PromptReceived || strings.Count(result.Text, "Visible fill instructions.") != 1 {
		t.Fatalf("help text: %q", result.Text)
	}
	count := 0
	for _, ev := range result.Events {
		if ev.Help != nil && ev.Help.Topic == "FILL" && ev.Package == "Help.Topic" && ev.Help.Text == "Visible fill instructions.\r\n" && !ev.Help.More {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("got %d help replies", count)
	}
}
