//go:build desktop || observerui

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/observer/internal/replay"
)

func setHarness(t *testing.T, h harnessLink) {
	t.Helper()
	data, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "harness.json")
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERVER_HARNESS", path)
}

func TestDecisions(t *testing.T) {
	d := &Desk{}
	t.Setenv("OBSERVER_HARNESS", "")
	if got, err := d.Decisions(t.Context(), "http://game", "Wren", 0); got != nil || err != nil {
		t.Fatal("no harness", got, err)
	}
	asked := filepath.Join(t.TempDir(), "asked")
	setHarness(t, harnessLink{
		Origin: "http://game", World: "town", Env: map[string]string{"ASKED": asked},
		Command: []string{"sh", "-c", `echo "$0 $1" > "$ASKED"; cat >> "$ASKED"; cat testdata/decisions.json`},
	})
	got, err := d.Decisions(t.Context(), "http://game", "Wren", 1000)
	if err != nil || got == nil || len(got.Decisions) != 3 || got.Decisions[1].Options[0].Odds == nil {
		t.Fatal(got, err)
	}
	said, err := os.ReadFile(asked)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mission.decisions --json", `"character":"Wren"`, `"world":"town"`, `"at":"1970-01-01T00:00:01Z"`} {
		if !strings.Contains(string(said), want) {
			t.Errorf("request lacks %s: %s", want, said)
		}
	}
	// A character of the same name on another server is somebody else.
	if got, err = d.Decisions(t.Context(), "https://elsewhere", "Wren", 0); got != nil || err != nil {
		t.Fatal("wrong server", got, err)
	}
	setHarness(t, harnessLink{Origin: "http://game", World: "town", Command: []string{"false"}})
	if _, err = d.Decisions(t.Context(), "http://game", "Wren", 0); err == nil {
		t.Fatal("a failing harness was silent")
	}
}

