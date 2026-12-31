package combat

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/zax0rz/darkpawns/internal/dpclock"
	"github.com/zax0rz/darkpawns/pkg/engine"

	"github.com/zax0rz/darkpawns/pkg/metrics"
)

// CombatPairKey uniquely identifies a combat pair by both participants.
type CombatPairKey struct {
	Attacker Combatant
	Target   Combatant
}

// CombatPair represents two entities fighting each other
type CombatPair struct {
	// RangedRetaliation delays attacker enrollment until damage protections pass.
	RangedRetaliation bool
	Attacker          Combatant
	Defender          Combatant
	Started           time.Time
	// DeferDefenderEnrollment preserves hit()'s NPC-special ordering.  C's
	// damage() sets the victim's FIGHTING field after the NPC switcheroo scan;
	// ordinary command entry keeps the historical eager enrollment.
	DeferDefenderEnrollment bool
	// DeferAttackerEnrollment preserves C damage()'s enrolment point for a
	// first hit(): set_fighting(ch, victim) runs inside damage(), after the
	// protection block and the jail guard and before the charm/switcheroo
	// draws (fight.c:1404-1408). A refused first swing enrols nobody.
	DeferAttackerEnrollment bool
	// AllowRetiredDefender admits a body C has flagged for extraction but not yet
	// freed. extract_char only sets MOB_EXTRACT and counts the pending extraction
	// (src/handler.c:1194-1209); the body stays in world[room].people until
	// extract_pending_chars at the next heartbeat (src/comm.c:805), so
	// get_char_room_vis still finds it and hit() still swings. Named bodies are
	// never enrolled from such a swing.
	AllowRetiredDefender bool
	// AllowRetiredAttacker admits a FLAGGED body as the attacker of one swing:
	// C's hit() has no extraction guard on the attacker (src/fight.c:1763-1779),
	// so a body do_kill's raw_kill left standing still draws and swings when a
	// spell refusal or forced command makes it attack (src/spells.c:581-591).
	// The swing runs without re-enrolling the body (the DeferAttackerEnrollment
	// closure skips startCombat): it is extracted before any violence pass.
	AllowRetiredAttacker bool
}

// CombatEngine manages all active combat in the game
type CombatEngine struct {
	mu      sync.RWMutex
	roundMu sync.Mutex

	// Active combat pairs
	combatPairs map[CombatPairKey]*CombatPair // key: (attacker, target)
	combatOrder []Combatant                   // C combat_list order: most recently engaged first
	combatNext  map[Combatant]Combatant       // next_fighting links for the ordered combat list
	roundCursor Combatant                     // C next_combat_list cursor for the active violence pass
	parried     map[Combatant]string          // C IS_PARRIED flag, keyed by fighter whose next turn is reduced

	// Background-loop lifecycle. Stop closes stopChan exactly once and waits
	// for every started loop to exit, including an in-flight combat round.
	lifecycleMu sync.Mutex
	background  sync.WaitGroup
	stopChan    chan struct{}
	stopped     bool
	tickEvery   time.Duration

	// Message broadcaster function (set by game)
	BroadcastFunc func(roomVNum int, message string, exclude []Combatant)

	// MessageFunc routes hit/miss messages through the game-layer message system.
	// If non-nil, sendHitMessage and sendMissMessage call it and skip the generic
	// fallback output. The callback receives the attacker, defender, damage (0 for
	// misses), and the attack type recorded on the combat pair.
	MessageFunc func(attacker, defender Combatant, dam, attackType int) bool

	// DeathFunc handles corpse creation and deferred extraction (set by game layer)
	// Called after death messages are sent.
	DeathFunc func(victim, killer Combatant, attackType int)

	// ScriptFightFunc fires the "fight" trigger on a mob after each combat round.
	// Set by the game layer. Called with (mobName, targetName, roomVNum).
	// Source: mobact.c — mobs use scripts during combat
	ScriptFightFunc func(mob, target Combatant, roomVNum int)

	// MobSpecialFunc fires a MOB_SPEC procedure after an NPC's combat turn.
	// Set by the game layer. Source: fight.c:2030-2031 — perform_violence()
	// invokes the assigned special after the ordinary attack loop.
	MobSpecialFunc func(mob Combatant) bool

	// ScriptDeathFunc fires the "death" trigger on a mob when it dies.
	// Set by the game layer. Called with (victimName, killerName, roomVNum).
	// Source: fight.c — raw_kill() calls Lua death trigger.
	ScriptDeathFunc func(victim, killer Combatant, roomVNum int)

	// DamageFunc is called after damage is applied to a combatant each round.
	// Set by the session manager to propagate health changes to agent sessions.
	// victimName is the name of the character who took damage.
	DamageFunc func(victim Combatant)

	// OnRoundEnd is called after each combat round. Used for wait state decrement.
	OnRoundEnd func()

	// Callbacks holds the game-layer bridge functions used by the legacy
	// fight_core path. Populated during engine initialization.
	Callbacks *GameCallbacks
}

// NewCombatEngine creates a new combat engine
func NewCombatEngine() *CombatEngine {
	return &CombatEngine{
		combatPairs: make(map[CombatPairKey]*CombatPair),
		combatNext:  make(map[Combatant]Combatant),
		parried:     make(map[Combatant]string),
		stopChan:    make(chan struct{}),
		tickEvery:   2 * time.Second,
	}
}

// woundRoomAct routes wounded/death lines through the game's Act bridge when
// one is wired, preserving C's hide_invisible handling. Engine-only fixtures
// without that bridge keep the expanded BroadcastFunc fallback.
func (ce *CombatEngine) woundRoomAct() func(roomVNum int, victim Combatant, format string, hideInvisible bool) {
	return func(room int, victim Combatant, format string, hideInvisible bool) {
		if victim == nil {
			return
		}
		if ce.Callbacks != nil && ce.Callbacks.ActRoom != nil {
			ce.Callbacks.ActRoom(room, victim, format, hideInvisible)
			return
		}
		if ce.BroadcastFunc == nil {
			return
		}
		ce.BroadcastFunc(room, capitalizeFightMessage(expandActDollars(format, victim.GetName())), []Combatant{victim})
	}
}

// SetBroadcastFunc sets the function used to broadcast messages to rooms.
func (ce *CombatEngine) SetBroadcastFunc(fn func(roomVNum int, message string, exclude []Combatant)) {
	ce.BroadcastFunc = fn
}

// SetCallbacks wires the game-layer callback struct into the engine and sets
// the temporary package-level accessor used by fight_core during migration.
func (ce *CombatEngine) SetCallbacks(cb *GameCallbacks) {
	ce.Callbacks = cb
	SetCallbacks(cb)
}

// SkillMessage routes a combat message through the same skill_message path C's
// damage() uses (fight.c:1023-1092): it draws Dice(1, len(variants)) from the
// shared roller and emits the selected set's char/vict/room text for the given
// attackType. Returns false when attackType has no loaded message set.
//
// This is the public entry point the skill layer (e.g. DoBackstab) calls to
// emit a combat message from lib/misc/messages instead of a hardcoded string
// (R4/R3). attackType is the messages-file key — e.g. 131 for the Backstab set
// — NOT the Go-internal SKILL_* enum (fight_core.go:60), which is unrelated to
// the messages file and would miss the lookup.
func (ce *CombatEngine) SkillMessage(dam int, ch, vict Combatant, attackType int, roomVNum int) bool {
	return cbSkillMessage(dam, ch, vict, attackType, roomVNum)
}

// ValidateCallbacks returns an error if the callbacks struct is missing hooks
// required for the combat engine to function. Broadcast and SendToChar are the
// minimum required hooks; without them combat messages are silently dropped.
func (ce *CombatEngine) ValidateCallbacks() error {
	if ce.Callbacks == nil {
		return fmt.Errorf("combat callbacks not configured")
	}
	if ce.Callbacks.Broadcast == nil {
		return fmt.Errorf("combat callback Broadcast is required")
	}
	if ce.Callbacks.SendToChar == nil {
		return fmt.Errorf("combat callback SendToChar is required")
	}
	return nil
}

