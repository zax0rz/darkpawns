package session

import (
	"fmt"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/game"
)

// Typed everyday events for a MUDcast stream: what the broadcaster's own
// character just ate or drank, which of their moves did not happen and what
// state a door they met was in, what they bought and what a shop listed for
// them, and what their auto-loot took after a kill. Nothing here reads the
// player's output buffer and nothing is matched against a printed line.
//
// Three sources feed it, each at the site that just sent the player's text:
//
//   - the game's out-of-band reports (game.EverydayObserver): a consumable
//     command that succeeded, a move the player typed that did not happen,
//     a door the player's own typed move, look or door command met, an item
//     the auto-loot tail took. gmcpObserver implements the interface below
//     and hands each report to the session that plays the character.
//   - the shop commands, which are session code: cmdBuy and cmdList call
//     captureMUDcastPurchase and captureMUDcastShopList after they have sent
//     the player's line.
//
// What may leave is small on purpose. Every string is either a constant
// written in this file or an item's name through the inventory lane's rule
// (mudcastInventoryName: the prototype's short description, and only while
// nothing in play has rewritten the instance's name; otherwise the game's
// own word, "Something."). Specifically never on the stream, whatever the
// category says:
//
//   - consume: the liquid, the poison flag, how many bites or how much is
//     left, what the mouthful did to the character (hunger, thirst,
//     drunkenness), every refusal, and the lines the room was sent.
//   - movement: a door's name (it can be the name of a concealed exit), the
//     room, and every failed move whose text is about someone else or about
//     a relationship: another player in the next room, a charmed
//     character's master, a mount's state, and whatever a special procedure
//     printed. A move whose direction the game picked rather than the
//     player (a flee attempt, a follower's step, enter, leave) is not
//     reported at all: the player's own line names no direction, and the
//     stream leads with the direction because the player typed it.
//   - trade: prices (the shop's price depends on the buyer's charisma), the
//     purse, "you can't afford", how many are in stock or whether the shop
//     makes them, a drink's contents, a wand's charges, the keyword the
//     player filtered by, and every word the shopkeeper says.
//   - autoloot: money, the corpse's name (for a player it is who died), and
//     a get the player typed: only the auto-loot tail is this lane's.
//
// Each category is off in the first-run policy and off in the Mudlet
// package's defaults, and a stream carries it only when the operator's
// policy and the player's own request both say so (MUDcastPolicy.Narrow).
// captureMUDcastEvent then applies the gates every event passes: own
// non-switched body, mask neither map nor blackout, not in a private room,
// sanitized, bounded. One more gate is this lane's own, the speech lane's
// rule: a character that is being commanded (an alias expansion, a force,
// an order) did not author the act, so nothing of it is offered.
//
// The text is plain. C prints every one of these lines without colour, so
// the stream carries no colour for them either (mudcastEventText).

// mudcastEverydayOffered reports whether an everyday event for p may be read
// at all: a stream is live, the session is playing its own, non-switched
// character and p is that character, nobody is commanding p, and the
// stream's frozen scope was granted the category. With the category off, the
// default, no item is so much as named. captureMUDcastEvent repeats the
// scope check and applies the rest.
func (s *Session) mudcastEverydayOffered(p *game.Player, category string) bool {
	if s == nil || !s.mudcastStatsOwnBody(p) || isMUDcastCommanded(p) {
		return false
	}
	return s.mudcastStreamAllows(category)
}

// mudcastEverydayItemNameOf is the one name an everyday lane may give an
// item, as a variable so a test can record when it is consulted.
var mudcastEverydayItemNameOf = mudcastEverydayItemName

// mudcastEverydayItemName is an item as the stream may name it: by its
// prototype, under the inventory lane's rule, or not at all. The unnamed
// word ends in a full stop, as the game's own line for an item it will not
// show does; it is for a line of its own.
func mudcastEverydayItemName(item *game.ObjectInstance) string {
	if name, ok := mudcastInventoryName(item); ok {
		return name
	}
	return mudcastInventoryUnnamed
}

