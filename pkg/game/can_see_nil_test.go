package game

import "testing"

// A visibility predicate answers for a body that is not there. A nil *Player
// handed to a function that takes the Actor interface arrives as a non-nil
// interface holding a nil pointer, so an ordinary `ch == nil` test is
// defeated and the first field read dereferences nil. The exported checks
// are the session layer's boundary (the stream lanes' gates ask them first),
// so they return false there instead of panicking. Every answer for a player
// who exists is the same as before: the controls beside each case are the
// pre-existing rule.

// TestChVisibilityChecksAnswerForNobody: nil, typed nil and absent object
// are all "not seen", for each exported check and for the object predicate
// itself, with a nil mobile as well as a nil player.
func TestChVisibilityChecksAnswerForNobody(t *testing.T) {
	viewer := NewPlayer(1, "Watcher", 1001)
	plain := newDonatableItem(6002, "a steel blade", "blade", 50)
	hidden := newDonatableItem(6003, "an invisible blade", "blade", 50)
	hidden.SetExtraFlag(0, extraFlagInvisible)

	// The controls: the rule for a player who exists.
	if !ChCanSeeObj(viewer, plain) || ChCanSeeObj(viewer, hidden) {
		t.Fatal("fixture: the viewer's answers for a plain and an invisible object changed")
	}
	if !ChCanSee(viewer, viewer) {
		t.Fatal("fixture: a viewer no longer sees a lit-room body")
	}
	if ChCanSeeInDark(viewer) {
		t.Fatal("fixture: an ordinary player has dark vision")
	}

	if ChCanSeeObj(nil, plain) || ChCanSeeObj(nil, nil) || ChCanSeeObj(viewer, nil) {
		t.Error("no player, or no object: ChCanSeeObj = true, want false")
	}
	if chCanSeeObj((*Player)(nil), plain) || chCanSeeObj((*MobInstance)(nil), plain) || chCanSeeObj(nil, plain) {
		t.Error("a typed nil player or mobile as Actor: chCanSeeObj = true, want false")
	}
	if ChCanSee(nil, viewer) || ChCanSee(nil, nil) {
		t.Error("no player: ChCanSee = true, want false")
	}
	if ChCanSeeInDark(nil) {
		t.Error("no player: ChCanSeeInDark = true, want false")
	}

	// An Actor that is neither of the game's bodies keeps the predicate's
	// own answer: the nil guards are about bodies that are not there, not
	// about widening what an unknown actor may see.
	if actorIsAbsent(viewer) || actorIsAbsent(&MobInstance{}) {
		t.Error("a player or a mobile that exists was taken for no body")
	}
}