// Start begins the combat tick loop
func (ce *CombatEngine) Start() {
	if dpclock.Frozen() {
		return
	}
	ce.lifecycleMu.Lock()
	if ce.stopped {
		ce.lifecycleMu.Unlock()
		return
	}
	ce.background.Add(1)
	ce.lifecycleMu.Unlock()

	go func() {
		defer ce.background.Done()
		ticker := time.NewTicker(ce.tickEvery) // Combat round every 2 seconds
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				ce.PerformRound()
			case <-ce.stopChan:
				return
			}
		}
	}()
}

// PositionedMob is an interface for entities that can be knocked down and need position recovery.
type PositionedMob interface {
	GetName() string
	GetStatus() string
	SetStatus(string)
	GetFightingBody() Combatant
}

// Stop halts the combat engine and waits for all background loops to exit.
// It is safe to call more than once.
func (ce *CombatEngine) Stop() {
	ce.lifecycleMu.Lock()
	if !ce.stopped {
		ce.stopped = true
		close(ce.stopChan)
	}
	ce.lifecycleMu.Unlock()
	ce.background.Wait()
}

// StartCombat initiates combat between two combatants
func (ce *CombatEngine) StartCombat(attacker, defender Combatant) error {
	return ce.startCombat(attacker, defender, false, false)
}

// StartCombatAfterDamage enrolls the command's attacker without undoing
// damage()'s !AWAKE victim stop (src/fight.c:1443-1445, 1630-1632).
// The ordinary opener must still defer its position check until its hit.
func (ce *CombatEngine) StartCombatAfterDamage(attacker, defender Combatant) error {
	if !ValidBody(attacker) || !ValidBody(defender) || BodyRetired(attacker) || BodyRetired(defender) {
		return fmt.Errorf("combat requires concrete bodies")
	}
	if attacker == defender || defender.GetPosition() == PosDead {
		return nil
	}
	if attacker.GetPosition() <= PosStunned || attacker.GetFightingBody() != defender {
		if defender.GetFightingBody() == attacker && defender.GetPosition() > PosSleeping {
			return ce.startCombat(defender, attacker, attacker.GetPosition() <= PosSleeping, true)
		}
		return nil
	}
	return ce.startCombat(attacker, defender, defender.GetPosition() <= PosSleeping || defender.GetFightingBody() != attacker, true)
}

// EnrollAfterDamage bridges command/world engines to the post-damage entry.
// Older test engines can use ordinary entry only for an awake victim.
func EnrollAfterDamage(engine interface {
	StartCombat(Combatant, Combatant) error
}, attacker, defender Combatant,
) error {
	if starter, ok := engine.(interface {
		StartCombatAfterDamage(Combatant, Combatant) error
	}); ok {
		return starter.StartCombatAfterDamage(attacker, defender)
	}
	if defender.GetPosition() <= PosSleeping || attacker.GetPosition() <= PosStunned || attacker == defender {
		return nil
	}
	return engine.StartCombat(attacker, defender)
}

// StartCombatFromMob starts the synchronous combat opener used by a C mobile
// special that calls hit().  The defender is enrolled inside performOneHit,
// after hit() has consumed its to-hit and damage draws and after the C
// high-level switcheroo scan, rather than at the StartCombat boundary.
func (ce *CombatEngine) StartCombatFromMob(attacker, defender Combatant) error {
	return ce.startCombat(attacker, defender, true, false)
}

// ApplyMobDamageRedirects exposes the damage() redirect seam to native mob
// specials that call damage() directly rather than entering through a
// one_hit() combat pair. C performs these redirects before applying the
// caller-supplied damage amount (fight.c:1368-1440), so the game layer must
// use this same seam for direct fighter-special damage as well.
func (ce *CombatEngine) ApplyMobDamageRedirects(attacker, defender Combatant) bool {
	return ce.applyMobCombatRedirectsAfterJail(attacker, defender, nil)
}

// ApplyMobDamageRedirectsForDamage is ApplyMobDamageRedirects behind the
// damage()-amount signature the game layer's interface declares. C's redirect
// block never reads the incoming amount: damage() reaches the jail cart and
// the charm/switcheroo scans for a miss (dam == 0) exactly as for a hit
// (src/fight.c:1368-1440, called from one_hit's miss arm at
// src/fight.c:1806-1812), so the amount is accepted and not consulted.
func (ce *CombatEngine) ApplyMobDamageRedirectsForDamage(attacker, defender Combatant, _ int) bool {
	return ce.applyMobCombatRedirectsAfterJail(attacker, defender, nil)
}

// ApplyMobDamageRedirectsAfterAttackerEnrollment preserves damage()'s command
// order: the jail guard runs before set_fighting(ch), then the supplied
// callback runs before charm and switcheroo redirects (src/fight.c:1368-1440).
func (ce *CombatEngine) ApplyMobDamageRedirectsAfterAttackerEnrollment(attacker, defender Combatant, _ int, enrollAttacker func()) bool {
	return ce.applyMobCombatRedirectsAfterJail(attacker, defender, func() bool {
		if enrollAttacker != nil {
			enrollAttacker()
		}
		return true
	})
}

func (ce *CombatEngine) startCombat(attacker, defender Combatant, deferDefenderEnrollment, afterDamage bool) error {
	return ce.startCombatOpt(attacker, defender, deferDefenderEnrollment, afterDamage, false)
}

// startCombatOpt's allowRetiredDefender arm is C damage()'s set_fighting on a
// body do_kill's raw_kill flagged while leaving it standing (src/fight.c:1404-
// 1408): extract_char only queues the body (src/handler.c:1194-1209), so a
// swing whose protection gates pass enrolls the killer against the flagged
// body exactly as against a live one. Every other caller keeps the refusal —
// no C path enrolls a corpse that damage()'s POS_DEAD guard already refused
// (src/fight.c:1319-1326).
func (ce *CombatEngine) startCombatOpt(attacker, defender Combatant, deferDefenderEnrollment, afterDamage, allowRetiredDefender bool) error {
	if !ValidBody(attacker) || !ValidBody(defender) || BodyRetired(attacker) || (BodyRetired(defender) && !allowRetiredDefender) {
		return fmt.Errorf("combat requires concrete bodies")
	}
	ce.mu.Lock()
	defer ce.mu.Unlock()
	if BodyRetired(attacker) || (BodyRetired(defender) && !allowRetiredDefender) {
		return fmt.Errorf("combat requires live bodies")
	}

	attackerName := attacker.GetName()

	// Build composite key
	key := CombatPairKey{
		Attacker: attacker,
		Target:   defender,
	}

	// A damage call may stop an unconscious defender but leave the
	// attacker's pair intact. If a later damage call reaches C's awake-victim
	// gate, set_fighting(victim, ch) prepends the defender again even though
	// that pair already exists (src/fight.c:207-215, 1443-1445, 1630-1632).
	if _, exists := ce.combatPairs[key]; exists {
		if afterDamage && defender.GetPosition() > PosStunned && defender.GetFightingBody() == attacker {
			ce.prependFighterLocked(defender)
			return nil
		}
		return fmt.Errorf("%s is already fighting", attackerName)
	}

	// Also check same attacker attacking different target (prevent silent overwrite)
	for k := range ce.combatPairs {
		if k.Attacker == attacker {
			return fmt.Errorf("%s is already fighting", attackerName)
		}
	}

	// Set fighting state. The attacker always turns to face this defender.
	// The defender, however, keeps its existing target if it is already in
	// combat: in DikuMUD a character FIGHTs one opponent at a time and only
	// retargets when that opponent dies or flees. Overwriting it here would
	// leave the defender's FIGHTING pointing at the new attacker while its
	// original combat pair still exists — an inconsistent state. Mobile
	// specials defer this write until the damage-side C path.
	attacker.SetFightingBody(defender)
	// The attacker is stood to POS_FIGHTING at entry: it is always standing when
	// it initiates (do_hit gates on position), so this is observably equal to
	// C's set_fighting(ch)-in-damage() and keeps do_hit's swing-branch check
	// (GET_POS == POS_STANDING) refusing a second target once fighting.
	if !afterDamage && attacker.GetPosition() > PosStunned {
		attacker.SetPosition(PosFighting)
	}
	ce.prependFighterLocked(attacker)
	// Mirror C set_fighting(victim, ch) (src/fight.c:207-225, :1443-1445):
	// when enrolling an unfighting, unstunned defender directly, set both its
	// FIGHTING pointer and POS_FIGHTING immediately. Synchronous hit() openers
	// use PerformDeferredInitialAttack (which runs to-hit and prone-target
	// damage before enrolling inside performOneHit), and post-damage callers
	// (afterDamage=true) already ran damage()'s enrollment and update_pos.
	if !deferDefenderEnrollment && defender.GetFightingBody() == nil {
		defender.SetFightingBody(attacker)
		if !afterDamage && defender.GetPosition() > PosStunned {
			defender.SetPosition(PosFighting)
		}
	}
	// The defender must be in combatOrder (C's combat_list) whenever it is
	// fighting this attacker — even when its FIGHTING field was set before
	// StartCombat ran. DoSpellDamage sets the victim's field directly
	// (damage_stubs.go) without enrolling it, so gating the prepend on an
	// empty field left positive-damage skill victims out of combatOrder and
	// they never got a turn (DP-1213). prependFighterLocked is idempotent.
	if !deferDefenderEnrollment && defender.GetFightingBody() == attacker {
		ce.prependFighterLocked(defender)
	}

	// Start combat
	ce.combatPairs[key] = &CombatPair{
		Attacker:                attacker,
		Defender:                defender,
		Started:                 time.Now(),
		DeferDefenderEnrollment: deferDefenderEnrollment,
		AllowRetiredDefender:    allowRetiredDefender,
	}

	return nil
}

