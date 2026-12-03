package spells

import (
	"reflect"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/engine"
)

// affectMsgChar records messages and satisfies every interface magAffectsApply
// and its message helpers require for PC-shaped actors.
type affectMsgChar struct {
	name         string
	sex          int
	level        int
	class        int
	room         int
	alignment    int
	npc          bool
	mobFlags     uint64
	position     int
	affectedBits uint64
	affects      []*engine.Affect
	messages     []string
}

func (m *affectMsgChar) SendMessage(msg string)   { m.messages = append(m.messages, msg) }
func (m *affectMsgChar) GetName() string          { return m.name }
func (m *affectMsgChar) GetSex() int              { return m.sex }
func (m *affectMsgChar) GetLevel() int            { return m.level }
func (m *affectMsgChar) GetClass() int            { return m.class }
func (m *affectMsgChar) GetRoomVNum() int         { return m.room }
func (m *affectMsgChar) GetAlignment() int        { return m.alignment }
func (m *affectMsgChar) IsNPC() bool              { return m.npc }
func (m *affectMsgChar) HasMobFlag(f uint64) bool { return m.mobFlags&f != 0 }
func (m *affectMsgChar) GetPosition() int         { return m.position }
func (m *affectMsgChar) SetPosition(pos int)      { m.position = pos }
func (m *affectMsgChar) AddAffect(a *engine.Affect) {
	if a != nil {
		m.affects = append(m.affects, a)
	}
}

func (m *affectMsgChar) JoinAffect(a *engine.Affect, addDuration, addMagnitude bool) {
	m.AddAffect(a)
}

func (m *affectMsgChar) HasSpellAffect(spellID int) bool {
	for _, af := range m.affects {
		if af != nil && af.SpellID == spellID {
			return true
		}
	}
	return false
}

func (m *affectMsgChar) IsAffected(bit int) bool {
	return m.affectedBits&(1<<uint(bit)) != 0
}

func (m *affectMsgChar) GetFlags() uint64 { return m.affectedBits }

// affectMsgWorld is a roomIterable world that captures room-audience sends.
type affectMsgWorld struct {
	rooms map[int][]any
}

func (w *affectMsgWorld) ForEachPlayerInRoomInterface(room int, fn func(any)) {
	for _, p := range w.rooms[room] {
		fn(p)
	}
}

func (w *affectMsgWorld) ForEachMobInRoomInterface(room int, fn func(any)) {}

func (w *affectMsgWorld) GetAllCharsInRoom(room int) []any { return w.rooms[room] }

func (w *affectMsgWorld) SpellActToRoom(actor, target any, format string, hideInvisible bool) bool {
	return testActWorld{roomChars: w.GetAllCharsInRoom}.SpellActToRoom(actor, target, format, hideInvisible)
}

func (w *affectMsgWorld) SpellActNotVict(actor, target any, format string, hideInvisible bool) bool {
	return testActWorld{roomChars: w.GetAllCharsInRoom}.SpellActNotVict(actor, target, format, hideInvisible)
}

func (w *affectMsgWorld) SpellActToVictim(caster, victim any, format string) bool {
	return testActWorld{}.SpellActToVictim(caster, victim, format)
}

func newAffectMsgWorld(chars ...*affectMsgChar) *affectMsgWorld {
	w := &affectMsgWorld{rooms: map[int][]any{}}
	for _, c := range chars {
		w.rooms[c.room] = append(w.rooms[c.room], c)
	}
	return w
}

func newAffectMale(name string, room int) *affectMsgChar {
	return &affectMsgChar{name: name, sex: 0, level: 20, class: 0, room: room, position: 8}
}

