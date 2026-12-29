package game

import (
	"fmt"
	"strings"
)

type communicationEligibility struct {
	senderNoShout    bool
	senderSoundproof bool
	senderNoTell     bool
	targetNoTell     bool
	targetSoundproof bool
	targetWriting    bool
	targetVisible    bool
	self             bool
}

// communicationEligibility is the common gate snapshot for directed speech.
// Channel commands extend these same sender/room predicates in domain 6b.
func (w *World) communicationEligibility(ch *Player, target Actor) communicationEligibility {
	self := target == ch
	state := communicationEligibility{
		senderNoShout:    ch.GetFlags()&(1<<uint(PlrNoshout)) != 0,
		senderSoundproof: w.communicationRoomSoundproof(ch.GetRoom()),
		senderNoTell:     ch.GetFlags()&(1<<uint(PrfNotell)) != 0,
		targetVisible:    target != nil && (self || canSee(ch, target)),
		self:             self,
	}
	if player, ok := target.(*Player); ok {
		flags := player.GetFlags()
		state.targetNoTell = flags&(1<<uint(PrfNotell)) != 0
		state.targetWriting = flags&(1<<uint(PlrWriting)) != 0
		state.targetSoundproof = w.communicationRoomSoundproof(player.GetRoom())
	}
	return state
}

func (w *World) communicationRoomSoundproof(roomVNum int) bool {
	room := w.GetRoomInWorld(roomVNum)
	if room == nil {
		return false
	}
	if roomHasFlagBit(room.Flags, 5) {
		return true
	}
	for _, flag := range room.Flags {
		if strings.EqualFold(flag, "soundproof") {
			return true
		}
	}
	return false
}

func communicationSend(ch Actor, message string) {
	Act(nil, false, ch, nil, nil, nil, strings.TrimSuffix(message, "\r\n"), "", ToChar|ToSleep)
}

// DeleteANSIControls strips MUD color-code markers from message text.
// It is the Go equivalent of C delete_ansi_controls().
func DeleteANSIControls(message string) string {
	return strings.ReplaceAll(message, "&", "")
}

func deleteANSIControls(message string) string {
	return DeleteANSIControls(message)
}

func splitDirectedSpeech(argument string) (string, string) {
	// C half_chop: first token, then the rest after skip_spaces. The
	// remainder keeps its trailing spacing (PF-193).
	argument = strings.TrimLeft(argument, " \t\r\n\v\f")
	if argument == "" {
		return "", ""
	}
	if split := strings.IndexAny(argument, " \t\r\n\v\f"); split >= 0 {
		return argument[:split], strings.TrimLeft(argument[split:], " \t\r\n\v\f")
	}
	return argument, ""
}

// DoSay implements C do_say, including mute, drunken speech, punctuation,
// ANSI-control deletion, and norepeat behavior.
func (w *World) DoSay(ch *Player, argument string) {
	// C skips leading spaces for the emptiness test, then echoes the raw
	// argument (do_say switch also reads the raw trailing byte).
	argument = skipSpaces(argument)
	state := w.communicationEligibility(ch, nil)
	if checkStupid(ch) {
		communicationSend(ch, "You are too stupid to communicate with language!")
		return
	}
	if state.senderNoShout {
		communicationSend(ch, "You cannot speak!")
		return
	}
	if argument == "" {
		communicationSend(ch, "Yes, but WHAT do you want to say?")
		return
	}

	roomMessage := argument
	if ch.GetCondition(CondDrunk) > 10 {
		roomMessage = speakDrunk(argument)
	}
	roomMessage = deleteANSIControls(roomMessage)
	actorMessage := deleteANSIControls(argument)

	roomVerb, actorVerb := "says", "say"
	switch argument[len(argument)-1] {
	case '!':
		roomVerb, actorVerb = "exclaims", "exclaim"
	case '?':
		roomVerb, actorVerb = "asks", "ask"
	case '.':
		roomVerb, actorVerb = "states", "state"
	}
	w.channelAct("say", false, ch, nil, fmt.Sprintf("$n %s, '%s'", roomVerb, roomMessage), ToRoom)
	// The speaker's own line, as act() renders it for them. Reported whatever
	// PRF_NOREPEAT then does to the player's own echo: the room heard it.
	w.authoredLine(ch, "say", actLineFor(fmt.Sprintf("You %s '%s'", actorVerb, actorMessage), ch, nil, ""))
	if ch.GetFlags()&(1<<uint(PrfNoRepeat)) != 0 {
		ch.SendMessage("Ok.\n\r")
		return
	}
	w.channelSend("say", ch, fmt.Sprintf("You %s '%s'", actorVerb, actorMessage))
}

