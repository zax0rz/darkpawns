package session

import (
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// Private locations for a MUDcast stream.
//
// A stream follows the broadcaster, but not into every room. While the
// broadcaster's own character stands in a private room or a house, the
// stream says nothing about the game: no room view, no Room.Info, none of
// the broadcaster's own says or socials, and no other event (combat
// narration, prompt, equipment, score). Any of those would show who is in
// there with the broadcaster, or what is said and done there, to an
// audience that was never let in. What the player is shown does not
// change: this is a capture gate, not a game rule.
//
// The rooms are the ones the game itself keeps from outsiders:
//
//   - ROOM_PRIVATE (src/structs.h:65). The game's own reading of the flag
//     is the goto restriction: a private room with more than one person in
//     it is "a private conversation going on in that room"
//     (src/act.wizard.c:224-227). A stream must not publish that
//     conversation, so a private room is withheld whatever the headcount.
//   - ROOM_HOUSE (src/structs.h:67): a player house. hcontrol build flags
//     the room ROOM_HOUSE and ROOM_PRIVATE (src/house.c:464-465), but
//     House_boot puts back only ROOM_HOUSE (src/house.c:310), so after a
//     restart a house carries HOUSE alone. Both flags are read.
//   - ROOM_HOUSE_CRASH (src/structs.h:68): a house whose contents changed
//     since its last save. C sets it only on a ROOM_HOUSE room, when an
//     object leaves one (src/handler.c:931-932), and clears it when the
//     house is saved (src/house.c:168). It is read so the rule covers the
//     house status as a whole, not one bit of it.
//
// ROOM_ATRIUM is not private. It is the public room a house's door opens
// from (src/house.c:466). In this world's files the six atriums include
// room 1000, "The Beginning", so withholding them would silence streams
// where every player walks.

// mudcastPrivateRoomFlags are the room flags that keep a stream silent, as
// the names C's room_bits[] spells them (game.RoomBitNames).
var mudcastPrivateRoomFlags = [...]string{"PRIVATE", "HOUSE", "HOUSE_CRASH"}

// mudcastRoomIsPrivate reports whether room carries a private-location
// flag. game.HasRoomFlag resolves the .wld bitvector and the literal flags
// the house system appends after world loading ("house", "private"), as it
// does for the game's own room-flag questions. A nil room has no flags and
// is not private by itself; a caller that could not find the room decides
// its own fail-closed answer (mudcastPrivateLocation).
func mudcastRoomIsPrivate(room *parser.Room) bool {
	for _, flag := range mudcastPrivateRoomFlags {
		if game.HasRoomFlag(room, flag) {
			return true
		}
	}
	return false
}

// mudcastWorldRoom looks a room up in the world the session plays in. The
// room comes from the world's lock-free room snapshot (World.GetRoom), so
// the lookup takes no lock at all: capture runs inside the game's combat
// delivery funnel as well as the session's own command paths, and this
// must not add a World.mu acquisition to either. It takes no Manager.mu
// either, so it is safe where mudcastBodySnapshot is safe.
func (s *Session) mudcastWorldRoom(vnum int) (*parser.Room, bool) {
	if s == nil || s.manager == nil || s.manager.world == nil || vnum <= 0 {
		return nil, false
	}
	return s.manager.world.GetRoom(vnum)
}

// mudcastPrivateLocation reports whether the stream must stay silent
// because the broadcaster's own character, player, is in a private room.
// Callers have already established that player is the session's own,
// non-switched character (mudcastBodySnapshot), so its room is where the
// broadcaster is.
//
// It fails closed. With no world to ask, or when the world has no room at
// the character's room number, the character cannot be shown to stand
// anywhere public, and the answer is private.
func (s *Session) mudcastPrivateLocation(player *game.Player) bool {
	if s == nil || player == nil {
		return true
	}
	room, ok := s.mudcastWorldRoom(player.GetRoomVNum())
	if !ok || room == nil {
		return true
	}
	return mudcastRoomIsPrivate(room)
}

// mudcastPrivateRoomView is mudcastPrivateLocation for a room observation
// the stream is about to restate. The view is withheld when the room it
// describes is private or when the broadcaster has since entered one, so
// a look into a private room from outside is not streamed either.
//
// The view's own room counts only when the world knows it: production
// views are always built from a world room (game.buildRoomView), and a
// view the world cannot name is a fixture's, not evidence about any room.
// The broadcaster's location is still asked in that case.
func (s *Session) mudcastPrivateRoomView(player *game.Player, view *game.RoomView) bool {
	if s == nil || player == nil || view == nil {
		return true
	}
	if room, ok := s.mudcastWorldRoom(view.VNum); ok && mudcastRoomIsPrivate(room) {
		return true
	}
	return s.mudcastPrivateLocation(player)
}
