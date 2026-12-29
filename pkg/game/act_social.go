// act_social.go — Ported from src/act.social.c
//
// Social action commands: do_action, do_insult, do_dream
// Uses the Socials data from socials.go (parsed from lib/misc/socials).

package game

import (
	"fmt"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/dprng"

	"github.com/zax0rz/darkpawns/pkg/combat"
)

// Social message indices (matching the socials file loading order).
const (
	socCharNoArg   = 0 // No argument supplied — message to actor
	socOthersNoArg = 1 // No argument supplied — message to room
	socCharFound   = 2 // Target found — message to actor
	socOthersFound = 3 // Target found — message to room (not actor, not target)
	socVictFound   = 4 // Target found — message to target
	socNotFound    = 5 // Argument given but target not found
	socCharAuto    = 6 // Target is self — message to actor
	socOthersAuto  = 7 // Target is self — message to room
)

// socialTarget is anything that can be the target of a social.
type socialTarget interface {
	GetName() string
	SendMessage(msg string)
	GetSex() int
	GetRoom() int
}

// ensure Player satisfies socialTarget
var _ socialTarget = (*Player)(nil)

// ensure MobInstance satisfies socialTarget
var _ socialTarget = (*MobInstance)(nil)

// DoAction implements do_action() from act.social.c.
// cmd is the command name (e.g. "grin", "hug").
// argument is whatever the user typed after the command.
// Returns true if the social was found and handled, false if no social matches cmd.
func DoAction(w *World, ch combat.Combatant, cmd string, argument string) bool {
	social, ok := Socials[cmd]
	if !ok {
		ch.SendMessage("That action is not supported.\r\n")
		return true
	}

	// C: PLR_FLAGGED(ch, PLR_NOSHOUT) — mute check blocks socials
	if player, ok := ch.(*Player); ok && player.GetFlags()&(1<<PlrNoshout) != 0 {
		ch.SendMessage("You cannot perform emotes!\r\n")
		return true
	}

	// C treats a missing char_found message as a self-only social: typed
	// arguments are ignored and the no-argument pair is emitted.
	if _, ok := socialMessage(social, socCharFound); !ok {
		if message, ok := socialMessage(social, socCharNoArg); ok {
			w.socialSelfLine(ch, nil, message, ToChar)
		}
		if message, ok := socialMessage(social, socOthersNoArg); ok {
			Act(w, social.hidesInvisibleActor(), ch, nil, nil, nil, message, "", ToRoom)
		}
		return true
	}

	// Extract target name from argument
	targetName := extractArg(argument)

	// No argument supplied — use no_arg messages
	if targetName == "" {
		if message, ok := socialMessage(social, socCharNoArg); ok {
			w.socialSelfLine(ch, nil, message, ToChar)
		}
		if message, ok := socialMessage(social, socOthersNoArg); ok {
			Act(w, social.hidesInvisibleActor(), ch, nil, nil, nil, message, "", ToRoom)
		}
		return true
	}

	// Try to find the target in the room
	target := w.findSocialTarget(ch, targetName)

	if target == nil {
		// Target not found
		if message, ok := socialMessage(social, socNotFound); ok {
			// C sends action->not_found directly with send_to_char(), so
			// literal $-codes remain literal when no victim exists.
			ch.SendMessage(message + "\r\n")
		}
		return true
	}

	// Check if target is self
	targetActor := target.(Actor)
	if isSocialSelf(target, ch) {
		if message, ok := socialMessage(social, socCharAuto); ok {
			// C sends char_auto with send_to_char(), not act(). Preserve the
			// authored bytes and any literal $-codes in this actor-only path.
			ch.SendMessage(message + "\r\n")
			w.authoredLine(ch, "social", message+"\r\n")
		}
		if message, ok := socialMessage(social, socOthersAuto); ok {
			Act(w, social.hidesInvisibleActor(), ch, nil, nil, nil, message, "", ToRoom)
		}
		return true
	}

	// Check minimum victim position (DP-411)
	if minimumPosition := social.minimumVictimPosition(); minimumPosition > 0 && targetActor.GetPosition() < minimumPosition {
		Act(nil, false, ch, targetActor, nil, nil, "$N is not in a proper position for that.", "", ToChar|ToSleep)
		return true
	}

	// Target is another character — send messages to actor, room, and target
	// using the new Act() engine which handles $-codes, capitalization, \r\n
	if message, ok := socialMessage(social, socCharFound); ok {
		w.socialSelfLine(ch, targetActor, message, ToChar|ToSleep)
	}

	if message, ok := socialMessage(social, socOthersFound); ok {
		Act(w, social.hidesInvisibleActor(), ch, targetActor, nil, nil, message, "", ToNotVict)
	}

	if message, ok := socialMessage(social, socVictFound); ok {
		Act(nil, social.hidesInvisibleActor(), ch, targetActor, nil, nil, message, "", ToVict)
	}

	return true
}

