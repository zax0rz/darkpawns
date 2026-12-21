package game

import (
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
)

// OutOfBandObserver receives structured copies of game moments that already
// produce player-facing text, so a transport can mirror them out of band
// (GMCP for Mudlet and other rich telnet clients).
//
// Every call is made after — and never instead of — the C-faithful text for
// that moment, and implementations must not write player text or draw from
// the game RNG. The observer may only restate what the player was just
// shown; it is not a channel for information the text withheld (R4).
type OutOfBandObserver interface {
	// RoomShown fires after a room render reaches the player: the same moment
	// C's look_at_room() prints the room name. Dark and blind renders print no
	// room, so they do not fire.
	RoomShown(p *Player, roomVNum int)
	// ChannelLine fires once per delivered communication line, with the exact
	// line the player received and the speaker as that player saw them ("$n"
	// resolved through the same visibility rules, so an invisible speaker is
	// "Someone").
	ChannelLine(p *Player, channel, talker, line string)
	// DoorShown fires after text that told the player the state of a door in
	// their own room (roomVNum): a look at the exit, a move it blocked, or the
	// player's own door command. state is what that text established — "open",
	// "closed" or "locked" — which can be less than the world knows (a locked
	// door a move bumped into is "closed"). dir is the exit's key (n e s w u
	// d), or empty when neither the player nor the text named a direction; name
	// is the door as the text named it, or empty when the text named none.
	DoorShown(p *Player, roomVNum int, dir, name, state string)
	// PointUpdated fires once after each point_update() tick, when silent
	// regeneration has changed vitals without printing anything.
	PointUpdated()
}

// Door states as the text that told the player established them.
const (
	DoorStateOpen   = "open"
	DoorStateClosed = "closed"
	DoorStateLocked = "locked"
)

// doorShown reports a door line the player was just sent about exit dir (an
// index into dirs, or -1 when the player was not told which) of the room the
// player is in.
func (w *World) doorShown(p *Player, dir int, name, state string) {
	if observer := w.outOfBand(); observer != nil && p != nil {
		observer.DoorShown(p, p.GetRoom(), doorDirectionKey(dir), name, state)
	}
}

// doorDirectionKey is the exit key GMCP reports a direction by.
func doorDirectionKey(dir int) string {
	if dir < 0 || dir >= len(dirs) {
		return ""
	}
	return dirs[dir][:1]
}

// channelAct is Act for a line that belongs to a named communication
// channel. Delivery is Act's own (actDeliver), so the text bytes are exactly
// Act's; each player who received the line is then reported to the
// out-of-band observer with that same line.
func (w *World) channelAct(channel string, hideInvisible bool, ch, vict Actor, format string, actType int) {
	w.channelActWrapped(channel, hideInvisible, ch, vict, format, actType, nil)
}

func (w *World) channelActWrapped(channel string, hideInvisible bool, ch, vict Actor, format string, actType int, wrap func(Actor, string) string) {
	observer := w.outOfBand()
	if observer == nil && wrap == nil {
		Act(w, hideInvisible, ch, vict, nil, nil, format, "", actType)
		return
	}
	actDeliver(w, hideInvisible, ch, vict, nil, nil, format, "", actType, func(to Actor, line string) {
		if wrap != nil {
			line = wrap(to, line)
		}
		sendActLineWithWorld(w, to, line)
		if observer != nil {
			if p, ok := to.(*Player); ok && p != nil {
				observer.ChannelLine(p, channel, channelTalker(ch, to), line)
			}
		}
	})
}

// GroupSay delivers one do_gsay line through act() to the grouped leader and
// followers in the same order as C's prepended follower list.
func (w *World) GroupSay(ch *Player, message string) {
	if ch == nil {
		return
	}
	if !ch.IsAffected(affGroup) {
		ch.SendMessage("But you are not the member of a group!\r\n")
		return
	}
	if message == "" {
		ch.SendMessage("Yes, but WHAT do you want to group-say?\r\n")
		return
	}

	leader := Actor(ch)
	if following := ch.GetFollowing(); following != "" {
		leader = w.followingActor(following)
	}
	if leader != nil {
		leaderName := leader.GetName()
		format := DeleteANSIControls("$n tells the group, '" + message + "'")
		if leader != ch && actorInGroup(leader) {
			w.channelActWrapped("group", false, ch, leader, format, ToVict|ToSleep,
				wrapGroupColor(3, 3))
		}
		for _, follower := range w.GetFollowerActors(leaderName) {
			if follower == ch || !actorInGroup(follower) {
				continue
			}
			w.channelActWrapped("group", false, ch, follower, format, ToVict|ToSleep,
				wrapGroupColor(3, 3))
		}
	}

	if ch.GetFlags()&(1<<uint(PrfNoRepeat)) != 0 {
		ch.SendMessage("Okay.\r\n")
		return
	}
	echo := DeleteANSIControls("You tell the group, '" + message + "'")
	w.channelActWrapped("group", false, ch, nil, echo, ToChar|ToSleep,
		wrapGroupColor(1, 2))
}

