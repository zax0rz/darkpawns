package combat

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// narration.go's reports are read from the delivery itself: one per line the
// funnel delivers, carrying that delivery's bytes. These tests pin four
// things: the hook changes no delivered byte (R1), every delivered line is
// reported exactly once with the receiver's own rendering, the kind follows
// C's arm (hit, miss, die), and the tone is the colour C gives that copy —
// read at the delivery site, where the colour was sent.

type narrationEvent struct {
	Receiver, Kind, Line, Attacker, Victim string
	Tone                                   CombatLineTone
}

// narrationCallbacks is the production funnel in miniature: BroadcastPerReceiver
// renders once per body it delivers to and sends what the render returned.
func narrationCallbacks(hook bool, room []Combatant, unseen Combatant) (cb *GameCallbacks, delivered map[string][]string, events *[]narrationEvent) {
	delivered = map[string][]string{}
	reported := []narrationEvent{}
	cb = &GameCallbacks{
		BroadcastPerReceiver: func(_ int, render func(to Combatant) string, exclude []Combatant) {
			for _, to := range room {
				if slices.Contains(exclude, to) {
					continue
				}
				delivered[to.GetName()] = append(delivered[to.GetName()], render(to))
			}
		},
		SendToChar: func(name Combatant, msg string) {
			delivered[name.GetName()] = append(delivered[name.GetName()], msg)
		},
	}
	if unseen != nil {
		cb.CanSee = func(observer, _ Combatant) bool { return observer != unseen }
	}
	if hook {
		cb.CombatLine = func(receiver Combatant, ev CombatLineEvent) {
			reported = append(reported, narrationEvent{
				Receiver: receiver.GetName(), Kind: ev.Kind, Line: ev.Line,
				Attacker: named(ev.Attacker), Victim: named(ev.Victim),
				Tone: ev.Tone,
			})
		}
	}
	return cb, delivered, &reported
}

// named is a report's attacker or victim as a name; damage()'s own lines to
// the victim have neither.
func named(c Combatant) string {
	if c == nil {
		return ""
	}
	return c.GetName()
}

// withCallbacks installs cb for the duration of fn.
func withCallbacks(t *testing.T, cb *GameCallbacks, fn func()) {
	t.Helper()
	old := callbacks
	SetCallbacks(cb)
	defer SetCallbacks(old)
	fn()
}