// AuthoredLineObserver is an OutOfBandObserver that also receives the lines
// a player's own character just authored: the player's own say, and the stock
// socials the player performs. A transport can thereby mirror exactly what
// the game rendered for that player without reading anyone's output stream.
// As with OutOfBandObserver, implementations must not write player text or
// draw from the game RNG.
//
// Only the author's own lines are reported. Another character's say or
// social reaches this observer's player as a room line and is not reported:
// whether a speaker's words may be shared is that speaker's decision, not
// the listener's transport's. The author's own line is the one reported, as
// the author was sent it (a targeted social names its target there, as the
// room view names the room's occupants); the transport's policy decides
// what may leave.
type AuthoredLineObserver interface {
	// AuthoredLine fires for a line the player's character just authored,
	// whether or not the player's own screen repeated it. kind is "say" or
	// "social"; line is the line as the player was sent it, ending included.
	AuthoredLine(p *Player, kind, line string)
}

// authoredLineObserver is the world's out-of-band observer when it also
// mirrors authored lines, and nil otherwise.
func (w *World) authoredLineObserver() AuthoredLineObserver {
	if observer, ok := w.outOfBand().(AuthoredLineObserver); ok {
		return observer
	}
	return nil
}

// actLineFor is the line act() delivers to ch for format (TO_CHAR): the
// $-codes resolved for ch, capitalized, with the line ending act() adds.
func actLineFor(format string, ch, vict Actor, arg2 string) string {
	return cap(performAct(format, ch, vict, nil, nil, "", arg2, ch)) + "\r\n"
}

// authoredLine reports to the observer a line the player's character just
// authored and the player was sent, or is rendered for them, by SendMessage
// or a direct render rather than act(). It sends nothing itself.
func (w *World) authoredLine(ch combat.Combatant, kind, line string) {
	observer := w.authoredLineObserver()
	if observer == nil {
		return
	}
	if p, ok := ch.(*Player); ok && p != nil {
		observer.AuthoredLine(p, kind, line)
	}
}

// socialSelfLine is the Act call for a stock social's message to the actor
// (do_action's TO_CHAR lines). Delivery is Act's own; once the line has
// reached the player it is reported to the observer. Without an observer it
// is that Act call.
func (w *World) socialSelfLine(ch combat.Combatant, vict Actor, format string, actType int) {
	observer := w.authoredLineObserver()
	if observer == nil {
		Act(nil, false, ch, vict, nil, nil, format, "", actType)
		return
	}
	actDeliver(nil, false, ch, vict, nil, nil, format, "", actType, func(to Actor, line string) {
		sendActLineWithWorld(nil, to, line)
		if p, ok := to.(*Player); ok && p != nil {
			observer.AuthoredLine(p, "social", line)
		}
	})
}

func socialMessage(social *Social, index int) (string, bool) {
	if social == nil || index < 0 || index >= len(social.Messages) || social.Messages[index] == "#" {
		return "", false
	}
	return social.Messages[index], true
}

