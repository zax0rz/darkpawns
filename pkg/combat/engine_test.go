package combat

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/engine"
)

type msgMockCombatant struct {
	mockCombatant
	messages []string
}

func TestCombatEngineStartFreezesWhenDPClockIsSet(t *testing.T) {
	t.Setenv("DP_CLOCK", "1")
	ce := NewCombatEngine()
	ce.tickEvery = time.Millisecond
	round := make(chan struct{}, 1)
	ce.OnRoundEnd = func() { round <- struct{}{} }

	ce.Start()
	time.Sleep(20 * time.Millisecond)
	ce.Stop()

	select {
	case <-round:
		t.Fatal("combat round ran under DP_CLOCK")
	default:
	}
}

func TestCombatEngineStopWaitsForInFlightTick(t *testing.T) {
	ce := NewCombatEngine()
	ce.tickEvery = time.Millisecond

	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce sync.Once
	ce.OnRoundEnd = func() {
		enteredOnce.Do(func() { close(entered) })
		<-release
	}
	ce.Start()

	select {
	case <-entered:
	case <-time.After(time.Second):
		close(release)
		ce.Stop()
		t.Fatal("combat ticker did not enter a round")
	}

	stopped := make(chan struct{})
	go func() {
		ce.Stop()
		close(stopped)
	}()

	select {
	case <-stopped:
		t.Error("Stop returned while a combat tick was still running")
	case <-time.After(25 * time.Millisecond):
	}

	close(release)
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("Stop did not return after the in-flight tick exited")
	}
}

func (m *msgMockCombatant) SendMessage(msg string) {
	m.messages = append(m.messages, msg)
}

func TestSendHitMessageUsesMessageFunc(t *testing.T) {
	ce := NewCombatEngine()
	var gotAttacker, gotDefender Combatant
	var gotDam, gotAttackType int
	ce.MessageFunc = func(attacker, defender Combatant, dam int, atkType int) bool {
		gotAttacker = attacker
		gotDefender = defender
		gotDam = dam
		gotAttackType = atkType
		return true
	}

	atk := &mockCombatant{name: "Alice", room: 1}
	def := &mockCombatant{name: "Bob", room: 1}
	ce.sendHitMessage(atk, def, 25, 5)

	if gotAttacker != atk {
		t.Errorf("MessageFunc got attacker %v, want %v", gotAttacker, atk)
	}
	if gotDefender != def {
		t.Errorf("MessageFunc got defender %v, want %v", gotDefender, def)
	}
	if gotDam != 25 {
		t.Errorf("MessageFunc got dam=%d, want 25", gotDam)
	}
	if gotAttackType != 5 {
		t.Errorf("MessageFunc got attackType=%d, want 5", gotAttackType)
	}
}

func TestSendMissMessageUsesMessageFunc(t *testing.T) {
	ce := NewCombatEngine()
	var gotDam, gotAttackType int
	ce.MessageFunc = func(attacker, defender Combatant, dam int, atkType int) bool {
		gotDam = dam
		gotAttackType = atkType
		return true
	}

	atk := &mockCombatant{name: "Alice", room: 1}
	def := &mockCombatant{name: "Bob", room: 1}
	ce.sendMissMessage(atk, def, 7)

	if gotDam != 0 {
		t.Errorf("MessageFunc miss got dam=%d, want 0", gotDam)
	}
	if gotAttackType != 7 {
		t.Errorf("MessageFunc miss got attackType=%d, want 7", gotAttackType)
	}
}

func TestPerformInitialAttackResolvesExactlyOneSynchronousHit(t *testing.T) {
	ce := NewCombatEngine()
	attacker := &mockCombatant{
		name: "Attacker", room: 1, level: 1, hp: 20, maxHP: 20,
		position: PosStanding, class: ClassWarrior, str: 10, dex: 10, intVal: 10, wis: 10,
	}
	// An NPC defender: two level-1 players would be refused by damage()'s
	// level protection (fight.c:1344-1357) before any message.
	defender := &mockCombatant{
		name: "Defender", room: 1, level: 1, hp: 20, maxHP: 20, npc: true,
		position: PosStanding, class: ClassWarrior, str: 10, dex: 10, intVal: 10, wis: 10,
	}
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat() error = %v", err)
	}

	messageCalls := 0
	ce.MessageFunc = func(gotAttacker, gotDefender Combatant, damage, attackType int) bool {
		messageCalls++
		if gotAttacker != attacker || gotDefender != defender || damage != 0 {
			t.Errorf("initial miss callback = (%v, %v, %d), want attacker, defender, 0", gotAttacker, gotDefender, damage)
		}
		return true
	}

	roller := NewScriptedRoller([]int{1, 99}) // natural 1: guaranteed miss
	WithRoller(roller, func() {
		if err := ce.PerformInitialAttack(attacker, defender); err != nil {
			t.Fatalf("PerformInitialAttack() error = %v", err)
		}
	})

	if got, want := messageCalls, 1; got != want {
		t.Fatalf("initial attack message calls = %d, want %d", got, want)
	}
	if got, want := roller.Index, 1; got != want {
		t.Fatalf("initial miss draws = %d, want one to-hit draw", got)
	}
	if defender.GetHP() != 20 {
		t.Fatalf("defender HP after forced miss = %d, want 20", defender.GetHP())
	}
}

func TestPerformInitialAttack_ModifiersApplied(t *testing.T) {
	// Base: attacker level 1 NPC (calcThaco=20), defender AC 100 standing (victimAC=10)
	// Roll 9 misses without bless; with bless, calcThaco=19 and roll 9 hits (takes damage).
	ce := NewCombatEngine()
	isBlessed := false
	drunkVal := 0
	orig := GetCallbacks()
	defer SetCallbacks(orig)
	ce.SetCallbacks(&GameCallbacks{
		GetWeaponInfo: func(chName Combatant) (wType, damDice, damSize int, blessed bool) {
			return 0, 0, 0, isBlessed
		},
		GetDrunk: func(chName Combatant) int {
			return drunkVal
		},
	})

	attacker := &mockCombatant{
		name: "Hero", room: 1, level: 1, hp: 20, maxHP: 20,
		position: PosStanding, str: 13, dex: 10, intVal: 13, wis: 13,
		damageRoll: DiceRoll{Num: 1, Sides: 1},
	}
	defender := &mockCombatant{
		name: "Monster", room: 1, level: 1, hp: 20, maxHP: 20, npc: true,
		position: PosStanding, ac: 100, dex: 13, intVal: 10, wis: 10,
	}
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat() error = %v", err)
	}

	// 1. Without bless, roll 9 misses (HP remains 20)
	isBlessed = false
	WithRoller(NewScriptedRoller([]int{9, 9}), func() {
		if err := ce.PerformInitialAttack(attacker, defender); err != nil {
			t.Fatalf("PerformInitialAttack error: %v", err)
		}
	})
	if defender.GetHP() != 20 {
		t.Fatalf("unblessed roll 9 should miss; defender HP = %d, want 20", defender.GetHP())
	}

	// 2. With bless, roll 9 hits (HP reduced)
	isBlessed = true
	WithRoller(NewScriptedRoller([]int{9, 1, 9}), func() { // roll 9 to-hit, roll 1 damage
		if err := ce.PerformInitialAttack(attacker, defender); err != nil {
			t.Fatalf("PerformInitialAttack error: %v", err)
		}
	})
	if defender.GetHP() >= 20 {
		t.Fatalf("blessed roll 9 should hit; defender HP = %d, want < 20", defender.GetHP())
	}

	// Reset defender HP
	defender.hp = 20
	isBlessed = false

	// 3. Roll 10 hits when sober (drunkVal=0)
	drunkVal = 0
	WithRoller(NewScriptedRoller([]int{10, 1, 10}), func() {
		if err := ce.PerformInitialAttack(attacker, defender); err != nil {
			t.Fatalf("PerformInitialAttack error: %v", err)
		}
	})
	if defender.GetHP() >= 20 {
		t.Fatalf("sober roll 10 should hit; defender HP = %d, want < 20", defender.GetHP())
	}

	// Reset defender HP
	defender.hp = 20

	// 4. Roll 10 misses when drunk (drunkVal=2, +2 THAC0 penalty)
	drunkVal = 2
	WithRoller(NewScriptedRoller([]int{10, 10}), func() {
		if err := ce.PerformInitialAttack(attacker, defender); err != nil {
			t.Fatalf("PerformInitialAttack error: %v", err)
		}
	})
	if defender.GetHP() != 20 {
		t.Fatalf("drunk roll 10 should miss; defender HP = %d, want 20", defender.GetHP())
	}
}