// PerformInitialAttack resolves the single synchronous hit made by do_hit.
// It deliberately bypasses perform_violence's round-only attack-count,
// parry/dodge, wait-state, redirect, and fight-trigger work. Subsequent attacks
// continue through PerformRound on the normal combat pulse.
func (ce *CombatEngine) PerformInitialAttack(attacker, defender Combatant) error {
	if !ValidBody(attacker) || !ValidBody(defender) || BodyRetired(attacker) || BodyRetired(defender) {
		return fmt.Errorf("combat requires concrete bodies")
	}
	key := CombatPairKey{Attacker: attacker, Target: defender}

	ce.mu.RLock()
	pair, ok := ce.combatPairs[key]
	ce.mu.RUnlock()
	if !ok {
		return fmt.Errorf("combat pair %s -> %s is not active", key.Attacker.GetName(), key.Target.GetName())
	}

	ce.performOneHit(pair)
	return nil
}

// PerformDeferredInitialAttack resolves a first hit() with C damage()'s
// enrolment point: hit() consumes its to-hit and damage draws, damage()'s
// protection block runs against the pre-enrolment state (neither FIGHTING
// field names the other yet), and both sides enrol at the damage point
// (fight.c:1408, 1445) only when the damage is not refused. This is the entry
// every C hit() caller's first swing uses — do_hit, do_assist, the failed
// cutthroat arm, cast-fumble retaliation and caught stealing — so a refused
// first swing still draws and prints C's refusal bytes while leaving nobody
// fighting (src/fight.c:1318-1368; src/act.offensive.c:126).
func (ce *CombatEngine) PerformDeferredInitialAttack(attacker, defender Combatant) error {
	if !ValidBody(attacker) || !ValidBody(defender) || BodyRetired(attacker) || BodyRetired(defender) {
		return fmt.Errorf("combat requires concrete bodies")
	}
	ce.performOneHit(&CombatPair{
		Attacker:                attacker,
		Defender:                defender,
		DeferDefenderEnrollment: true,
		DeferAttackerEnrollment: true,
	})
	return nil
}

// PerformPendingBodySwing runs C's hit() when either side may be a body
// flagged for extraction but not yet freed (src/handler.c:1194-1248). C's
// hit() has no extraction guard on the attacker (src/fight.c:1763-1779): a
// body do_kill's raw_kill left standing still draws its to-hit and damage
// and swings — identify on a just-killed mob is the reachable case
// (src/spells.c:581-591, hit(victim, ch, TYPE_UNDEFINED)). The swing consumes
// hit()'s draws and damage()'s protection block decides for the DEFENDER: the
// corpse guard refuses a POS_DEAD body silently (fight.c:1319-1326), and a
// body that is still standing falls through to the peaceful, newbie and
// shopkeeper refusals (fight.c:1336-1368). A pending ATTACKER swings without
// re-enrolling (see the DeferAttackerEnrollment closure): it is extracted at
// the next heartbeat before any violence pass, so enrolment has no
// observable consequence and must not refuse the swing.
func (ce *CombatEngine) PerformPendingBodySwing(attacker, defender Combatant) error {
	if !ValidBody(attacker) || !ValidBody(defender) {
		return fmt.Errorf("combat requires concrete bodies")
	}
	ce.performOneHit(&CombatPair{
		Attacker:                attacker,
		Defender:                defender,
		DeferDefenderEnrollment: true,
		DeferAttackerEnrollment: true,
		AllowRetiredDefender:    true,
		AllowRetiredAttacker:    true,
	})
	return nil
}

// PerformRangedRetaliation executes shoot's synchronous hit(), without eager
// enrollment. C damage enrolls the attacker after protections and the victim
// after redirects (src/act.offensive.c:955; src/fight.c:1314-1458).
// Existing initial attack paths retain their behavior.
func (ce *CombatEngine) PerformRangedRetaliation(attacker, defender Combatant) error {
	if !ValidBody(attacker) || !ValidBody(defender) || BodyRetired(attacker) || BodyRetired(defender) {
		return fmt.Errorf("combat requires concrete live bodies")
	}
	ce.performOneHit(&CombatPair{Attacker: attacker, Defender: defender, RangedRetaliation: true, DeferDefenderEnrollment: true})
	return nil
}

// StopCombat ports stop_fighting for one body, including C's ordered retarget.
func (ce *CombatEngine) StopCombat(body Combatant) {
	if !ValidBody(body) {
		return
	}
	ce.mu.Lock()
	defer ce.mu.Unlock()
	ce.stopCombatLocked(body, false)
}

// stopCombatLocked never calls world/session hooks. Engine -> one body lock.
func (ce *CombatEngine) stopCombatLocked(body Combatant, force bool) {
	target := body.GetFightingBody()
	if !force && target != nil && (target.GetPosition() == PosDead || target.GetRoom() != body.GetRoom()) {
		for _, candidate := range ce.combatOrder {
			if candidate != body && candidate.GetFightingBody() == body && candidate.GetPosition() > PosDead && !BodyRetired(candidate) {
				body.SetFightingBody(candidate)
				for key, pair := range ce.combatPairs {
					if key.Attacker == body {
						delete(ce.combatPairs, key)
						ce.combatPairs[CombatPairKey{Attacker: body, Target: candidate}] = &CombatPair{Attacker: body, Defender: candidate, Started: pair.Started}
					}
				}
				return
			}
		}
	}
	body.StopFighting()
	body.SetPosition(GetPositionFromHP(body.GetHP(), PosStanding))
	for key := range ce.combatPairs {
		if key.Attacker == body {
			delete(ce.combatPairs, key)
		}
	}
	// stop_fighting in C preserves IS_PARRIED until this fighter's own
	// perform_violence turn consumes it (fight.c:2027-2028). Only retirement
	// frees the body and clears the marker; ordinary movement/stop must keep it.
	if force {
		delete(ce.parried, body)
	}
	ce.removeFighterLocked(body)
}

// RetireCombatant removes the retired body and only references to that body.
// Survivors may retarget through C's ordinary dead-target stop path.
func (ce *CombatEngine) RetireCombatant(body Combatant) {
	if !ValidBody(body) {
		return
	}
	ce.mu.Lock()
	defer ce.mu.Unlock()
	if marker, ok := body.(interface{ SetCombatRetired(bool) }); ok {
		marker.SetCombatRetired(true)
	}
	ce.stopCombatLocked(body, true)
	fighters := append([]Combatant(nil), ce.combatOrder...)
	for _, fighter := range fighters {
		if fighter.GetFightingBody() == body {
			ce.stopCombatLocked(fighter, false)
		}
	}
	for key := range ce.combatPairs {
		if key.Attacker == body || key.Target == body {
			delete(ce.combatPairs, key)
		}
	}
}