// checkReportedDelivered asserts the invariant the stream rests on: each
// delivered line is reported once, to the body that received it, with the
// same bytes and the tone toneOf gives that body's copy, and nothing else is
// reported.
func checkReportedDelivered(t *testing.T, delivered map[string][]string, events []narrationEvent, kind, attacker, victim string, toneOf func(name string) CombatLineTone) {
	t.Helper()
	var want []narrationEvent
	for name, lines := range delivered {
		for _, line := range lines {
			want = append(want, narrationEvent{Receiver: name, Kind: kind, Line: line, Attacker: attacker, Victim: victim, Tone: toneOf(name)})
		}
	}
	slices.SortFunc(want, func(a, b narrationEvent) int {
		return strings.Compare(a.Receiver+"\x00"+a.Line, b.Receiver+"\x00"+b.Line)
	})
	got := slices.Clone(events)
	slices.SortFunc(got, func(a, b narrationEvent) int {
		return strings.Compare(a.Receiver+"\x00"+a.Line, b.Receiver+"\x00"+b.Line)
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reported events differ from delivered lines\n got: %+v\nwant: %+v", got, want)
	}
	if len(got) == 0 {
		t.Fatal("nothing was delivered; the fixture proves no report")
	}
}

// copiesTone is the tone of each body's copy of an ordinary attack line: the
// attacker's own is yellow, the victim's own red, a watcher's uncolored
// (src/fight.c:1001-1014, 1049-1087). A body that is neither, or the attacker
// and the victim in one, is not this function's to say.
func copiesTone(attacker, victim string) func(name string) CombatLineTone {
	return func(name string) CombatLineTone {
		switch name {
		case attacker:
			return CombatToneOutgoing
		case victim:
			return CombatToneIncoming
		}
		return CombatToneNone
	}
}

// colorless is a callback table that sends no colour to anyone, so a tone
// that merely echoed the escapes on the wire would read None.
func colorless(cb *GameCallbacks) *GameCallbacks {
	cb.GetColorLevel = func(Combatant) int { return 0 }
	cb.SendRaw = func(Combatant, string) {}
	return cb
}

func TestNarrationDamMessageLeavesBytesAndReportsEachDelivery(t *testing.T) {
	attacker := NewNamedCombatant("Alice", 100)
	victim := NewNamedCombatant("Bob", 100)
	watcher := NewNamedCombatant("Watcher", 100)
	room := []Combatant{attacker, victim, watcher}

	plainCb, plain, _ := narrationCallbacks(false, room, nil)
	withCallbacks(t, plainCb, func() { DamMessage(25, attacker, victim, 0) })

	hookCb, hooked, events := narrationCallbacks(true, room, nil)
	withCallbacks(t, hookCb, func() { DamMessage(25, attacker, victim, 0) })

	if !reflect.DeepEqual(plain, hooked) {
		t.Fatalf("the narration hook changed delivered bytes (R1)\nplain:  %q\nhooked: %q", plain, hooked)
	}
	// Room line to the watcher; the attacker's and victim's own lines.
	for _, name := range []string{"Alice", "Bob", "Watcher"} {
		if len(hooked[name]) != 1 {
			t.Fatalf("%s received %d lines, want 1: %q", name, len(hooked[name]), hooked[name])
		}
	}
	if !strings.HasPrefix(hooked["Alice"][0], "You ") || !strings.Contains(hooked["Bob"][0], " you ") {
		t.Fatalf("self lines are not the C TO_CHAR/TO_VICT shapes: %q", hooked)
	}
	checkReportedDelivered(t, hooked, *events, CombatLineDamage, "Alice", "Bob", copiesTone("Alice", "Bob"))

	// The tone is the copy's colour, not the player's colour setting: with
	// nobody sent a single escape, the attacker's copy still reads yellow.
	uncoloredCB, uncoloredDelivered, uncolored := narrationCallbacks(true, room, nil)
	withCallbacks(t, colorless(uncoloredCB), func() { DamMessage(25, attacker, victim, 0) })
	checkReportedDelivered(t, uncoloredDelivered, *uncolored, CombatLineDamage, "Alice", "Bob", copiesTone("Alice", "Bob"))
}

func TestNarrationDamMessageMissArm(t *testing.T) {
	attacker := NewNamedCombatant("Alice", 100)
	victim := NewNamedCombatant("Bob", 100)
	watcher := NewNamedCombatant("Watcher", 100)
	room := []Combatant{attacker, victim, watcher}

	cb, delivered, events := narrationCallbacks(true, room, nil)
	withCallbacks(t, cb, func() { DamMessage(0, attacker, victim, 0) })

	checkReportedDelivered(t, delivered, *events, CombatLineMiss, "Alice", "Bob", copiesTone("Alice", "Bob"))
}

// A body that hits itself gets both copies, as C sends it both (fight.c:
// 1001-1014): the attacker's yellow one and the victim's red one, in that
// order. Comparing the receiver with the attacker or the victim alone could
// not tell them apart.
func TestNarrationSelfInflictedHitReportsBothCopies(t *testing.T) {
	loner := NewNamedCombatant("Loner", 100)
	watcher := NewNamedCombatant("Watcher", 100)
	room := []Combatant{loner, watcher}

	plainCb, plain, _ := narrationCallbacks(false, room, nil)
	withCallbacks(t, plainCb, func() { DamMessage(25, loner, loner, 0) })
	cb, hooked, events := narrationCallbacks(true, room, nil)
	withCallbacks(t, cb, func() { DamMessage(25, loner, loner, 0) })
	if !reflect.DeepEqual(plain, hooked) {
		t.Fatalf("the narration hook changed delivered bytes (R1)\nplain:  %q\nhooked: %q", plain, hooked)
	}
	if len(hooked["Loner"]) != 2 || len(hooked["Watcher"]) != 1 {
		t.Fatalf("Loner received %d lines and Watcher %d, want 2 and 1: %q", len(hooked["Loner"]), len(hooked["Watcher"]), hooked)
	}
	var own []CombatLineTone
	for _, ev := range *events {
		if ev.Receiver == "Loner" {
			own = append(own, ev.Tone)
		} else if ev.Tone != CombatToneNone {
			t.Fatalf("the watcher's room copy was reported with tone %d", ev.Tone)
		}
	}
	if !slices.Equal(own, []CombatLineTone{CombatToneOutgoing, CombatToneIncoming}) {
		t.Fatalf("the self-inflicted copies were reported with tones %v, want outgoing then incoming", own)
	}
}

// A watcher who cannot see the attacker is told "someone", and the report
// carries that rendering: the stream learns nothing the watcher's own text
// withheld (DP-1481 shape 3).
func TestNarrationCarriesTheRecipientsOwnMasking(t *testing.T) {
	attacker := NewNamedCombatant("Alice", 100)
	victim := NewNamedCombatant("Bob", 100)
	watcher := NewNamedCombatant("Watcher", 100)
	room := []Combatant{attacker, victim, watcher}

	cb, _, events := narrationCallbacks(true, room, watcher)
	withCallbacks(t, cb, func() { DamMessage(25, attacker, victim, 0) })

	for _, ev := range *events {
		if ev.Receiver != "Watcher" {
			continue
		}
		if strings.Contains(ev.Line, "Alice") || !strings.Contains(ev.Line, "someone") {
			t.Fatalf("the watcher's report is not the watcher's own rendering: %q", ev.Line)
		}
		return
	}
	t.Fatal("the watcher's line was not reported")
}

// skill_message: the file-backed corpus, the path most misses take.
func TestNarrationSkillMessageArms(t *testing.T) {
	messages, err := LoadEmbeddedFightMessages()
	if err != nil {
		t.Fatalf("load embedded fight messages: %v", err)
	}
	attackType := -1
	for typ, variants := range messages {
		if len(variants) > 0 {
			if attackType < 0 || typ < attackType {
				attackType = typ
			}
		}
	}
	if attackType < 0 {
		t.Fatal("the embedded corpus has no variants")
	}

	for _, tc := range []struct {
		name     string
		dam      int
		victimHP int
		kind     string
	}{
		{name: "hit", dam: 25, victimHP: 100, kind: CombatLineDamage},
		{name: "die", dam: 25, victimHP: -11, kind: CombatLineDeath},
		{name: "miss", dam: 0, victimHP: 100, kind: CombatLineMiss},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attacker := NewNamedCombatant("Alice", 100)
			victim := NewNamedCombatant("Bob", 100)
			watcher := NewNamedCombatant("Watcher", 100)
			room := []Combatant{attacker, victim, watcher}

			run := func(hook bool) (bool, map[string][]string, *[]narrationEvent) {
				cb, delivered, events := narrationCallbacks(hook, room, nil)
				cb.GetHP = func(combatant Combatant) int {
					if combatant == victim {
						return tc.victimHP
					}
					return 100
				}
				InitFightMessages(cb, messages)
				var ok bool
				withCallbacks(t, cb, func() { ok = cb.SkillMessage(tc.dam, attacker, victim, attackType, 100) })
				return ok, delivered, events
			}

			plainOK, plain, _ := run(false)
			hookedOK, hooked, events := run(true)
			if !plainOK || !hookedOK {
				t.Fatalf("skill_message declined attack type %d (plain %v, hooked %v)", attackType, plainOK, hookedOK)
			}
			if !reflect.DeepEqual(plain, hooked) {
				t.Fatalf("the narration hook changed delivered bytes (R1)\nplain:  %q\nhooked: %q", plain, hooked)
			}
			// The die arm is a killing blow, and C colours it like a hit:
			// yellow to the attacker, red to the victim (fight.c:1049-1057).
			checkReportedDelivered(t, hooked, *events, tc.kind, "Alice", "Bob", copiesTone("Alice", "Bob"))
		})
	}
}