// mudcastEverydayItemPhrase is the same name for use inside a sentence.
func mudcastEverydayItemPhrase(item *game.ObjectInstance) string {
	return strings.TrimSuffix(mudcastEverydayItemNameOf(item), ".")
}

// ItemConsumed, MoveBlocked and ItemAutoLooted make the manager's
// out-of-band observer the typed everyday source for MUDcast, as
// AuthoredLine and CombatLine do for speech and combat. A report is
// considered only for the session that plays the character, and only that
// session's own character can put text on that session's stream.
func (o gmcpObserver) ItemConsumed(p *game.Player, act string, item *game.ObjectInstance) {
	if s, ok := o.everydaySession(p); ok {
		s.captureMUDcastConsume(p, act, item)
	}
}

func (o gmcpObserver) MoveBlocked(p *game.Player, dir, reason string) {
	if s, ok := o.everydaySession(p); ok {
		s.captureMUDcastMoveBlocked(p, dir, reason)
	}
}

func (o gmcpObserver) ItemAutoLooted(p *game.Player, item *game.ObjectInstance) {
	if s, ok := o.everydaySession(p); ok {
		s.captureMUDcastAutoLoot(p, item)
	}
}

// DoorMet is the game's own report of a door line the player was sent
// (game.EverydayObserver). It is not DoorShown, the GMCP mirror's: that one
// also fires for a follower's step, and it carries the door's name, which
// this lane never wants.
func (o gmcpObserver) DoorMet(p *game.Player, roomVNum int, dir, state string) {
	if s, ok := o.everydaySession(p); ok {
		s.captureMUDcastDoor(p, roomVNum, dir, state)
	}
}

// everydaySession is mudcastSpeechSession for the everyday reports.
func (o gmcpObserver) everydaySession(p *game.Player) (*Session, bool) {
	if o.m == nil {
		return nil, false
	}
	return o.mudcastSpeechSession(p)
}

// Consume -------------------------------------------------------------------

// mudcastConsumeLines is the stream's line for each consumable command. Eat
// and taste are the player's own lines with the item named; drink and sip
// say what was drunk from, because the player's own lines name the liquid
// ("You drink the beer.", "It tastes like wine."), which this lane withholds.
var mudcastConsumeLines = map[string]string{
	game.ConsumeEat:   "You eat %s.\r\n",
	game.ConsumeTaste: "You nibble a little bit of %s.\r\n",
	game.ConsumeDrink: "You drink from %s.\r\n",
	game.ConsumeSip:   "You sip from %s.\r\n",
}

// captureMUDcastConsume streams the consumable command that just sent p its
// line about item. An act this lane has no line for is dropped.
func (s *Session) captureMUDcastConsume(p *game.Player, act string, item *game.ObjectInstance) {
	if item == nil || !s.mudcastEverydayOffered(p, MUDcastEventConsume) {
		return
	}
	line, ok := mudcastConsumeLines[act]
	if !ok {
		return
	}
	s.captureMUDcastEvent(p, MUDcastEventConsume, fmt.Sprintf(line, mudcastEverydayItemPhrase(item)))
}

// Movement ------------------------------------------------------------------

// mudcastDirectionWords is how the stream spells the exit keys the game
// reports a direction by. A key outside it is not a direction this lane knows.
var mudcastDirectionWords = map[string]string{
	"n": "north", "e": "east", "s": "south", "w": "west", "u": "up", "d": "down",
}

// mudcastMoveBlockedLines is the player's own line for each reported reason.
var mudcastMoveBlockedLines = map[string]string{
	game.MoveBlockedNoWay:     "Alas, you cannot go that way...",
	game.MoveBlockedBoat:      "You need a boat to go there.",
	game.MoveBlockedExhausted: "You are too exhausted.",
}

// mudcastDoorPhrases is what each door state established by the text comes
// to once the door's name is left out. The wording is the game's own for the
// state ("seems to be closed", "is open", "seems to be locked"); the noun is
// this lane's, because the game's is the door's name.
var mudcastDoorPhrases = map[string]string{
	game.DoorStateClosed: "door seems to be closed.",
	game.DoorStateOpen:   "door is open.",
	game.DoorStateLocked: "door seems to be locked.",
}