// TestMagAffectsMessages_SelfTarget proves the to_vict bytes C mag_affects
// sends when the drinker/caster is also the victim (quaff/recite-self shape:
// to_self never fires). Source of truth: src/magic.c per-spell to_vict strings.
func TestMagAffectsMessages_SelfTarget(t *testing.T) {
	cases := []struct {
		name     string
		spellNum int
		level    int
		want     []string
	}{
		{"chill touch", SpellChillTouch, 20, []string{"You feel your strength wither!\r\n"}},
		{"bless", SpellBless, 20, []string{"You feel righteous.\r\n"}},
		{"armor", SpellArmor, 20, []string{"You feel someone protecting you.\r\n"}},
		{"detect invis", SpellDetectInvis, 20, []string{"Your eyes tingle.\r\n"}},
		{"detect magic", SpellDetectMagic, 20, []string{"Your eyes tingle.\r\n"}},
		{"detect align", SpellDetectAlign, 20, []string{"Your eyes tingle.\r\n"}},
		{"know align", SpellKnowAlign, 20, []string{"Like a physical blow, emotions of others wash over you.\r\n"}},
		{"slow", SpellSlow, 20, []string{"You feel the world speed up around you.\r\n"}},
		{"dream travel", SpellDreamTravel, 20, []string{"You feel the power of the Dream Lords surround you.\r\n"}},
		{"water breathe", SpellWaterBreathe, 20, []string{"You feel your breath become colder.\r\n"}},
		{"invisible", SpellInvisible, 20, []string{"You vanish.\r\n"}},
		{"transparency", SpellTransparency, 20, []string{"Your skin turns transparent.\r\n"}},
		{"fly", SpellFly, 20, []string{"Your feet rise off the ground!\r\n"}},
		{"levitate", SpellLevitate, 20, []string{"Your feet rise off the ground!\r\n"}},
		{"strength", SpellStrength, 20, []string{"You feel stronger!\r\n"}},
		{"adrenaline", SpellAdrenaline, 20, []string{"You feel stronger!\r\n"}},
		{"sense life", SpellSenseLife, 20, []string{"Your feel your awareness improve.\r\n"}},
		{"waterwalk", SpellWaterwalk, 20, []string{"You feel webbing between your toes.\r\n"}},
		{"change density", SpellChangeDensity, 20, []string{"Your molecular density shifts.\r\n"}},
		{"chameleon", SpellChameleon, 20, []string{"You blend into the surroundings.\r\n"}},
		{"metalskin", SpellMetalskin, 20, []string{"Your skin turns metallic!\r\n"}},
		{"invulnerability", SpellInvulnerability, 20, []string{"A globe of protection appears around you!\r\n"}},
		{"psyshield", SpellPsyshield, 20, []string{"You feel a shield of energy form around you.\r\n"}},
		{"great percept", SpellGreatPercept, 20, []string{"Your eyes glow briefly.\r\n"}},
		{"less percept", SpellLessPercept, 20, []string{"Your eyes glow briefly.\r\n"}},
		{"intellect", SpellIntellect, 20, []string{"Your head clears and you realize some of the secrets of life!\r\n"}},
		{"mind bar", SpellMindBar, 20, []string{"Suddenly, your mind numbs and you feel somewhat impaired.\r\n"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			self := newAffectMale("Mordecai", 8162)
			magAffectsApply(tc.level, self, self, tc.spellNum, false, 0, nil)
			if !reflect.DeepEqual(self.messages, tc.want) {
				t.Errorf("self-cast %s messages = %q, want %q", tc.name, self.messages, tc.want)
			}
		})
	}
}

// TestMagPointsMessages pins the direct, victim, and room bytes from
// src/magic.c:1754-1824. The room acts use TO_NOTVICT, so both caster and
// healed character are excluded while another player receives the line.
func TestMagPointsMessages(t *testing.T) {
	cases := []struct {
		name        string
		spellNum    int
		casterClass int
		victim      []string
		observer    []string
	}{
		{"cure light", SpellCureLight, 0, []string{"You feel better.\r\n"}, []string{"Barnaby's wounds glow and mend themselves.\r\n"}},
		{"cure critic", SpellCureCritic, 0, []string{"You feel a lot better!\r\n"}, []string{"Barnaby's wounds glow and mend themselves.\r\n"}},
		{"heal", SpellHeal, 0, []string{"A warm feeling floods your body.\r\n"}, []string{"Barnaby's wounds glow and mend themselves.\r\n"}},
		{"mass heal", SpellMassHeal, 0, []string{"A warm feeling floods your body.\r\n"}, []string{"Barnaby's wounds glow and mend themselves.\r\n"}},
		{"cell adjustment", SpellCellAdjustment, 0, []string{"A warm feeling floods your body.\r\n"}, []string{"Barnaby's wounds glow and mend themselves.\r\n"}},
		{"vitality", SpellVitality, 0, []string{"You feel vitalized!\r\n"}, nil},
		{"invigorate", SpellInvigorate, 0, []string{"You feel invigorated!\r\n"}, nil},
		{"psionic heal", SpellHeal, 9, []string{"You focus your mind on healing your body..\r\n", "Your wounds mend themselves!\r\n"}, nil},
		{"psionic cell adjustment", SpellCellAdjustment, 9, []string{"You focus your mind on healing your body..\r\n", "Your wounds mend themselves!\r\n"}, nil},
		{"lay hands", SpellLayHands, 0, []string{"Your wounds start to heal beneath Castero's hands!\r\n"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caster := newAffectMale("Castero", 8162)
			caster.class = tc.casterClass
			victim := newAffectMale("Barnaby", 8162)
			observer := newAffectMale("Observe", 8162)
			world := newAffectMsgWorld(caster, victim, observer)
			MagPoints(20, caster, victim, tc.spellNum, int(SaveSpell), world)
			if !reflect.DeepEqual(victim.messages, tc.victim) {
				t.Errorf("victim messages = %q, want %q", victim.messages, tc.victim)
			}
			if !reflect.DeepEqual(observer.messages, tc.observer) {
				t.Errorf("observer messages = %q, want %q", observer.messages, tc.observer)
			}
			if len(caster.messages) != 0 {
				t.Errorf("caster messages = %q, want none for TO_NOTVICT/TO_VICT", caster.messages)
			}
		})
	}
}