// prependFighterLocked mirrors C's set_fighting(), which inserts a newly
// fighting character at the head of combat_list. A fighter may appear once.
// ce.mu must be held for writing.
func (ce *CombatEngine) prependFighterLocked(fighter Combatant) {
	if fighter == nil {
		return
	}
	for _, existing := range ce.combatOrder {
		if existing != nil && existing == fighter {
			return
		}
	}
	var oldHead Combatant
	if len(ce.combatOrder) > 0 {
		oldHead = ce.combatOrder[0]
	}
	ce.combatOrder = append(ce.combatOrder, nil)
	copy(ce.combatOrder[1:], ce.combatOrder[:len(ce.combatOrder)-1])
	ce.combatOrder[0] = fighter
	ce.combatNext[fighter] = oldHead
}

// removeFighterLocked removes one character from the combat_list analogue.
// ce.mu must be held for writing.
func (ce *CombatEngine) removeFighterLocked(body Combatant) {
	for i, fighter := range ce.combatOrder {
		if fighter != nil && fighter == body {
			next := ce.combatNext[body]
			// perform_violence stores ch->next_fighting in next_combat_list
			// before processing ch. stop_fighting advances that cursor when
			// it removes the cursor body, so a body re-enrolled at combat_list's
			// head does not get a second turn in this pass (src/fight.c:1906-
			// 1908, 245-249).
			if ce.roundCursor == body {
				ce.roundCursor = next
			}
			if i > 0 {
				ce.combatNext[ce.combatOrder[i-1]] = next
			}
			delete(ce.combatNext, body)
			copy(ce.combatOrder[i:], ce.combatOrder[i+1:])
			ce.combatOrder[len(ce.combatOrder)-1] = nil
			ce.combatOrder = ce.combatOrder[:len(ce.combatOrder)-1]
			return
		}
	}
}

// Enrolled reports whether body is on the engine's combat list (C's
// combat_list), as opposed to merely carrying a FIGHTING field. The two differ
// whenever a damage seam copies set_fighting's fields without enrolling the
// pair, which is exactly the DP-1481 shape-2 failure; damage-seam tests need
// to tell them apart.
func (ce *CombatEngine) Enrolled(body Combatant) bool {
	if body == nil {
		return false
	}
	ce.mu.RLock()
	defer ce.mu.RUnlock()
	for _, fighter := range ce.combatOrder {
		if fighter == body {
			return true
		}
	}
	return false
}

// IsFighting checks if a character is in combat
func (ce *CombatEngine) IsFighting(body Combatant) bool {
	if !ValidBody(body) {
		return false
	}
	return !BodyRetired(body) && body.GetFightingBody() != nil
}

// PerformRound executes one round of combat for all active fighters.
//
// Source: fight.c perform_violence() walks combat_list head-first, saving each
// fighter's next_fighting link in next_combat_list before its turn. set_fighting
// prepends newly engaged characters, while stop_fighting can advance that saved
// cursor when it removes the next fighter. Each fighter attacks its own current
// FIGHTING target.
func (ce *CombatEngine) PerformRound() {
	ce.roundMu.Lock()
	defer ce.roundMu.Unlock()

	metrics.CombatRound()
	ce.mu.Lock()
	var fighter Combatant
	if len(ce.combatOrder) > 0 {
		fighter = ce.combatOrder[0]
	}
	ce.roundCursor = nil
	ce.mu.Unlock()
	defer func() {
		ce.mu.Lock()
		ce.roundCursor = nil
		ce.mu.Unlock()
	}()

	seen := make(map[Combatant]bool)
	for fighter != nil {
		ce.mu.Lock()
		next, enrolled := ce.combatNext[fighter]
		if !enrolled {
			// A concurrent removal can invalidate the local body between
			// cursor reads. stopCombatLocked has already advanced the live
			// C-style cursor in that case.
			fighter = ce.roundCursor
			ce.mu.Unlock()
			continue
		}
		ce.roundCursor = next
		ce.mu.Unlock()

		if !BodyRetired(fighter) && fighter.GetPosition() != PosDead && fighter.GetFightingBody() != nil && !seen[fighter] {
			seen[fighter] = true

			// Combat can mutate while a round is executing (death, flee,
			// redirect), so resolve the fighter's live target immediately
			// before its turn.
			ce.mu.RLock()
			target := ce.findFightingTarget(fighter)
			ce.mu.RUnlock()
			if target != nil {
				ce.processCombatPair(&CombatPair{Attacker: fighter, Defender: target})
			}
		}

		ce.mu.RLock()
		fighter = ce.roundCursor
		ce.mu.RUnlock()
	}

	// C-10: decrement wait states each round
	if ce.OnRoundEnd != nil {
		ce.OnRoundEnd()
	}
}

// findFightingTarget resolves the Combatant that `fighter` is currently
// attacking. Returns nil if the fighter has no stored body reference.
//
// Must be called with ce.mu held (at least RLock).
func (ce *CombatEngine) findFightingTarget(fighter Combatant) Combatant {
	return fighter.GetFightingBody()
}

// processCombatPair handles a single combat exchange
type waitStateHolder interface {
	GetWaitState() int
	SetWaitState(int)
	DecrementWaitState()
}

// mobWaitHolder reaches GET_MOB_WAIT — the Lua bridge's timer counter, a
// different field from WAIT_STATE's ch->wait (src/utils.h:434,462-464).
type mobWaitHolder interface {
	GetMobWait() int
	SetMobWait(int)
}