func TestPerformInitialAttackSkipsDeadDefenderAfterHitDraws(t *testing.T) {
	attacker := &mockCombatant{
		name: "Guard", room: 1, level: 20, hp: 100, maxHP: 100,
		position: PosStanding, class: ClassWarrior, str: 10, dex: 10, intVal: 10, wis: 10,
		damageRoll: DiceRoll{Num: 1, Sides: 1},
	}
	defender := &mockCombatant{
		name: "DeadTarget", room: 1, level: 1, hp: 0, maxHP: 20,
		position: PosDead, class: ClassWarrior, str: 10, dex: 10, intVal: 10, wis: 10,
	}

	ce := NewCombatEngine()
	messageCalls := 0
	ce.MessageFunc = func(Combatant, Combatant, int, int) bool {
		messageCalls++
		return true
	}
	if err := ce.StartCombatFromMob(attacker, defender); err != nil {
		t.Fatalf("StartCombatFromMob() error = %v", err)
	}
	defer ce.StopCombat(attacker)

	roller := NewScriptedRoller([]int{20, 1, 1})
	WithRoller(roller, func() {
		if err := ce.PerformInitialAttack(attacker, defender); err != nil {
			t.Fatalf("PerformInitialAttack() error = %v", err)
		}
	})

	if messageCalls != 0 {
		t.Fatalf("dead defender received %d combat messages, want 0", messageCalls)
	}
	if defender.GetHP() != 0 {
		t.Fatalf("dead defender HP = %d, want unchanged at 0", defender.GetHP())
	}
	if roller.Index != 2 {
		t.Fatalf("dead-defender attack consumed %d draws, want to-hit plus damage", roller.Index)
	}
}

func TestHandleSurvivingVictimState_AutoWimpyFleesAfterBleedingMessage(t *testing.T) {
	orig := GetCallbacks()
	defer SetCallbacks(orig)

	attacker := &msgMockCombatant{mockCombatant: mockCombatant{
		name: "a guard trainee", npc: true, room: 8105, hp: 20, maxHP: 20,
		position: PosFighting, fighting: &mockCombatant{name: "Cfighter"},
	}}
	defender := &msgMockCombatant{mockCombatant: mockCombatant{
		name: "Cfighter", room: 8105, hp: 4, maxHP: 20,
		position: PosFighting, fighting: &mockCombatant{name: "a guard trainee"},
	}}
	attacker.SetFightingBody(defender)
	defender.SetFightingBody(attacker)
	fled := false
	ce := NewCombatEngine()
	ce.SetCallbacks(&GameCallbacks{
		GetWimpyLev: func(bodyname Combatant) int { return 5 },
		GetSkill:    func(bodyname Combatant, skill int) int { return 0 },
		DoFlee: func(bodyname Combatant) {
			name := bodyname.GetName()

			fled = name == "Cfighter"
			defender.StopFighting()
		},
	})

	if ended := ce.handleSurvivingVictimState(attacker, defender, 3, PosFighting); !ended {
		t.Fatal("successful wimpy flee should end the current exchange")
	}
	if !fled {
		t.Fatal("low-HP player did not invoke the C wimpy flee hook")
	}
	want := "You wish that your wounds would stop BLEEDING so much!\r\n" +
		"You wimp out, and attempt to flee!\r\n"
	if got := strings.Join(defender.messages, ""); got != want {
		t.Fatalf("wimpy message order = %q, want %q", got, want)
	}
}

func TestHandleSurvivingVictimState_MobileWimpyCallsDirectFleeHook(t *testing.T) {
	orig := GetCallbacks()
	defer SetCallbacks(orig)

	attacker := &msgMockCombatant{mockCombatant: mockCombatant{
		name: "a hunter", npc: true, room: 8105, hp: 20, maxHP: 20,
		position: PosFighting,
	}}
	defender := &msgMockCombatant{mockCombatant: mockCombatant{
		name: "a wounded guard", npc: true, room: 8105, hp: 4, maxHP: 20,
		position: PosFighting,
	}}
	attacker.SetFightingBody(defender)
	defender.SetFightingBody(attacker)
	fled := false
	ce := NewCombatEngine()
	ce.SetCallbacks(&GameCallbacks{
		HasMobFlag: func(body Combatant, flag string) bool {
			return body == defender && flag == "MOB_WIMPY"
		},
		DoFlee: func(body Combatant) {
			fled = body == defender
			defender.StopFighting()
		},
	})

	if ended := ce.handleSurvivingVictimState(attacker, defender, 3, PosFighting); !ended {
		t.Fatal("mobile flee should end the current exchange")
	}
	if !fled {
		t.Fatal("low-HP MOB_WIMPY did not invoke the direct flee hook")
	}
}

func TestHandleSurvivingVictimState_PainAndObserverScream(t *testing.T) {
	origRoller := GetRoller()
	origCB := GetCallbacks()
	t.Cleanup(func() { SetRoller(origRoller); SetCallbacks(origCB) })
	roller := NewScriptedRoller([]int{0, 1})
	SetRoller(roller)
	SetCallbacks(defaultCombatCallbacks())

	attacker := &msgMockCombatant{mockCombatant: mockCombatant{
		name: "Attacker", npc: true, room: 8105, hp: 20, maxHP: 20,
		position: PosFighting, fighting: &mockCombatant{name: "Victim"},
	}}
	victim := &msgMockCombatant{mockCombatant: mockCombatant{
		name: "Victim", room: 8105, hp: 15, maxHP: 20,
		position: PosFighting, fighting: attacker,
	}}
	attacker.SetFightingBody(victim)
	ce := NewCombatEngine()
	var roomMessages []string
	ce.BroadcastFunc = func(_ int, message string, _ []Combatant) { roomMessages = append(roomMessages, message) }

	if ended := ce.handleSurvivingVictimState(attacker, victim, 6, PosFighting); ended {
		t.Fatal("surviving pain feedback ended the combat exchange")
	}
	if got, want := strings.Join(victim.messages, ""), "That really did HURT!\r\n"; got != want {
		t.Fatalf("pain actor output = %q, want %q", got, want)
	}
	if got, want := strings.Join(roomMessages, ""), "Victim screams in pain!\r\n"; got != want {
		t.Fatalf("pain observer output = %q, want %q", got, want)
	}
	if roller.Index != 1 {
		t.Fatalf("pain response consumed %d draws, want exactly the C Number(0,2) draw", roller.Index)
	}
}

func TestSendHitAndMissWithoutMessageFuncAreNoOps(t *testing.T) {
	ce := NewCombatEngine()
	atk := &msgMockCombatant{mockCombatant: mockCombatant{name: "Alice"}}
	def := &msgMockCombatant{mockCombatant: mockCombatant{name: "Bob"}}
	ce.sendHitMessage(atk, def, 25, 5)
	ce.sendMissMessage(atk, def, 5)
	if len(atk.messages) != 0 || len(def.messages) != 0 {
		t.Errorf("expected no invented fallback messages when MessageFunc is nil, got atk=%q def=%q", atk.messages, def.messages)
	}
}

