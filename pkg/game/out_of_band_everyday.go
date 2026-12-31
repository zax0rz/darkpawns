package game

// Everyday acts for the out-of-band observer: typed copies of the moments
// when a player's own eat, taste, drink or sip, a move of theirs that did
// not happen, a door their own move or door command met, and the auto-loot
// after their kill produced player-facing text. The out-of-band contract
// applies (OutOfBandObserver): every report is made after, and never
// instead of, the C-faithful text, and only for a player body.
//
// A report carries what the game knows at its site, and no text:
//
//   - ItemConsumed: which consumable command succeeded, and the item it
//     acted on. Not the liquid, the poison flag, how much is left, or what
//     the bite or sip did to the character: those are values, and a
//     transport that wants them needs its own lane and its own consent.
//   - MoveBlocked: the direction the player typed, and one of three reasons
//     whose text is the same for every player and says nothing about anyone
//     else (MoveBlockReason).
//   - DoorMet: the state a line just established for a door the player's own
//     typed direction met, and the direction when the player typed it. Not
//     the door's name.
//   - ItemAutoLooted: one item the auto-loot tail took. Not the container it
//     came from, which for a corpse carries the name of who died.
//
// The player typed every act reported here. A move whose direction the game
// picked for the character is not reported, whatever stopped it: a flee
// attempt, a follower's step, and the exit enter and leave choose
// (do_simple_move and perform_move with need_specials_check, which only
// do_move omits). The line the player is sent for one of those names no
// direction, because the player did not type one.
//
// Nothing here is matched against a printed line and nothing is read from an
// output buffer: each call sits at the site that just sent the text. What a
// transport may restate is that transport's decision; MUDcast's is in
// pkg/session/mudcast_everyday.go.
//
// It is a separate, optional interface, as CombatNarrationObserver is: an
// observer that does not implement it gets no reports, and the game's bytes
// are the same with a report and without.
//
// Reference points in the C source, for the sites below: do_eat and do_drink
// (src/act.item.c:895-1156), do_simple_move and perform_move
// (src/act.movement.c:95-352), damage()'s auto-loot tail (src/fight.c:1708-1712)
// and the get it runs (src/act.item.c:196-267: perform_get_from_container
// and get_from_container).

// Consumable commands, as the consumable flows name them (ExecEat,
// ExecTaste, ExecDrink, ExecSip).
const (
	ConsumeEat   = "eat"
	ConsumeTaste = "taste"
	ConsumeDrink = "drink"
	ConsumeSip   = "sip"
)

// MoveBlockReason is why a move the player typed did not happen, for the
// failures that are reported at all. Each is the player's own line in
// do_simple_move and perform_move, word for word the same for every
// character:
//
//   - MoveBlockedNoWay: "Alas, you cannot go that way..." — no exit that
//     way, or a concealed door the text did not name. The report says what
//     the line said, no more: it does not tell the two apart.
//   - MoveBlockedBoat: "You need a boat to go there."
//   - MoveBlockedExhausted: "You are too exhausted.", the character's own
//     stamina, which the prompt already carries. ("... to follow." is said
//     only to a character that is following, whose move is not reported.)
//
// The other ways a move fails are not reported, and must not be given a
// reason here without that decision: a blocked move can be about someone
// else ("There isn't enough room there!" means another player is in the
// next room), about a relationship ("The thought of leaving your master
// makes you weep."), or a mount's state, and a special procedure that stops
// a move prints whatever it likes. A closed door is not a reason either: the
// text that bumped into it already reports the door's state (DoorMet).
const (
	MoveBlockedNoWay     = "noway"
	MoveBlockedBoat      = "boat"
	MoveBlockedExhausted = "exhausted"
)

// EverydayObserver receives each player's own everyday acts. Optional: an
// OutOfBandObserver that does not implement it gets no reports.
type EverydayObserver interface {
	// ItemConsumed fires after the player's own line for a successful eat,
	// taste, drink or sip. item is what the command acted on: the food, or
	// the container or fountain drunk from.
	ItemConsumed(p *Player, act string, item *ObjectInstance)
	// MoveBlocked fires after text told the player their move did not
	// happen. dir is the exit's key (n e s w u d), as DoorShown reports it.
	// Only a direction the player typed is reported.
	MoveBlocked(p *Player, dir, reason string)
	// DoorMet fires after text told the player the state of a door in the
	// room the player is in (roomVNum), met by a direction the player typed,
	// a look down an exit the player named, or the player's own open, close,
	// lock, unlock or pick. state is what that text established, as
	// DoorShown's is. dir is the exit's key, or empty when the player typed
	// none (a door command that named the door by keyword). The door's name
	// is not passed: for a concealed exit it is what concealment keeps.
	DoorMet(p *Player, roomVNum int, dir, state string)
	// ItemAutoLooted fires after the player's own "You get" line for one
	// item the auto-loot tail took. Money is never reported.
	ItemAutoLooted(p *Player, item *ObjectInstance)
}

func (w *World) everydayObserver() EverydayObserver {
	if o, ok := w.outOfBand().(EverydayObserver); ok {
		return o
	}
	return nil
}

// itemConsumed reports the consumable command that just sent ch its line
// about item.
func (w *World) itemConsumed(ch *Player, act string, item *ObjectInstance) {
	if observer := w.everydayObserver(); observer != nil && ch != nil && item != nil {
		observer.ItemConsumed(ch, act, item)
	}
}

// moveBlocked reports the failed move in exit dir (an index into dirs) whose
// line ch was just sent, when the player typed the direction (moveTyped):
// needSpecialsCheck is the move's own flag.
func (w *World) moveBlocked(ch *Player, dir int, reason string, needSpecialsCheck bool) {
	if !moveTyped(needSpecialsCheck) {
		return
	}
	if observer := w.everydayObserver(); observer != nil && ch != nil {
		observer.MoveBlocked(ch, doorDirectionKey(dir), reason)
	}
}

// moveTyped is whether the move is one the player typed: the do_move leg of
// perform_move, the only caller that passes needSpecialsCheck false. A flee
// attempt, a follower's step and the exit enter and leave choose all pass
// true, and no line of theirs names a direction, because the player typed
// none. It changes nothing in the move itself.
func moveTyped(needSpecialsCheck bool) bool { return !needSpecialsCheck }

// doorMet reports the door line ch was just sent about exit dir (an index
// into dirs, or -1 when the player typed none) of the room ch is in. The
// state is what the line established; the door's name is left here. A move
// that bumped into the door is reported when the player typed the direction
// (moveTyped): needSpecialsCheck is the move's own flag, and false for a
// look or a door command, which the player typed.
func (w *World) doorMet(ch *Player, dir int, state string, needSpecialsCheck bool) {
	if !moveTyped(needSpecialsCheck) {
		return
	}
	if observer := w.everydayObserver(); observer != nil && ch != nil {
		observer.DoorMet(ch, ch.GetRoom(), doorDirectionKey(dir), state)
	}
}

// itemAutoLooted reports one item the auto-loot tail just moved to ch.
func (w *World) itemAutoLooted(ch *Player, item *ObjectInstance) {
	if observer := w.everydayObserver(); observer != nil && ch != nil && item != nil {
		observer.ItemAutoLooted(ch, item)
	}
}