func TestMagMassesSmokescreenMessages(t *testing.T) {
	originalSaveRoll := magAffectsSaveRoll
	magAffectsSaveRoll = func(any, int) bool { return false }
	t.Cleanup(func() { magAffectsSaveRoll = originalSaveRoll })

	caster := newAffectMale("Castero", 8162)
	victim := newAffectMale("Barnaby", 8162)
	observer := newAffectMale("Observe", 8162)
	world := newAffectMsgWorld(caster, victim, observer)

	MagMasses(20, caster, SpellSmokescreen, int(SaveSpell), world)

	if !reflect.DeepEqual(caster.messages, []string{"As you quickly mumble the incantation a cloud of thick, acrid black smoke forms around you.\r\n"}) {
		t.Errorf("caster messages = %q", caster.messages)
	}
	wantRoom := "Suddenly, a cloud of thick, acrid black smoke appears, obscuring your view of Castero!\r\n"
	if !reflect.DeepEqual(victim.messages, []string{wantRoom}) {
		t.Errorf("victim messages = %q, want room announcement", victim.messages)
	}
	if !reflect.DeepEqual(observer.messages, []string{wantRoom}) {
		t.Errorf("observer messages = %q, want room announcement", observer.messages)
	}
	if caster.HasSpellAffect(SpellSmokescreen) {
		t.Error("caster received the room-only smokescreen affect")
	}
	if !victim.HasSpellAffect(SpellSmokescreen) {
		t.Error("non-grouped victim did not receive the smokescreen affect")
	}
	if !observer.HasSpellAffect(SpellSmokescreen) {
		t.Error("non-grouped observer did not receive the smokescreen affect")
	}
}

// TestMagAffectsMessages_CastOnOther proves the to_self dispatch gate: when
// ch != victim the caster receives the to_self line with $M/$S resolved from
// the victim, and the victim still receives to_vict (magic.c:1414-1419).
func TestMagAffectsMessages_CastOnOther(t *testing.T) {
	cases := []struct {
		name       string
		spellNum   int
		wantCaster []string
		wantVictim []string
	}{
		{"chill touch", SpellChillTouch, []string{"Summoning the forces of magick, you press your icy hand against him.\r\n"}, []string{"You feel your strength wither!\r\n"}},
		{"bless", SpellBless, []string{"You bestow the blessing of your gods on him.\r\n"}, []string{"You feel righteous.\r\n"}},
		{"armor", SpellArmor, []string{"The magick protects him.\r\n"}, []string{"You feel someone protecting you.\r\n"}},
		{"detect invis", SpellDetectInvis, []string{"A streak of yellow light courses from your hand, washing over him!\r\n"}, []string{"Your eyes tingle.\r\n"}},
		{"detect magic", SpellDetectMagic, []string{"A streak blue light courses from your fingertips, washing over him!\r\n"}, []string{"Your eyes tingle.\r\n"}},
		{"infravision", SpellInfravision, []string{"With a light touch, you bestow the magick into his eyes.\r\n", "Barnaby's eyes glow red.\r\n"}, []string{"Your eyes glow red.\r\n"}},
		{"slow", SpellSlow, []string{"You send the forces of time against his!\r\n"}, []string{"You feel the world speed up around you.\r\n"}},
		{"fly", SpellFly, []string{"Like a falling feather, your magick floats toward him.\r\n", "Barnaby's feet rise off the ground!\r\n"}, []string{"Your feet rise off the ground!\r\n"}},
		{"strength", SpellStrength, []string{"Grabbing him, you feel a strong flow of magick course between you.\r\n"}, []string{"You feel stronger!\r\n"}},
		{"waterwalk", SpellWaterwalk, []string{"Your magic makes him light footed.\r\n"}, []string{"You feel webbing between your toes.\r\n"}},
		{"change density", SpellChangeDensity, []string{"You shift his molecular density.\r\n"}, []string{"Your molecular density shifts.\r\n"}},
		{"mind bar", SpellMindBar, []string{"You place a mental bar across his mind.\r\n"}, []string{"Suddenly, your mind numbs and you feel somewhat impaired.\r\n"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caster := newAffectMale("Castero", 8162)
			victim := newAffectMale("Barnaby", 8162)
			world := newAffectMsgWorld(caster, victim)
			magAffectsApply(20, caster, victim, tc.spellNum, false, 0, world)
			if !reflect.DeepEqual(caster.messages, tc.wantCaster) {
				t.Errorf("cast-on-other %s caster messages = %q, want %q", tc.name, caster.messages, tc.wantCaster)
			}
			if !reflect.DeepEqual(victim.messages, tc.wantVictim) {
				t.Errorf("cast-on-other %s victim messages = %q, want %q", tc.name, victim.messages, tc.wantVictim)
			}
		})
	}
}