// TestShopkeeperProtection_RemovesCombatPair is the DP-923 regression:
// shopkeeper protection must stop combat for both attacker and defender,
// matching C fight.c:1359-1366.
func TestShopkeeperProtection_RemovesCombatPair(t *testing.T) {
	orig := GetCallbacks()
	defer SetCallbacks(orig)

	attacker := &mockCombatant{name: "Attacker", hp: 100, maxHP: 100, room: 1, level: 20, position: PosFighting}
	defender := &mockCombatant{name: "Shopkeeper", hp: 100, maxHP: 100, room: 1, level: 20, npc: true, position: PosFighting}

	ce := NewCombatEngine()
	ce.SetCallbacks(&GameCallbacks{
		IsShopkeeper: func(bodyname Combatant) bool {
			name := bodyname.GetName()
			return name == "Shopkeeper"
		},
	})
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])

	if ce.IsFighting(attacker) {
		t.Error("expected Attacker to be removed from combat after shopkeeper protection")
	}
	if ce.IsFighting(defender) {
		t.Error("expected Shopkeeper to be removed from combat after shopkeeper protection")
	}
	if attacker.GetFighting() != "" {
		t.Errorf("expected Attacker.StopFighting called, still fighting %q", attacker.GetFighting())
	}
	if defender.GetFighting() != "" {
		t.Errorf("expected Shopkeeper.StopFighting called, still fighting %q", defender.GetFighting())
	}
}

type fixedRoller struct {
	number int
}

func (r fixedRoller) Number(_, _ int) int { return r.number }
func (r fixedRoller) Dice(_, _ int) int   { return 1 }
func (r fixedRoller) IntN(int) int        { return 0 }

type zeroTwiceThenOneRoller struct{ calls int }

func (r *zeroTwiceThenOneRoller) Number(_, _ int) int {
	r.calls++
	if r.calls <= 3 {
		return 0
	}
	return 1
}

func (r *zeroTwiceThenOneRoller) Dice(_, _ int) int { return 1 }
func (r *zeroTwiceThenOneRoller) IntN(int) int      { return 0 }

func TestMobRedirect_JailGuardSubduesInsteadOfDamaging(t *testing.T) {
	orig := GetCallbacks()
	defer SetCallbacks(orig)

	guard := &mockCombatant{
		name:       "jail guard",
		npc:        true,
		room:       8117,
		level:      30,
		hp:         80,
		maxHP:      100,
		position:   PosFighting,
		damageRoll: DiceRoll{Num: 10, Sides: 10},
	}
	victim := &mockCombatant{
		name:     "Thief",
		room:     8117,
		level:    20,
		hp:       50,
		maxHP:    50,
		position: PosFighting,
	}

	subdued := false
	ce := NewCombatEngine()
	ce.SetCallbacks(&GameCallbacks{
		MobHasJailGuardSpec: func(bodyname Combatant) bool {
			name := bodyname.GetName()
			return name == "jail guard"
		},
		HasAffect: func(bodyname Combatant, aff int) bool { return false },
		JailGuardSubdue: func(bodyguardName Combatant, bodyvictimName Combatant) bool {
			guardName := bodyguardName.GetName()
			victimName := bodyvictimName.GetName()

			subdued = guardName == "jail guard" && victimName == "Thief"
			return subdued
		},
	})
	if err := ce.StartCombat(guard, victim); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	if !ce.ApplyMobDamageRedirectsForDamage(guard, victim, 25) {
		t.Fatal("positive damage should enter the jail guard redirect")
	}

	if !subdued {
		t.Fatal("expected jail guard subdue callback")
	}
	if victim.GetHP() != 50 {
		t.Errorf("expected no live-path melee damage after subdue, hp=%d", victim.GetHP())
	}
	if ce.IsFighting(guard) || ce.IsFighting(victim) {
		t.Fatal("expected jail guard intercept to clear combat")
	}
}

// TestMobRedirect_JailGuardSubduesOnMiss pins damage()'s jail arm with a
// zero-damage swing. C nests the cart under no amount test at all
// (src/fight.c:1368-1375): one_hit's miss arm calls damage(ch, victim, 0, w_type)
// (src/fight.c:1806-1812), damage() arrests there, and the block sits above the
// hit/miss message path, so the victim sees the cart and never the swing. A
// port that gates the cart on a positive amount prints the miss line first and
// arrests on a later round — an extra line and an extra round of draws (R1/R3).
func TestMobRedirect_JailGuardSubduesOnMiss(t *testing.T) {
	orig := GetCallbacks()
	defer SetCallbacks(orig)

	guard := &mockCombatant{
		name:     "jail guard",
		npc:      true,
		room:     8117,
		level:    30,
		hp:       80,
		maxHP:    100,
		position: PosFighting,
	}
	victim := &mockCombatant{
		name:     "Thief",
		room:     8117,
		level:    20,
		hp:       50,
		maxHP:    50,
		position: PosFighting,
	}

	subdued := false
	ce := NewCombatEngine()
	ce.SetCallbacks(&GameCallbacks{
		MobHasJailGuardSpec: func(bodyname Combatant) bool { return bodyname.GetName() == "jail guard" },
		HasAffect:           func(Combatant, int) bool { return false },
		HasAffectStr:        func(Combatant, string) bool { return false },
		JailGuardSubdue: func(guardName, victimName Combatant) bool {
			subdued = guardName.GetName() == "jail guard" && victimName.GetName() == "Thief"
			return subdued
		},
	})
	if err := ce.StartCombat(guard, victim); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	if !ce.ApplyMobDamageRedirectsForDamage(guard, victim, 0) {
		t.Fatal("zero-damage swing must enter the jail guard redirect (src/fight.c:1368-1375)")
	}
	if !subdued {
		t.Fatal("expected jail guard subdue callback on a miss")
	}
	if ce.IsFighting(guard) || ce.IsFighting(victim) {
		t.Fatal("expected the jail guard intercept to clear combat")
	}
}

func TestMobRedirect_JailGuardDoesNotSubdueInvisibleVictim(t *testing.T) {
	orig := GetCallbacks()
	defer SetCallbacks(orig)

	guard := &mockCombatant{name: "jail guard", npc: true, room: 8117, level: 30, hp: 80, maxHP: 100}
	victim := &mockCombatant{name: "Thief", room: 8117, level: 20, hp: 1000, maxHP: 1000}
	subdued := false
	ce := NewCombatEngine()
	ce.SetCallbacks(&GameCallbacks{
		MobHasJailGuardSpec: func(Combatant) bool { return true },
		CanSee:              func(observer, subject Combatant) bool { return false },
		HasAffect:           func(Combatant, int) bool { return false },
		HasAffectStr:        func(Combatant, string) bool { return false },
		JailGuardSubdue: func(Combatant, Combatant) bool {
			subdued = true
			return true
		},
	})

	if ce.applyMobCombatRedirects(guard, victim) {
		t.Fatal("invisible victim triggered the jail-guard redirect")
	}
	if subdued {
		t.Fatal("jail guard subdue callback ran for an invisible victim")
	}
}

func TestMobRedirect_NonJailMobDoesNotSubdue(t *testing.T) {
	orig := GetCallbacks()
	defer SetCallbacks(orig)

	attacker := &mockCombatant{
		name:       "angry mob",
		npc:        true,
		room:       8117,
		level:      30,
		hp:         80,
		maxHP:      100,
		position:   PosFighting,
		damageRoll: DiceRoll{Num: 10, Sides: 10},
	}
	// HP set high so the attacker's 10d10 round cannot kill the victim and end
	// combat — otherwise the "combat continues" assertion below is nondeterministic.
	victim := &mockCombatant{
		name:     "Thief",
		room:     8117,
		level:    20,
		hp:       1000,
		maxHP:    1000,
		position: PosFighting,
	}

	subdued := false
	ce := NewCombatEngine()
	ce.SetCallbacks(&GameCallbacks{
		MobHasJailGuardSpec: func(bodyname Combatant) bool { return false },
		HasAffect:           func(bodyname Combatant, aff int) bool { return false },
		JailGuardSubdue: func(bodyguardName Combatant, bodyvictimName Combatant) bool {
			subdued = true
			return true
		},
	})
	if err := ce.StartCombat(attacker, victim); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: victim}])

	if subdued {
		t.Fatal("expected JailGuardSubdue not to fire for non-jail mob")
	}
	if !ce.IsFighting(attacker) || !ce.IsFighting(victim) {
		t.Fatal("expected combat to continue normally")
	}
}