// skill_message's god_msg arm, an immortal victim, is the one attack line C
// sends without colour to attacker and victim both (fight.c:1039-1043). Its
// copies carry no tone although each body is the attacker or the victim: a
// stream that painted by "who was fighting whom" would colour them wrongly.
func TestNarrationSkillMessageGodArmCarriesNoTone(t *testing.T) {
	messages, err := LoadEmbeddedFightMessages()
	if err != nil {
		t.Fatalf("load embedded fight messages: %v", err)
	}
	attackType := -1
	for typ, variants := range messages {
		if len(variants) > 0 && (attackType < 0 || typ < attackType) {
			attackType = typ
		}
	}
	attacker := NewNamedCombatant("Alice", 100)
	victim := NewNamedCombatant("Bob", 100)
	watcher := NewNamedCombatant("Watcher", 100)
	room := []Combatant{attacker, victim, watcher}
	cb, delivered, events := narrationCallbacks(true, room, nil)
	cb.IsNPC = func(Combatant) bool { return false }
	cb.GetLevel = func(c Combatant) int { return map[Combatant]int{victim: LVL_IMMORT}[c] }
	InitFightMessages(cb, messages)
	var ok bool
	withCallbacks(t, cb, func() { ok = cb.SkillMessage(25, attacker, victim, attackType, 100) })
	if !ok {
		t.Fatalf("skill_message declined attack type %d", attackType)
	}
	// The arm was taken: nobody was sent a colour escape.
	for name, lines := range delivered {
		for _, line := range lines {
			if strings.Contains(line, "\x1b") {
				t.Fatalf("%s was sent a colour in the god arm: %q", name, line)
			}
		}
	}
	checkReportedDelivered(t, delivered, *events, CombatLineDamage, "Alice", "Bob", func(string) CombatLineTone { return CombatToneNone })
}