func (ce *CombatEngine) processCombatPair(pair *CombatPair) {
	attacker := pair.Attacker
	defender := pair.Defender

	// C perform_violence per-combatant sequence (fight.c:1906-2025): attacks-
	// count draws → parry/dodge draws → wait/stand-up → IS_PARRIED adjust →
	// attack loop gated on AWAKE. The draw-bearing blocks run FIRST, before
	// any early exit — C draws them even when the combatant is downed or about
	// to stop fighting (DP-1215, R3a/R3b).

	// 1. Attacks-count computation (fight.c:1910-1947). NPC draws Number(0,900);
	// PC draws Number(1,100)/Number(0,500). These run unconditionally.
	hasHaste := cbHasAffect(attacker, AFF_HASTE)
	hasSlow := cbHasAffect(attacker, AFF_SLOW)
	numAttacks := GetAttacksPerRound(attacker, hasHaste, hasSlow)

	// 2. Parry/dodge pre-check (fight.c:1949-1973). PC draws Number(0,10000)
	// every round; NPC dodge draws Number(0,100) if AFF_DODGE.
	ce.prepareRoundDefense(attacker, defender)

	// 3. NPC wait drain and stand-up (fight.c:1975-1988). GET_MOB_WAIT —
	// the Lua bridge's timer (scripts.c:2015-2018), NOT the ch->wait
	// WAIT_STATE writes — zeroes this round's attacks and drains by
	// PULSE_VIOLENCE per pass, unclamped so it may go negative (C's own
	// arithmetic; a negative counter still blocks the stand-up, since C tests
	// !GET_MOB_WAIT). A downed mob stands only when the counter is clear, and
	// stands and swings in the same round (DP-1215).
	if attacker.IsNPC() {
		if mw, ok := attacker.(mobWaitHolder); ok {
			if wait := mw.GetMobWait(); wait > 0 {
				mw.SetMobWait(wait - engine.PULSE_VIOLENCE)
				numAttacks = 0
			}
			if attacker.GetPosition() < PosFighting && mw.GetMobWait() == 0 {
				attacker.SetPosition(PosFighting)
				ce.scrambleBroadcast(attacker)
			}
		} else if attacker.GetPosition() < PosFighting {
			attacker.SetPosition(PosFighting)
			ce.scrambleBroadcast(attacker)
		}
	}

	// 4. PC stand-up (fight.c:1990-1998). C: !IS_NPC && GET_POS < POS_FIGHTING
	// && !CHECK_WAIT (wait <= 1). PC wait drains in the heartbeat (manager.go
	// OnDrainInput), NOT here — do not decrement (C drains in comm.c:597).
	if !attacker.IsNPC() && attacker.GetPosition() < PosFighting {
		waitOK := true // a combatant without wait tracking reads as !CHECK_WAIT
		if wc, ok := attacker.(waitStateHolder); ok {
			waitOK = wc.GetWaitState() <= 1 // C CHECK_WAIT: ch->wait > 1
		}
		if waitOK {
			attacker.SetPosition(PosFighting)
			ce.scrambleBroadcast(attacker)
		}
	}

	// 5. IS_PARRIED adjustment (fight.c:1999-2007).
	defenseAction := ce.consumeParried(attacker)
	if defenseAction != "" {
		defenderDexDefense := dexApp[dexIndex(defender)].Defensive
		if defenderDexDefense < 0 {
			numAttacks += defenderDexDefense
		} else {
			numAttacks--
		}
		if numAttacks < 0 {
			numAttacks = 0
		}
	}

	// 6. Attack loop (fight.c:2009-2025). Gated ONLY on AWAKE (GET_POS >
	// POS_SLEEPING) and same-room — a sitting/resting attacker (downed but
	// awake) still swings. NOT awake or different room → stop_fighting.
	if attacker.GetPosition() <= PosSleeping {
		ce.StopCombat(attacker)
		return
	}
	if attacker.GetRoom() != defender.GetRoom() {
		ce.StopCombat(attacker)
		return
	}
	if BodyRetired(defender) {
		// Deferred extraction (src/handler.c:1194-1209): a body killed this
		// pulse is flagged MOB_EXTRACT but still in the room, and survivors
		// whose FIGHTING names it keep swinging until extract_pending_chars
		// stops them at the next heartbeat (src/handler.c:1147-1151), which
		// runs before the next violence pulse (src/comm.c:805). C's own loop
		// never revisits the dead body — stop_fighting patches the cursor
		// past it (src/fight.c:245-246) — but every LATER combatant in the
		// pass swings. Each swing consumes hit()'s to-hit and damage draws;
		// damage() then refuses the flagged corpse after its position gate
		// (src/fight.c:1319-1326). AllowRetiredDefender performs exactly
		// those draws and that refusal; a body that already left the room
		// (extracted) failed the same-room gate above instead.
		corpsePair := &CombatPair{
			Attacker:                attacker,
			Defender:                defender,
			DeferDefenderEnrollment: true,
			DeferAttackerEnrollment: true,
			AllowRetiredDefender:    true,
		}
		for i := 0; i < numAttacks; i++ {
			if fighting := attacker.GetFightingBody(); fighting == nil || fighting != defender {
				break
			}
			ce.performOneHit(corpsePair)
		}
	} else {
		current, def := pair, defender
		for i := 0; i < numAttacks; i++ {
			// C's per-swing gate (fight.c:2017-2024) re-reads FIGHTING(ch)
			// every swing FIRST — before any consideration of the pair under
			// iteration — and swings at whoever it names: damage()'s mercy
			// stop (fight.c:1491-1494) or the !AWAKE victim stop (:1630-1632)
			// can clear it MID-LOOP, a switcheroo can re-point it
			// (fight.c:1413-1440), and a mid-round death retarget moves it to
			// a survivor (stop_fighting's dead-opponent scan, src/fight.c:236-
			// 245). PL-005: without the re-read the second swing of a
			// multi-attack round kept hitting an already-stopped victim, and
			// DP-1507: without resolving onto the retargeted survivor the
			// round's remaining swings vanished where C spends them there.
			fighting := attacker.GetFightingBody()
			if fighting == nil || fighting == attacker {
				break // stopped (or self-fighting, which C's loop also stops)
			}
			if fighting != def {
				// Resolve the pair around the CURRENT FIGHTING. A switcheroo's
				// redirect enrolled its pair; a death retarget re-points
				// FIGHTING with no pair, so synthesize the plain round pair
				// the way PerformRound builds one. A stale pair whose defender
				// is dead or retired never gates this: the swing consumes
				// hit()'s draws and the new pair names a live body.
				key := CombatPairKey{Attacker: attacker, Target: fighting}
				ce.mu.RLock()
				next := ce.combatPairs[key]
				ce.mu.RUnlock()
				if next == nil {
					next = &CombatPair{Attacker: attacker, Defender: fighting}
				}
				current, def = next, fighting
			}
			// C's while loop never exits on damage()'s return value: every
			// iteration re-reads FIGHTING(ch). A stop (mercy, shopkeeper,
			// jail) leaves FIGHTING nil and the next gate ends the round with
			// no further draws; a redirect re-enrolling the same target keeps
			// swinging.
			ce.performOneHit(current)
		}
	}

	// C perform_violence() invokes MOB_SPEC after the mob's ordinary attack
	// loop and before the combat-round script trigger.
	if attacker.IsNPC() && ce.MobSpecialFunc != nil {
		ce.MobSpecialFunc(attacker)
	}
}

// scrambleBroadcast emits the "$n scrambles to $s feet!" stand-up message
// (fight.c:1985/1995) — the room broadcast (capitalized via CAP, comm.c:2477)
// plus the "You drag yourself to your feet.\r\n" self-message.
func (ce *CombatEngine) scrambleBroadcast(c Combatant) {
	if ce.Callbacks != nil && ce.Callbacks.ActRoom != nil {
		ce.Callbacks.ActRoom(c.GetRoom(), c, "$n scrambles to $s feet!", true)
	} else if ce.BroadcastFunc != nil {
		pronoun := "its"
		switch c.GetSex() {
		case 0:
			pronoun = "his"
		case 1:
			pronoun = "her"
		}
		// C act() → CAP uppercases the first byte of the fully-composed string.
		ce.BroadcastFunc(c.GetRoom(),
			capitalizeFightMessage(fmt.Sprintf("%s scrambles to %s feet!", c.GetName(), pronoun)),
			[]Combatant{c})
	}
	sendCombatMessage(c, "You drag yourself to your feet.\r\n")
}

func (ce *CombatEngine) prepareRoundDefense(fighter, opponent Combatant) {
	defenseAction := ""
	switch {
	case CheckParry(fighter, opponent) == ParrySuccess:
		defenseAction = "parry"
		sendCombatMessage(fighter, "With a dazzling show of swordplay, you move into defensive position...\r\n")
		// C act() → CAP uppercases the first byte (comm.c:2477) and PERS
		// renders $n as "someone" for any receiver that cannot see the actor
		// (src/comm.c PERS; src/utils.h:515-530): a blinded opponent and blind
		// observers each get their own rendering. The room line is TO_ROOM,
		// not TO_NOTVICT, so the opponent reads it before its own TO_VICT
		// line (src/fight.c:1959-1962).
		ce.sendDefenseRoomMessage(
			fighter,
			opponent,
			func(to Combatant) string {
				return capitalizeFightMessage(fmt.Sprintf("%s displays a dazzling show of swordplay, fending off %s's every blow!\r\n", persName(fighter, to), persName(opponent, to)))
			},
		)
		sendCombatMessage(opponent, capitalizeFightMessage(fmt.Sprintf("%s displays a dazzling show of swordplay, fending off your every blow!\r\n", persName(fighter, opponent))))
	case CheckDodge(fighter, opponent) == DodgeSuccess:
		defenseAction = "dodge"
		sendCombatMessage(fighter, "You dodge!\r\n")
		sendCombatMessage(opponent, capitalizeFightMessage(fmt.Sprintf("%s dodges your attack!\r\n", persName(fighter, opponent))))
		ce.sendDefenseObserverMessage(
			fighter,
			opponent,
			func(to Combatant) string {
				return capitalizeFightMessage(fmt.Sprintf("%s dodges %s's attack!\r\n", persName(fighter, to), persName(opponent, to)))
			},
		)
	}
	if defenseAction != "" {
		ce.setParried(opponent, defenseAction)
	}
}

func (ce *CombatEngine) sendDefenseObserverMessage(fighter, opponent Combatant, render func(to Combatant) string) {
	ce.sendDefenseAct(fighter, opponent, true, false, render)
}

// sendDefenseRoomMessage is act(..., TRUE, ch, 0, victim, TO_ROOM) with the
// opponent as $N: every awake character but the fighter whom the fighter's
// visibility gate admits. act()'s hide_invisible flag SKIPS any receiver that
// cannot see ch (src/comm.c:2533), so a blinded opponent and blind observers
// receive nothing from this act; the opponent's own TO_VICT line returns
// before that gate (src/comm.c:2512-2516) and is delivered separately.
func (ce *CombatEngine) sendDefenseRoomMessage(fighter, opponent Combatant, render func(to Combatant) string) {
	ce.sendDefenseAct(fighter, opponent, false, true, render)
}