func TestMobRedirect_CharmedPetRetargetsToMaster(t *testing.T) {
	orig := GetCallbacks()
	defer SetCallbacks(orig)

	attacker := &mockCombatant{name: "angry mob", npc: true, room: 10, level: 15, hp: 50, maxHP: 50, position: PosFighting}
	pet := &mockCombatant{name: "charmed pet", npc: true, room: 10, level: 5, hp: 50, maxHP: 50, position: PosFighting}
	master := &mockCombatant{name: "Master", room: 10, level: 20, hp: 50, maxHP: 50, position: PosFighting}

	ce := NewCombatEngine()
	ce.SetCallbacks(&GameCallbacks{
		HasAffect: func(bodyname Combatant, aff int) bool {
			name := bodyname.GetName()

			return name == "charmed pet" && aff == AFF_CHARM
		},
		GetFollowing: func(bodyname Combatant) Combatant {
			name := bodyname.GetName()

			if name == "charmed pet" {
				return master
			}
			return nil
		},
		GetRoomCombatants: func(roomVNum int) []Combatant {
			return []Combatant{attacker, pet, master}
		},
	})
	if err := ce.StartCombat(attacker, pet); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	WithRoller(fixedRoller{number: 0}, func() {
		ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: pet}])
	})

	if attacker.GetFighting() != "Master" {
		t.Fatalf("expected attacker retargeted to Master, got %q", attacker.GetFighting())
	}
	if _, ok := ce.combatPairs[CombatPairKey{Attacker: attacker, Target: master}]; !ok {
		t.Fatal("expected combat pair redirected to Master")
	}
	if pet.GetHP() != 50 {
		t.Errorf("expected charmed pet to take no damage during redirect, hp=%d", pet.GetHP())
	}
}

func TestMobRedirect_HighLevelSwitcheroo(t *testing.T) {
	orig := GetCallbacks()
	defer SetCallbacks(orig)

	dragon := &mockCombatant{name: "dragon", npc: true, room: 20, level: 30, hp: 200, maxHP: 200, position: PosFighting}
	tank := &mockCombatant{name: "Tank", room: 20, level: 20, hp: 100, maxHP: 100, position: PosFighting}
	rogue := &mockCombatant{name: "Rogue", room: 20, level: 20, hp: 100, maxHP: 100, position: PosFighting, fighting: &mockCombatant{name: "dragon"}}
	rogue.SetFightingBody(dragon)

	ce := NewCombatEngine()
	ce.SetCallbacks(&GameCallbacks{
		GetRoomCombatants: func(roomVNum int) []Combatant {
			// C scans the complete room list, including the current
			// defender. Keep the alternate fighter first so the fixed
			// switcheroo draw selects Rogue, as the source call path does.
			return []Combatant{dragon, rogue, tank}
		},
	})
	if err := ce.StartCombat(dragon, tank); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	roller := &zeroTwiceThenOneRoller{}
	WithRoller(roller, func() {
		ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: dragon, Target: tank}])
	})

	if dragon.GetFighting() != "Rogue" {
		t.Fatalf("expected high-level mob retargeted to Rogue, got %q (roller calls=%d)", dragon.GetFighting(), roller.calls)
	}
	if _, ok := ce.combatPairs[CombatPairKey{Attacker: dragon, Target: rogue}]; !ok {
		t.Fatal("expected combat pair redirected to Rogue")
	}
	if tank.GetHP() != 100 {
		t.Errorf("expected original defender to take no damage during switcheroo, hp=%d", tank.GetHP())
	}
}

func TestHandleDeath_PassesAttackType(t *testing.T) {
	// StartCombat now stands the defender at entry (C set_fighting,
	// fight.c:223), so the defender is AWAKE: dex-based AC applies and a
	// natural 1 always misses. A fixed stream makes the retry loop below
	// deterministic instead of a ~0.5% flake.
	dprng.ResetStream(1)

	// The death callback must receive C's w_type: TYPE_HIT + the weapon's
	// val3 offset (fight.c:1792-1806), because make_corpse selects the
	// corpse's long description from that TYPE_* constant (fight.c:283-370).
	orig := GetCallbacks()
	defer SetCallbacks(orig)
	cb := defaultCombatCallbacks()
	cb.GetWeaponInfo = func(chName Combatant) (wType, damDice, damSize int, isBlessed bool) {
		if chName.GetName() == "Attacker" {
			return 3, 1, 8, false // slash
		}
		return 0, 0, 0, false
	}
	SetCallbacks(cb)

	attacker := &mockCombatant{
		name:     "Attacker",
		npc:      false,
		level:    30,
		hp:       100,
		maxHP:    100,
		position: PosStanding,
	}
	defender := &mockCombatant{
		name:     "Defender",
		npc:      true,
		level:    1,
		hp:       1,
		maxHP:    10,
		position: PosSleeping,
	}

	ce := NewCombatEngine()
	err := ce.StartCombat(attacker, defender)
	if err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	deathFuncCalled := false
	receivedAttackType := -1
	ce.DeathFunc = func(victim, killer Combatant, attackType int) {
		deathFuncCalled = true
		receivedAttackType = attackType
	}

	pairKey := CombatPairKey{Attacker: attacker, Target: defender}
	pair := ce.combatPairs[pairKey]

	// Run processCombatPair until a blow lands. Reset the defender to just
	// above the POS_DEAD floor (-11, DP-1021) each iteration so ANY landed hit
	// is lethal — the loop only needs to survive natural-1 misses, not also
	// roll >=12 damage. Resetting to hp=1 made the kill depend on the damage
	// roll crossing -11, which flaked when 10 straight swings rolled low.
	for i := 0; i < 10 && !deathFuncCalled; i++ {
		defender.hp = -10
		ce.processCombatPair(pair)
	}

	if !deathFuncCalled {
		t.Fatal("DeathFunc was not called")
	}

	// C passes one_hit's w_type (TYPE_HIT + weapon offset) to damage(), which
	// hands it to die_with_killer -> raw_kill -> make_corpse. Slash's offset is
	// 3, so the callback must see TYPE_SLASH, not AttackNormal.
	if receivedAttackType != TYPE_SLASH {
		t.Errorf("expected attackType %d (TYPE_HIT+3, TYPE_SLASH), got %d; the death "+
			"callback feeds make_corpse's corpse wording", TYPE_SLASH, receivedAttackType)
	}
}

// dp900Fighter returns a mock combatant tuned to land hits deterministically.
//
// TestMain (formulas_test.go) wires GetSkill to return values for parry tests.
// Making these mocks NPCs (npc: true) short-circuits player parry; because they
// do not have AFF_DODGE, the dodge path does not consume roller values either.
//
// Level 10 keeps GetAttacksPerRound at its baseline 1 attack without firing
// the level-gated bonus-attack d100 rolls (formulas.go:578-602), so the only
// roller call before the hit roll is the single Number(0,500) probe at line 602.
func dp900Fighter(name string) *mockCombatant {
	return &mockCombatant{
		name:       name,
		npc:        true,
		hp:         100,
		maxHP:      100,
		room:       1,
		level:      10,
		thac0:      1,
		ac:         10,
		hitroll:    50,
		intVal:     25,
		wis:        25,
		damageRoll: DiceRoll{Num: 1, Sides: 8, Plus: 5},
		position:   PosStanding,
	}
}

// TestPerformRound_DefenderRetaliates is the DP-900 regression: previously
// PerformRound only processed pair.Attacker, so defenders never swung. With the
// fix it iterates both sides of every pair, so both the attacker and the
// defender deal damage in the same round.
//
// Determinism: a ScriptedRoller forces every d20 to 20 (natural-20 auto-hit).
// The remaining values feed the attacks-per-round probe and the damage dice.
// The pattern repeats for each combatant's edge.

