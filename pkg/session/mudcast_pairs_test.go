package session

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"golang.org/x/time/rate"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// Paired screens: one invented scene, shown as a full-colour telnet player
// receives it (the reference) and as the stream's render helpers lay it out
// (the candidate). Every visible difference is found, named and pinned, so a
// new one fails here whether it is a regression or an improvement.
//
// The pairs are also exported to testdata/presentation-pairs for tools that
// compare screens without this server. The export's vocabulary is neutral on
// purpose; TestPresentationPairsExportIsPortable holds it to that.
//
// Regenerate: go test ./pkg/session/ -run TestPresentationPairs -update-pairs

var updatePairs = flag.Bool("update-pairs", false, "rewrite testdata/presentation-pairs/pairs.json")

var pairsPath = filepath.Join("testdata", "presentation-pairs", "pairs.json")

type pairFile struct {
	Format  string     `json:"format"`
	Version int        `json:"version"`
	Pairs   []pairJSON `json:"pairs"`
}

type pairJSON struct {
	ID          string     `json:"id"`
	Surface     string     `json:"surface"`
	Layout      string     `json:"layout"`
	About       string     `json:"about"`
	Reference   pairScreen `json:"reference"`
	Candidate   pairScreen `json:"candidate"`
	Differences []pairDiff `json:"differences"`
}

// pairScreen is one side: the exact text, escapes and line endings included,
// and the same text as a terminal shows it.
type pairScreen struct {
	Text string      `json:"text"`
	Rows [][]pairRun `json:"rows"`
}

type pairRun struct {
	Text  string `json:"text"`
	Color string `json:"color"`
}

// pairDiff names one difference. A row index is absent when that side has no
// such row.
type pairDiff struct {
	Kind         string `json:"kind"`
	ReferenceRow *int   `json:"reference_row,omitempty"`
	CandidateRow *int   `json:"candidate_row,omitempty"`
}

var pairColors = map[string]string{
	"\x1b[0m": "default", "\x1b[31m": "red", "\x1b[32m": "green", "\x1b[33m": "yellow",
	"\x1b[34m": "blue", "\x1b[35m": "magenta", "\x1b[36m": "cyan", "\x1b[37m": "white",
}

// pairRows reads text as a terminal would. It refuses what the fixtures have
// no use for, so nothing is silently dropped from a comparison.
func pairRows(text string) ([][]pairRun, error) {
	rows := [][]pairRun{}
	row, color := []pairRun{}, "default"
	for i := 0; i < len(text); {
		switch c := text[i]; {
		case strings.HasPrefix(text[i:], "\r\n"):
			rows, row = append(rows, row), []pairRun{}
			i += 2
		case c == mudcastESC:
			end := strings.IndexByte(text[i:], 'm')
			if end < 0 || pairColors[text[i:i+end+1]] == "" {
				return nil, fmt.Errorf("unsupported escape at %d in %q", i, text)
			}
			color = pairColors[text[i:i+end+1]]
			i += end + 1
		case c < 0x20 || c > 0x7e:
			return nil, fmt.Errorf("unsupported byte %#02x at %d in %q", c, i, text)
		default:
			if n := len(row); n > 0 && row[n-1].Color == color {
				row[n-1].Text += string(rune(c))
			} else {
				row = append(row, pairRun{string(rune(c)), color})
			}
			i++
		}
	}
	if len(row) > 0 {
		return nil, fmt.Errorf("last row is not terminated in %q", text)
	}
	if color != "default" {
		return nil, fmt.Errorf("%s left open in %q", color, text)
	}
	return rows, nil
}

func pairPlain(row []pairRun) string {
	var b strings.Builder
	for _, run := range row {
		b.WriteString(run.Text)
	}
	return b.String()
}

// pairInk is the colour of every character of row.
func pairInk(row []pairRun) []string {
	var ink []string
	for _, run := range row {
		for range len(run.Text) {
			ink = append(ink, run.Color)
		}
	}
	return ink
}

func pairKey(row []pairRun) string { return strings.ToLower(strings.TrimSpace(pairPlain(row))) }

