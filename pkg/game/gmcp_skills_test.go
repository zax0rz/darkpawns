package game

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The golden manifest is one SHA-256 per (class, level, skills, colour) over
// the RenderSkillList text for 0, 1 and 5 practice sessions, captured from
// the code before the list and GMCP's Char.Skills share one walk.

type goldenCase struct {
	class, level, pattern, color int
}

var goldenLevels = []int{1, 7, 12, 20, 34}

func goldenPlayer(c goldenCase, practices int) *Player {
	p := NewPlayer(1, "Golden", 1001)
	p.SetClass(c.class)
	p.SetLevel(c.level)
	p.SetPractices(practices)
	if c.color != 0 {
		p.SetPlrFlag(PrfColor1, true)
		p.SetPlrFlag(PrfColor2, true)
	}
	if c.pattern != 0 {
		for num := 1; num < skillCatalogSize() && num < cSkillListMaxSkills; num++ {
			p.SetSkill(SkillStorageName(num), (num*7)%101)
		}
	}
	return p
}

func goldenLabel(c goldenCase) string {
	return fmt.Sprintf("class=%d level=%d pattern=%d color=%d", c.class, c.level, c.pattern, c.color)
}

// parseSkillLine reads one list_skills line the way C wrote it:
// "%-20s %s %s\r\n" with how_good's leading space and, when the mana cost is
// non-zero, "( CCRED %d mana|psi pts CCNRM )".
func parseSkillLine(line string) (name, how string, cost int, unit string, ok bool) {
	const ansiRed, ansiReset = "\x1b[31m", "\x1b[0m"
	// "%-20s %s %s": the name (padded to 20, or longer), a space, then
	// how_good's own leading space, so the line holds "  (" exactly once.
	at := strings.Index(line, "  (")
	if len(line) < 23 || at < 1 {
		return
	}
	name, rest := strings.TrimRight(line[:at], " "), line[at+1:]
	how, rest, found := strings.Cut(rest[2:], ")")
	if !found {
		return
	}
	if rest == " " {
		return name, how, 0, "", true
	}
	if !strings.HasPrefix(rest, " ( ") {
		return
	}
	rest = strings.TrimPrefix(rest[3:], ansiRed)
	digits, tail, found := strings.Cut(rest, " ")
	cost, err := strconv.Atoi(digits)
	if !found || err != nil {
		return
	}
	tail = strings.ReplaceAll(tail, ansiReset, "")
	unit = strings.TrimSuffix(tail, " )")
	if unit != "mana" && unit != "psi pts" {
		return
	}
	return name, how, cost, unit, true
}

func TestSkillListTextMatchesGoldenBeforeSharedWalk(t *testing.T) {
	file, err := os.Open("testdata/practice_list_golden.sha256")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	want := make(map[string]string)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "#") {
			continue
		}
		label, sum, ok := strings.Cut(scanner.Text(), "  ")
		if !ok {
			t.Fatalf("bad golden line %q", scanner.Text())
		}
		want[label] = sum
	}
	seen := 0
	for class := 0; class < 12; class++ {
		for _, level := range goldenLevels {
			for pattern := 0; pattern < 2; pattern++ {
				for color := 0; color < 2; color++ {
					c := goldenCase{class, level, pattern, color}
					h := sha256.New()
					for _, practices := range []int{0, 1, 5} {
						fmt.Fprintf(h, " practices=%d\n%s", practices, RenderSkillList(goldenPlayer(c, practices)))
					}
					got := hex.EncodeToString(h.Sum(nil))
					if want[goldenLabel(c)] != got {
						t.Errorf("%s: practice text changed:\n got %s\nwant %s", goldenLabel(c), got, want[goldenLabel(c)])
					}
					seen++
				}
			}
		}
	}
	if seen != len(want) {
		t.Fatalf("checked %d cases, manifest has %d", seen, len(want))
	}
}

// TestSkillListTextLiterals pins a few whole lists a reader can check against
// src/spec_procs.c list_skills by eye.
func TestSkillListTextLiterals(t *testing.T) {
	tests := []struct {
		class, level, color, practices int
		want                           string
	}{
		{ClassWarrior, 1, 0, 0, "You have no practice sessions remaining.\r\nYou know of the following skills:\r\nkick                  (poor) \r\n"},
		{ClassPsionic, 7, 1, 1, "You have 1 practice session remaining.\r\nYou know of the following arts:\r\n" +
			"adrenaline boost      (MASTER) ( \x1b[31m35 psi pts\x1b[0m )\r\n" +
			"chameleon             (poor) ( \x1b[31m45 psi pts\x1b[0m )\r\n" +
			"flesh alter           (fair) \r\n" +
			"lesser perception     (good) ( \x1b[31m36 psi pts\x1b[0m )\r\n" +
			"mind attack           (superb) ( \x1b[31m53 psi pts\x1b[0m )\r\n" +
			"mind poke             (poor) ( \x1b[31m15 psi pts\x1b[0m )\r\n" +
			"mindsight             (very good) ( \x1b[31m67 psi pts\x1b[0m )\r\n" +
			"psychic shield        (awful) ( \x1b[31m25 psi pts\x1b[0m )\r\n"},
	}
	for _, tt := range tests {
		c := goldenCase{tt.class, tt.level, 1, tt.color}
		if got := RenderSkillList(goldenPlayer(c, tt.practices)); got != tt.want {
			t.Errorf("class %d level %d:\n got %q\nwant %q", tt.class, tt.level, got, tt.want)
		}
	}
}

