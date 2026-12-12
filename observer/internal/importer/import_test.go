package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/observer/internal/replay"
)

func fixture(t *testing.T) (*replay.Store, string) {
	t.Helper()
	store, err := replay.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store, filepath.Join(t.TempDir(), "synthetic.jsonl")
}

func TestCaptureFilterRotationAndResume(t *testing.T) {
	ctx := t.Context()
	store, path := fixture(t)
	header := `{"type":"header","schema":1,"wall":"2026-01-02T00:00:00Z","char":"Wren","lab_commit":"abc","public_commit":"def","party_id":"three"}`
	prefix := header + "\n" + `{"type":"session","char":"Wren","seq":1,"detail":"login","mono_ns":1000000}
{"type":"input_received","char":"Wren","seq":4,"raw":"flee","pulse":2001,"mono_ns":2000000}
{"type":"input_executed","char":"Wren","seq":7,"command":"flee","aliased":true,"wait_state":3}
{"type":"output_flush","char":"Wren","seq":8,"kind":"text","text":"You flee head over heels.\r\n"}
{"type":"prompt","char":"Wren","seq":9,"kind":"prompt","text":"\r\n5H 100M 83V > "}
{"type":"input_received","char":"Wren","seq":10,"raw":"tell Rook PRIVATE"}
{"type":"output_flush","char":"Wren","seq":11,"kind":"text","text":"Rook tells you, 'PRIVATE'"}
{"type":"prompt","char":"Wren","seq":12,"kind":"entry","text":"password:"}
{"type":"input_received","char":"Wren","seq":13,"raw":"north"}
{"type":"prompt","char":"Wren","seq":14,"kind":"prompt","text":"] "}
{"type":"input_received","char":"Wren","seq":15,"raw":"south"}
{"type":"prompt","char":"Wren","seq":16,"kind":"prompt","text":"> "}
{"type":"violence_round","char":"Wren","seq":17,"hp":5,"max_hp":21,"opponent":"a rat","mana":8,"max_mana":90}
{"type":"drops","char":"*","seq":20,"dropped":4}
{"type":"input_received","char":"Rook","seq":22,"raw":"west"}
{"type":"input_received","char":"Wren","seq":24,"raw":"`
	read := func(text string) replay.View {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		report, err := Files(ctx, store, []string{path})
		if err != nil || len(report.Keys) != 1 {
			t.Fatal(err, report)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(after, []byte(text)) {
			t.Fatal("source changed")
		}
		v, err := store.View(ctx, replay.Cursor{Key: report.Keys[0]})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := read(prefix)
	if !v.Track.Incomplete || !v.Track.Partial || v.ID != 10 || v.Sheet != nil || v.Lines[1].Flag != "" || v.Lines[1].Event.Ref != "4" || v.Lines[2].Event.Source != "alias" || v.Lines[2].Event.Ref != "seq 7 · wait 3" || v.Lines[4].Event.Text != "\r\n5H 100M 83V > " || v.Lines[8].Event.Vitals.HP != 5 {
		t.Fatalf("bad capture %+v", v)
	}
	b, _ := json.Marshal(v)
	for _, x := range []string{"PRIVATE", "north", "south", "west", "password", "three"} {
		if bytes.Contains(b, []byte(x)) {
			t.Fatal("leak", x)
		}
	}
	if err := store.Bookmark(ctx, v.Track.Key, 4, "review", false); err != nil {
		t.Fatal(err)
	}
	v = read(prefix + "look\"}\n")
	if v.Track.Incomplete || v.ID != 11 || !v.Lines[3].Marked || v.Lines[10].Event.Text != "look" {
		t.Fatal("resume", v)
	}
	rotated := prefix + "look\"}\n" + strings.Replace(header, "01-02", "01-03", 1) + "\n" + `{"type":"session","char":"Wren","seq":7,"detail":"reconnect"}`
	if err := os.WriteFile(path, []byte(rotated), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := Files(ctx, store, []string{path})
	if err != nil || len(rep.Keys) != 2 || rep.Keys[0] == rep.Keys[1] {
		t.Fatal(err, rep)
	}
}

func TestPlayDecisionSeparated(t *testing.T) {
	s, p := fixture(t)
	input := `{"kind":"session","session":"sample","character":"Fen","started":"2026-01-01T00:00:00Z","go_head":"abc","creation":["PRIVATE"]}
{"kind":"step","phase":"create","seq":1,"command":"north","output":"PRIVATE"}
{"kind":"step","phase":"play","seq":2,"step":4,"command":"kill rat","output":"They don't seem to be here.\r\n5H 100M 83V > "}
{"kind":"step","phase":"pulse","seq":3,"step":5,"pulses":9}
{"kind":"decision","step":4,"policy":"planner","teacher_model":"fixture-model","goal":"find food","options":[{"kind":"wait"},{"command":"get bread","source":"visible"},{"command":"tell Vigil PRIVATE"}],"choice":"get bread","confidence":0.78,"escalate":false,"rationale":"PRIVATE","meta":{"secret":"PRIVATE"},"state":{"room":5000},"outcome":{"win":true}}
{"kind":"end","steps":5}`
	if err := os.WriteFile(p, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := Files(t.Context(), s, []string{p})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.View(t.Context(), replay.Cursor{Key: report.Keys[0], ID: 6})
	if err != nil || v.Decision == nil || v.Decision.Choice != "get bread" || v.Decision.Model != "fixture-model" || *v.Decision.Escalate || *v.Decision.Confidence != 0.78 || len(v.Decision.Options) != 2 || v.Lines[1].Event.Kind != "automation" || v.Lines[2].Event.Source != "oracle" || v.Lines[3].Event.Kind != "prompt" || v.Lines[4].Event.Pulse != 9 {
		t.Fatalf("decision %v %+v", err, v)
	}
	b, _ := json.Marshal(v)
	if bytes.Contains(b, []byte("PRIVATE")) || bytes.Contains(b, []byte("north")) || bytes.Contains(b, []byte("5000")) {
		t.Fatal("sensitive input", string(b))
	}
	before, err := s.View(t.Context(), replay.Cursor{Key: v.Track.Key, ID: 5})
	if err != nil || before.Decision != nil || before.Sheet != nil {
		t.Fatal("future knowledge")
	}
}

func TestRejectManifestAndLimits(t *testing.T) {
	s, _ := fixture(t)
	for _, input := range []string{`{"kind":"window_start","path":"/etc/passwd"}`, `{"type":"header","schema":999}`, `{bad}`, "", strings.Repeat("a", 2<<20+1)} {
		if err := read(context.Background(), s, strings.NewReader(input), &Report{}); err == nil {
			t.Fatal("invalid file accepted")
		}
	}
}

func TestConflictCannotExtendRecording(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	var report Report
	input := `{"kind":"session","session":"sample","character":"Fen","started":"2026-01-01T00:00:00Z"}
{"kind":"step","phase":"play","seq":1,"command":"look"}
`
	if err := read(ctx, s, strings.NewReader(input), &report); err != nil {
		t.Fatal(err)
	}
	modified := strings.Replace(input, "look", "north", 1) + `{"kind":"step","phase":"play","seq":2,"command":"west"}`
	if err := read(ctx, s, strings.NewReader(modified), &report); err == nil {
		t.Fatal("conflicting prefix appended")
	}
	v, err := s.View(ctx, replay.Cursor{Key: report.Keys[0]})
	if err != nil || v.ID != 2 || v.Lines[1].Event.Text != "look" {
		t.Fatal(err, v)
	}
}

func TestRotationMayBeginDuringEditor(t *testing.T) {
	s, _ := fixture(t)
	var report Report
	// A midnight rotation is independent of the player's mode. A single
	// line of an editor can look exactly like an allowlisted command.
	input := `{"type":"header","schema":1,"wall":"2026-01-02T00:00:00Z","char":"Wren"}
{"type":"input_received","char":"Wren","seq":302,"raw":"north"}
{"type":"prompt","char":"Wren","seq":303,"kind":"prompt","text":"] "}
{"type":"prompt","char":"Wren","seq":304,"kind":"prompt","text":"5H 100M 83V > "}
{"type":"input_received","char":"Wren","seq":305,"raw":"flee"}
`
	if err := read(t.Context(), s, strings.NewReader(input), &report); err != nil {
		t.Fatal(err)
	}
	v, err := s.View(t.Context(), replay.Cursor{Key: report.Keys[0]})
	if err != nil || len(v.Lines) != 2 || v.Lines[1].Event.Text != "flee" {
		t.Fatal("unknown pre-prompt mode accepted", err, len(v.Lines))
	}
}

func TestOnlyAnExplicitWaitChoiceCounts(t *testing.T) {
	s, _ := fixture(t)
	var report Report
	input := `{"kind":"session","session":"synthetic","character":"Fen","started":"2026-01-01T00:00:00Z"}
{"kind":"decision","step":3,"options":[{"key":"wait","kind":"wait","source":"position"}],"choice_key":"wait","decision_end_step":9}
{"kind":"decision","step":10,"options":[{"key":"wait","kind":"wait"}],"pulses":2}
`
	if err := read(t.Context(), s, strings.NewReader(input), &report); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"wait", ""} {
		v, err := s.View(t.Context(), replay.Cursor{Key: report.Keys[0], ID: int64(i + 2)})
		if err != nil || v.Decision == nil || v.Decision.Choice != want {
			t.Fatal("choice", i, err, v.Decision)
		}
		if i == 0 && v.Lines[1].Event.Ref != "step 3 · through 9" {
			t.Fatal(v.Lines[1].Event.Ref)
		}
	}
}