// drunkSyllables is speak_drunk's table verbatim (act.comm.c:1400-1435). The
// single-letter IDENTITY entries are load-bearing: they consume letters as
// matches mid-scan, which changes what a later table pass can match ("Sick"
// → "SHick" because the 'c' falls back past the "ck" entry). Do not prune.
var drunkSyllables = []syllable{
	{" ", " "},
	{"are", "arsh"},
	{"and", "andsh"},
	{"how", "howsh"},
	{"what", "wha'"},
	{"is", "ish"},
	{"where", "whersh"},
	{"kill", "murderize"},
	{"ck", "shkin"},
	{"the ", "th' "},
	{"A", "A"},
	{"B", "B"},
	{"C", "C"},
	{"D", "D"},
	{"E", "E"},
	{"F", "F"},
	{"G", "G"},
	{"H", "H"},
	{"I", "I"},
	{"J", "J"},
	{"K", "K"},
	{"L", "L"},
	{"M", "M"},
	{"N", "N"},
	{"O", "O"},
	{"P", "P"},
	{"Q", "Q"},
	{"R", "R"},
	{"S", "SH"},
	{"T", "Th"},
	{"U", "u"},
	{"V", "V"},
	{"W", "W"},
	{"X", "X"},
	{"Y", "Y"},
	{"Z", "Z"},
	{"a", "a"},
	{"b", "b"},
	{"c", "c"},
	{"d", "d"},
	{"e", "e"},
	{"f", "f"},
	{"g", "g"},
	{"h", "h"},
	{"i", "i"},
	{"j", "j"},
	{"k", "k"},
	{"l", "l"},
	{"m", "m"},
	{"n", "n"},
	{"o", "o"},
	{"p", "p"},
	{"q", "q"},
	{"r", "r"},
	{"s", "sh"},
	{"t", "th"},
	{"u", "u"},
	{"v", "v"},
	{"w", "w"},
	{"x", "x"},
	{"y", "y"},
	{"z", "z"},
}

func speakDrunk(message string) string {
	return applySyllableSubstitution(message, drunkSyllables)
}

// DoTell implements C do_tell and records the reply target on the recipient.
// The target comes from get_char_vis (src/handler.c:1303-1324), so a switched
// mobile in the room is a legal target, and a descriptorless mobile shadows a
// same-named player elsewhere (C NOPERSON).
func (w *World) DoTell(ch *Player, argument string) {
	targetName, message := splitDirectedSpeech(argument)
	if targetName == "" || message == "" {
		communicationSend(ch, "Who do you wish to tell what??")
		return
	}
	resolved, ok := w.GetCharVis(ch, targetName)
	if !ok {
		communicationSend(ch, "No-one by that name here.")
		return
	}
	if resolved.Mob != nil {
		mob := resolved.Mob
		if w.MobileDescriptorOwner == nil || w.MobileDescriptorOwner(mob) == nil {
			communicationSend(ch, "No-one by that name here.")
			return
		}
		if ch.GetFlags()&(1<<PrfNotell) != 0 && ch.GetLevel() < lvlImmort {
			communicationSend(ch, "You can't tell other people while you have notell on.")
			return
		}
		if ch.GetFlags()&(1<<PlrNoshout) != 0 {
			communicationSend(ch, "You cannot tell anyone anything!")
			return
		}
		if w.RoomHasFlag(ch.GetRoom(), "soundproof") {
			communicationSend(ch, "The walls seem to absorb your words.")
			return
		}
		// PLR_FLAGGED(mob) is NPC-guarded and the shared dummy PRF_NOTELL is
		// zero; only the target room's soundproof applies.
		if ch.GetLevel() < lvlImmort && w.RoomHasFlag(mob.GetRoom(), "soundproof") {
			Act(nil, false, ch, mob, nil, nil, "$E can't hear you.", "", ToChar|ToSleep)
			return
		}
		w.playerTellMob(ch, mob, message)
		return
	}
	target := resolved.Player
	if target == nil {
		// Unreachable after GetCharVis with nil Mob; return silently without invented output.
		return
	}
	state := w.communicationEligibility(ch, target)
	if state.self {
		communicationSend(ch, "You try to tell yourself something.")
		return
	}
	if state.senderNoTell && ch.GetLevel() < lvlImmort {
		communicationSend(ch, "You can't tell other people while you have notell on.")
		return
	}
	if state.senderNoShout {
		communicationSend(ch, "You cannot tell anyone anything!")
		return
	}
	if state.senderSoundproof {
		communicationSend(ch, "The walls seem to absorb your words.")
		return
	}
	if target.IsLinkless() {
		Act(nil, false, ch, target, nil, nil, "$E's linkless at the moment.", "", ToChar|ToSleep)
		return
	}
	if state.targetWriting {
		Act(nil, false, ch, target, nil, nil, "$E's writing a message right now; try again later.", "", ToChar|ToSleep)
		return
	}
	if (state.targetNoTell || state.targetSoundproof) && ch.GetLevel() < lvlImmort {
		Act(nil, false, ch, target, nil, nil, "$E can't hear you.", "", ToChar|ToSleep)
		return
	}
	w.performTell(ch, target, message)
}