// damage()'s own lines to the victim: only the wounded-band one is coloured,
// red, and it is the one report that carries the wounded tone. The pain line
// and the wimpy line are the game's plain text (fight.c:1587-1613).
func TestNarrationDamageDefaultArmTones(t *testing.T) {
	attacker := &mockCombatant{name: "Alice", hp: 1000, maxHP: 1000}
	victim := &mockCombatant{name: "Bob", hp: 99, maxHP: 400}
	watcher := NewNamedCombatant("Watcher", 1000)
	room := []Combatant{attacker, victim, watcher}

	cb, _, events := narrationCallbacks(true, room, nil)
	withCallbacks(t, cb, func() { ApplySurvivingVictimDefaultArm(attacker, victim, 101, PosFighting) })

	// "That really did HURT!" (dam over a quarter of the maximum), then the
	// bleed line (under a quarter left).
	var victimReports []narrationEvent
	for _, ev := range *events {
		switch ev.Receiver {
		case "Bob":
			victimReports = append(victimReports, ev)
		case "Watcher":
			// The scream line, when its number(0, 2) draw lands: a room copy.
			if ev.Tone != CombatToneNone || !strings.Contains(ev.Line, "screams in pain") {
				t.Fatalf("the watcher was reported %+v, want at most the untoned scream line", ev)
			}
		default:
			t.Fatalf("%s was reported a line of an attack on Bob: %+v", ev.Receiver, ev)
		}
	}
	if len(victimReports) != 2 || victimReports[0].Tone != CombatToneNone || !strings.Contains(victimReports[0].Line, "HURT") ||
		victimReports[1].Tone != CombatToneWounded || plainLine(victimReports[1].Line) != "You wish that your wounds would stop BLEEDING so much!\r\n" {
		t.Fatalf("the victim's default-arm reports are %+v, want the pain line untoned then the wound wounded", victimReports)
	}
}

// plainLine is BleedLine's text without the colour the player's level may
// have added, so the check above reads the words and not a colour setting.
func plainLine(line string) string {
	return strings.NewReplacer(skillColorRed, "", skillColorReset, "").Replace(line)
}

// Without the game layer's CombatLine the seam is inert: narratedRoomRender
// returns the original closure.
func TestNarrationWithoutHookReturnsOriginalRender(t *testing.T) {
	original := func(to Combatant) string { return "x" }
	if got := narratedRoomRender(nil, nil, CombatLineDamage, original); reflect.ValueOf(got).Pointer() != reflect.ValueOf(original).Pointer() {
		t.Fatal("narratedRoomRender wrapped the render although no CombatLine is wired")
	}
}