func TestStartCombatFromMobDefersDefenderEnrollment(t *testing.T) {
	original := GetCallbacks()
	t.Cleanup(func() { SetCallbacks(original) })
	SetCallbacks(defaultCombatCallbacks())

	attacker := &mockCombatant{
		name: "stalker", npc: true, room: 1, level: 40, hp: 100, maxHP: 100,
		position: PosStanding,
	}
	defender := &mockCombatant{
		name: "victim", room: 1, level: 40, hp: 100, maxHP: 100,
		position: PosStanding,
	}

	ce := NewCombatEngine()
	ce.MessageFunc = func(Combatant, Combatant, int, int) bool { return true }
	if err := ce.StartCombatFromMob(attacker, defender); err != nil {
		t.Fatalf("StartCombatFromMob failed: %v", err)
	}
	if got := defender.GetFighting(); got != "" {
		t.Fatalf("defender fighting before damage = %q, want empty", got)
	}
	if err := ce.PerformInitialAttack(attacker, defender); err != nil {
		t.Fatalf("PerformInitialAttack failed: %v", err)
	}
	if got := defender.GetFighting(); got != attacker.GetName() {
		t.Fatalf("defender fighting after damage = %q, want %q", got, attacker.GetName())
	}
}

func TestPerformRoundUsesReverseEngagementOrder(t *testing.T) {
	attacker := dp900Fighter("Attacker")
	defender := dp900Fighter("Defender")

	ce := NewCombatEngine()
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	var swingOrder []string
	ce.MessageFunc = func(attacker, _ Combatant, _ int, _ int) bool {
		swingOrder = append(swingOrder, attacker.GetName())
		return true
	}

	old := GetRoller()
	SetRoller(NewScriptedRoller([]int{
		900, 20, 8, // defender → attacker
		900, 20, 8, // attacker → defender
	}))
	defer SetRoller(old)

	ce.PerformRound()

	if got, want := strings.Join(swingOrder, ","), "Defender,Attacker"; got != want {
		t.Fatalf("swing order = %s, want %s", got, want)
	}
}

// TestPerformRound_BothSidesDealDamageOverRounds runs several rounds and
// confirms both combatants bleed HP — the core symptom from the Fable repro
// ("player HP never moves"). Same deterministic roller as the single-round
// test, sized to cover 10 rounds × 2 edges.
func TestPerformRound_BothSidesDealDamageOverRounds(t *testing.T) {
	p := dp900Fighter("Player")
	m := dp900Fighter("Mob")

	ce := NewCombatEngine()
	if err := ce.StartCombat(p, m); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	old := GetRoller()
	// 10 rounds × 2 edges × 3 values = 60; supply extra headroom. ScriptedRoller
	// wraps if it runs short, so this is belt-and-suspenders.
	script := make([]int, 0, 100)
	for i := 0; i < 25; i++ {
		script = append(script, 900, 20, 8) // one edge: probe, hit, dmg
	}
	SetRoller(NewScriptedRoller(script))
	defer SetRoller(old)

	for i := 0; i < 10; i++ {
		if p.GetHP() <= 0 || m.GetHP() <= 0 {
			break
		}
		ce.PerformRound()
	}

	if p.GetHP() >= 100 {
		t.Errorf("DP-900: player should have lost HP over 10 rounds, still %d", p.GetHP())
	}
	if m.GetHP() >= 100 {
		t.Errorf("DP-900: mob should have lost HP over 10 rounds, still %d", m.GetHP())
	}
}

func TestProcessCombatPair_ParryDefersReductionToOpponentsTurn(t *testing.T) {
	mob := &mockCombatant{
		name:       "orc",
		npc:        true,
		hp:         100,
		maxHP:      100,
		room:       1,
		level:      11, // C NPC baseline: 2 attacks
		thac0:      1,
		ac:         100,
		hitroll:    50,
		damageRoll: DiceRoll{Num: 1, Sides: 1},
		position:   PosStanding,
		fighting:   &mockCombatant{name: "parry_warrior"},
	}
	player := &mockCombatant{
		name:     "parry_warrior",
		npc:      false,
		hp:       100,
		maxHP:    100,
		room:     1,
		level:    20,
		thac0:    1,
		ac:       100,
		hitroll:  50,
		dex:      10,
		position: PosStanding,
		fighting: &mockCombatant{name: "orc"},
	}
	mob.SetFightingBody(player)
	player.SetFightingBody(mob)

	ce := NewCombatEngine()
	var observerMessages []string
	ce.BroadcastFunc = func(_ int, message string, _ []Combatant) { observerMessages = append(observerMessages, message) }
	// act(..., TO_ROOM) walks world[].people (src/comm.c:2541-2550); the test
	// room list is [player, mob] so the room act reaches the mob and the
	// BroadcastFunc fallback stays unused.
	oldCallbacks := GetCallbacks()
	merged := GameCallbacks{}
	if oldCallbacks != nil {
		merged = *oldCallbacks
	}
	merged.GetRoomCombatants = func(int) []Combatant { return []Combatant{player, mob} }
	SetCallbacks(&merged)
	defer SetCallbacks(oldCallbacks)
	hits := 0
	// DamageFunc runs once for every landed hit, on the same path that
	// applies the damage.
	ce.DamageFunc = func(bodyvictimName Combatant) {
		victimName := bodyvictimName.GetName()

		if victimName == "parry_warrior" {
			hits++
		}
	}
	old := GetRoller()
	// First mob turn: bonus probe, then two hit/damage pairs. The player then
	// succeeds on its own parry-position probe. The next mob turn is reduced
	// from two attacks to one.
	SetRoller(NewScriptedRoller([]int{900, 20, 1, 20, 1, 80, 900, 20, 1}))
	defer SetRoller(old)

	pair := &CombatPair{Attacker: mob, Defender: player}
	ce.processCombatPair(pair)
	if hits != 2 {
		t.Fatalf("hits before opponent prepares parry = %d, want 2", hits)
	}

	player.messages = nil
	mob.messages = nil
	observerMessages = nil
	ce.prepareRoundDefense(player, mob)
	if got, want := strings.Join(player.messages, ""), "With a dazzling show of swordplay, you move into defensive position...\r\n"; got != want {
		t.Fatalf("parry actor output = %q, want %q", got, want)
	}
	// C sends the TO_ROOM line to the opponent too, before its TO_VICT line
	// (src/fight.c:1959-1962); both acts admit the sighted opponent, so its
	// transcript carries the room rendering and then the your-form.
	if got, want := strings.Join(mob.messages, ""), "Parry_warrior displays a dazzling show of swordplay, fending off orc's every blow!\r\n"+
		"Parry_warrior displays a dazzling show of swordplay, fending off your every blow!\r\n"; got != want {
		t.Fatalf("parry victim output = %q, want %q", got, want)
	}
	// The TO_ROOM act walked the wired room list, so the BroadcastFunc
	// fallback (no game-layer roster) stays unused.
	if len(observerMessages) != 0 {
		t.Fatalf("parry room fallback output = %q, want none", strings.Join(observerMessages, ""))
	}
	if hits != 2 {
		t.Fatalf("preparing parry performed an immediate attack: hits = %d, want 2", hits)
	}

	ce.processCombatPair(pair)
	if hits != 3 {
		t.Fatalf("hits after deferred parry reduction = %d, want 3", hits)
	}
	if got := player.GetHP(); got != 97 {
		t.Fatalf("player HP after 2-hit then parried 1-hit turns = %d, want 97", got)
	}
}