// DoReply implements C do_reply using the game-owned last-teller identity.
func (w *World) DoReply(ch *Player, argument string) {
	lastTeller := ch.GetLastTeller()
	if lastTeller == "" {
		communicationSend(ch, "You have no-one to reply to!")
		return
	}
	// C: skip_spaces, then the raw argument is echoed (do_reply).
	argument = skipSpaces(argument)
	if argument == "" {
		communicationSend(ch, "What is your reply?")
		return
	}
	target, ok := w.GetPlayer(lastTeller)
	if !ok {
		for _, player := range w.GetAllPlayers() {
			if strings.EqualFold(player.Name, lastTeller) {
				target = player
				ok = true
				break
			}
		}
	}
	if !ok || target == nil {
		communicationSend(ch, "They are no longer playing.")
		return
	}
	state := w.communicationEligibility(ch, target)
	if state.targetWriting {
		communicationSend(ch, "They are writing now, try later.")
		return
	}
	if state.senderNoShout {
		communicationSend(ch, "You cannot tell anyone anything!")
		return
	}
	if state.targetNoTell {
		communicationSend(ch, "They can't hear you.")
		return
	}
	if state.senderSoundproof {
		communicationSend(ch, "The walls seem to absorb your words.")
		return
	}
	if target.IsLinkless() {
		Act(nil, false, ch, target, nil, nil, "$E's linkless at the moment.", "", ToChar|ToSleep)
		return
	}
	if state.targetSoundproof {
		Act(nil, false, ch, target, nil, nil, "$E can't hear you.", "", ToChar|ToSleep)
		return
	}
	w.performTell(ch, target, argument)
}

// performTell is C's perform_tell (src/act.comm.c:873-895): the tell color
// sandwich, the optional AFK notice, the speaker's own echo (TO_CHAR, so a
// mobile's is dropped) and the recipient's reply target. The sender is an Actor
// because hunt_victim's do_tell is issued by a mobile.
func (w *World) performTell(ch Actor, target *Player, message string) {
	message = deleteANSIControls(message)
	// C sends CCRED(vict, C_NRM) before the line and CCNRM after
	// (src/act.comm.c:875-879); the speaker's echo uses C_CMP (:887-891). Both
	// gate on the recipient's own COLOR_LEV, which channelColorWrap models.
	w.channelActWrapped("tell", false, ch, target, fmt.Sprintf("$n tells you, '%s'", message), ToVict|ToSleep,
		channelColorWrap(colorNormal, ansiRed, false))
	if target.GetAFK() {
		Act(nil, false, ch, target, nil, nil, "$E is AFK right now, $E may not hear you.", "", ToChar|ToSleep)
	}
	if player, ok := ch.(*Player); ok && player.GetFlags()&(1<<uint(PrfNoRepeat)) != 0 {
		communicationSend(player, "Okay.")
	} else {
		w.channelActWrapped("tell", false, ch, target, fmt.Sprintf("You tell $N, '%s'", message), ToChar|ToSleep,
			channelColorWrap(colorComplete, ansiRed, false))
	}
	// C stores GET_IDNUM(ch) (src/act.comm.c:894). The port keys reply on the
	// name; a mobile's name resolves to no player, which is C's failed idnum
	// lookup ("They are no longer playing.").
	target.SetLastTeller(ch.GetName())
}