// TestMagAffectsMessages_HasteToSelfQuirk pins the C quirk at magic.c:1046:
// haste's only message is a to_self line, so the caster sees "You feel your
// movement quicken!" when ch != victim and the victim sees nothing at all.
func TestMagAffectsMessages_HasteToSelfQuirk(t *testing.T) {
	caster := newAffectMale("Castero", 8162)
	victim := newAffectMale("Barnaby", 8162)
	world := newAffectMsgWorld(caster, victim)
	magAffectsApply(20, caster, victim, SpellHaste, false, 0, world)
	if !reflect.DeepEqual(caster.messages, []string{"You feel your movement quicken!\r\n"}) {
		t.Errorf("haste caster messages = %q, want the single to_self line", caster.messages)
	}
	if len(victim.messages) != 0 {
		t.Errorf("haste victim messages = %q, want none (C sends no to_vict for haste)", victim.messages)
	}

	self := newAffectMale("Mordecai", 8162)
	magAffectsApply(20, self, self, SpellHaste, false, 0, nil)
	if len(self.messages) != 0 {
		t.Errorf("self-haste messages = %q, want none (to_self is ch != victim only)", self.messages)
	}
}

// TestMagAffectsMessages_RoomAudience proves to_room bytes with $n and $m
// resolved from the victim, delivered to everyone in the room except the
// victim (C act(..., victim, ..., TO_ROOM)).
func TestMagAffectsMessages_RoomAudience(t *testing.T) {
	cases := []struct {
		name     string
		spellNum int
		want     string
	}{
		{"invisible", SpellInvisible, "Barnaby slowly fades out of existence.\r\n"},
		{"transparency", SpellTransparency, "Barnaby slowly fades out of existence.\r\n"},
		{"sanctuary neutral", SpellSanctuary, "Barnaby is surrounded by a white aura.\r\n"},
		{"fly", SpellFly, "Barnaby's feet rise off the ground!\r\n"},
		{"levitate", SpellLevitate, "Barnaby's feet rise off the ground!\r\n"},
		{"prot evil", SpellProtFromEvil, "A stream of silver light surges from Barnaby's fingertips, covering him!\r\n"},
		{"prot good", SpellProtFromGood, "A stream of silver light surges from Barnaby's fingertips, covering him!\r\n"},
		{"great percept", SpellGreatPercept, "Barnaby's eyes glow briefly.\r\n"},
		{"less percept", SpellLessPercept, "Barnaby's eyes glow briefly.\r\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caster := newAffectMale("Castero", 8162)
			victim := newAffectMale("Barnaby", 8162)
			observer := newAffectMale("Observe", 8162)
			world := newAffectMsgWorld(caster, victim, observer)
			magAffectsApply(20, caster, victim, tc.spellNum, false, 0, world)
			for _, msg := range observer.messages {
				if msg == tc.want {
					return
				}
			}
			t.Errorf("%s observer messages = %q, want to contain %q", tc.name, observer.messages, tc.want)
			// The victim is excluded from TO_ROOM.
			for _, msg := range victim.messages {
				if msg == tc.want {
					t.Errorf("%s victim also received room line %q", tc.name, msg)
				}
			}
		})
	}
}

// TestMagAffectsMessages_SanctuaryAlignment proves the IS_EVIL branch pair.
func TestMagAffectsMessages_SanctuaryAlignment(t *testing.T) {
	victim := newAffectMale("Barnaby", 8162)
	victim.alignment = -600
	magAffectsApply(20, victim, victim, SpellSanctuary, false, 0, nil)
	if !reflect.DeepEqual(victim.messages, []string{"A black aura momentarily surrounds you.\r\n"}) {
		t.Errorf("evil sanctuary to_vict = %q, want black aura", victim.messages)
	}
}