func TestSendDefenseActSkipsBroadcastFallbackWhenRoomListFilteredEmpty(t *testing.T) {
	fighter := &msgMockCombatant{mockCombatant: mockCombatant{
		name: "ItemMage", room: 8162, position: PosFighting, npc: false,
	}}
	blindOpponent := &msgMockCombatant{mockCombatant: mockCombatant{
		name: "ItemPeer", room: 8162, position: PosFighting, fighting: fighter, npc: false,
	}}
	sleeper := &msgMockCombatant{mockCombatant: mockCombatant{
		name: "Sleeper", room: 8162, position: PosSleeping, npc: false,
	}}
	fighter.SetFightingBody(blindOpponent)

	ce := NewCombatEngine()
	var fallbackMessages []string
	ce.BroadcastFunc = func(_ int, message string, _ []Combatant) { fallbackMessages = append(fallbackMessages, message) }

	oldCallbacks := GetCallbacks()
	merged := GameCallbacks{}
	if oldCallbacks != nil {
		merged = *oldCallbacks
	}
	merged.GetRoomCombatants = func(int) []Combatant { return []Combatant{fighter, blindOpponent, sleeper} }
	merged.CanSee = func(observer, _ Combatant) bool { return observer != blindOpponent }
	SetCallbacks(&merged)
	defer SetCallbacks(oldCallbacks)

	oldRoller := GetRoller()
	SetRoller(NewScriptedRoller([]int{0}))
	defer SetRoller(oldRoller)

	// 1. Parry TO_ROOM (hide_invisible=TRUE): blindOpponent cannot see fighter
	// and sleeper is asleep, so zero receivers qualify — BroadcastFunc must NOT
	// fire, and blindOpponent must get only its TO_VICT "Someone ..." line.
	ce.prepareRoundDefense(fighter, blindOpponent)
	if len(fallbackMessages) != 0 {
		t.Fatalf("parry BroadcastFunc fallback fired unexpectedly: %q", strings.Join(fallbackMessages, ""))
	}
	if got, want := strings.Join(blindOpponent.messages, ""), "Someone displays a dazzling show of swordplay, fending off your every blow!\r\n"; got != want {
		t.Fatalf("blind opponent parry output = %q, want %q", got, want)
	}
	if len(sleeper.messages) != 0 {
		t.Fatalf("sleeper received parry output: %q", strings.Join(sleeper.messages, ""))
	}

	// 2. Dodge/pain TO_NOTVICT: only sleeper is a non-fighter, non-opponent
	// occupant, so zero observers qualify — BroadcastFunc must NOT fire.
	ce.sendDefenseObserverMessage(fighter, blindOpponent, func(Combatant) string { return "observer line\r\n" })
	if len(fallbackMessages) != 0 {
		t.Fatalf("observer BroadcastFunc fallback fired unexpectedly: %q", strings.Join(fallbackMessages, ""))
	}
	if len(sleeper.messages) != 0 {
		t.Fatalf("sleeper received observer output: %q", strings.Join(sleeper.messages, ""))
	}
}

func TestProcessCombatPair_MobileDodgeEmitsAllCOutputs(t *testing.T) {
	origRoller := GetRoller()
	origCB := GetCallbacks()
	t.Cleanup(func() { SetRoller(origRoller); SetCallbacks(origCB) })
	SetRoller(NewScriptedRoller([]int{900, 0}))
	SetCallbacks(&GameCallbacks{HasAffect: func(c Combatant, affect int) bool {
		return c.GetName() == "dodging_mob" && affect == AFF_DODGE
	}})

	mob := &mockCombatant{name: "dodging_mob", npc: true, room: 1, level: 10, hp: 100, maxHP: 100, position: PosStanding}
	player := &mockCombatant{name: "Hero", room: 1, level: 20, hp: 100, maxHP: 100, position: PosStanding}
	mob.SetFightingBody(player)
	player.SetFightingBody(mob)
	ce := NewCombatEngine()
	var roomMessages []string
	ce.BroadcastFunc = func(_ int, message string, _ []Combatant) { roomMessages = append(roomMessages, message) }
	ce.processCombatPair(&CombatPair{Attacker: mob, Defender: player})

	if len(mob.messages) == 0 || mob.messages[0] != "You dodge!\r\n" {
		t.Fatalf("dodge actor output = %q, want leading exact C line", strings.Join(mob.messages, ""))
	}
	if len(player.messages) == 0 || player.messages[0] != "Dodging_mob dodges your attack!\r\n" {
		t.Fatalf("dodge victim output = %q, want leading exact C line", strings.Join(player.messages, ""))
	}
	if len(roomMessages) == 0 || roomMessages[0] != "Dodging_mob dodges Hero's attack!\r\n" {
		t.Fatalf("dodge room output = %q, want leading exact C line", strings.Join(roomMessages, ""))
	}
}

// TestPerformRound_IgnoresNonFightingCombatant confirms a combatant whose
// FIGHTING target was cleared (e.g. fled) does not get a phantom attack — the
// fix resolves each fighter's actual FIGHTING target rather than blindly
// processing every pair edge.
func TestPerformRound_IgnoresNonFightingCombatant(t *testing.T) {
	attacker := dp900Fighter("Attacker")
	defender := dp900Fighter("Defender")

	ce := NewCombatEngine()
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	// Defender "flees" — clears its own FIGHTING but the pair still exists.
	defender.SetFightingBody(nil)

	startHP := attacker.GetHP()
	ce.PerformRound()

	if attacker.GetHP() != startHP {
		t.Errorf("DP-900: attacker should not be hit by a non-fighting defender, HP %d → %d", startHP, attacker.GetHP())
	}
}

// -----------------------------------------------------------------------------
// DP-1032: mob wait-state enforcement in combat rounds
// -----------------------------------------------------------------------------

type waitStateMockCombatant struct {
	mockCombatant
	waitState int // ch->wait (WAIT_STATE)
	mobWait   int // GET_MOB_WAIT (the Lua bridge's timer)
}

func (m *waitStateMockCombatant) GetWaitState() int      { return m.waitState }
func (m *waitStateMockCombatant) SetWaitState(ticks int) { m.waitState = ticks }
func (m *waitStateMockCombatant) DecrementWaitState() {
	if m.waitState > 0 {
		m.waitState--
	}
}

func (m *waitStateMockCombatant) GetMobWait() int       { return m.mobWait }
func (m *waitStateMockCombatant) SetMobWait(pulses int) { m.mobWait = pulses }

// TestProcessCombatPair_MobWithWaitStillAttacks — DP-1215/DP-1473: C's
// perform_violence zeroes mob attacks only for GET_MOB_WAIT (written solely
// by the Lua bridge, scripts.c:2015-2018), NOT for ch->wait (written by
// WAIT_STATE, utils.h:462-464 — a bash's victim wait, invisible to the
// violence pass). A mob carrying only a ch->wait still stands up and attacks
// in the same round, and the engine never decrements ch->wait (only
// descriptors drain it, comm.c:597).
func TestProcessCombatPair_MobWithWaitStillAttacks(t *testing.T) {
	attacker := &waitStateMockCombatant{
		mockCombatant: mockCombatant{name: "Orc", npc: true, room: 1, position: PosSitting, fighting: &mockCombatant{name: "Hero"}, hp: 100, maxHP: 100, level: 10, ac: 10},
		waitState:     2,
	}
	defender := &mockCombatant{name: "Hero", room: 1, position: PosFighting, hp: 100, maxHP: 100, ac: 10}
	attacker.SetFightingBody(defender)

	ce := NewCombatEngine()
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}
	// StartCombat stands the attacker at entry (C set_fighting, fight.c:223);
	// re-down the attacker to model a mid-fight bash.
	attacker.SetPosition(PosSitting)

	var broadcasts []string
	ce.BroadcastFunc = func(roomVNum int, message string, excludedBodies []Combatant) {
		broadcasts = append(broadcasts, message)
	}
	var attackMessages int
	ce.MessageFunc = func(attacker, defender Combatant, dam, attackType int) bool {
		attackMessages++
		return true
	}
	origCB := GetCallbacks()
	t.Cleanup(func() { SetCallbacks(origCB) })
	SetCallbacks(defaultCombatCallbacks())

	WithRoller(NewScriptedRoller([]int{20, 1, 20, 1}), func() {
		ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])
	})

	// The mob stands (scramble broadcast) — ch->wait does NOT block stand-up.
	if attacker.GetPosition() != PosFighting {
		t.Errorf("mob should stand (ch->wait does not block stand-up): pos %d, want %d", attacker.GetPosition(), PosFighting)
	}
	if len(broadcasts) == 0 || !strings.Contains(broadcasts[0], "scrambles") {
		t.Errorf("expected scramble broadcast, got %v", broadcasts)
	}
	// ch->wait does NOT zero attacks: the scripted hit lands via MessageFunc.
	if attackMessages == 0 {
		t.Errorf("ch->wait must not zero attacks: attackMessages = %d", attackMessages)
	}
	// ch->wait is NOT decremented by the engine (it drains in the heartbeat,
	// matching C's comm.c:597 descriptor-loop decrement, not perform_violence).
	if attacker.waitState != 2 {
		t.Errorf("mob ch->wait should NOT be decremented by the engine: got %d, want 2", attacker.waitState)
	}
}

