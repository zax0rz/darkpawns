package session

import "github.com/zax0rz/darkpawns/pkg/game"

// mudcastCombatKinds are the combat narrations a stream may carry. A kind
// outside this set is dropped before it reaches the policy gate: a new lane
// adds its kind here deliberately, and anything else fails closed.
var mudcastCombatKinds = map[string]bool{
	game.CombatNarrationDamage: true,
	game.CombatNarrationMiss:   true,
	game.CombatNarrationDeath:  true,
	game.CombatNarrationXP:     true,
	game.CombatNarrationLevel:  true,

	game.CombatNarrationCondition: true,
	game.CombatNarrationLoot:      true,
}

// CombatLine implements game.CombatNarrationObserver for the manager's
// out-of-band observer. It mirrors the report to the session that plays p and
// nothing else: the line is already p's own copy of the text (the engine's
// per-recipient rendering), and captureMUDcastEvent applies every stream gate
// — live, own non-switched body, mask, and the stream's frozen scope — and
// sanitizes and paints the text itself.
//
// The game calls this from the violence pulse, inside the combat delivery
// funnel. It takes the manager's read lock only to match the session, as
// RoomShown does, and enqueues under the stream's own mutex.
func (o gmcpObserver) CombatLine(p *game.Player, n game.CombatNarration) {
	if o.m == nil || p == nil || p.Name == "" || !mudcastCombatKinds[n.Kind] {
		return
	}
	s, ok := o.m.bodySessionByName(p.Name)
	if !ok || s == nil {
		return
	}
	o.m.mu.RLock()
	matches := s.player == p
	o.m.mu.RUnlock()
	if !matches {
		return
	}
	s.captureMUDcastEvent(p, MUDcastEventCombat, n.Text)
}