// pairAffinity says how well two rows match: the same words, one inside the
// other, both blank, or (0) not at all.
func pairAffinity(a, b []pairRun) int {
	x, y := pairKey(a), pairKey(b)
	switch {
	case x == "" && y == "":
		return 10
	case x == "" || y == "":
		return 0
	case x == y:
		return 1000
	case strings.Contains(x, y) || strings.Contains(y, x):
		return 500
	}
	return 0
}

// comparePairRows aligns the two screens row by row and names each
// difference. Colour is compared on printed characters only: a space has none
// to see.
func comparePairRows(ref, cand [][]pairRun) []pairDiff {
	best := make([][]int, len(ref)+1)
	for i := range best {
		best[i] = make([]int, len(cand)+1)
	}
	for i := len(ref) - 1; i >= 0; i-- {
		for j := len(cand) - 1; j >= 0; j-- {
			best[i][j] = max(best[i+1][j], best[i][j+1])
			if a := pairAffinity(ref[i], cand[j]); a > 0 {
				best[i][j] = max(best[i][j], a+best[i+1][j+1])
			}
		}
	}
	diffs := []pairDiff{}
	alone := func(side string, row []pairRun) string {
		if pairKey(row) == "" {
			return side + "-blank-line"
		}
		return side + "-line"
	}
	for i, j := 0, 0; i < len(ref) || j < len(cand); {
		if i < len(ref) && j < len(cand) {
			if a := pairAffinity(ref[i], cand[j]); a > 0 && best[i][j] == a+best[i+1][j+1] {
				for _, kind := range pairRowKinds(ref[i], cand[j]) {
					diffs = append(diffs, pairDiff{kind, new(i), new(j)})
				}
				i, j = i+1, j+1
				continue
			}
		}
		if j == len(cand) || (i < len(ref) && best[i][j] == best[i+1][j]) {
			diffs = append(diffs, pairDiff{Kind: alone("missing", ref[i]), ReferenceRow: new(i)})
			i++
		} else {
			diffs = append(diffs, pairDiff{Kind: alone("extra", cand[j]), CandidateRow: new(j)})
			j++
		}
	}
	return diffs
}

func pairRowKinds(ref, cand []pairRun) []string {
	var kinds []string
	a, b := pairPlain(ref), pairPlain(cand)
	x, y := pairKey(ref), pairKey(cand)
	indent := func(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }
	trail := func(s string) int { return len(s) - len(strings.TrimRight(s, " ")) }
	atA, atB := indent(a), indent(b)
	switch {
	case x != y && strings.Contains(x, y):
		kinds = append(kinds, "missing-text")
		atA += strings.Index(x, y)
	case x != y:
		kinds = append(kinds, "added-text")
		atB += strings.Index(y, x)
	default:
		if strings.TrimSpace(a) != strings.TrimSpace(b) {
			kinds = append(kinds, "letter-case")
		}
		if x != "" && trail(a) != trail(b) {
			kinds = append(kinds, "trailing-space")
		}
	}
	// Rows that start with the same words should start in the same column,
	// whatever either has after them.
	if x != "" && indent(a) != indent(b) && (strings.HasPrefix(x, y) || strings.HasPrefix(y, x)) {
		kinds = append(kinds, "indent")
	}
	inkA, inkB := pairInk(ref), pairInk(cand)
	for k := range min(len(x), len(y)) {
		if a[atA+k] != ' ' && inkA[atA+k] != inkB[atB+k] {
			return append(kinds, "color")
		}
	}
	return kinds
}

func pairKindSet(diffs []pairDiff) []string {
	kinds := []string{}
	for _, d := range diffs {
		kinds = append(kinds, d.Kind)
	}
	slices.Sort(kinds)
	return slices.Compact(kinds)
}

// pairStage is three players in one lit room of an invented world, each with
// full colour and every prompt field on.
type pairStage struct {
	t     *testing.T
	rec   *presentRecorder
	seats [3]*Session // attacker, victim, watcher
	live  bool        // a real stream is watching: play the scene once, as typed
}