// DoSpecComm implements C do_spec_comm for room-local whisper and ask.
func (w *World) DoSpecComm(ch *Player, argument string, ask bool) {
	state := w.communicationEligibility(ch, nil)
	if state.senderNoShout {
		communicationSend(ch, "Sorry, you cannot do that.")
		return
	}
	actionSing, actionPlur := "whisper to", "whispers to"
	actionOthers := "$n whispers something to $N."
	if ask {
		actionSing, actionPlur = "ask", "asks"
		actionOthers = "$n asks $N a question."
	}
	targetName, message := splitDirectedSpeech(argument)
	if targetName == "" || message == "" {
		communicationSend(ch, fmt.Sprintf("Whom do you want to %s.. and what??", actionSing))
		return
	}

	var victim Actor
	if strings.EqualFold(targetName, ch.Name) || strings.EqualFold(targetName, "self") || strings.EqualFold(targetName, "me") {
		victim = ch
	} else if target, ok := w.ResolveCharInRoom(ch, targetName); ok {
		victim = asActor(target.Combatant)
	}
	if victim == nil {
		communicationSend(ch, "No-one by that name here.")
		return
	}
	state = w.communicationEligibility(ch, victim)
	if !state.targetVisible {
		communicationSend(ch, "No-one by that name here.")
		return
	}
	if state.self {
		communicationSend(ch, "You can't get your mouth close enough to your ear...")
		return
	}

	message = deleteANSIControls(message)
	Act(nil, false, ch, victim, nil, nil, fmt.Sprintf("$n %s you, '%s'", actionPlur, message), "", ToVict)
	if ch.GetFlags()&(1<<uint(PrfNoRepeat)) != 0 {
		communicationSend(ch, "Okay.")
	} else {
		// C sprintf's the reply with its own \r\n and act() appends a
		// second one (act.comm.c:1010-1012) — the double break is the blank
		// line C prints before the prompt (PF-063 cluster 5).
		Act(nil, false, ch, victim, nil, nil, fmt.Sprintf("You %s $N, '%s'\r\n", actionSing, message), "", ToChar)
	}
	Act(w, false, ch, victim, nil, nil, actionOthers, "", ToNotVict)
}

// DoSpecCommMobile is do_spec_comm for a mobile body. PLR_NOSHOUT is false
// for NPCs by C's PLR_FLAGGED macro; the mobile's descriptor is still used by
// send_to_char/act when a wizard has switched into it.
func (w *World) DoSpecCommMobile(ch *MobInstance, argument string, ask bool) {
	if ch == nil {
		return
	}
	actionSing, actionPlur := "whisper to", "whispers to"
	actionOthers := "$n whispers something to $N."
	if ask {
		actionSing, actionPlur = "ask", "asks"
		actionOthers = "$n asks $N a question."
	}
	targetName, message := halfChop(argument)
	if targetName == "" || message == "" {
		ch.SendMessage(fmt.Sprintf("Whom do you want to %s.. and what??\r\n", actionSing))
		return
	}
	target, found := w.ResolveCharInRoom(ch, targetName)
	if !found {
		ch.SendMessage("No-one by that name here.\r\n")
		return
	}
	victim := asActor(target.Combatant)
	if target.Combatant == ch {
		ch.SendMessage("You can't get your mouth close enough to your ear...\r\n")
		return
	}
	message = deleteANSIControls(message)
	Act(nil, false, ch, victim, nil, nil,
		fmt.Sprintf("$n %s you, '%s'", actionPlur, message), "", ToVict)
	// NPC player_specials point at C's shared zeroed dummy_mob, so
	// PRF_NOREPEAT is clear and the descriptor receives the normal echo.
	Act(nil, false, ch, victim, nil, nil,
		fmt.Sprintf("You %s %s, '%s'\r\n", actionSing, victim.GetName(), message), "", ToChar)
	Act(w, false, ch, victim, nil, nil, actionOthers, "", ToNotVict)
}