func TestAnswer(t *testing.T) {
	d := &Desk{}
	dir := t.TempDir()
	asked := filepath.Join(dir, "asked")
	waiting := `{"id":"m1","needs_help":true,"decisions":[{"step":4,"choice":"ask for help","question":"Stuck."}]}`
	h := harnessLink{Origin: "http://game", World: "town", Env: map[string]string{"ASKED": asked, "WAITING": waiting}, Command: []string{"sh", "-c", `
case "$0" in
mission.decisions) grep -q Wren && echo "$WAITING" || echo '{"id":"","decisions":[]}' ;;
*) echo "$0" >> "$ASKED"; cat >> "$ASKED"; test -e "$ASKED.fail" && exit 2; echo '{"needs_help":false}' ;;
esac`}}
	setHarness(t, h)
	var told []Question
	gather := func() {
		d.gather(t.Context(), h, []replay.Track{{Name: "Rook", Key: "r"}, {Name: "Wren", Key: "w"}, {Name: "Wren", Key: "w2"}}, func(q Question) { told = append(told, q) })
	}
	gather()
	gather()
	if got := d.Asking(); len(got) != 1 || got[0].Name != "Wren" || got[0].Track != "w" || got[0].Step != 4 || len(told) != 1 {
		t.Fatal("one question, told once:", got, told)
	}
	// Words meant for one question must not reach another.
	if err := d.Answer(t.Context(), "m1", 3, "Go north."); err == nil {
		t.Fatal("answered a question that is not open")
	}
	// A failed answer leaves the question open.
	if err := os.WriteFile(asked+".fail", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.Answer(t.Context(), "m1", 4, "Go north."); err == nil || len(d.Asking()) != 1 {
		t.Fatal("a lost answer looked settled", err)
	}
	if err := os.Remove(asked + ".fail"); err != nil {
		t.Fatal(err)
	}
	if err := d.Answer(t.Context(), "m1", 4, " Go north. "); err != nil || len(d.Asking()) != 0 {
		t.Fatal(err, d.Asking())
	}
	// A reading that began before the answer must not bring the question back.
	gather()
	if len(d.Asking()) != 0 || len(told) != 1 {
		t.Fatal("an answered question returned", d.Asking(), told)
	}
	h.Env["WAITING"] = strings.Replace(waiting, `"step":4`, `"step":9`, 1)
	setHarness(t, h)
	gather()
	if len(told) != 2 {
		t.Fatal("a second question went untold")
	}
	if err := d.Answer(t.Context(), "m1", 9, " "); err != nil {
		t.Fatal(err)
	}
	said, err := os.ReadFile(asked)
	if err != nil {
		t.Fatal(err)
	}
	want := `mission.answer
{"id":"m1","text":"Go north."}mission.answer
{"id":"m1","text":"Go north."}mission.resume
{"id":"m1"}`
	if string(said) != want {
		t.Fatalf("harness heard %s", said)
	}
	// A character that thinks it is done is told yes, not given words.
	h.Env["WAITING"] = strings.Replace(waiting, `"step":4`, `"step":10`, 1)
	h.Env["WAITING"] = strings.Replace(h.Env["WAITING"], `"needs_help":true`, `"needs_help":true,"says_done":true`, 1)
	setHarness(t, h)
	gather()
	if got := d.Asking(); len(got) != 1 || !got[0].Done {
		t.Fatal("lost the claim", got)
	}
	if err := d.Agree(t.Context(), "m1", 9); err == nil {
		t.Fatal("agreed to a claim that is not open")
	}
	if err := d.Agree(t.Context(), "m1", 10); err != nil || len(d.Asking()) != 0 {
		t.Fatal(err, d.Asking())
	}
	if said, err = os.ReadFile(asked); err != nil || !strings.HasSuffix(string(said), "mission.answer\n{\"done\":true,\"id\":\"m1\"}") {
		t.Fatalf("harness heard %s %v", said, err)
	}
	// Silence from the harness is not an answer.
	h.Env["WAITING"] = strings.Replace(waiting, `"step":4`, `"step":12`, 1)
	setHarness(t, h)
	gather()
	h.Command = []string{"false"}
	setHarness(t, h)
	gather()
	if len(d.Asking()) != 1 {
		t.Fatal("a silent harness cleared the question")
	}
}

func TestOuting(t *testing.T) {
	d := &Desk{}
	asked := filepath.Join(t.TempDir(), "asked")
	h := harnessLink{
		Origin: "http://game", World: "town", Characters: []string{"Wren"},
		Env:     map[string]string{"ASKED": asked, "LOG": `{"id":"","decisions":[]}`, "REPLY": `{"id":"m2"}`},
		Command: []string{"sh", "-c", `cat >> "$ASKED"; case "$0" in mission.decisions) echo "$LOG" ;; *) echo "$0" >> "$ASKED"; echo '{"id":"m2"}' ;; esac`},
		Start:   []string{"sh", "-c", `cat >> "$ASKED"; echo "$REPLY"; case "$REPLY" in *error*) exit 1 ;; esac`},
	}
	tracks := []replay.Track{
		{Name: "Wren", Key: "old", Ended: true, Updated: 1},
		{Name: "Wren", Key: "new", Ended: true, Updated: 2},
	}
	gather := func() Outing {
		t.Helper()
		setHarness(t, h)
		d.gather(t.Context(), h, tracks, nil)
		if got := d.Outings(); len(got) == 1 {
			return got[0]
		}
		t.Fatal("want one character to send out, have", d.Outings())
		return Outing{}
	}
	setHarness(t, h)
	if _, err := d.Start(t.Context(), "Wren", "bread-water"); err == nil {
		t.Fatal("started before signing in")
	}
	if o := gather(); o.ID != "" || o.Name != "Wren" {
		t.Fatal(o)
	}
	if _, err := d.Start(t.Context(), "Rook", "bread-water"); err == nil {
		t.Fatal("started a character the owner did not list")
	}
	if id, err := d.Start(t.Context(), "Wren", "bread-water"); err != nil || id != "m2" {
		t.Fatal(id, err)
	}
	said, err := os.ReadFile(asked)
	if err != nil || !strings.HasSuffix(string(said), `{"character":"Wren","goal":"bread-water"}`) {
		t.Fatalf("%s %v", said, err)
	}
	// The model picked in Settings goes along, but only to a harness with models.
	d.prefs.Model = "jev"
	h.Models = []string{"true"}
	gather()
	if _, err = d.Start(t.Context(), "Wren", "bread-water"); err != nil {
		t.Fatal(err)
	}
	if said, err = os.ReadFile(asked); err != nil || !strings.HasSuffix(string(said), `{"character":"Wren","goal":"bread-water","model":"jev"}`) {
		t.Fatalf("%s %v", said, err)
	}
	h.Models = nil
	// The start program's own explanation reaches the owner.
	h.Env["REPLY"] = `{"error":"the game did not open"}`
	gather()
	if _, err = d.Start(t.Context(), "Wren", "bread-water"); err == nil || err.Error() != "the game did not open" {
		t.Fatal(err)
	}
	// Out: an ended session is not where the character is.
	h.Env["LOG"] = `{"id":"m2","state":"active","goal":"bread-water","decisions":[{"step":1,"at":"1970-01-01T00:00:05Z"},{"step":4,"at":"1970-01-01T00:00:09Z","room":"Lane","after":"Square"}]}`
	if o := gather(); o.Track != "" || o.Step != 4 || o.Room != "Square" || o.Terminal {
		t.Fatal(o)
	}
	// Getting ready can use a session of its own. The list may still call it live
	// just after the first choice, but nothing has happened in it since.
	tracks = append(tracks, replay.Track{Name: "Wren", Key: "setup", Updated: 4000})
	if o := gather(); o.Track != "" {
		t.Fatal("opened the session used for getting ready", o)
	}
	tracks = append(tracks, replay.Track{Name: "Wren", Key: "live", Updated: 5500})
	if o := gather(); o.Track != "live" {
		t.Fatal(o)
	}
	if _, err = d.Start(t.Context(), "Wren", "bread-water"); err == nil {
		t.Fatal("started twice")
	}
	if err = d.Stop(t.Context(), "Wren"); err != nil {
		t.Fatal(err)
	}
	if said, err = os.ReadFile(asked); err != nil || !strings.HasSuffix(string(said), "{\"id\":\"m2\"}mission.stop\n") {
		t.Fatalf("%s %v", said, err)
	}
	// Back: the newest session is the one it was played in.
	tracks = tracks[:2]
	h.Env["LOG"] = strings.Replace(h.Env["LOG"], `"active"`, `"completed","terminal":true`, 1)
	if o := gather(); o.Track != "new" || !o.Terminal {
		t.Fatal(o)
	}
	if err = d.Stop(t.Context(), "Wren"); err == nil {
		t.Fatal("stopped an errand that was over")
	}
	h.Env["LOG"] = `{"id":"m2","state":"stopped","terminal":true,"decisions":[{"step":5,"blocked":"policy error"}]}`
	if o := gather(); !o.Silent {
		t.Fatal("hid that the model gave no answer", o)
	}
}

func TestModels(t *testing.T) {
	d, err := openDesk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.close() })
	h := harnessLink{Origin: "http://game", World: "town", Command: []string{"false"}}
	setHarness(t, h)
	if all, err := d.Models(t.Context(), ""); err != nil || all != nil {
		t.Fatal(all, err)
	}
	h.Models = []string{"sh", "-c", `case "$(cat)" in '{}') works=false ;; '{"check":"b"}') works=true ;; esac
echo "{\"models\":[{\"id\":\"a\",\"has_key\":true},{\"id\":\"b\",\"works\":$works}]}"`}
	setHarness(t, h)
	all, err := d.Models(t.Context(), "")
	if err != nil || len(all) != 2 || !all[0].Chosen || all[1].Chosen || all[1].Works {
		t.Fatal(all, err)
	}
	if err = d.UseModel("b"); err != nil {
		t.Fatal(err)
	}
	// Changing another setting keeps the choice, and so does the next opening.
	if err = d.Retention(t.Context(), 9); err != nil {
		t.Fatal(err)
	}
	if err = d.Forget("http://game"); err != nil {
		t.Fatal(err)
	}
	again, err := openDesk(d.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { again.close() })
	if all, err = again.Models(t.Context(), "b"); err != nil || all[0].Chosen || !all[1].Chosen || !all[1].Works || again.prefs.Days != 9 {
		t.Fatal(all, err)
	}
	h.Models = []string{"false"}
	setHarness(t, h)
	if _, err = d.Models(t.Context(), ""); err == nil {
		t.Fatal("hid a harness that did not answer")
	}
}