// DoInsult implements do_insult() from act.social.c.
func DoInsult(w *World, ch combat.Combatant, argument string) {
	targetName := extractArg(argument)

	if targetName == "" {
		ch.SendMessage("I'm sure you don't want to insult *everybody*...\r\n")
		return
	}

	target := w.findSocialTarget(ch, targetName)

	if target == nil {
		ch.SendMessage("Can't hear you!\r\n")
		return
	}

	if isSocialSelf(target, ch) {
		ch.SendMessage("You feel insulted.\r\n")
		return
	}

	targetActor := target.(Actor)

	ch.SendMessage(fmt.Sprintf("You insult %s.\r\n", target.GetName()))

	// Pick a random insult — send to target via Act()
	var insultFormat string
	// #nosec G404 — game RNG, not cryptographic
	// #nosec G404
	switch dprng.Number(0, 2) {
	case 0:
		if ch.GetSex() == SexMale {
			if target.GetSex() == SexMale {
				insultFormat = "$n accuses you of fighting like a woman!"
			} else {
				insultFormat = "$n says that women can't fight."
			}
		} else { // female or neutral
			if target.GetSex() == SexMale {
				insultFormat = "$n accuses you of having the smallest... (brain?)"
			} else {
				insultFormat = "$n tells you that you'd lose a beauty contest against a troll."
			}
		}
	case 1:
		insultFormat = "$n calls your mother a bitch!"
	default:
		insultFormat = "$n tells you to get lost!"
	}
	Act(nil, false, ch, targetActor, nil, nil, insultFormat, "", ToVict)

	// Message to everyone else in the room
	Act(w, false, ch, targetActor, nil, nil, "$n insults $N.", "", ToNotVict)
}

// DoDream implements do_dream() from act.social.c.
func DoDream(w *World, ch *Player) {
	if ch.GetPosition() != combat.PosSleeping {
		ch.SendMessage("You daydream about better times.\r\n")
		return
	}

	// C emits the room act before the actor's private line.  TO_ROOM keeps
	// sleeping recipients out through SENDOK, and hide_invisible=TRUE keeps
	// the source actor hidden from observers who cannot see them.
	Act(w, true, ch, nil, nil, nil, "$n dreams of running naked through a field of tulips.", "", ToRoom)
	ch.SendMessage("You dream of running naked through a field of tulips.\r\n")
}

// extractArg returns the first word of argument, or "" if empty.
func extractArg(argument string) string {
	arg := strings.TrimSpace(argument)
	if arg == "" {
		return ""
	}
	// C do_action parses the target with one_argument (act.social.c): fill
	// words dropped, token lowercased.
	arg1, _ := oneArgument(arg)
	return arg1
}

// findSocialTarget resolves a social's victim the way C does: do_action and
// do_insult both call get_char_room_vis (src/act.social.c:132, :160 →
// src/handler.c:1277-1300), so "me"/"self", N.<name> ordinals, 0.<name>
// player-only matches, CAN_SEE and the combined room order all apply.
func (w *World) findSocialTarget(observer combat.Combatant, name string) socialTarget {
	if mob, ok := observer.(*MobInstance); ok {
		t, found := w.ResolveCharInRoom(mob, name)
		if !found {
			return nil
		}
		if t.Player != nil {
			return t.Player
		}
		return t.Mob
	}
	player, ok := observer.(*Player)
	if !ok || player == nil {
		return nil
	}
	t, ok := w.resolveCharInRoomAt(player, player.GetRoomVNum(), name)
	if !ok {
		return nil
	}
	if t.Player != nil {
		return t.Player
	}
	return t.Mob
}

// isSocialSelf mirrors C's vict == ch identity test (src/act.social.c:134,
// :166): the self branch triggers when the resolver answered with the actor,
// not when a target merely shares the actor's name.
func isSocialSelf(target socialTarget, ch combat.Combatant) bool {
	switch actor := target.(type) {
	case *Player:
		return actor == ch
	case *MobInstance:
		return actor == ch
	default:
		return false
	}
}

// roomMessageExcludeTwo sends a message to all occupants in a room except two named ones.
func (w *World) roomMessageExcludeTwo(vnum int, msg string, exclude1, exclude2 string) {
	for _, to := range w.actChar(vnum) {
		name := to.GetName()
		if name == exclude1 || name == exclude2 || !w.hasRoomDescriptor(to) || !CanReceiveActActor(to) {
			continue
		}
		to.SendMessage(msg + "\r\n")
	}
}