// GroupSayBody is do_gsay for a switched mobile body. C reads AFF_GROUP,
// master, followers, and the body descriptor from ch; player preference
// fields on a mobile resolve through the shared zeroed dummy_mob record.
func (w *World) GroupSayBody(ch combat.Combatant, message string) {
	if player, ok := ch.(*Player); ok {
		w.GroupSay(player, message)
		return
	}
	mob, ok := ch.(*MobInstance)
	if !ok || mob == nil {
		return
	}
	if !mob.IsAffected(affGroup) {
		mob.SendMessage("But you are not the member of a group!\r\n")
		return
	}
	message = strings.TrimLeft(message, " \t\r\n\v\f")
	if message == "" {
		mob.SendMessage("Yes, but WHAT do you want to group-say?\r\n")
		return
	}
	leader := Actor(mob)
	if master := w.FollowingActor(mob); master != nil {
		leader = master
	}
	format := DeleteANSIControls("$n tells the group, '" + message + "'")
	if leader != mob && actorInGroup(leader) {
		w.channelActWrapped("group", false, mob, leader, format, ToVict|ToSleep,
			wrapGroupColor(3, 3))
	}
	for _, follower := range w.FollowersOf(leader) {
		if follower == mob || !actorInGroup(follower) {
			continue
		}
		w.channelActWrapped("group", false, mob, follower, format, ToVict|ToSleep,
			wrapGroupColor(3, 3))
	}
	// dummy_mob's PRF_NOREPEAT is zero. A switched mob's send_to_char reaches
	// its owning descriptor through MobInstance.SendMessage.
	echo := DeleteANSIControls("You tell the group, '" + message + "'")
	w.channelActWrapped("group", false, mob, nil, echo, ToChar|ToSleep,
		wrapGroupColor(1, 2))
}

func actorInGroup(actor Actor) bool {
	switch member := actor.(type) {
	case *Player:
		return member.IsAffected(affGroup)
	case *MobInstance:
		return member.IsAffected(affGroup)
	default:
		return false
	}
}

// wrapGroupColor is do_gsay's send_to_char(CCWHT(k, open)) / act() /
// send_to_char(CCNRM(k, reset)) sandwich: the reset follows act's whole line,
// line ending included.
func wrapGroupColor(openLevel, resetLevel int) func(Actor, string) string {
	return func(to Actor, line string) string {
		player, ok := to.(*Player)
		if !ok || player == nil {
			return line
		}
		flags := player.GetFlags()
		level := 0
		if flags&(1<<uint(PrfColor1)) != 0 {
			level++
		}
		if flags&(1<<uint(PrfColor2)) != 0 {
			level += 2
		}
		if level < openLevel {
			return line
		}
		wrapped := "\x1b[37m" + line
		if level >= resetLevel {
			wrapped += "\x1b[0m"
		}
		return wrapped
	}
}

// channelSend is communicationSend for a sender's own echo of a channel line
// ("You gossip, '...'"). The speaker of an echo is always the sender.
func (w *World) channelSend(channel string, ch *Player, message string) {
	w.channelAct(channel, false, ch, nil, strings.TrimSuffix(message, "\r\n"), ToChar|ToSleep)
}

// mirrorChannelLine reports a channel line that was delivered by a direct
// SendMessage rather than through Act (NPC gossip, clan tell).
func (w *World) mirrorChannelLine(p *Player, channel, talker, line string) {
	if observer := w.outOfBand(); observer != nil && p != nil {
		observer.ChannelLine(p, channel, talker, line)
	}
}

// channelTalker renders the speaker exactly as act()'s "$n" does for this
// viewer, capitalized the way it leads the delivered line.
func channelTalker(ch, to Actor) string {
	if ch == nil {
		return ""
	}
	return cap(performAct("$n", ch, nil, nil, nil, "", "", to))
}

func (w *World) outOfBand() OutOfBandObserver {
	if w == nil {
		return nil
	}
	return w.OutOfBand
}