// pairObserver keeps each combat report for the render helpers and passes it
// on to the production observer.
type pairObserver struct{ *presentRecorder }

func (o pairObserver) CombatLine(p *game.Player, n game.CombatNarration) {
	o.presentRecorder.CombatLine(p, n)
	o.gmcpObserver.CombatLine(p, n)
}

const (
	pairRoom  = 1001
	pairGlow  = 1 << 0
	pairHum   = 1 << 1
	pairUnsee = 1 << 5
)

func newPairStage(t *testing.T, compact bool) *pairStage {
	t.Helper()
	old := combat.GetCallbacks()
	t.Cleanup(func() { combat.SetCallbacks(old) })
	lit := []string{"0", "0", "0", "0"}
	obj := func(vnum int, word, short, long string, extra int) parser.Obj {
		return parser.Obj{VNum: vnum, Keywords: word, ShortDesc: short, LongDesc: long, Weight: 2, ExtraFlags: [4]int{extra}}
	}
	w, err := game.NewWorld(&parser.World{
		Zones: []parser.Zone{{Number: 1, Name: "Invented Halls", TopRoom: 1099}},
		Rooms: []parser.Room{
			{
				VNum: pairRoom, Name: "The Invented Hall", Zone: 1, Sector: game.SECT_INSIDE, Flags: lit,
				Description: "   Paper lanterns hang over a floor of painted squares.\nNothing here was ever real.\n",
				Exits:       map[string]parser.Exit{"north": {Direction: "north", ToRoom: 1002}},
			},
			{VNum: 1002, Name: "The Empty Closet", Zone: 1, Sector: game.SECT_INSIDE, Flags: lit},
		},
		Mobs: []parser.Mob{{
			VNum: 1101, Keywords: "puppet", ShortDesc: "a paper puppet", LongDesc: "a paper puppet bows to no one.\r\n",
			Position: combat.PosStanding, DefaultPos: combat.PosStanding, HP: parser.DiceRoll{Plus: 10},
		}},
		Objs: []parser.Obj{
			obj(1201, "stone", "a painted stone", "A painted stone lies here.", 0),
			obj(1202, "lamp", "a tin lamp", "A tin lamp has been left here.", pairGlow),
			obj(1203, "crate", "a balsa crate", "A balsa crate stands in the corner.", 0),
			obj(1204, "foil", "a wooden foil", "A wooden foil lies here.", pairGlow|pairHum),
			obj(1205, "tunic", "a paper tunic", "A paper tunic lies here.", 0),
			obj(1206, "cloak", "a paper cloak", "A paper cloak lies here.", 0),
			obj(1207, "hat", "a hat nobody sees", "A hat lies here.", pairUnsee),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)
	m := newTestManager(t, w, nil)
	st := &pairStage{t: t}
	for i, name := range []string{"Synthia", "Mockert", "Watchet"} {
		s := makeTestSession(t, m, name, pairRoom, true)
		s.send = make(chan []byte, 4096)
		s.terminalNamed = true
		s.limiter = rate.NewLimiter(rate.Inf, 1000)
		s.player = game.NewPlayer(i+1, name, pairRoom)
		p := s.player
		p.SetLevel(10)
		p.SetPosition(combat.PosStanding)
		p.MaxHealth, p.MaxMana, p.MaxMove = 100, 100, 100
		p.SetHP(100)
		p.Mana, p.Move = 50, 10
		for _, bit := range []int{game.PrfColor1, game.PrfColor2, game.PrfDisphp, game.PrfDispmmana, game.PrfDispmove, game.PrfDispTarget, game.PrfDispTank} {
			p.SetPlrFlag(bit, true)
		}
		p.SetPlrFlag(game.PrfCompact, compact)
		registerTestSession(t, m, s, strings.ToLower(name))
		st.seats[i] = s
	}
	m.WireCombatCallbacks()
	if err := m.SetCombatMessageFunc(); err != nil {
		t.Fatal(err)
	}
	st.rec = &presentRecorder{gmcpObserver{m: m}, map[*game.Player][]game.CombatNarration{}}
	w.OutOfBand = pairObserver{st.rec}
	for _, s := range st.seats {
		captureWire(s)
	}
	return st
}

func (st *pairStage) world() *game.World { return st.seats[0].manager.world }

func (st *pairStage) object(vnum int) *game.ObjectInstance {
	st.t.Helper()
	proto, ok := st.world().GetObjPrototype(vnum)
	if !ok {
		st.t.Fatalf("no object %d", vnum)
	}
	return game.NewObjectInstance(proto, -1)
}

// typed runs one command for the first seat and returns the wire it caused.
func (st *pairStage) typed(line string) string {
	s := st.seats[0]
	s.TerminalLine(line)
	return captureWire(s)
}

// flush runs s's prompt pass.
func (st *pairStage) flush(s *Session) string {
	s.sendPromptNow()
	return captureWire(s)
}

// pairScene plays one scene and returns both sides. The reference's last
// prompt waits for a line ending the player has not caused yet; the exporter
// adds it.
type pairScene struct {
	id, surface, about string
	seat               int
	play               func(st *pairStage) (reference, candidate string)
	// Every kind of difference the scene shows, by layout. Empty is a match.
	spaced, compact []string
}

func pairFightScene(seat int) func(*pairStage) (string, string) {
	return func(st *pairStage) (ref, cand string) {
		a, v, s := st.seats[0].player, st.seats[1].player, st.seats[seat]
		a.SetFightingBody(v)
		v.SetFightingBody(a)
		flush := func() {
			ref += st.flush(s)
			cand += presentRound(st.rec, s)
		}
		combat.DamMessage(12, a, v, 0)
		combat.DamMessage(0, a, v, 0)
		flush()
		v.SetHP(20)
		combat.DamMessage(24, a, v, 0)
		combat.ApplySurvivingVictimDefaultArm(a, v, 1, combat.PosFighting)
		flush()
		// Delivered and reported as World.sendNarrated does.
		for _, n := range []game.CombatNarration{
			{Kind: game.CombatNarrationDeath, Text: "A paper puppet is dead!  R.I.P.\r\n"},
			{Kind: game.CombatNarrationXP, Text: "You receive 3 experience points.\r\n"},
			{Kind: game.CombatNarrationLoot, Text: "You loot 5 gold from the corpse.\r\n"},
		} {
			s.player.SendMessage(n.Text)
			pairObserver{st.rec}.CombatLine(s.player, n)
		}
		flush()
		return ref, cand
	}
}

func pairEquipmentText(st *pairStage) string {
	s := st.seats[0]
	p := s.player
	return mudcastStatsEquipmentText(p) + mudcastStatsPromptStyled(p, presentFramed(s)).text
}

func pairInventoryText(st *pairStage) string {
	s := st.seats[0]
	p := s.player
	return mudcastInventoryText(mudcastInventoryProjection(p)) + mudcastStatsPromptStyled(p, presentFramed(s)).text
}

// pairLook types "look" and renders the view the game built for the same room.
func pairLook(st *pairStage) (string, string) {
	s := st.seats[0]
	ref := st.typed("look")
	if st.live {
		return ref, "" // a second look would reach the live stream too
	}
	view := st.world().DoLookRoomAt(s.player, pairRoom, false).Room
	captureWire(s)
	return ref, mudcastRoomText(view) + mudcastStatsPromptStyled(s.player, presentFramed(s)).text
}

var pairScenes = []pairScene{
	{
		id: "fight-attacker", surface: "combat", seat: 0, play: pairFightScene(0),
		about: "Three rounds, seen by the one attacking: a hit, a miss, a heavy hit, then a kill's plain lines.",
	},
	{
		id: "fight-victim", surface: "combat", seat: 1, play: pairFightScene(1),
		about: "The same rounds, seen by the one being hit, with the badly-wounded warning.",
	},
	{
		id: "fight-watcher", surface: "combat", seat: 2, play: pairFightScene(2),
		about: "The same rounds, seen by someone standing by.",
	},
	{
		id: "prompt-bands", surface: "prompt",
		about: "One status line per threshold: 100, 75, 74, 33, 32 and 0 percent.",
		play: func(st *pairStage) (ref, cand string) {
			s := st.seats[0]
			for _, n := range []int{100, 75, 74, 33, 32, 0} {
				s.player.SetHP(n)
				s.player.Mana, s.player.Move = n, n
				line := fmt.Sprintf("Gauge at %d.\r\n", n)
				s.player.SendMessage(line)
				if st.live {
					s.captureMUDcastEvent(s.player, MUDcastEventCombat, line)
				}
				ref += st.flush(s)
				cand += line + mudcastStatsPromptStyled(s.player, presentFramed(s)).text
			}
			return ref, cand
		},
	},
	{
		id: "prompt-chosen-fields", surface: "prompt",
		about: "The player shows health only; the candidate always shows every field.",
		play: func(st *pairStage) (string, string) {
			s := st.seats[0]
			s.player.SetPlrFlag(game.PrfDispmmana, false)
			s.player.SetPlrFlag(game.PrfDispmove, false)
			return st.typed("equipment"), pairEquipmentText(st)
		},
		spaced: []string{"extra-line", "missing-line"},
		// A compact player's prompt has no blank line before it, and
		// now neither does the candidate's (the frame is the flush's).
		compact: []string{"extra-line", "missing-line"},
	},
	{
		id: "equipment-empty", surface: "equipment",
		about: "Nothing worn.",
		play:  func(st *pairStage) (string, string) { return st.typed("equipment"), pairEquipmentText(st) },
	},
	{
		id: "equipment-worn", surface: "equipment",
		about: "A glowing, humming weapon, a tunic covered by a cloak, and a hat the wearer cannot see.",
		play: func(st *pairStage) (string, string) {
			for slot, vnum := range map[game.EquipmentSlot]int{
				game.SlotWield: 1204, game.SlotBody: 1205, game.SlotAbout: 1206, game.SlotHead: 1207,
			} {
				if err := st.seats[0].player.Equipment.SetSlot(slot, st.object(vnum)); err != nil {
					st.t.Fatal(err)
				}
			}
			return st.typed("equipment"), pairEquipmentText(st)
		},
		// The glow is the candidate's now. The game paints the glow words
		// at complete colour; the helper's text is unpainted, for the
		// capture lane to paint (color).
		spaced:  []string{"color", "missing-text"},
		compact: []string{"color", "missing-text"},
	},
	{
		id: "inventory-empty", surface: "inventory",
		about: "Nothing carried.",
		play:  func(st *pairStage) (string, string) { return st.typed("inventory"), pairInventoryText(st) },
	},
	{
		id: "inventory-carried", surface: "inventory",
		about: "Two stones that stack, a crate and a glowing lamp.",
		play: func(st *pairStage) (string, string) {
			for _, vnum := range []int{1201, 1201, 1203, 1202} {
				if err := st.seats[0].player.Inventory.AddItem(st.object(vnum)); err != nil {
					st.t.Fatal(err)
				}
			}
			return st.typed("inventory"), pairInventoryText(st)
		},
		spaced:  []string{"missing-blank-line", "missing-line", "missing-text"},
		compact: []string{"missing-blank-line", "missing-line", "missing-text"},
	},
	{
		id: "room-people", surface: "room",
		about: "A room with two other players and a mobile whose stored line starts in lower case.",
		play: func(st *pairStage) (string, string) {
			if _, err := st.world().SpawnMob(1101, pairRoom); err != nil {
				st.t.Fatal(err)
			}
			st.seats[0].player.SetAutoExit(false)
			return pairLook(st)
		},
		spaced:  []string{"extra-line", "missing-line", "missing-text"},
		compact: []string{"extra-line", "missing-line", "missing-text"},
	},
	{
		id: "room-things", surface: "room",
		about: "The same room with exits shown and, on the floor, two stones that stack, a crate and a glowing lamp.",
		play: func(st *pairStage) (string, string) {
			for _, vnum := range []int{1201, 1201, 1203, 1202} {
				st.world().AddItemToRoom(st.object(vnum), pairRoom)
			}
			st.seats[0].player.SetAutoExit(true)
			return pairLook(st)
		},
		spaced:  []string{"extra-line", "missing-line", "missing-text"},
		compact: []string{"extra-line", "missing-line", "missing-text"},
	},
}

func pairLayoutName(compact bool) string {
	if compact {
		return "compact"
	}
	return "spaced"
}

func TestPresentationPairs(t *testing.T) {
	file := pairFile{Format: "paired-screens", Version: 1}
	for _, scene := range pairScenes {
		for _, compact := range []bool{false, true} {
			layout := pairLayoutName(compact)
			t.Run(scene.id+"/"+layout, func(t *testing.T) {
				ref, cand := scene.play(newPairStage(t, compact))
				ref += "\r\n"
				refRows, err := pairRows(ref)
				if err != nil {
					t.Fatalf("reference: %v", err)
				}
				candRows, err := pairRows(cand)
				if err != nil {
					t.Fatalf("candidate: %v", err)
				}
				diffs := comparePairRows(refRows, candRows)
				want := scene.spaced
				if compact {
					want = scene.compact
				}
				if got := pairKindSet(diffs); !slices.Equal(got, want) {
					t.Errorf("differences %q, want %q\nreference\n%s\ncandidate\n%s", got, want, ref, cand)
				}
				file.Pairs = append(file.Pairs, pairJSON{
					ID: scene.id + "." + layout, Surface: scene.surface, Layout: layout, About: scene.about,
					Reference: pairScreen{ref, refRows}, Candidate: pairScreen{cand, candRows}, Differences: diffs,
				})
			})
		}
	}
	if t.Failed() || len(file.Pairs) != 2*len(pairScenes) {
		return // a filtered or failing run has no complete export to compare
	}
	var got bytes.Buffer
	enc := json.NewEncoder(&got)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(file); err != nil {
		t.Fatal(err)
	}
	if *updatePairs {
		if err := os.WriteFile(pairsPath, got.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(pairsPath)
	if err != nil {
		t.Fatal(err)
	}
	// A checkout may have converted the file's own line endings. The screens'
	// are escaped inside strings and cannot be touched by that.
	if !bytes.Equal(got.Bytes(), bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
		t.Fatalf("%s is out of date; review the change, then rerun with -update-pairs", pairsPath)
	}
}

// The export stands alone: it can be checked from the file with no game code,
// and it does not name the software on either side.
func TestPresentationPairsExportIsPortable(t *testing.T) {
	data, err := os.ReadFile(pairsPath)
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(string(data))
	for _, name := range []string{"mudcast", "darkpawns", "dark pawns", "circle", "golang", "telnet", "stream", "sgr", "vnum"} {
		if strings.Contains(lower, name) {
			t.Errorf("the export names %q", name)
		}
	}
	var file pairFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range file.Pairs {
		if seen[p.ID] {
			t.Errorf("%s appears twice", p.ID)
		}
		seen[p.ID] = true
		for side, screen := range map[string]pairScreen{"reference": p.Reference, "candidate": p.Candidate} {
			rows, err := pairRows(screen.Text)
			if err != nil {
				t.Errorf("%s %s: %v", p.ID, side, err)
			} else if fmt.Sprint(rows) != fmt.Sprint(screen.Rows) {
				t.Errorf("%s %s: rows do not match text", p.ID, side)
			}
		}
	}
	if len(seen) != 2*len(pairScenes) {
		t.Errorf("%d pairs, want %d", len(seen), 2*len(pairScenes))
	}
}

// The comparer must be able to fail: each kind of difference, alone, is found
// and named.
func TestPresentationPairsComparerNamesEachKind(t *testing.T) {
	const ref = "\x1b[31mOne two\x1b[0m\r\n\r\nthree\r\n"
	for _, tc := range []struct {
		kind, cand string
	}{
		{"", ref},
		{"", "\x1b[31mOne\x1b[0m \x1b[31mtwo\x1b[0m\r\n\r\nthree\r\n"}, // an unpainted space looks the same
		{"color", "\x1b[33mOne two\x1b[0m\r\n\r\nthree\r\n"},
		{"color", "\x1b[31mOne tw\x1b[0mo\r\n\r\nthree\r\n"},
		{"missing-blank-line", "\x1b[31mOne two\x1b[0m\r\nthree\r\n"},
		{"extra-blank-line", ref + "\r\n"},
		{"missing-line", "\x1b[31mOne two\x1b[0m\r\n\r\n"},
		{"extra-line", ref + "four\r\n"},
		{"indent", "\x1b[31mOne two\x1b[0m\r\n\r\n three\r\n"},
		{"trailing-space", "\x1b[31mOne two\x1b[0m\r\n\r\nthree \r\n"},
		{"letter-case", "\x1b[31mOne two\x1b[0m\r\n\r\nThree\r\n"},
		{"missing-text", "\x1b[31mOne\x1b[0m\r\n\r\nthree\r\n"},
		{"added-text", "\x1b[31mOne two\x1b[0m\r\n\r\nthree (glowing)\r\n"},
	} {
		a, err := pairRows(ref)
		if err != nil {
			t.Fatal(err)
		}
		b, err := pairRows(tc.cand)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(pairKindSet(comparePairRows(a, b)), " "); got != tc.kind {
			t.Errorf("%q: %q, want %q", tc.cand, got, tc.kind)
		}
	}
	for _, bad := range []string{"no ending", "bare\nfeed\r\n", "\x1b[31mopen\r\n", "\x1b[1mbold\x1b[0m\r\n", "caf\xe9\r\n"} {
		if _, err := pairRows(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// What a live stream publishes for the same scenes, end to end. The capture
// lane may repaint and respace the helpers' text, so only the printed
// characters are held here, in order; -v lists how the published screen still
// differs from the game's.
func TestPresentationPairsLiveStreamKeepsContent(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	// Health no fixture has: a prompt pass sends real vitals of its own.
	const fence = `{"hp":987654,"maxhp":987654,"mp":0,"maxmp":0,"mv":0,"maxmv":0}`
	printed := func(text string) string {
		return strings.Join(strings.Fields(mudcastSanitize(text)), " ")
	}
	for _, scene := range pairScenes {
		t.Run(scene.id, func(t *testing.T) {
			_, want := scene.play(newPairStage(t, false))

			hub := newMockMUDcastHub(t, 1)
			SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
			st := newPairStage(t, false)
			s := st.seats[scene.seat]
			t.Cleanup(s.closeMUDcast)
			s.EnableGMCP()
			drainQueued(t, s)
			s.HandleGMCP("MUDcast.Pair", `{}`)
			waitForGMCP(t, s, "MUDcast.PairCode")
			waitForGMCP(t, s, "MUDcast.Status")
			drainQueued(t, s)
			s.mudcast.mu.Lock()
			s.mudcast.sharing = MUDcastSharing{Combat: true, Prompt: true, Equipment: true, Inventory: true}
			s.mudcast.mu.Unlock()
			st.live = true

			// Frames arrive in order, so the scene is complete at the fence.
			ref, _ := scene.play(st)
			s.forwardMUDcastGMCP("Char.Vitals", fence)
			var got strings.Builder
			waitUntilMUDcast(t, "the fence at the hub", func() bool {
				got.Reset()
				for _, f := range hub.framesSnapshot() {
					if strings.Contains(string(f.Data), "987654") {
						return true
					}
					var text string
					if f.Code == mudcast.CodeOutput && json.Unmarshal(f.Data, &text) == nil {
						got.WriteString(text)
					}
				}
				return false
			})
			if printed(got.String()) != printed(want) {
				t.Fatalf("published %q\nwant the characters of %q", got.String(), want)
			}
			a, err := pairRows(ref + "\r\n")
			if err != nil {
				t.Fatal(err)
			}
			b, err := pairRows(got.String())
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("published screen differs from the game's in: %q", pairKindSet(comparePairRows(a, b)))
		})
	}
}
