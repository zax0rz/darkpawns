package game

import (
	"bytes"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

// TestMobInstanceSpellAffectGates pins real *MobInstance interactions with
// spells.MagAffects (src/magic.c:1033-1040,1387-1419; src/handler.c:460-469):
//  1. Casting infravision on a mob without innate AFF_INFRAVISION (Shadow #21217,
//     mask 131112 = AFF_DODGE|AFF_SENSE_LIFE|AFF_DETECT_INVIS) succeeds and
//     accumulates on recast instead of tripping the innate-affect gate.
//  2. Casting infravision on a mob with innate AFF_INFRAVISION refuses with
//     NOEFFECT and adds no affect record.
//  3. Recasting a non-accumulating stat-only spell (armor) on a mob refuses
//     with NOEFFECT because MobInstance implements HasSpellAffect.
func TestMobInstanceSpellAffectGates(t *testing.T) {
	newCaster := func() (*Player, *bytes.Buffer) {
		var buf bytes.Buffer
		p := NewPlayer(1, "Caster", 8105)
		p.Level = 30
		p.entryTextSink = func(msg string) { buf.WriteString(msg) }
		return p, &buf
	}

	t.Run("infravision applies and accumulates on Shadow-flagged mob", func(t *testing.T) {
		caster, buf := newCaster()
		proto := &parser.Mob{
			VNum:        21217,
			ShortDesc:   "Shadow the thief guildmaster",
			Sex:         2,
			Level:       30,
			AffectFlags: []string{"DETECT_INVIS", "SENSE_LIFE", "DODGE"},
		}
		mob := NewMob(proto, 8105)

		if mob.HasSpellAffect(spells.SpellInfravision) {
			t.Fatal("mob unexpectedly has SpellInfravision before cast")
		}

		spells.MagAffects(1, caster, mob, spells.SpellInfravision, 0, nil)
		out := buf.String()
		if strings.Contains(out, "Nothing seems to happen.") {
			t.Fatalf("first cast infravision failed with NOEFFECT: %q", out)
		}
		if !strings.Contains(out, "With a light touch, you bestow the magick into her eyes.") {
			t.Fatalf("first cast missing caster line: %q", out)
		}
		if !mob.IsAffected(affInfravision) || !mob.HasSpellAffect(spells.SpellInfravision) {
			t.Fatalf("mob missing infravision affect after first cast (IsAffected=%v, HasSpellAffect=%v)",
				mob.IsAffected(affInfravision), mob.HasSpellAffect(spells.SpellInfravision))
		}

		// Recasting an accumulating spell on a mob must succeed via HasSpellAffect.
		buf.Reset()
		spells.MagAffects(1, caster, mob, spells.SpellInfravision, 0, nil)
		out = buf.String()
		if strings.Contains(out, "Nothing seems to happen.") {
			t.Fatalf("second cast infravision failed with NOEFFECT: %q", out)
		}
		if len(mob.OrderedAffects()) != 1 || mob.OrderedAffects()[0].Duration != 26 {
			t.Fatalf("expected joined infravision duration 26, got %+v", mob.OrderedAffects())
		}

		mob.RemoveAffectBySpell(spells.SpellInfravision)
		if mob.HasSpellAffect(spells.SpellInfravision) {
			t.Fatal("mob still reports HasSpellAffect after RemoveAffectBySpell")
		}
	})

	t.Run("innate infravision mob refuses without adding affect", func(t *testing.T) {
		caster, buf := newCaster()
		proto := &parser.Mob{
			VNum:        21217,
			ShortDesc:   "Inframob",
			Level:       30,
			AffectFlags: []string{"INFRAVISION"},
		}
		mob := NewMob(proto, 8105)

		spells.MagAffects(1, caster, mob, spells.SpellInfravision, 0, nil)
		if got := buf.String(); got != "Nothing seems to happen.\r\n" {
			t.Fatalf("innate infravision mob caster = %q, want NOEFFECT", got)
		}
		if len(mob.OrderedAffects()) != 0 {
			t.Fatalf("innate infravision mob gained affects: %+v", mob.OrderedAffects())
		}
	})

	t.Run("non-accumulating armor refuses recast on mob", func(t *testing.T) {
		caster, buf := newCaster()
		mob := NewMob(&parser.Mob{VNum: 16303, ShortDesc: "a trainee", Level: 10}, 8105)

		spells.MagAffects(10, caster, mob, spells.SpellArmor, 0, nil)
		if !mob.HasSpellAffect(spells.SpellArmor) {
			t.Fatal("mob missing armor affect after first cast")
		}

		buf.Reset()
		spells.MagAffects(10, caster, mob, spells.SpellArmor, 0, nil)
		if got := buf.String(); got != "Nothing seems to happen.\r\n" {
			t.Fatalf("recast armor on mob = %q, want NOEFFECT", got)
		}
		if len(mob.OrderedAffects()) != 1 {
			t.Fatalf("recast armor stacked on mob: %d affects", len(mob.OrderedAffects()))
		}
	})

	t.Run("armor sets AFF_NOTHING blocking bless until armor ends", func(t *testing.T) {
		caster, buf := newCaster()
		mob := NewMob(&parser.Mob{VNum: 16303, ShortDesc: "a trainee", Level: 10}, 8105)

		spells.MagAffects(10, caster, mob, spells.SpellArmor, 0, nil)
		if !mob.IsAffected(affNothing) {
			t.Fatal("mob missing AFF_NOTHING bit after armor")
		}

		// Cross-spell NPC gate (magic.c:1387-1394): armor set AFF_NOTHING, so
		// bless (!affected_by_spell(mob, SPELL_BLESS)) must fail with NOEFFECT.
		buf.Reset()
		spells.MagAffects(10, caster, mob, spells.SpellBless, 0, nil)
		if got := buf.String(); got != "Nothing seems to happen.\r\n" {
			t.Fatalf("bless after armor on mob = %q, want NOEFFECT", got)
		}
		if mob.HasSpellAffect(spells.SpellBless) {
			t.Fatal("bless unexpectedly applied while armor held AFF_NOTHING")
		}

		// Removing the last AFF_NOTHING affect clears bit 32 (affect_remove + affect_total).
		mob.RemoveAffectBySpell(spells.SpellArmor)
		if mob.IsAffected(affNothing) {
			t.Fatal("mob still has AFF_NOTHING after removing armor")
		}

		// Now bless succeeds and sets two AFF_NOTHING records (hitroll + saving_spell).
		buf.Reset()
		spells.MagAffects(10, caster, mob, spells.SpellBless, 0, nil)
		if strings.Contains(buf.String(), "Nothing seems to happen.") {
			t.Fatalf("bless after armor removal failed with NOEFFECT: %q", buf.String())
		}
		if !mob.IsAffected(affNothing) {
			t.Fatal("mob missing AFF_NOTHING after bless")
		}
		affects := mob.OrderedAffects()
		if len(affects) != 2 {
			t.Fatalf("expected 2 bless affect records, got %d", len(affects))
		}

		// Removing one of two AFF_NOTHING records keeps bit 32 set; removing the last clears it.
		mob.RemoveAffectRecord(affects[0])
		if !mob.IsAffected(affNothing) {
			t.Fatal("AFF_NOTHING cleared while second bless record still active")
		}
		mob.RemoveAffectRecord(affects[1])
		if mob.IsAffected(affNothing) {
			t.Fatal("AFF_NOTHING remained set after last bless record removed")
		}
	})

	t.Run("player AFF_NOTHING clears on removal and is never persisted in p.Affects", func(t *testing.T) {
		caster, _ := newCaster()
		target := NewPlayer(2, "Target", 8105)
		target.Level = 10

		spells.MagAffects(10, caster, target, spells.SpellArmor, 0, nil)
		if !target.IsAffected(affNothing) {
			t.Fatal("player missing AFF_NOTHING while armor is active")
		}
		if target.Affects&(1<<affNothing) != 0 {
			t.Fatalf("player permanent Affects mask polluted with AFF_NOTHING: %#x", target.Affects)
		}

		raw, err := SerializePlayer(target)
		if err != nil {
			t.Fatalf("SerializePlayer: %v", err)
		}
		restored, err := DeserializePlayer(raw)
		if err != nil {
			t.Fatalf("DeserializePlayer: %v", err)
		}
		if restored.Affects&(1<<affNothing) != 0 {
			t.Fatalf("restored player permanent Affects mask has AFF_NOTHING: %#x", restored.Affects)
		}
		if !restored.IsAffected(affNothing) {
			t.Fatal("restored player missing AFF_NOTHING from active armor affect")
		}

		restored.RemoveAffectBySpell(spells.SpellArmor)
		if restored.IsAffected(affNothing) {
			t.Fatal("restored player still has AFF_NOTHING after removing armor")
		}
	})
}