// captureMUDcastMoveBlocked streams the move in dir that did not happen,
// for the reasons the game reports (game.MoveBlockReason). The line leads
// with the direction, which the player's own line leaves out because the
// player typed it. A reason or a direction this lane has no words for is
// dropped.
func (s *Session) captureMUDcastMoveBlocked(p *game.Player, dir, reason string) {
	if !s.mudcastEverydayOffered(p, MUDcastEventMovement) {
		return
	}
	word, knownDir := mudcastDirectionWords[dir]
	line, knownReason := mudcastMoveBlockedLines[reason]
	if !knownDir || !knownReason {
		return
	}
	s.captureMUDcastEvent(p, MUDcastEventMovement, word+": "+line+"\r\n")
}

// captureMUDcastDoor streams the state a line just established for a door in
// p's room, by direction. dir is the exit key the game reports by, or empty
// when the player typed none (a door command given by the door's keyword):
// then the stream says "a door", and nothing about which. The door's name
// is not a parameter: it is the name of the exit's keywords, and for a
// concealed exit that is exactly what must not leave.
func (s *Session) captureMUDcastDoor(p *game.Player, roomVNum int, dir, state string) {
	if !s.mudcastEverydayOffered(p, MUDcastEventMovement) {
		return
	}
	phrase, knownState := mudcastDoorPhrases[state]
	if !knownState || roomVNum != p.GetRoom() {
		return
	}
	if dir == "" {
		// No direction: the player's own line named none either.
		s.captureMUDcastEvent(p, MUDcastEventMovement, "A "+phrase+"\r\n")
		return
	}
	word, knownDir := mudcastDirectionWords[dir]
	if !knownDir {
		return
	}
	s.captureMUDcastEvent(p, MUDcastEventMovement, word+": the "+phrase+"\r\n")
}

// Trade ---------------------------------------------------------------------

// captureMUDcastPurchase streams what p just bought: bought of item, counted
// the way the player's own line counts them. No price, and nothing about the
// purse. Call it after the shop command has sent the player's line, and only
// when something was bought: every refusal, the keeper's included, streams
// nothing.
func (s *Session) captureMUDcastPurchase(p *game.Player, bought int, item *game.ObjectInstance) {
	if item == nil || bought <= 0 || !s.mudcastEverydayOffered(p, MUDcastEventTrade) {
		return
	}
	s.captureMUDcastEvent(p, MUDcastEventTrade, "You now have "+shopTimesMessage(mudcastEverydayItemPhrase(item), bought)+".\r\n")
}

// captureMUDcastShopList streams the goods a shop just listed for p, in the
// list's own order and numbering, each by name and nothing else: not the
// number in stock, not whether the shop makes them, not the price, not what
// a drink container holds or a wand has left of it. listed is what the
// player's own list showed, one object per line of it. Call it after the
// list has been sent; an empty one ("nothing for sale", a keyword that
// matched none) streams nothing.
func (s *Session) captureMUDcastShopList(p *game.Player, listed []*game.ObjectInstance) {
	if len(listed) == 0 || !s.mudcastEverydayOffered(p, MUDcastEventTrade) {
		return
	}
	var b strings.Builder
	for i, item := range listed {
		if item == nil {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("For sale:\r\n")
		}
		fmt.Fprintf(&b, " %2d)  %s\r\n", i+1, mudcastEverydayItemNameOf(item))
	}
	if b.Len() == 0 {
		return
	}
	s.captureMUDcastEvent(p, MUDcastEventTrade, b.String())
}

// Autoloot ------------------------------------------------------------------

// captureMUDcastAutoLoot streams one item the auto-loot tail just moved to
// p: the player's own line without its "from", because what it came from is
// a corpse, and for a player that is who died.
func (s *Session) captureMUDcastAutoLoot(p *game.Player, item *game.ObjectInstance) {
	if item == nil || !s.mudcastEverydayOffered(p, MUDcastEventAutoloot) {
		return
	}
	s.captureMUDcastEvent(p, MUDcastEventAutoloot, "You get "+mudcastEverydayItemPhrase(item)+".\r\n")
}