// TestMagAffectsMessages_SaveBranches proves the early-return bytes on the
// save-gated hostile affects (RNG is fixed by passing `saved` directly).
func TestMagAffectsMessages_SaveBranches(t *testing.T) {
	t.Run("curse saved sends NOEFFECT to the caster only", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		world := newAffectMsgWorld(caster, victim)
		magAffectsApply(20, caster, victim, SpellCurse, true, 0, world)
		if !reflect.DeepEqual(caster.messages, []string{"Nothing seems to happen.\r\n"}) {
			t.Errorf("saved curse caster = %q, want NOEFFECT", caster.messages)
		}
		if len(victim.messages) != 0 {
			t.Errorf("saved curse victim = %q, want silence", victim.messages)
		}
	})
	t.Run("curse unsaved full audiences", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		observer := newAffectMale("Observe", 8162)
		world := newAffectMsgWorld(caster, victim, observer)
		magAffectsApply(20, caster, victim, SpellCurse, false, 0, world)
		if !reflect.DeepEqual(victim.messages, []string{"You feel very uncomfortable.\r\n"}) {
			t.Errorf("curse victim = %q", victim.messages)
		}
		if !reflect.DeepEqual(observer.messages, []string{"Barnaby briefly glows red!\r\n"}) {
			t.Errorf("curse room = %q", observer.messages)
		}
		if !reflect.DeepEqual(caster.messages, []string{"A streak of red light courses from your hand!\r\n", "Barnaby briefly glows red!\r\n"}) {
			t.Errorf("curse caster = %q", caster.messages)
		}
	})
	t.Run("poison saved sends NOEFFECT to the caster", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		world := newAffectMsgWorld(caster, victim)
		magAffectsApply(20, caster, victim, SpellPoison, true, 0, world)
		if !reflect.DeepEqual(caster.messages, []string{"Nothing seems to happen.\r\n"}) {
			t.Errorf("saved poison caster = %q, want NOEFFECT", caster.messages)
		}
		if len(victim.messages) != 0 {
			t.Errorf("saved poison victim = %q, want silence", victim.messages)
		}
	})
	t.Run("poison unsaved full audiences", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		observer := newAffectMale("Observe", 8162)
		world := newAffectMsgWorld(caster, victim, observer)
		magAffectsApply(20, caster, victim, SpellPoison, false, 0, world)
		if !reflect.DeepEqual(victim.messages, []string{"You feel very sick.\r\n"}) {
			t.Errorf("poison victim = %q", victim.messages)
		}
		if !reflect.DeepEqual(observer.messages, []string{"Barnaby gets violently ill!\r\n"}) {
			t.Errorf("poison room = %q", observer.messages)
		}
		if !reflect.DeepEqual(caster.messages, []string{"Your tainted magick pulses towards him.\r\n", "Barnaby gets violently ill!\r\n"}) {
			t.Errorf("poison caster = %q", caster.messages)
		}
	})
	t.Run("blindness saved fade message", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		world := newAffectMsgWorld(caster, victim)
		magAffectsApply(20, caster, victim, SpellBlindness, true, 0, world)
		if !reflect.DeepEqual(caster.messages, []string{"Your magic fades, then dies out totally.\r\n"}) {
			t.Errorf("saved blindness caster = %q", caster.messages)
		}
	})
	t.Run("blindness unsaved full audiences", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		observer := newAffectMale("Observe", 8162)
		world := newAffectMsgWorld(caster, victim, observer)
		magAffectsApply(20, caster, victim, SpellBlindness, false, 0, world)
		if !reflect.DeepEqual(victim.messages, []string{"You have been blinded!\r\n"}) {
			t.Errorf("blindness victim = %q", victim.messages)
		}
		if !reflect.DeepEqual(observer.messages, []string{"Barnaby seems to be blinded!\r\n"}) {
			t.Errorf("blindness room = %q", observer.messages)
		}
		if !reflect.DeepEqual(caster.messages, []string{"A streak of blackness courses from your hand!\r\n", "Barnaby seems to be blinded!\r\n"}) {
			t.Errorf("blindness caster = %q", caster.messages)
		}
	})
	t.Run("sleep saved room-only shake head", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		observer := newAffectMale("Observe", 8162)
		world := newAffectMsgWorld(caster, victim, observer)
		magAffectsApply(20, caster, victim, SpellSleep, true, 0, world)
		if !reflect.DeepEqual(observer.messages, []string{"Barnaby shakes his head wearily, but then snaps out of it!\r\n"}) {
			t.Errorf("saved sleep room = %q", observer.messages)
		}
		if !reflect.DeepEqual(caster.messages, []string{"Barnaby shakes his head wearily, but then snaps out of it!\r\n"}) {
			t.Errorf("saved sleep caster = %q, want the room line (caster is in the room)", caster.messages)
		}
		if len(victim.messages) != 0 {
			t.Errorf("saved sleep victim = %q, want silence", victim.messages)
		}
	})
	t.Run("sleep unsaved sleepy lines and position drop", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		observer := newAffectMale("Observe", 8162)
		world := newAffectMsgWorld(caster, victim, observer)
		magAffectsApply(20, caster, victim, SpellSleep, false, 0, world)
		if !reflect.DeepEqual(victim.messages, []string{"You feel very sleepy...  Zzzz......\r\n"}) {
			t.Errorf("sleep victim = %q", victim.messages)
		}
		if !reflect.DeepEqual(observer.messages, []string{"Barnaby goes to sleep.\r\n"}) {
			t.Errorf("sleep room = %q", observer.messages)
		}
		if victim.position != int(PosSleeping) {
			t.Errorf("sleep position = %d, want %d", victim.position, PosSleeping)
		}
	})
	t.Run("flamestrike saved NOEFFECT", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		magAffectsApply(20, caster, victim, SpellFlameStrike, true, 0, nil)
		if !reflect.DeepEqual(caster.messages, []string{"Nothing seems to happen.\r\n"}) {
			t.Errorf("saved flamestrike caster = %q, want NOEFFECT", caster.messages)
		}
	})
	t.Run("flamestrike unsaved full audiences", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		observer := newAffectMale("Observe", 8162)
		world := newAffectMsgWorld(caster, victim, observer)
		magAffectsApply(20, caster, victim, SpellFlameStrike, false, 0, world)
		if !reflect.DeepEqual(victim.messages, []string{"A bolt of flame shoots down from the heavens and engulfs you!\r\n"}) {
			t.Errorf("flamestrike victim = %q", victim.messages)
		}
		if !reflect.DeepEqual(observer.messages, []string{"A bolt of flame shoots down from the heavens and engulfs Barnaby!\r\n"}) {
			t.Errorf("flamestrike room = %q", observer.messages)
		}
		if !reflect.DeepEqual(caster.messages, []string{"You call down a bolt of flame on him!\r\n", "A bolt of flame shoots down from the heavens and engulfs Barnaby!\r\n"}) {
			t.Errorf("flamestrike caster = %q", caster.messages)
		}
	})
}