// TestSkillListStateEqualsText parses the practice text and requires the
// structured state to carry exactly what the lines say — including the lines
// printed before an **OVERFLOW** stop and none after it.
func TestSkillListStateEqualsText(t *testing.T) {
	overflow, empty, withCost := 0, 0, 0
	for class := 0; class < 12; class++ {
		for _, level := range goldenLevels {
			for pattern := 0; pattern < 2; pattern++ {
				for color := 0; color < 2; color++ {
					for _, practices := range []int{0, 1, 5} {
						c := goldenCase{class, level, pattern, color}
						p := goldenPlayer(c, practices)
						text := RenderSkillList(p)
						state := SkillListState(p)
						head, body, _ := strings.Cut(text, ":\r\n")
						var wantHead string
						if practices == 0 {
							wantHead = "You have no practice sessions remaining.\r\nYou know of the following " + SplSkl(class) + "s"
						} else {
							wantHead = fmt.Sprintf("You have %d practice session%s remaining.\r\nYou know of the following %ss", practices, map[bool]string{true: "", false: "s"}[practices == 1], SplSkl(class))
						}
						if head != wantHead || state.Practices != practices || state.Kind != SplSkl(class) {
							t.Fatalf("%s practices=%d: header %q state %+v", goldenLabel(c), practices, head, state)
						}
						if strings.Contains(body, "**OVERFLOW**") {
							overflow++
							body, _, _ = strings.Cut(body, "**OVERFLOW**")
						}
						if state.Skills == nil {
							t.Fatalf("%s practices=%d: skills is null", goldenLabel(c), practices)
						}
						lines := strings.Split(strings.TrimSuffix(body, "\r\n"), "\r\n")
						if body == "" {
							lines, empty = nil, empty+1
						}
						if len(lines) != len(state.Skills) {
							t.Fatalf("%s practices=%d: %d text lines, %d entries\n%q", goldenLabel(c), practices, len(lines), len(state.Skills), body)
						}
						for i, line := range lines {
							name, how, cost, unit, ok := parseSkillLine(line)
							if !ok {
								t.Fatalf("%s: unparsable line %q", goldenLabel(c), line)
							}
							e := state.Skills[i]
							if cost != 0 {
								withCost++
							}
							if e.Name != name || e.Proficiency != how || e.Cost != cost || e.CostUnit != unit {
								t.Fatalf("%s: line %q vs entry %+v", goldenLabel(c), line, e)
							}
						}
					}
				}
			}
		}
	}
	if overflow == 0 || withCost == 0 {
		t.Fatalf("the matrix reached overflow %d times and a cost column %d times; it must reach both", overflow, withCost)
	}
	t.Logf("overflow cases %d, lines with a cost %d, empty lists %d", overflow, withCost, empty)
}

// TestSkillListStateNeverSendsPercent: every numeric skill is set to a value
// that is not a word, and no entry may carry it.
func TestSkillListStateNeverSendsPercent(t *testing.T) {
	p := NewPlayer(1, "Mum", 1001)
	p.SetClass(ClassMageUser)
	p.SetLevel(34)
	for num := 1; num < skillCatalogSize() && num < cSkillListMaxSkills; num++ {
		p.SetSkill(SkillStorageName(num), 3)
	}
	state := SkillListState(p)
	if len(state.Skills) == 0 {
		t.Fatal("no skills listed")
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"percent", "pct", "\"level\":", "value"} {
		if strings.Contains(strings.ToLower(string(raw)), banned) {
			t.Fatalf("payload leaks %q: %s", banned, raw)
		}
	}
	for _, e := range state.Skills {
		one, _ := json.Marshal(e)
		if e.Proficiency == "" || strings.ContainsAny(e.Proficiency, "0123456789") {
			t.Fatalf("proficiency is not a bare word: %s", one)
		}
		// The only number an entry may carry is the cost its line shows.
		if e.Cost == 0 && strings.ContainsAny(string(one), "0123456789") {
			t.Fatalf("entry carries a number without a cost: %s", one)
		}
		if e.Cost != 0 && !strings.Contains(string(one), strconv.Itoa(e.Cost)) {
			t.Fatalf("cost missing: %s", one)
		}
	}
	// "skills" is an array whether or not anything is listed.
	if !strings.Contains(string(raw), `"skills":[`) {
		t.Fatalf("skills is not an array: %s", raw)
	}
}