// TestProcessCombatPair_MobWaitZeroesAttacksAndDrains — DP-1473: C
// perform_violence zeroes a mob's attacks while GET_MOB_WAIT > 0 and
// subtracts PULSE_VIOLENCE per pass (src/fight.c:1977-1981). The counter is
// unclamped: a value under one PULSE_VIOLENCE goes negative, and the negative
// counter still blocks the NPC stand-up because C tests !GET_MOB_WAIT
// (src/fight.c:1982-1986).
func TestProcessCombatPair_MobWaitZeroesAttacksAndDrains(t *testing.T) {
	attacker := &waitStateMockCombatant{
		mockCombatant: mockCombatant{name: "Orc", npc: true, room: 1, position: PosFighting, fighting: &mockCombatant{name: "Hero"}, hp: 100, maxHP: 100, level: 10, ac: 10},
		mobWait:       2 * engine.PULSE_VIOLENCE,
	}
	defender := &mockCombatant{name: "Hero", room: 1, position: PosFighting, hp: 1000, maxHP: 1000, ac: 10}
	attacker.SetFightingBody(defender)

	ce := NewCombatEngine()
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}
	var broadcasts []string
	ce.BroadcastFunc = func(roomVNum int, message string, excludedBodies []Combatant) {
		broadcasts = append(broadcasts, message)
	}
	var attackMessages int
	ce.MessageFunc = func(attacker, defender Combatant, dam, attackType int) bool {
		attackMessages++
		return true
	}
	origCB := GetCallbacks()
	t.Cleanup(func() { SetCallbacks(origCB) })
	SetCallbacks(defaultCombatCallbacks())

	startHP := defender.GetHP()
	// Per-pass draw order: the attacks-count roll runs before the wait gate,
	// so passes 1-2 each consume one value while zeroed; pass 3 draws the
	// count (20: no extra attack), an auto-hit to-roll (20) and the bare-hand
	// die (1).
	WithRoller(NewScriptedRoller([]int{20, 1, 20, 20, 1, 20, 1}), func() {
		ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])
		if len(broadcasts) != 0 || attackMessages != 0 {
			t.Fatalf("GET_MOB_WAIT must zero attacks: broadcasts = %v, attackMessages = %d", broadcasts, attackMessages)
		}
		if got := attacker.GetMobWait(); got != engine.PULSE_VIOLENCE {
			t.Fatalf("GET_MOB_WAIT after one pass = %d, want %d", got, engine.PULSE_VIOLENCE)
		}

		ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])
		if got := attacker.GetMobWait(); got != 0 {
			t.Fatalf("GET_MOB_WAIT after two passes = %d, want 0", got)
		}

		ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])
	})
	// The scripted rolls were never consumed while attacks were zeroed: the
	// defender is untouched until the counter clears, and the round after
	// clearance attacks again.
	if got := defender.GetHP(); got >= startHP {
		t.Errorf("attacks did not resume after the timer cleared: defender HP = %d, want < %d", got, startHP)
	}
	if attackMessages == 0 {
		t.Errorf("no attack output after the timer cleared: attackMessages = %d", attackMessages)
	}
}

// TestProcessCombatPair_MobWaitBlocksStandUp — DP-1473: the NPC scramble to
// its feet is gated on a clear GET_MOB_WAIT (src/fight.c:1982-1986), and C
// never clamps the counter, so a negative value keeps blocking the stand-up.
func TestProcessCombatPair_MobWaitBlocksStandUp(t *testing.T) {
	attacker := &waitStateMockCombatant{
		mockCombatant: mockCombatant{name: "Orc", npc: true, room: 1, position: PosSitting, fighting: &mockCombatant{name: "Hero"}, hp: 100, maxHP: 100, level: 10, ac: 10},
		mobWait:       30, // 1.5 PULSE_VIOLENCE: one pass leaves it negative
	}
	defender := &mockCombatant{name: "Hero", room: 1, position: PosFighting, hp: 1000, maxHP: 1000, ac: 10}
	attacker.SetFightingBody(defender)

	ce := NewCombatEngine()
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}
	attacker.SetPosition(PosSitting)
	var broadcasts []string
	ce.BroadcastFunc = func(roomVNum int, message string, excludedBodies []Combatant) {
		broadcasts = append(broadcasts, message)
	}
	origCB := GetCallbacks()
	t.Cleanup(func() { SetCallbacks(origCB) })
	SetCallbacks(defaultCombatCallbacks())

	WithRoller(NewScriptedRoller([]int{20, 1}), func() {
		ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])
		if attacker.GetPosition() != PosSitting {
			t.Fatalf("mob stood while GET_MOB_WAIT = %d", attacker.GetMobWait())
		}
		if got := attacker.GetMobWait(); got != 30-engine.PULSE_VIOLENCE {
			t.Fatalf("GET_MOB_WAIT after one pass = %d, want %d", got, 30-engine.PULSE_VIOLENCE)
		}
		if len(broadcasts) != 0 {
			t.Fatalf("zeroed round emitted output: %v", broadcasts)
		}

		// 10 - 20 = -10: unclamped, and the negative counter still blocks.
		ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])
		if attacker.GetPosition() != PosSitting {
			t.Fatalf("mob stood while GET_MOB_WAIT is negative (%d)", attacker.GetMobWait())
		}
		if got := attacker.GetMobWait(); got != 30-2*engine.PULSE_VIOLENCE {
			t.Fatalf("GET_MOB_WAIT must drain unclamped: got %d, want %d", got, 30-2*engine.PULSE_VIOLENCE)
		}

		attacker.SetMobWait(0)
		ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])
		if attacker.GetPosition() != PosFighting {
			t.Fatal("mob did not stand once GET_MOB_WAIT cleared")
		}
	})
}

// TestProcessCombatPair_MobStandsWhenDowned — DP-1215: a downed mob (below
// PosFighting) always stands up on its combat turn, regardless of wait. The
// scramble broadcast is emitted (capitalized). Matches C fight.c:1982-1986.
func TestProcessCombatPair_MobStandsWhenDowned(t *testing.T) {
	attacker := &waitStateMockCombatant{
		mockCombatant: mockCombatant{name: "a guard trainee", npc: true, room: 1, position: PosSitting, fighting: &mockCombatant{name: "Hero"}, hp: 100, maxHP: 100, level: 10, ac: 10, sex: 0},
		waitState:     0,
	}
	defender := &mockCombatant{name: "Hero", room: 1, position: PosFighting, hp: 100, maxHP: 100, ac: 10}
	attacker.SetFightingBody(defender)

	ce := NewCombatEngine()
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}
	// StartCombat stands the attacker at entry (C set_fighting, fight.c:223);
	// re-down the attacker to model a mid-fight bash.
	attacker.SetPosition(PosSitting)

	var broadcasts []string
	ce.BroadcastFunc = func(roomVNum int, message string, excludedBodies []Combatant) {
		broadcasts = append(broadcasts, message)
	}
	origCB := GetCallbacks()
	t.Cleanup(func() { SetCallbacks(origCB) })
	SetCallbacks(defaultCombatCallbacks())

	ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])

	if attacker.GetPosition() != PosFighting {
		t.Errorf("downed mob should stand: pos %d, want %d", attacker.GetPosition(), PosFighting)
	}
	// Capitalization (R1): C act() → CAP uppercases the first byte. "a guard
	// trainee" → "A guard trainee scrambles to his feet!".
	if len(broadcasts) == 0 {
		t.Fatal("expected scramble broadcast")
	}
	if want := "A guard trainee scrambles to his feet!"; broadcasts[0] != want {
		t.Errorf("scramble capitalization: got %q, want %q", broadcasts[0], want)
	}
}