// TestMagAffectsReapplyGate pins C magic.c:1400-1404: a victim already
// affected by a non-accumulating spell refuses the recast with NOEFFECT to
// the caster, while accumulating spells re-apply.
func TestMagAffectsReapplyGate(t *testing.T) {
	t.Run("armor refuses recast", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		victim.AddAffect(engine.NewAffect(SpellArmor, engine.ApplyAC, 24, -15, "armor"))
		magAffectsApply(20, caster, victim, SpellArmor, false, 0, nil)
		if !reflect.DeepEqual(caster.messages, []string{"Nothing seems to happen.\r\n"}) {
			t.Errorf("reapplied armor caster = %q, want NOEFFECT", caster.messages)
		}
		if len(victim.messages) != 0 {
			t.Errorf("reapplied armor victim = %q, want silence", victim.messages)
		}
		if len(victim.affects) != 1 {
			t.Errorf("reapplied armor should not stack affects; got %d", len(victim.affects))
		}
	})
	t.Run("infravision accumulates", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		victim := newAffectMale("Barnaby", 8162)
		victim.AddAffect(engine.NewAffectDirect(SpellInfravision, engine.ApplyNone, 12, 0, engine.AFFInfrared, "infravision"))
		magAffectsApply(20, caster, victim, SpellInfravision, false, 0, nil)
		for _, msg := range caster.messages {
			if strings.Contains(msg, "Nothing seems to happen") {
				t.Errorf("accumulating infravision recast must not NOEFFECT; caster = %q", caster.messages)
			}
		}
		if !reflect.DeepEqual(victim.messages, []string{"Your eyes glow red.\r\n"}) {
			t.Errorf("accumulating infrivision recast victim = %q", victim.messages)
		}
	})
}

// TestMagAffectsMobInnateGate pins C magic.c:1387-1394: an NPC that carries
// the spell's affect flag innately (mob file, not the spell) refuses the
// spell with NOEFFECT.
func TestMagAffectsMobInnateGate(t *testing.T) {
	caster := newAffectMale("Castero", 8162)
	mob := newAffectMale("Sanctumob", 8162)
	mob.npc = true
	// C AFF_SANCTUARY is bit 7 in the innate-affect mask (structs.h) — the
	// engine's AFFSanctuary flag (1<<4) is a different numbering and must not
	// be used here.
	mob.affectedBits = 1 << 7
	magAffectsApply(20, caster, mob, SpellSanctuary, false, 0, nil)
	if !reflect.DeepEqual(caster.messages, []string{"Nothing seems to happen.\r\n"}) {
		t.Errorf("innate-sanctuary mob caster = %q, want NOEFFECT", caster.messages)
	}
	if len(mob.affects) != 0 {
		t.Errorf("innate-sanctuary mob should gain no affects; got %d", len(mob.affects))
	}
}