// And with no hook the reports go nowhere while every line is still
// delivered unchanged: a report is a side channel of the delivery, never
// part of it. This reaches damage()'s own lines (sendNarrated), which the
// byte-equality checks of the attack arms above do not. The damage is not
// over a quarter of the maximum, so the scream arm and its draw stay out.
func TestNarrationWithoutHookDeliversTheSameBytes(t *testing.T) {
	run := func(hook bool) (map[string][]string, int) {
		attacker := &mockCombatant{name: "Alice", hp: 1000, maxHP: 1000}
		victim := &mockCombatant{name: "Bob", hp: 99, maxHP: 400}
		watcher := NewNamedCombatant("Watcher", 1000)
		cb, delivered, events := narrationCallbacks(hook, []Combatant{attacker, victim, watcher}, nil)
		// sendNarrated sends through SendText, as the manager wires it.
		cb.SendText = func(body Combatant, msg string) { delivered[body.GetName()] = append(delivered[body.GetName()], msg) }
		withCallbacks(t, cb, func() { ApplySurvivingVictimDefaultArm(attacker, victim, 100, PosFighting) })
		return delivered, len(*events)
	}
	plain, plainEvents := run(false)
	hooked, hookedEvents := run(true)
	if !reflect.DeepEqual(plain, hooked) {
		t.Fatalf("the narration hook changed delivered bytes (R1)\nplain:  %q\nhooked: %q", plain, hooked)
	}
	if len(plain["Bob"]) != 1 || !strings.Contains(plain["Bob"][0], "stop BLEEDING") || len(plain["Watcher"]) != 0 || len(plain["Alice"]) != 0 {
		t.Fatalf("fixture: the wounded band did not reach the victim alone: %q", plain)
	}
	if plainEvents != 0 || hookedEvents != 1 {
		t.Fatalf("%d events reported without the hook, %d with: want 0 and the victim's one wound", plainEvents, hookedEvents)
	}
}

// The engine's own surviving-victim arm is the second site that sends
// damage()'s pain, scream and wound lines (CombatEngine.handleSurvivingVictimState
// for the engine's rounds, ApplySurvivingVictimDefaultArm for every other
// caller). It reports them with the same tones, so it is held by its own test:
// the pain line and the watcher's scream uncolored, the wound wounded. The
// scream arm's number(0, 2) draw is scripted to land.
func TestNarrationEngineSurvivingArmTones(t *testing.T) {
	origRoller := GetRoller()
	t.Cleanup(func() { SetRoller(origRoller) })
	SetRoller(NewScriptedRoller([]int{0}))

	attacker := &mockCombatant{name: "Alice", hp: 1000, maxHP: 1000, position: PosFighting}
	victim := &mockCombatant{name: "Bob", hp: 99, maxHP: 400, position: PosFighting}
	watcher := NewNamedCombatant("Watcher", 1000)
	attacker.SetFightingBody(victim)
	victim.SetFightingBody(attacker)
	room := []Combatant{attacker, victim, watcher}

	cb, delivered, events := narrationCallbacks(true, room, nil)
	cb.SendText = func(body Combatant, msg string) { delivered[body.GetName()] = append(delivered[body.GetName()], msg) }
	cb.GetRoomCombatants = func(int) []Combatant { return room }
	var wound string
	withCallbacks(t, cb, func() {
		wound = BleedLine(victim)
		ce := NewCombatEngine()
		ce.SetCallbacks(cb)
		if ended := ce.handleSurvivingVictimState(attacker, victim, 101, PosFighting); ended {
			t.Fatal("fixture: the surviving-victim arm ended the exchange")
		}
	})

	// Each report is a line its receiver was sent exactly once, in delivery order.
	want := []narrationEvent{
		{Receiver: "Bob", Kind: CombatLineCondition, Attacker: "", Victim: "Bob", Line: "That really did HURT!\r\n", Tone: CombatToneNone},
		{Receiver: "Watcher", Kind: CombatLineCondition, Attacker: "Alice", Victim: "Bob", Line: "Bob screams in pain!\r\n", Tone: CombatToneNone},
		{Receiver: "Bob", Kind: CombatLineCondition, Attacker: "", Victim: "Bob", Line: wound, Tone: CombatToneWounded},
	}
	if plainLine(wound) != "You wish that your wounds would stop BLEEDING so much!\r\n" {
		t.Fatalf("fixture: the wound is %q", wound)
	}
	if !reflect.DeepEqual(*events, want) {
		t.Fatalf("reported %+v, want %+v", *events, want)
	}
	if got := map[string][]string{"Bob": {"That really did HURT!\r\n", wound}, "Watcher": {"Bob screams in pain!\r\n"}}; !reflect.DeepEqual(delivered, got) {
		t.Fatalf("delivered %q, want %q", delivered, got)
	}
}