// -----------------------------------------------------------------------------
// DP-1213: positive-damage skill enrollment + downed-mob stand-up
// -----------------------------------------------------------------------------

// TestStartCombat_EnrollsDefenderWhoseFightingWasPreSet — DoSpellDamage sets
// the victim's FIGHTING field directly (damage_stubs.go) without enrolling it
// in combatOrder. StartCombat must STILL prepend such a defender (C:
// set_fighting adds both combatants to combat_list); previously the prepend
// was gated on an empty FIGHTING field, so positive-damage skill victims
// never got a turn (DP-1213).
func TestStartCombat_EnrollsDefenderWhoseFightingWasPreSet(t *testing.T) {
	attacker := &mockCombatant{name: "Rogue", room: 1, position: PosFighting, hp: 100, maxHP: 100}
	defender := &mockCombatant{name: "Guard", npc: true, room: 1, position: PosFighting, hp: 100, maxHP: 100}
	defender.SetFightingBody(attacker) // exactly what DoSpellDamage does before enrollment

	ce := NewCombatEngine()
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat: %v", err)
	}

	inOrder := map[string]bool{}
	for _, f := range ce.combatOrder {
		if f != nil {
			inOrder[f.GetName()] = true
		}
	}
	if !inOrder["Rogue"] {
		t.Error("attacker missing from combatOrder")
	}
	if !inOrder["Guard"] {
		t.Error("defender with pre-set FIGHTING missing from combatOrder — it would never get a turn (DP-1213)")
	}
	if defender.GetFighting() != "Rogue" {
		t.Errorf("defender should keep fighting its pre-set target, got %q", defender.GetFighting())
	}
	if attacker.GetFighting() != "Guard" {
		t.Errorf("attacker should fight the defender, got %q", attacker.GetFighting())
	}
}

// TestStartCombat_DrawsNoRNG — C's set_fighting is pure combat_list
// manipulation, so StartCombat must advance the shared dprng stream by ZERO
// (R3a). sendSkillResult calls it between the skill_message dice and the
// deferred improvement; a phantom draw there would be the DP-1212 class of
// stream desync.
func TestStartCombat_DrawsNoRNG(t *testing.T) {
	const seed = 123
	dprng.ResetStream(seed)
	wantNext := dprng.Number(0, 999)

	dprng.ResetStream(seed)
	attacker := &mockCombatant{name: "Rogue", room: 1, position: PosFighting, hp: 100, maxHP: 100}
	defender := &mockCombatant{name: "Guard", npc: true, room: 1, position: PosFighting, hp: 100, maxHP: 100}
	ce := NewCombatEngine()
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat: %v", err)
	}
	if got := dprng.Number(0, 999); got != wantNext {
		t.Errorf("StartCombat advanced the shared stream (next=%d want=%d) — it must be draw-free like C's set_fighting (R3a)",
			got, wantNext)
	}
}

// TestProcessCombatPair_DownedMobWithZeroWaitStandsUpAndAttacks — C
// (fight.c:1982-1987) makes the stand-up a SEPARATE step from the wait
// decrement: a downed NPC whose wait is ALREADY 0 stands up ("scrambles to
// his feet!") and attacks. The old gating nested the stand-up inside the
// wait>0 block, so a wait-0 downed mob fell through to the StopCombat branch
// and combat ENDED instead (DP-1213).
func TestProcessCombatPair_DownedMobWithZeroWaitStandsUpAndAttacks(t *testing.T) {
	var attacker *waitStateMockCombatant
	var defender *mockCombatant
	var ce *CombatEngine
	var broadcasts []string
	setup := func() {
		attacker = &waitStateMockCombatant{
			mockCombatant: mockCombatant{
				name: "Orc", npc: true, room: 1, position: PosSitting, fighting: &mockCombatant{name: "Hero"},
				hp: 100, maxHP: 100, level: 10, thac0: 1, ac: 10, hitroll: 50,
				intVal: 25, wis: 25, str: 18, damroll: 5,
				damageRoll: DiceRoll{Num: 1, Sides: 4},
			},
			waitState: 0, // downed with NO wait — the DP-1213 case
		}
		defender = &mockCombatant{name: "Hero", room: 1, position: PosFighting, hp: 100, maxHP: 100, ac: 10}
		attacker.SetFightingBody(defender)
		ce = NewCombatEngine()
		if err := ce.StartCombat(attacker, defender); err != nil {
			t.Fatalf("StartCombat: %v", err)
		}
		// StartCombat stands the attacker at entry (C set_fighting, fight.c:223);
		// re-down the attacker to model a mid-fight bash.
		attacker.SetPosition(PosSitting)
		broadcasts = nil
		ce.BroadcastFunc = func(_ int, msg string, _ []Combatant) { broadcasts = append(broadcasts, msg) }
	}

	// Standing up, staying in the fight, and the broadcast are unconditional
	// — they must not depend on whether the attack connects (fixed seed).
	setup()
	dprng.ResetStream(1)
	ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])

	if attacker.GetPosition() != PosFighting {
		t.Errorf("downed wait-0 mob should stand up (C: POS_FIGHTING), got position %d", attacker.GetPosition())
	}
	if len(broadcasts) == 0 || !strings.Contains(broadcasts[0], "scrambles") {
		t.Errorf("expected 'scrambles to his feet' room broadcast, got %v", broadcasts)
	}
	if attacker.GetFighting() != "Hero" {
		t.Errorf("combat must NOT stop when a downed wait-0 mob stands (old buggy path), fighting=%q",
			attacker.GetFighting())
	}

	// The attack itself is chance-gated; sweep seeds until the d20 connects.
	// Only this assertion may skip.
	hit := false
	for s := uint32(1); s < 50 && !hit; s++ {
		setup()
		dprng.ResetStream(s)
		ce.processCombatPair(ce.combatPairs[CombatPairKey{Attacker: attacker, Target: defender}])
		hit = defender.hp < 100
	}
	if !hit {
		t.Skip("no seed in 1..49 landed the stood-up mob's attack")
	}
}

// TestPerformRound_DefenderRetaliates is the DP-900 regression: previously
// PerformRound only processed pair.Attacker, so defenders never swung. With the
// fix it iterates both sides of every pair, so both the attacker and the
// defender deal damage in the same round.
//
// Determinism: a ScriptedRoller forces every d20 to 20 (natural-20 auto-hit).
// The remaining values feed the attacks-per-round probe and the damage dice.
// The pattern repeats for each combatant's edge.
func TestPerformRound_DefenderRetaliates(t *testing.T) {
	attacker := dp900Fighter("Attacker")
	defender := dp900Fighter("Defender")

	ce := NewCombatEngine()
	if err := ce.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat failed: %v", err)
	}

	// Both combatants must be flagged fighting for PerformRound to swing them.
	if defender.GetFighting() == "" {
		t.Fatalf("DP-900 precondition: defender should have FIGHTING set after StartCombat, got %q", defender.GetFighting())
	}

	old := GetRoller()
	// Per edge: Number(0,900)=900 [no bonus attack], Number(1,20)=20 [auto-hit],
	// Dice(1,8)=8 [damage die].
	SetRoller(NewScriptedRoller([]int{
		900, 20, 8, // attacker → defender
		900, 20, 8, // defender → attacker
		900, 20, 8, 900, 20, 8, // headroom
	}))
	defer SetRoller(old)

	ce.PerformRound()

	if defender.GetHP() >= 100 {
		t.Errorf("DP-900: defender should have taken damage from attacker, HP still %d", defender.GetHP())
	}
	if attacker.GetHP() >= 100 {
		t.Errorf("DP-900: attacker should have taken retaliation damage from defender, HP still %d", attacker.GetHP())
	}
}