// TestMagAffectsMobInnateGateUnsetSlot pins C's unset-slot quirk
// (magic.c:1388-1391): the gate tests IS_AFFECTED(victim, af[1].bitvector)
// even when the spell never set af[1] — zero is AFF_BLIND's bit — so an
// innately blind mob refuses a single-affect spell like sanctuary too.
func TestMagAffectsMobInnateGateUnsetSlot(t *testing.T) {
	caster := newAffectMale("Castero", 8162)
	mob := newAffectMale("Blindob", 8162)
	mob.npc = true
	mob.affectedBits = 1 << 0 // C AFF_BLIND
	magAffectsApply(20, caster, mob, SpellSanctuary, false, 0, nil)
	if !reflect.DeepEqual(caster.messages, []string{"Nothing seems to happen.\r\n"}) {
		t.Errorf("innate-blind mob caster = %q, want NOEFFECT via the unset af[1] slot", caster.messages)
	}
	if len(mob.affects) != 0 {
		t.Errorf("innate-blind mob should gain no affects; got %d", len(mob.affects))
	}
}

// TestMagAffectsMobInfravisionGate pins C magic.c:1033-1040,1387-1419:
// infravision must not mutate the victim before the NPC innate-affect gate.
// Pre-fix, case SpellInfravision called joinAffect before npcInnatelyAffected,
// so an innately infravisioned mob gained a spell record anyway and a mob
// without HasSpellAffect failed its very first cast with NOEFFECT.
func TestMagAffectsMobInfravisionGate(t *testing.T) {
	t.Run("innate infravision refuses without mutating affects", func(t *testing.T) {
		caster := newAffectMale("Castero", 8162)
		mob := newAffectMale("Inframob", 8162)
		mob.npc = true
		mob.affectedBits = 1 << cAffInfravision
		magAffectsApply(20, caster, mob, SpellInfravision, false, 0, nil)
		if !reflect.DeepEqual(caster.messages, []string{"Nothing seems to happen.\r\n"}) {
			t.Errorf("innate-infravision mob caster = %q, want NOEFFECT", caster.messages)
		}
		if len(mob.affects) != 0 {
			t.Errorf("innate-infravision mob should gain no affects; got %d", len(mob.affects))
		}
	})

	t.Run("two-slot spells bless and invulnerability do not trip on innate AFF_BLIND", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			spell int
		}{
			{"bless", SpellBless},
			{"invulnerability", SpellInvulnerability},
		} {
			t.Run(tc.name, func(t *testing.T) {
				caster := newAffectMale("Castero", 8162)
				mob := newAffectMale("Blindob", 8162)
				mob.npc = true
				mob.affectedBits = 1 << cAffBlind
				magAffectsApply(20, caster, mob, tc.spell, false, 0, nil)
				for _, msg := range caster.messages {
					if strings.Contains(msg, "Nothing seems to happen") {
						t.Errorf("%s on innate-blind mob must not NOEFFECT; caster = %q", tc.name, caster.messages)
					}
				}
				if len(mob.affects) != 2 {
					t.Errorf("%s on innate-blind mob should apply 2 affects; got %d", tc.name, len(mob.affects))
				}
			})
		}
	})
}