// Every line of damage() that C sends without colour is reported without a
// tone, at each of its sites: the three wounded-band lines (the update_pos
// switch and emitWoundBand), the dead player's own line (both death sites),
// and the wimpy line (both surviving-victim arms). C colours none of them
// (src/fight.c:1560-1614); a tone on one would paint it on a stream where the
// player's own screen has none.
func TestNarrationUncoloredLinesCarryNoTone(t *testing.T) {
	const (
		mortally = "You are mortally wounded, and will die soon, if not aided.\r\n"
		incap    = "You are incapacitated an will slowly die, if not aided.\r\n"
		stunned  = "You're stunned, but will probably regain consciousness again.\r\n"
		dead     = "You are dead!  Sorry...\r\n"
		wimpy    = "You wimp out, and attempt to flee!\r\n"
	)
	// untoned requires events to be exactly the victim's one report: kind,
	// line, and no tone.
	untoned := func(events []narrationEvent, kind, line string) {
		t.Helper()
		want := []narrationEvent{{Receiver: "Bob", Kind: kind, Attacker: "", Victim: "Bob", Line: line, Tone: CombatToneNone}}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("reported %+v, want the one untoned report %+v", events, want)
		}
	}

	for _, tc := range []struct {
		name string
		hp   int
		pos  int
		line string
	}{
		{"mortally wounded", -6, PosMortally, mortally},
		{"mortally wounded, deeper", -10, PosMortally, mortally},
		{"incapacitated", -4, PosIncap, incap},
		{"stunned", -2, PosStunned, stunned},
		{"stunned, barely", -1, PosStunned, stunned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attacker := &mockCombatant{name: "Alice", hp: 1000, maxHP: 1000, position: PosFighting}
			watcher := NewNamedCombatant("Watcher", 1000)
			room := []Combatant{attacker, watcher}

			// update_pos's own switch (the engine's rounds).
			cb, delivered, events := narrationCallbacks(true, room, nil)
			cb.SendText = func(body Combatant, msg string) { delivered[body.GetName()] = append(delivered[body.GetName()], msg) }
			cb.ActRoom = func(int, Combatant, string, bool) {}
			victim := &mockCombatant{name: "Bob", hp: tc.hp, maxHP: 100, position: PosFighting}
			withCallbacks(t, cb, func() {
				if got := UpdatePositionAfterDamage(victim, nil, nil); got != tc.pos {
					t.Fatalf("fixture: position = %d, want %d", got, tc.pos)
				}
			})
			untoned(*events, CombatLineCondition, tc.line)
			if got := map[string][]string{"Bob": {tc.line}}; !reflect.DeepEqual(delivered, got) {
				t.Fatalf("delivered %q, want %q", delivered, got)
			}

			// emitWoundBand, for every other caller of the wounded band.
			cb, delivered, events = narrationCallbacks(true, room, nil)
			cb.SendText = func(body Combatant, msg string) { delivered[body.GetName()] = append(delivered[body.GetName()], msg) }
			cb.ActRoom = func(int, Combatant, string, bool) {}
			withCallbacks(t, cb, func() { emitWoundBand(victim, tc.pos) })
			untoned(*events, CombatLineCondition, tc.line)
			if got := map[string][]string{"Bob": {tc.line}}; !reflect.DeepEqual(delivered, got) {
				t.Fatalf("emitWoundBand delivered %q, want %q", delivered, got)
			}
		})
	}

	// The dead player's own line, at both sites that send it.
	attacker := &mockCombatant{name: "Alice", hp: 1000, maxHP: 1000, position: PosFighting}
	watcher := NewNamedCombatant("Watcher", 1000)
	room := []Combatant{attacker, watcher}
	victim := &mockCombatant{name: "Bob", hp: -11, maxHP: 100, position: PosDead}
	cb, delivered, events := narrationCallbacks(true, room, nil)
	cb.SendText = func(body Combatant, msg string) { delivered[body.GetName()] = append(delivered[body.GetName()], msg) }
	withCallbacks(t, cb, func() { EmitDeathPositionMessage(victim, func(int, Combatant, string, bool) {}) })
	untoned(*events, CombatLineDeath, dead)
	if got := map[string][]string{"Bob": {dead}}; !reflect.DeepEqual(delivered, got) {
		t.Fatalf("EmitDeathPositionMessage delivered %q, want %q", delivered, got)
	}

	cb, delivered, events = narrationCallbacks(true, room, nil)
	cb.SendText = func(body Combatant, msg string) { delivered[body.GetName()] = append(delivered[body.GetName()], msg) }
	withCallbacks(t, cb, func() { emitDamagePositionMessage(attacker, victim, 120, PosDead, "Bob", 1001) })
	// The victim's own untoned line, then the room's untoned copy to
	// everyone else in the room (fight.c:1582 excludes the victim alone).
	// The report carries the line as this site wrote it, framing included.
	if len(*events) != 3 {
		t.Fatalf("emitDamagePositionMessage reported %+v, want three lines", *events)
	}
	for i, receiver := range []string{"Bob", "Alice", "Watcher"} {
		ev := (*events)[i]
		if ev.Receiver != receiver || ev.Kind != CombatLineDeath || ev.Victim != "Bob" || ev.Attacker != "" || ev.Tone != CombatToneNone {
			t.Fatalf("report %d is %+v, want %s's untoned death line", i, ev, receiver)
		}
		if ev.Line != delivered[receiver][0] || len(delivered[receiver]) != 1 {
			t.Fatalf("%s: reported %q but was delivered %q", receiver, ev.Line, delivered[receiver])
		}
	}
	if (*events)[0].Line != dead || strings.TrimRight((*events)[1].Line, "\r\n") != "Bob is dead!  R.I.P." {
		t.Fatalf("the death lines are %+v", *events)
	}

	// The wimpy line: a player under their wimpy level, not hurt enough for
	// the pain or the wound, at both surviving-victim arms.
	attacker = &mockCombatant{name: "Alice", hp: 1000, maxHP: 1000, position: PosFighting}
	victim = &mockCombatant{name: "Bob", hp: 80, maxHP: 100, position: PosFighting}
	room = []Combatant{attacker, victim, watcher}
	cb, delivered, events = narrationCallbacks(true, room, nil)
	cb.SendText = func(body Combatant, msg string) { delivered[body.GetName()] = append(delivered[body.GetName()], msg) }
	cb.GetWimpyLev = func(Combatant) int { return 90 }
	cb.GetSkill = func(Combatant, int) int { return 0 }
	cb.DoFlee = func(Combatant) { victim.StopFighting() }
	withCallbacks(t, cb, func() { ApplySurvivingVictimDefaultArm(attacker, victim, 20, PosFighting) })
	untoned(*events, CombatLineCondition, wimpy)
	if got := map[string][]string{"Bob": {wimpy}}; !reflect.DeepEqual(delivered, got) {
		t.Fatalf("the wimpy arm delivered %q, want %q", delivered, got)
	}

	victim.SetFightingBody(attacker)
	cb, delivered, events = narrationCallbacks(true, room, nil)
	cb.SendText = func(body Combatant, msg string) { delivered[body.GetName()] = append(delivered[body.GetName()], msg) }
	cb.GetWimpyLev = func(Combatant) int { return 90 }
	cb.GetSkill = func(Combatant, int) int { return 0 }
	cb.DoFlee = func(Combatant) { victim.StopFighting() }
	withCallbacks(t, cb, func() {
		ce := NewCombatEngine()
		ce.SetCallbacks(cb)
		if ended := ce.handleSurvivingVictimState(attacker, victim, 20, PosFighting); !ended {
			t.Fatal("fixture: the wimpy flee did not end the exchange")
		}
	})
	untoned(*events, CombatLineCondition, wimpy)
	if got := map[string][]string{"Bob": {wimpy}}; !reflect.DeepEqual(delivered, got) {
		t.Fatalf("the engine's wimpy arm delivered %q, want %q", delivered, got)
	}
}
