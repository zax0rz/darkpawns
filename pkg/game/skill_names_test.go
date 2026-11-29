package game

import (
	"testing"

	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

// newNameTableLearner builds the fixture improve_skill needs: a player with the
// skill set and WIS+INT high enough to pass C's number(1,200) gate
// (src/act.other.c:1716). CopyBaseAttributes is what makes a Stats write
// effective — NewPlayer already froze a copy.
func newNameTableLearner(skill string) *Player {
	ch := NewPlayer(1, "Learner", 1001)
	ch.Stats.Wis, ch.Stats.Int = 100, 100
	ch.CopyBaseAttributes()
	ch.SetSkill(skill, 50)
	return ch
}

// TestImproveSkillMessageUsesCSpellNames runs the whole spells[] catalog:
// improve_skill prints spells[skill] (src/act.other.c:1721), so every entry's
// line must carry C's text, not Go's storage key. The play lab caught the case
// a player meets early — "Your skill in strike improves." where C says "strike
// of revenge" (spells[155], src/spell_parser.c:180) — but the same key-shaped
// text leaked for every entry whose storage key differs from its name.
func TestImproveSkillMessageUsesCSpellNames(t *testing.T) {
	// A seed whose improveSkillMessage draws land newpercent == 3, the only
	// case that prints.
	gate := newNameTableLearner(SkillKick).GetWis() + newNameTableLearner(SkillKick).GetInt()
	seed := uint32(0)
	for s := uint32(1); s < 50000 && seed == 0; s++ {
		dprng.ResetStream(s)
		if dprng.Number(1, 200) <= gate && dprng.Number(1, 3) == 3 {
			seed = s
		}
	}
	if seed == 0 {
		t.Fatalf("no seed in 1..49999 prints the improve line (gate %d)", gate)
	}

	checked := 0
	for num := 0; num < spells.SkillCatalogSize(); num++ {
		name := spells.GetSpellName(num)
		if name == "" {
			continue
		}
		key := SkillStorageName(num)
		ch := newNameTableLearner(key)

		dprng.ResetStream(seed)
		got := improveSkillMessage(ch, key)
		want := "Your skill in " + name + " improves.\r\n"
		if got != want {
			t.Errorf("spells[%d] (%s): improve line = %q, want %q", num, key, got, want)
		}
		checked++
	}
	if checked < 150 {
		t.Fatalf("only %d catalog entries checked; the table should cover the whole spells[]", checked)
	}
}