// TestAffectGateFlags_MatchesCMagicC pins every spell case in affectGateFlags
// against src/magic.c:888-1379 and src/structs.h:310-348.
func TestAffectGateFlags_MatchesCMagicC(t *testing.T) {
	cases := []struct {
		spell    int
		accumDur bool
		accumAff bool
		bit0     int
		bit1     int
	}{
		{SpellChillTouch, true, false, affNothingBit, 0},
		{SpellArmor, false, false, affNothingBit, 0},
		{SpellBless, true, false, affNothingBit, affNothingBit},
		{SpellBlindness, false, false, cAffBlind, cAffBlind},
		{SpellSmokescreen, false, false, cAffBlind, cAffBlind},
		{SpellCurse, true, true, cAffCurse, cAffCurse},
		{SpellKnowAlign, false, false, cAffDetectAlign, 0},
		{SpellDetectAlign, false, false, cAffDetectAlign, 0},
		{SpellDetectInvis, true, false, cAffDetectInvis, 0},
		{SpellDetectMagic, true, false, cAffDetectMagic, 0},
		{SpellInfravision, true, false, cAffInfravision, 0},
		{SpellHaste, false, false, cAffHaste, 0},
		{SpellSlow, false, false, cAffHaste, 0},
		{SpellDreamTravel, false, false, cAffDream, 0},
		{SpellWaterBreathe, true, false, cAffWaterBreathe, 0},
		{SpellTransparency, false, false, cAffInvisible, 0},
		{SpellInvisible, false, false, cAffInvisible, 0},
		{SpellPoison, false, false, cAffPoison, cAffPoison},
		{SpellFlameStrike, false, false, cAffFlaming, 0},
		{SpellFly, true, false, cAffFly, 0},
		{SpellLevitate, true, false, cAffFly, 0},
		{SpellProtFromEvil, false, false, cAffProtectEvil, 0},
		{SpellProtFromGood, false, false, cAffProtectGood, 0},
		{SpellSanctuary, true, false, cAffSanctuary, 0},
		{SpellSleep, false, false, cAffSleep, 0},
		{SpellAdrenaline, true, false, affNothingBit, 0},
		{SpellStrength, false, true, affNothingBit, 0},
		{SpellSenseLife, true, false, cAffSenseLife, 0},
		{SpellWaterwalk, true, false, cAffWaterwalk, 0},
		{SpellChangeDensity, true, false, cAffWaterwalk, 0},
		{SpellChameleon, false, false, cAffHide, 0},
		{SpellMetalskin, true, false, cAffMetalskin, 0},
		{SpellInvulnerability, true, false, cAffInvuln, cAffInvuln},
		{SpellPsyshield, true, false, affNothingBit, 0},
		{SpellGreatPercept, false, false, cAffSenseLife, cAffDetectInvis},
		{SpellLessPercept, false, false, cAffInfravision, cAffDetectAlign},
		{SpellIntellect, false, true, affNothingBit, 0},
		{SpellMindBar, false, false, affNothingBit, 0},
	}
	for _, tc := range cases {
		gotDur, gotAff, gotBit0, gotBit1 := affectGateFlags(tc.spell)
		if gotDur != tc.accumDur || gotAff != tc.accumAff || gotBit0 != tc.bit0 || gotBit1 != tc.bit1 {
			t.Errorf("affectGateFlags(%d) = (%v, %v, %d, %d), want (%v, %v, %d, %d)",
				tc.spell, gotDur, gotAff, gotBit0, gotBit1, tc.accumDur, tc.accumAff, tc.bit0, tc.bit1)
		}
	}
}

// reagentVNumSpellsChar exposes C's reagent lookup as exact prototype IDs for
// focused mag_affects output proofs.
type reagentVNumSpellsChar struct {
	*mockSpellsChar
	reagents map[int]bool
}

func (c *reagentVNumSpellsChar) ConsumeSpellReagentVNum(vnum int) bool {
	if !c.reagents[vnum] {
		return false
	}
	delete(c.reagents, vnum)
	return true
}

func TestMagAffectsMageBlindnessAndCurseReagentOutputsMatchC(t *testing.T) {
	previousSaveRoll := magAffectsSaveRoll
	magAffectsSaveRoll = func(any, int) bool { return false }
	defer func() { magAffectsSaveRoll = previousSaveRoll }()

	cases := []struct {
		name        string
		spell       int
		reagentVNum int
		casterLines []string
		victimLine  string
		roomLines   []string
	}{
		{
			name:        "blindness lens",
			spell:       SpellBlindness,
			reagentVNum: 1234,
			casterLines: []string{
				"You crush a small lens under your heel.\r\n",
				"A streak of blackness courses from your hand!\r\n",
			},
			victimLine: "You have been blinded!\r\n",
			roomLines: []string{
				"Mage crushes a small lens under his heel.\r\n",
				"Target seems to be blinded!\r\n",
			},
		},
		{
			name:        "curse feather",
			spell:       SpellCurse,
			reagentVNum: 1233,
			casterLines: []string{
				"You throw a raven's feather into the air...\r\n",
				"A streak of red light courses from your hand!\r\n",
			},
			victimLine: "You feel very uncomfortable.\r\n",
			roomLines: []string{
				"Mage throws a feather into the air...\r\n",
				"Target briefly glows red!\r\n",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caster := &reagentVNumSpellsChar{
				mockSpellsChar: &mockSpellsChar{
					name:     "Mage",
					level:    30,
					class:    0, // CLASS_MAGIC_USER
					roomVNum: 8162,
				},
				reagents: map[int]bool{tc.reagentVNum: true},
			}
			victim := newAffectMale("Target", 8162)
			witness := newAffectMale("Witness", 8162)
			world := newAffectMsgWorld(witness)

			MagAffects(30, caster, victim, tc.spell, int(SaveSpell), world)

			if len(caster.reagents) != 0 {
				t.Errorf("reagent vnum %d was not consumed", tc.reagentVNum)
			}
			if !reflect.DeepEqual(caster.messages, tc.casterLines) {
				t.Errorf("caster bytes = %q, want %q", caster.messages, tc.casterLines)
			}
			if !reflect.DeepEqual(victim.messages, []string{tc.victimLine}) {
				t.Errorf("victim bytes = %q, want %q", victim.messages, tc.victimLine)
			}
			if !reflect.DeepEqual(witness.messages, tc.roomLines) {
				t.Errorf("room bytes = %q, want %q", witness.messages, tc.roomLines)
			}
		})
	}
}