func (ce *CombatEngine) sendDefenseAct(fighter, opponent Combatant, excludeOpponent, hideInvisible bool, render func(to Combatant) string) {
	if occupants := cbGetRoomCombatants(fighter.GetRoom()); len(occupants) > 0 {
		for _, receiver := range occupants {
			if receiver == nil || receiver == fighter || receiver.GetPosition() <= PosSleeping {
				continue
			}
			if excludeOpponent && receiver == opponent {
				continue
			}
			if hideInvisible && !cbCanSee(receiver, fighter) {
				continue
			}
			sendCombatMessage(receiver, render(receiver))
		}
		return
	}
	if ce.BroadcastFunc != nil {
		// Test and embedding fallback when the game-layer room lookup is absent.
		excluded := []Combatant{fighter}
		if excludeOpponent {
			excluded = append(excluded, opponent)
		}
		ce.BroadcastFunc(fighter.GetRoom(), render(nil), excluded)
	}
}

func (ce *CombatEngine) setParried(body Combatant, defenseAction string) {
	ce.mu.Lock()
	defer ce.mu.Unlock()
	ce.parried[body] = defenseAction
}

// MarkParried records a C IS_PARRIED result for the actual fighter. Native
// mob specials use this same one-round defense state as perform_violence's
// built-in parry/dodge path.
func (ce *CombatEngine) MarkParried(body Combatant, defenseAction string) {
	if !ValidBody(body) {
		return
	}
	ce.setParried(body, defenseAction)
}

func (ce *CombatEngine) consumeParried(body Combatant) string {
	ce.mu.Lock()
	defer ce.mu.Unlock()
	defenseAction := ce.parried[body]
	delete(ce.parried, body)
	return defenseAction
}

// performOneHit is the shared C hit() path used by both do_hit's synchronous
// first strike and each attack selected by perform_violence.
// It returns true when death or a successful flee ends the exchange.
func (ce *CombatEngine) performOneHit(pair *CombatPair) bool {
	attacker := pair.Attacker
	defender := pair.Defender
	if (BodyRetired(attacker) && !pair.AllowRetiredAttacker) || (BodyRetired(defender) && !pair.AllowRetiredDefender) {
		return true
	}
	// C's hit() ends with the MS_FIGHTING script trigger, on every path that
	// got past the entry checks — miss, hit, refused damage and a dead victim
	// alike (fight.c:1889-1892). It fires here so first swings (do_hit, an
	// ordered pet's kill, cast-fumble retaliation) trigger it exactly like a
	// violence-round swing; the round runner no longer fires it separately.
	if attacker.IsNPC() && attacker.GetPosition() > PosStunned && ce.ScriptFightFunc != nil {
		defer ce.scriptFight(attacker, defender)
	}
	return ce.performOneHitBody(pair)
}

// scriptFight runs the fight trigger after the hit resolves; split out so the
// deferred tail stays readable.
func (ce *CombatEngine) scriptFight(attacker, defender Combatant) {
	ce.ScriptFightFunc(attacker, defender, attacker.GetRoom())
}

func (ce *CombatEngine) performOneHitBody(pair *CombatPair) bool {
	attacker := pair.Attacker
	defender := pair.Defender
	if (BodyRetired(attacker) && !pair.AllowRetiredAttacker) || (BodyRetired(defender) && !pair.AllowRetiredDefender) {
		return true
	}

	// fight.c:1792-1806 one_hit w_type derivation: the message attack-type is
	// derived from the wielded weapon (offset val3), NOT from the damage type.
	// Compute it fresh every round, so a miss and a hit in the same exchange
	// cannot share a stale value. This offset feeds the message senders and,
	// as TYPE_HIT+offset, the death callback (the corpse wording).
	// CalculateDamage keeps AttackNormal so AC reduction still applies (R3:
	// damage math is unchanged).
	msgAttackType := cbWeaponInfo(attacker)
	// w_type is C's TYPE_HIT+offset (fight.c:1792-1806): the same value feeds
	// the hit/miss messages and, through damage() -> die_with_killer ->
	// raw_kill -> make_corpse, the corpse's long description. C derives it
	// before the to-hit draw and passes it down the call stack; the port keeps
	// it in a local so a kill that resolves on a pair that was never enrolled
	// (do_hit's deferred first swing while already fighting, a pending-body
	// swing, a ranged retaliation) still reaches make_corpse.
	wType := TYPE_HIT + msgAttackType

	hit := CalculateHitChance(attacker, defender, HitModifiers{
		WeaponBlessed: cbWeaponBlessed(attacker),
		DrunkLevel:    cbDrunk(attacker),
	})
	var damage int
	if hit {
		weaponDamage := attacker.GetDamageRoll()
		damage = CalculateDamage(attacker, defender, weaponDamage, AttackNormal)
	}
	// hit() still consumes its to-hit and damage draws before damage() rejects
	// a POS_DEAD victim (fight.c:1319-1326). Keep that boundary here so a
	// second mobile special cannot print a duplicate death transcript during
	// the heartbeat in which the first attacker killed the target.
	if defender.GetPosition() <= PosDead {
		return false
	}

	// damage()'s protection block runs after hit() has consumed its to-hit
	// and damage draws, before combat enrollment or messages (fight.c:1318-
	// 1368). Shopkeeper protection stops both sides, which ends C's attack
	// loop; the peaceful and level refusals leave FIGHTING set, so C's loop
	// swings (and refuses) again on the next attack.
	if cbDamageRefused(attacker, defender) {
		if cbIsShopkeeper(defender) {
			ce.StopCombat(attacker)
			ce.StopCombat(defender)
			return true
		}
		return false
	}

	// Only ranged entry and deferred initial entry delay attacker enrollment
	// past the jail redirect: both place it where C damage() calls
	// set_fighting (fight.c:1404-1408), after the protection block and the
	// jail guard, before the charm/switcheroo draws.
	var afterJail func() bool
	ranged := pair.RangedRetaliation
	if ranged {
		afterJail = func() bool {
			if attacker.GetPosition() > PosStunned && attacker.GetFightingBody() == nil {
				if err := ce.startCombat(attacker, defender, true, true); err != nil {
					return false
				}
				attacker.SetPosition(PosFighting)
				key := CombatPairKey{Attacker: attacker, Target: defender}
				ce.mu.RLock()
				pair = ce.combatPairs[key]
				ce.mu.RUnlock()
				if pair == nil {
					return false
				}
			}
			return true
		}
	} else if pair.DeferAttackerEnrollment {
		// fight.c:1404-1408: an unstunned, not-yet-fighting attacker enrols
		// via set_fighting (which also stands it up); an already fighting one
		// keeps its current target. The hit itself proceeds either way. The
		// jail guard, charm-guard and switcheroo redirects are NPC-only
		// (fight.c:1369-1401, 1413-1440) while set_fighting(ch) is not, so a
		// player attacker enrols before the redirect call and an NPC attacker
		// enrols inside it — both between C's jail and charm arms.
		deferred := func() bool {
			if BodyRetired(attacker) {
				// A pending attacker (do_kill's raw_kill left it standing)
				// swings WITHOUT re-enrolling: C's hit() has no extraction
				// guard (src/fight.c:1763-1779), and the body is extracted at
				// the next heartbeat before any violence pass, so set_fighting
				// has no observable consequence — refusing here killed the
				// whole swing instead.
				return true
			}
			if attacker.GetPosition() <= PosStunned || attacker.GetFightingBody() != nil {
				return true
			}
			if err := ce.startCombatOpt(attacker, defender, true, true, pair.AllowRetiredDefender); err != nil {
				return false
			}
			attacker.SetPosition(PosFighting)
			key := CombatPairKey{Attacker: attacker, Target: defender}
			ce.mu.RLock()
			pair = ce.combatPairs[key]
			ce.mu.RUnlock()
			return pair != nil
		}
		if attacker.IsNPC() {
			afterJail = deferred
		} else if !deferred() {
			return true
		}
	}
	if ce.applyMobCombatRedirectsAfterJail(attacker, defender, afterJail) {
		return true
	}

	// C damage() enrolls the victim after the NPC switcheroo scan.  Do this
	// before the remaining damage-side effects, including stop_follower and
	// the hit/miss message path. A defender do_kill's raw_kill left standing
	// is enrolled too (set_fighting has no extraction check,
	// src/fight.c:1441-1445); the extraction pass retires the flagged body
	// before the next violence pulse, so it never swings.
	ce.mu.Lock()
	if (BodyRetired(attacker) && !pair.AllowRetiredAttacker) || (BodyRetired(defender) && !pair.AllowRetiredDefender) {
		ce.mu.Unlock()
		return true
	}
	defenderEnrolled := false
	if defender.GetFightingBody() == nil && defender.GetPosition() > PosStunned {
		defender.SetFightingBody(attacker)
		// C set_fighting(victim, ch) sets GET_POS(victim) = POS_FIGHTING right
		// here in damage() (src/fight.c:207-225, :1443-1445), after one_hit has
		// finished its to-hit and prone-victim damage multiplier.
		defender.SetPosition(PosFighting)
		ce.prependFighterLocked(defender)
		pair.DeferDefenderEnrollment = false
		defenderEnrolled = true
		if ranged && attacker.GetFightingBody() == nil {
			// C enrolls the awake victim even when the attacking mob is wounded.
			ce.combatPairs[CombatPairKey{Attacker: defender, Target: attacker}] = &CombatPair{Attacker: defender, Defender: attacker}
		}
	}
	ce.mu.Unlock()

	if defenderEnrolled {
		NotifyDamageVictimEnrolled(attacker, defender)
	}
	NotifyDamageAttackerHunt(attacker, defender)

	// C damage() breaks the victim's following when the attacker IS the
	// master (fight.c:1457-1458): stop_follower's charm branch announces
	// "$n hates your guts!" to the master BEFORE the swing's message, on
	// both the miss (damage 0) and hit paths. Then the hide fade (:1460-1464).
	BreakFollowerOnDamage(attacker, defender)
	FadeHiddenAttacker(attacker)

	if !hit {
		if DamageBeforeMessage(attacker, defender, 0, callbacks) {
			return true
		}
		ce.sendMissMessage(attacker, defender, msgAttackType)
		// C's miss still calls damage(ch, victim, 0, attacktype), so the whole
		// tail runs after the message: update_pos, the position-state bytes,
		// the !AWAKE stop_fighting, and the default arm's bleed check with the
		// victim's MOB_WIMPY flee / player wimpy retreat (fight.c:1568-1614).
		// Skipping it dropped those draws and bytes: the werewolf diagnostic
		// lost the victim's failed-flee draws, which shifted the dice stream
		// and changed a later claw's damage (R1/R3).
		newPos := UpdatePositionAfterDamage(defender, ce.woundRoomAct(), ce.StopCombat)
		if newPos == PosDead {
			EmitDeathPositionMessage(defender, ce.woundRoomAct())
			ce.handleDeath(defender, attacker, wType)
			return true
		}
		return ce.handleSurvivingVictimState(attacker, defender, 0, newPos)
	}

	// fight.c:1792-1806 derives one_hit's w_type (the TYPE_* constant handed to
	// damage(), then to die_with_killer -> raw_kill -> make_corpse) from the
	// wielded weapon's val3, the mob's attack_type, or bare hands, always as
	// TYPE_HIT + offset. make_corpse selects the corpse's long description from
	// exactly that value (fight.c:283-370), so the death callback must receive
	// TYPE_HIT+msgAttackType. C passes w_type down the call stack (damage,
	// fight.c:1314, to die_with_killer, :1691); the port keeps that value in a
	// local and hands it to the death callback, because damage() can run on a
	// pair that was never the enrolled one (do_hit's deferred initial swing
	// while the attacker is already fighting, PerformPendingBodySwing, a ranged
	// retaliation). Pair state lost it there and every one-shot kill produced
	// the generic "The corpse of X is lying here." (R1/R3).
	damage = ApplyDamageModifiers(attacker, defender, damage)

	defender.TakeDamage(damage)
	rescued := DamageBeforeMessage(attacker, defender, damage, callbacks)
	if ce.DamageFunc != nil {
		ce.DamageFunc(defender)
	}

	// A body flagged before this swing (do_kill's raw_kill) keeps flowing
	// through damage()'s tail under AllowRetiredDefender, and a pending
	// ATTACKER flows the same way under AllowRetiredAttacker; the retirement
	// here only ends exchanges whose damage callbacks retired a body mid-swing.
	if (BodyRetired(attacker) && !pair.AllowRetiredAttacker) || (BodyRetired(defender) && !pair.AllowRetiredDefender) {
		return true
	}
	if rescued {
		return true
	}
	ce.sendHitMessage(attacker, defender, damage, msgAttackType)
	ApplyMountedHitTail(attacker, defender, damage)
	if (BodyRetired(attacker) && !pair.AllowRetiredAttacker) || (BodyRetired(defender) && !pair.AllowRetiredDefender) {
		return true
	}

	newPos := UpdatePositionAfterDamage(defender, ce.woundRoomAct(), ce.StopCombat)
	if newPos != PosDead {
		return ce.handleSurvivingVictimState(attacker, defender, damage, newPos)
	}

	// damage() emits its POS_DEAD bytes, then the death callback owns XP,
	// autogold, death_cry and the silent corpse (src/fight.c:1644-1691, 573-578).
	EmitDeathPositionMessage(defender, ce.woundRoomAct())
	// The death callback owns XP/autogold before raw_kill's cry/corpse. A
	// false return is die_with_killer's canceled tail (fight.c:599): the
	// healed body keeps fighting, so this exchange has not ended.
	return ce.handleDeath(defender, attacker, wType)
}

// handleSurvivingVictimState mirrors damage()'s default position branch after
// the weapon message: high-damage pain, low-HP bleeding, and automatic wimpy
// retreat/flee. It reports whether the callback ended this exchange.
func (ce *CombatEngine) handleSurvivingVictimState(attacker, defender Combatant, damage, newPos int) bool {
	if newPos < PosSleeping {
		return false
	}

	if damage > defender.GetMaxHP()/4 {
		sendNarrated(defender, CombatToneNone, CombatLineCondition, "That really did HURT!\r\n")
		if GetRoller().Number(0, 2) == 0 {
			ce.sendDefenseObserverMessage(
				defender,
				attacker,
				narratedRoomRender(attacker, defender, CombatLineCondition, func(to Combatant) string {
					// C act(..., FALSE, ch, 0, victim, TO_NOTVICT): $N renders
					// per receiver, uncapitalised (src/fight.c:1591).
					return fmt.Sprintf("%s screams in pain!\r\n", persName(defender, to))
				}),
			)
		}
	}

	if defender.GetHP() < defender.GetMaxHP()/4 {
		sendNarrated(defender, CombatToneWounded, CombatLineCondition, BleedLine(defender))
		if cbHasMobFlag(defender, "MOB_WIMPY") && attacker != defender {
			cbDoFlee(defender)
		}
	}

	wimpLevel := cbGetWimpyLev(defender)
	if !defender.IsNPC() && wimpLevel > 0 &&
		attacker != defender &&
		newPos >= PosFighting && defender.GetHP() < wimpLevel {
		sendNarrated(defender, CombatToneNone, CombatLineCondition, "You wimp out, and attempt to flee!\r\n")
		if cbGetSkill(defender, SKILL_RETREAT) > 0 ||
			cbGetSkill(defender, SKILL_ESCAPE) > 0 {
			cbDoRetreat(defender)
		} else {
			cbDoFlee(defender)
		}
	}

	return defender.GetRoom() != attacker.GetRoom() || defender.GetFightingBody() == nil
}

// applyMobCombatRedirects ports the mob-initiated damage() redirects from
// src/fight.c:1368-1440. These run before damage lands and may move the victim
// or retarget the attacker, causing this combat exchange to abort.
func (ce *CombatEngine) applyMobCombatRedirects(attacker, defender Combatant) bool {
	return ce.applyMobCombatRedirectsAfterJail(attacker, defender, nil)
}

// afterJail is exclusive to direct ranged hit entry; ordinary readers pass nil.
func (ce *CombatEngine) applyMobCombatRedirectsAfterJail(attacker, defender Combatant, afterJail func() bool) bool {
	if !attacker.IsNPC() {
		return false
	}

	// Jail guard intercept: city jail guards subdue eligible PCs instead of
	// killing them, then cart them to jail. C reads no damage amount here
	// (src/fight.c:1368-1375): a guard whose swing MISSES still carts the PC
	// away, and because the block sits above the hit/miss message path the
	// victim never sees the swing's miss bytes (src/fight.c:1547-1560).
	if !defender.IsNPC() &&
		cbMobHasJailGuardSpec(attacker) &&
		cbCanSee(attacker, defender) &&
		attacker.GetHP() > attacker.GetMaxHP()/2 &&
		!cbHasAffectStr(defender, AFF_STR_VAMPIRE) &&
		!cbHasAffectStr(defender, AFF_STR_WEREWOLF) {
		// Capture the victim's mutual fighter before cbJailGuardSubdue: the
		// callback clears the fighting pointers on both bodies, and C stops
		// that fighter while the victim is still in the room so no
		// dead-or-fled retarget can fire (src/fight.c:1379-1384).
		opponent := defender.GetFightingBody()
		mutual := opponent != nil && opponent.GetFightingBody() == defender
		if cbJailGuardSubdue(attacker, defender) {
			ce.StopCombat(defender)
			// C's stop_fighting(FIGHTING(victim)) removes the mutual fighter
			// from combat_list outright. The body-level StopFighting inside
			// the callback cannot reach this engine's combatOrder, and leaving
			// the entry behind re-enrols the fighter MID-PASS when a later
			// set_fighting re-points its body: the same violence pass then
			// revisits the stale entry where C's removed-and-prepended fighter
			// waits for the next pass (DP-1507).
			if mutual {
				ce.StopCombat(opponent)
			}
			ce.StopCombat(attacker)
			return true
		}
	}

	if afterJail != nil && !afterJail() {
		return true
	}

	// Charmed-pet retarget: an NPC about to damage a charmed NPC follower may
	// switch to the follower's master if the master is in the same room.
	if defender.IsNPC() &&
		cbHasAffect(defender, AFF_CHARM) &&
		GetRoller().Number(0, 10) == 0 {
		master := cbGetFollowing(defender)
		if master != nil && master.GetRoom() == attacker.GetRoom() && ce.redirectAttacker(attacker, master) {
			return true
		}
	}

	// High-level NPC switcheroo: high-level mobs sometimes switch to another
	// character in the room that is currently fighting them.
	if attacker.GetLevel() > 20 {
		for _, vict := range cbGetRoomCombatants(attacker.GetRoom()) {
			if vict == nil {
				continue
			}
			if vict.GetFightingBody() == attacker && GetRoller().Number(0, 80) == 0 {
				if ce.redirectAttacker(attacker, vict) {
					return true
				}
			}
		}
	}

	return false
}

func (ce *CombatEngine) redirectAttacker(attacker, target Combatant) bool {
	ce.StopCombat(attacker)
	// C's charm and switcheroo redirects call stop_fighting(ch) followed by
	// hit(ch, vict, TYPE_UNDEFINED) (src/fight.c:1414-1416, :1435-1437).
	// PerformDeferredInitialAttack preserves hit()'s pre-enrollment to-hit and
	// prone-victim damage math before set_fighting runs inside damage().
	if err := ce.PerformDeferredInitialAttack(attacker, target); err != nil {
		slog.Warn("combat redirect failed, original attack proceeds",
			"attacker", attacker.GetName(),
			"target", target.GetName(),
			"error", err)
		return false
	}
	return true
}

// sendHitMessage sends hit messages to combatants and room via MessageFunc.
// Production always wires MessageFunc (cmd/server/main.go → SetCombatMessageFunc →
// pkg/combat/messages.go DamMessage); when unset in isolated unit tests, no
// invented fallback strings are emitted (R4/DP-1596).
func (ce *CombatEngine) sendHitMessage(attacker, defender Combatant, damage, attackType int) {
	if ce.MessageFunc != nil {
		ce.MessageFunc(attacker, defender, damage, attackType)
	}
}

// sendMissMessage sends miss messages via MessageFunc.
// Production always wires MessageFunc; when unset in isolated unit tests, no
// invented fallback strings are emitted (R4/DP-1596).
func (ce *CombatEngine) sendMissMessage(attacker, defender Combatant, attackType int) {
	if ce.MessageFunc != nil {
		ce.MessageFunc(attacker, defender, 0, attackType)
	}
}

// handleDeath processes character death.
//
// attackType is the killing swing's w_type, supplied by the caller the way C's
// damage() supplies it to die_with_killer (src/fight.c:1314, 1691). Nothing in
// here takes the engine lock: retirement takes engine Lock then one body mutex
// at a time, and both release before DeathFunc acquires World or session locks,
// so no world/session callback runs under the engine lock.
//
// Faithful to Dark Pawns die()/raw_kill() in fight.c:
//   - Player: lose EXP/3, create corpse with inventory+equipment+gold, send to room 8004
//   - Mob: create corpse, remove from world
//   - Corpse creation is delegated via DeathFunc callback (set by game layer)
//
// The death callback runs die_with_killer's bookkeeping AND its dying spec arm
// (src/fight.c:586-597). The HP<0 tail that follows (fight.c:599-621) is gated
// here on the callback's return state: a special that healed the body —
// never_die (src/spec_procs2.c:2075-2090) — cancels stop_fighting, POS_DEAD
// and raw_kill, and the exchange reports itself as continuing.
func (ce *CombatEngine) handleDeath(victim, killer Combatant, attackType int) bool {
	roomVNum := victim.GetRoom()

	// Fire death script trigger on victim mob (before DeathFunc removes it)
	if ce.ScriptDeathFunc != nil && victim.IsNPC() {
		ce.ScriptDeathFunc(victim, killer, roomVNum)
	}

	// attackType is the swing's w_type, passed by the caller exactly as C's
	// damage() hands it to die_with_killer (fight.c:1691). Callbacks run
	// unlocked. Do not read it back from pair state: a swing can resolve on a
	// pair that was never enrolled, and a killer fighting two bodies has two
	// pairs with different last attacks (R3 would be map-order dependent).
	if ce.DeathFunc != nil {
		ce.DeathFunc(victim, killer, attackType)
	}
	// die_with_killer's HP<0 tail (fight.c:599-621). The dying spec arm ran
	// inside the callback; a healed body fails C's `if (GET_HIT(ch)<0)` gate,
	// so neither stop_fighting, nor POS_DEAD, nor raw_kill runs, and every
	// FIGHTING pointer the arm set stays for the continuing fight.
	if victim.GetHP() >= 0 {
		return false
	}
	ce.retireDeathVictim(victim, killer)
	return true
}

// retireDeathVictim is die()'s HP<0 tail (src/fight.c:612-617): the dead body
// leaves combat, and the killer's stop_fighting (src/fight.c:615-616) runs
// when the killer's pointer still names the victim. The game die_with_killer
// port's stopKillerAfterDie stops the killer first; when it did, the pointer
// already names that stop's dead-target retarget, and stopping a second time
// would see a live opponent, skip the retarget and strip the killer from
// combat where C keeps it (DP-1507). Survivors still fighting the body keep
// their FIGHTING pointer at the flagged corpse — extract_char only queues the
// body (src/handler.c:1194-1209) — and their swings land on it until
// extract_char_final stops them at the next heartbeat (src/handler.c:1147-
// 1151), mirrored by RetireCombatant through the extraction pass.
func (ce *CombatEngine) retireDeathVictim(victim, killer Combatant) {
	if !ValidBody(victim) {
		return
	}
	ce.mu.Lock()
	defer ce.mu.Unlock()
	if marker, ok := victim.(interface{ SetCombatRetired(bool) }); ok {
		marker.SetCombatRetired(true)
	}
	ce.stopCombatLocked(victim, true)
	if killer != nil && killer != victim && ValidBody(killer) && killer.GetFightingBody() == victim {
		ce.stopCombatLocked(killer, false)
	}
}

// GetCombatTarget returns who a character is fighting
func (ce *CombatEngine) GetCombatTarget(body Combatant) (Combatant, bool) {
	if !ValidBody(body) {
		return nil, false
	}
	target := body.GetFightingBody()
	return target, target != nil
}
