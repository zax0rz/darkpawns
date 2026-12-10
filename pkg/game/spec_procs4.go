package game

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/common"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

const (
	conductorsRoom = 18505
	paintingRoom   = 18101
	portalRoom     = 5799
	elevatorDest   = 5743
	newbieLevel    = 11
	lvlImmort      = LVL_IMMORT
)

// conductorNumber is the C conductor special's RNG seam, kept separate from
// randRange for the same reason as citizenNumber (spec_procs.go): focused
// tests pin the fight-line draw without moving the process-wide stream.
var conductorNumber = dprng.Number

func init() {
	RegisterSpec("conductor", specConductor)
	RegisterSpec("brass_dragon", specBrassDragon)
	RegisterSpec("outofjailguard", specOutOfJailGuard)
	RegisterSpec("jailguard", specJailGuard)
	RegisterSpec("dracula", specDracula)
	RegisterSpec("pet_shops", specPetShops)
	RegisterSpec("enter_circle", specEnterCircle)
	RegisterSpec("elevator", specElevator)
	RegisterSpec("elemental_room", specElementalRoom)
	RegisterSpec("pray_for_items", specPrayForItems)
	RegisterSpec("fearface", specFearface)
	RegisterSpec("start_room", specStartRoom)
	RegisterSpec("newbie_zone_entrance", specNewbieZoneEntrance)
	RegisterSpec("suck_in", specSuckIn)
	RegisterSpec("oro_quarters_room", specOroQuartersRoom)
	RegisterSpec("oro_study_room", specOroStudyRoom)
	RegisterSpec("bank", specBank)
	RegisterActorObjectSpec("bank", specActorBankObject)
	RegisterSpec("horn", specHorn)
	RegisterObjSpec("horn", specHornObject)
	RegisterActorObjectSpec("horn", specActorHornObject)
}

// specConductor ports SPECIAL(conductor) (src/spec_procs.c:1612).
func specConductor(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || me == nil || cmd != "" || me.GetPosition() <= combat.PosSleeping || !me.IsNPC() || me.GetHP() < 0 {
		return false
	}

	if me.GetFightingBody() == nil {
		switch conductorNumber(1, 10) {
		case 1, 2:
			w.performMoveMob(me, 1, false)
			return true
		case 9, 10:
			w.performMoveMob(me, 3, false)
			return true
		}
	}

	if me.GetFightingBody() != nil {
		if me.GetPosition() > combat.PosSleeping && me.GetPosition() < combat.PosFighting {
			w.NPCCommandDirect(me, "stand", "")
		} else {
			msg := ""
			switch conductorNumber(1, 10) {
			case 1:
				msg = "$n shouts, 'I said give me your ticket!'"
			case 2:
				msg = "$n asks, 'Why are you so stupid?'"
			case 3:
				msg = "$n shouts 'Get off my train you trash!'"
			case 4:
				msg = "$n shouts 'Security!  Help me with this piece of garbage!'"
			case 5:
				msg = "$n asks, 'Why wouldn't you just give me your ticket?'"
			}
			if msg != "" {
				Act(w, false, me, nil, nil, nil, msg, "", ToRoom)
			}
		}
		return true
	}

	var victim *Player
	for _, player := range w.GetPlayersInRoom(me.GetRoom()) {
		if player.GetLevel() >= LVL_IMMORT || player.GetFlags()&(1<<PrfNohassle) != 0 || !CanSee(me, player) {
			continue
		}
		victim = player
		if player.GetAlignment()+player.GetRace()-player.GetClass() != me.GetAlignment() {
			me.ResetTalk()
			me.SetAlignment(player.GetAlignment() + player.GetRace() - player.GetClass())
		}
		break
	}
	if victim == nil {
		return false
	}

	chances := 0
	if me.GetTalk(1) != 0 {
		chances++
	}
	if me.GetTalk(2) != 0 {
		chances++
	}
	switch chances {
	case 0:
		w.NPCCommandDirect(me, "wake", victim.GetName())
		Act(w, false, me, victim, nil, nil, "$n asks, 'Pardon me $N, do you have your ticket?'", "", ToRoom)
		me.SetTalk(1, 1)
		return true
	case 1:
		Act(w, false, me, victim, nil, nil, "$n asks, 'I said, do you have your ticket?'", "", ToRoom)
		me.SetTalk(2, 1)
		return true
	default:
		if w.roomHasFlag(me.GetRoom(), "peaceful") {
			Act(w, false, me, victim, nil, nil, "$n says, 'Ok $N, I'll let ya off this time, but don't do it again'.", "", ToRoom)
			Act(w, false, me, victim, nil, nil, "$n walks out the door and vanishes.", "", ToRoom)
			_ = w.MobTransfer(me, conductorsRoom)
		} else {
			Act(w, false, me, nil, nil, nil, "$n says, 'Well then...'.", "", ToRoom)
			Act(w, false, me, nil, nil, nil, "$n screams, 'GET THE HELL OFF MY TRAIN!!!'", "", ToRoom)
			_ = w.mobHit(me, victim)
		}
		me.ResetTalk()
		return true
	}
}

// specBrassDragon ports SPECIAL(brass_dragon) (src/spec_procs.c:1740).
func specBrassDragon(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || ch == nil || cmd == "" || !isMoveCmd(cmd) || ch.GetLevel() >= LVL_IMMORT || w.IsHunting(ch.GetName(), false) {
		return false
	}

	if ch.GetRoomVNum() == 5065 && cmd == "west" {
		Act(w, false, ch, nil, nil, nil, "The brass dragon humiliates $n, and blocks $s way.", "", ToRoom)
		ch.SendMessage("The brass dragon humiliates you, and blocks your way.\n\r")
		return true
	}
	return false
}

func specOutOfJailGuard(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || ch == nil || me == nil || cmd == "" || !isMoveCmd(cmd) {
		return false
	}

	// C: spec_procs.c:1765-1767 — only mortal, non-hunting movers reach the
	// room-specific guard. Players have no hunting state in this port, so the
	// world query is the faithful false result for the player case.
	if ch.GetLevel() >= lvlImmort || w.IsHunting(ch.GetName(), false) {
		return false
	}

	// C: ch->in_room, not the special mob's room. CMD_IS("south") is already
	// canonicalized by command dispatch; the move-command gate above rejects
	// all non-direction commands before this exact comparison.
	if ch.GetRoomVNum() == 8117 && cmd == "south" {
		Act(w, false, ch, nil, nil, nil,
			"The guard grabs $n by the collar and blocks $s way.", "", ToRoom)
		sendToChar(ch, "The guard stops you from entering with one quick jerk of your collar.")
		return true
	}

	return false
}

func specJailGuard(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || ch == nil || me == nil || cmd == "" || !isMoveCmd(cmd) {
		return false
	}

	// C: spec_procs.c:1783-1785 — only mortal, non-hunting movers reach the
	// room-specific guard. Players have no hunting state in this port, so the
	// world query is the faithful false result for the player case.
	if ch.GetLevel() >= lvlImmort || w.IsHunting(ch.GetName(), false) {
		return false
	}

	// C: ch->in_room, not the special mob's room. CMD_IS("north") is already
	// canonicalized by command dispatch; the move-command gate above rejects
	// all non-direction commands before this exact comparison.
	if ch.GetRoomVNum() == 8118 && cmd == "north" {
		Act(w, false, ch, nil, nil, nil,
			"The guard grabs $n with one hand and throws $m back in the room.", "", ToRoom)
		sendToChar(ch, "The guard stops you from leaving with one flabby hand.")
		return true
	}

	return false
}

func specDracula(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || me == nil {
		return false
	}
	if cmd != "look" && cmd != "" {
		return false
	}

	if cmd == "" {
		if me.IsFighting() {
			return specMagicUser(w, ch, me, cmd, arg)
		}
		return false
	}

	if ch == nil || ch.GetFlags()&(1<<uint(PrfNohassle)) != 0 {
		return false
	}
	// C: skip_spaces then isname_with_abbrevs — a trailing space fails
	// is_abbrev, so no trim here (src/spec_procs.c:1811-1812).
	arg = skipSpaces(arg)
	if !isnameWithAbbrevs(arg, charKeywords(me)) {
		return false
	}

	// src/spec_procs.c:1815: buf3 ends in LF CR, not the CRLF sendToChar
	// would add (send_to_char writes verbatim, comm.c:2335-2339).
	ch.SendMessage("You feel mesmerized... your will weakens.\n\r")
	sendToChar(ch, fmt.Sprintf("%s sinks his fangs into your neck!", me.GetName()))
	Act(w, false, ch, nil, nil, nil, fmt.Sprintf("$n looks at %s.\r\n", me.GetName()), "", ToRoom)
	Act(w, false, ch, nil, nil, nil, fmt.Sprintf("%s gazes intently at $n.\r\n", me.GetName()), "", ToRoom)
	Act(w, false, ch, nil, nil, nil, fmt.Sprintf("%s sinks his fangs into $n!\r\n", me.GetName()), "", ToRoom)
	w.DoSay(ch, "Now I know... The blood is the life!")
	if ch.GetFlags()&(1<<uint(PlrVampire)) == 0 && ch.GetFlags()&(1<<uint(PlrWerewolf)) == 0 {
		ch.SetPlrFlag(PlrVampire, true)
		sendToChar(ch, "Your blood boils with a stinging fire...")
	}

	return true
}

func petPrice(pet combat.Combatant) int {
	return pet.GetLevel() * 25
}

func specPetShops(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil {
		return false
	}
	roomIndex, ok := w.RealRoomIndex(ch.GetRoomVNum())
	if !ok {
		return false
	}
	petRoom, ok := w.RoomVNumByIndex(roomIndex + 1)
	if !ok {
		return false
	}

	if cmd == "list" {
		ch.SendMessage("Available pets are:\r\n")
		pets := cRoomPeople(w, petRoom)
		for _, pet := range pets {
			ch.SendMessage(fmt.Sprintf("%8d - %s\r\n", petPrice(pet.(combat.Combatant)), pet.GetName()))
		}
		return true
	}

	if cmd == "buy" {
		petQuery, rest := OneArgument(arg)
		petName, _ := OneArgument(rest)

		ordinal := GetNumber(&petQuery)
		var pet *MobInstance
		matched := 0
		if ordinal > 0 {
			for _, p := range w.COrderedRoomMobs(petRoom) {
				if !isnameWithAbbrevs(petQuery, charKeywords(p)) {
					continue
				}
				matched++
				if matched == ordinal {
					pet = p
					break
				}
			}
		}
		if pet == nil {
			ch.SendMessage("There is no such pet!\r\n")
			return true
		}

		if w.NumFollowers(ch.GetName()) >= ch.GetCha()/2 {
			ch.SendMessage("You can't have any more followers!\r\n")
			return true
		}

		price := petPrice(pet)
		if ch.GetGold() < price {
			ch.SendMessage("You don't have enough gold!\r\n")
			return true
		}
		ch.SetGold(ch.GetGold() - price)

		newPet, err := w.SpawnMob(pet.GetVNum(), ch.GetRoomVNum())
		if err != nil {
			slog.Error("pet shop: failed to spawn selected pet", "player", ch.GetName(), "mob_vnum", pet.GetVNum(), "error", err)
			return true
		}

		zeroExp := 0
		newPet.mu.Lock()
		newPet.Runtime.ExpOverride = &zeroExp
		newPet.Runtime.CarriedWeight = 1000
		newPet.Runtime.CarriedNumber = 100
		newPet.mu.Unlock()
		newPet.SetAffected(affCharm)
		petNameList := charKeywords(pet)
		if petName != "" {
			petProto := newPet.Proto()
			if petProto != nil {
				clone := *petProto
				clone.Keywords = petNameList + " " + petName
				clone.DetailedDesc = fmt.Sprintf("%sA small sign on a chain around the neck says 'My name is %s'\r\n", clone.DetailedDesc, petName)
				newPet.SetProto(&clone)
			}
		}
		AddFollowerMob(w, newPet, ch)

		ch.SendMessage("May you enjoy your pet.\r\n")
		Act(w, false, ch, newPet, nil, nil, "$n buys $N as a pet.", "", ToRoom)

		return true
	}

	return false
}

// specEnterCircle ports SPECIAL(enter_circle) (src/spec_procs.c:1920).
func specEnterCircle(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || ch == nil || (cmd != "enter" && cmd != "look") {
		return false
	}

	if cmd == "enter" {
		// C: skip_spaces then strcmp — a trailing space fails
		// (src/spec_procs.c:1931-1932).
		arg = skipSpaces(arg)
		if arg != "circle" && arg != "platform" {
			// C: "Enter what?\n\r" (LF CR), verbatim through send_to_char
			// (src/spec_procs.c:1933); SendMessage is verbatim, so keep it.
			ch.SendMessage("Enter what?\n\r")
			return true
		}

		if len(w.GetAllCharsInRoom(portalRoom)) >= 2 {
			ch.SendMessage("You can't fit on the portal, it's too crowded.\n\r")
			return true
		}

		ch.SendMessage("You stand in the circle.\n\r")
		Act(w, true, ch, nil, nil, nil, "$n enters the circle which suddenly starts glowing brightly, obscuring your view of $m!", "", ToRoom)
		ch.SetRoom(portalRoom)
		w.doLook(ch, nil, "look", "")
		return true
	}

	// C: skip_spaces then strcmp — a trailing space fails
	// (src/spec_procs.c:1957-1958).
	arg = skipSpaces(arg)
	if arg != "circle" && arg != "platform" {
		w.doLook(ch, nil, "look", arg)
		return true
	}

	ch.SendMessage("Looking into the circle at the platform in the middle of the room, you see\n\r")
	occupants := w.GetAllCharsInRoom(portalRoom)
	if len(occupants) > 0 {
		for i, raw := range occupants {
			body, ok := raw.(interface{ GetName() string })
			if !ok {
				continue
			}
			if i > 0 {
				ch.SendMessage(" and ")
			}
			ch.SendMessage(body.GetName())
		}
	} else {
		ch.SendMessage("no one")
	}
	ch.SendMessage(".\n\r\n\r")
	return true
}

// specElevator ports SPECIAL(elevator) (src/spec_procs.c:1981).
func specElevator(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || ch == nil || (cmd != "say" && cmd != "'") {
		return false
	}

	// C compares the raw argument (with its leading space) against two
	// space-prefixed literals, with no trim at all (src/spec_procs.c:1992-1993):
	// a trailing space fails there and must fail here too.
	phrase := skipSpaces(arg)
	if phrase != "Sumuni Elementi Avia Elevata" && phrase != "sumuni elementi avia elevata" {
		return false
	}

	w.DoSay(ch, phrase)
	ch.SendMessage("The portal begins to rise, lifted by the air elemental summoned by your rune!\n\r\n\r")
	Act(w, false, ch, nil, nil, nil, "The portal begins to rise, lifted by the air elemental summoned by $n!\r\n\r\n", "", ToRoom)

	for i, raw := range w.GetAllCharsInRoom(portalRoom) {
		if i >= 2 {
			break
		}
		body, ok := raw.(combat.Combatant)
		if !ok {
			continue
		}
		if err := w.transferBody(body, elevatorDest, false); err != nil {
			continue
		}
		w.doLook(body, nil, "look", "")
	}
	return true
}

// specElementalRoom ports SPECIAL(elemental_room) (src/spec_procs.c:2021).
// C declares it in assign_rooms but never assigns it, so unit tests
// pin its bytes, not the census.
func specElementalRoom(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || me == nil || cmd != "" {
		return false
	}

	for _, raw := range w.GetAllCharsInRoom(me.GetRoom()) {
		body, ok := raw.(combat.Combatant)
		if !ok {
			continue
		}
		if body.GetLevel() >= LVL_IMMORT {
			sendBodyMessage(w, body, "You ignore the elements that barrage you.\n\r")
			continue
		}

		room := w.GetRoomInWorld(body.GetRoom())
		sector := -1
		if room != nil {
			sector = room.Sector
		}
		msg := ""
		switch sector {
		case 0:
			msg = "Your skin blackens as fire burns you alive...\n\r"
		case 1:
			msg = "Your skin is pummeled by the forces of earth, breaking your bones...\n\r"
		case 2:
			msg = "Your flesh is peeled from your bones as the forcesof air pummel you...\n\r"
		case 3:
			msg = "You struggle for air as your lungs fill with water...\n\r"
		default:
			msg = "The forces of nature slowly rip you apart...\n\r"
		}
		sendBodyMessage(w, body, msg)
		sendBodyMessage(w, body, "\n\rYou are DYING!\n\r")
		health, ok := body.(interface {
			GetHealth() int
			SetHealth(int)
		})
		if !ok {
			continue
		}
		health.SetHealth(health.GetHealth() - 100)
		if health.GetHealth() <= 0 {
			Act(w, true, body, body, nil, nil, "The forces of nature slowly rip $N to shreds.", "", ToNotVict)
			w.RawKillCombatant(body, -1)
			return true
		}
	}
	return false
}

func specPrayForItems(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "pray" {
		return false
	}

	what, _ := oneArgument(arg)

	if what == "immortality" {
		// C grants a hard-coded staff name immortal level here (Serapis and
		// Orodreth 40, Frontline 39; spec_procs.c:2081-2126): a name-based
		// backdoor any new player could claim by creating that character.
		// Deliberate security divergence, approved by Zach (DP-1373): those
		// names are told the door is closed and nothing changes. C's other
		// names in this branch contain spaces, so no character can hold them.
		switch ch.GetName() {
		case "Serapis", "Orodreth", "Frontline":
			sendToChar(ch, "Nice try.")
		}
		// C's immortality branch returns TRUE for every other name, silently.
		return true
	}

	key := "item_for_" + ch.GetName()
	gold := 0
	found := false
	// src/spec_procs.c:2077/2141: C scans `world[key_room = 1 + ch->in_room]`,
	// the world-index-next room — not the altar room itself.
	roomIndex, ok := w.RealRoomIndex(ch.GetRoomVNum())
	if !ok {
		return false
	}
	keyRoomVNum, ok := w.RoomVNumByIndex(roomIndex + 1)
	if !ok {
		return false
	}
	for _, tmpObj := range w.GetItemsInRoom(keyRoomVNum) {
		for _, extra := range tmpObj.GetExtraDescs() {
			if !strings.EqualFold(key, extra.Keywords) {
				continue
			}
			if gold == 0 {
				gold = 1
				// C routes this room line through act(), preserving PERS and CAP
				// for the praying character (src/spec_procs.c:2146-2147).
				Act(w, false, ch, nil, nil, nil,
					"$n kneels and at the altar and chants a prayer to Odin.", "", ToRoom)
				sendToChar(ch, "You notice a faint light in Odin's eye.")
			}

			obj, err := w.SpawnObject(tmpObj.GetVNum(), -1)
			if err != nil {
				slog.Error("pray_for_items failed to read object", "obj_vnum", tmpObj.GetVNum(), "error", err)
				continue
			}
			// C pray_for_items places with obj_to_room (spec_procs.c:2152).
			if err := w.MoveObjectToRoomFront(obj, ch.GetRoomVNum()); err != nil {
				slog.Error("pray_for_items failed to place object", "obj_vnum", tmpObj.GetVNum(), "room", ch.GetRoomVNum(), "error", err)
				w.ExtractObject(obj, ch.GetRoomVNum())
				continue
			}
			// C's paired TO_ROOM/TO_CHAR acts use the viewer's object name and
			// capitalize the rendered sentence (src/spec_procs.c:2153-2154).
			Act(w, false, ch, nil, obj, nil, "$p slowly fades into existence.", "", ToRoom)
			Act(w, false, ch, nil, obj, nil, "$p slowly fades into existence.", "", ToChar)
			gold += obj.GetCost()
			found = true
		}
	}

	if found {
		if remaining := ch.GetGold() - gold; remaining > 0 {
			ch.SetGold(remaining)
		} else {
			ch.SetGold(0)
		}
		return true
	}

	// The C special returns FALSE here, allowing interpreter.c to dispatch
	// the ordinary pray social. In particular, me is nil for room specials.
	return false
}

// specFearface ports SPECIAL(fearface) (src/spec_procs.c:2171-2194): the mob
// makes the first visible player in its room panic and flee. C's `ch` is the
// mob itself; in this lane me carries that body (the typed-command dispatch
// requires cmd == "" anyway).
func specFearface(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	_ = ch
	_ = arg
	// src/spec_procs.c:2175: !AWAKE(ch) || !IS_NPC(ch) || cmd || GET_HIT(ch) < 0.
	if me == nil || me.GetPosition() <= combat.PosSleeping || !me.IsNPC() || cmd != "" || me.GetHP() < 0 {
		return false
	}
	// src/spec_procs.c:2178: only a fighting fearface acts.
	if me.GetFightingBody() == nil {
		return false
	}
	// src/spec_procs.c:2179: a seated fearface stands first instead of
	// scaring; C's do_stand is silent for an NPC.
	if pos := me.GetPosition(); pos > combat.PosSleeping && pos < combat.PosFighting {
		me.SetPosition(combat.PosStanding)
		return false
	}
	// src/spec_procs.c:2182: the first visible non-NPC without nohassle
	// (room people, newest-first). The commit is unconditional: a saved
	// victim still ends the walk, like C.
	for _, body := range cRoomPeople(w, me.GetRoomVNum()) {
		victim, ok := body.(*Player)
		if !ok {
			continue
		}
		if !canSeeForPers(me, victim) {
			continue
		}
		if victim.GetFlags()&(1<<uint(PrfNohassle)) != 0 {
			continue
		}
		// src/spec_procs.c:2189: mag_savingthrow(victim, SAVING_SPELL).
		if spells.CheckSavingThrow(victim, spells.SaveSpell) {
			return false
		}
		Act(w, true, me, victim, nil, nil, "$n stares into the eyes of $N, who panics in fear!", "", ToRoom)
		// src/spec_procs.c:2191: one number(1,5) draw, then that many flees.
		for count := dprng.Number(1, 5); count > 0; count-- {
			w.DoFlee(victim)
		}
		return true
	}
	return false
}

// specStartRoom is the player lane of SPECIAL(start_room), src/spec_procs.c:2204-2258.
func specStartRoom(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	_ = me
	_ = cmd
	_ = arg
	if w == nil || ch == nil {
		return false
	}
	return specStartRoomBody(w, ch.GetRoomVNum())
}

func startRoomBirthMessage(name string) string {
	// The C body intends to retain this introduction before the figure speaks.
	// Its former overlapping sprintf made those bytes compiler-dependent; the
	// reference oracle now appends without aliasing its source and destination.
	msg := "   Suddenly the hairs on the back of your neck stand up as if lightning had\n\r"
	msg += "struck nearby. A keen wailing fills the air, and an ethereal image appears\n"
	msg += "before you.\n\r"
	msg += fmt.Sprintf("   '%s, now is not your time to die,' speaks the figure.\r\n", name)
	msg += "   'Prove your worth and I may well grant you eternal life.'\r\n"
	msg += "   'Trust no one, for all here are but dark pawns above which you must \r\nstruggle to prove yourself.  All here strive to be a king... at any cost.'\r\n"
	msg += "   The figure glows a moment, then disappears, but his voice remains.\r\n"
	msg += "   'Your life begins now...' it says, then fades -- just as the world around\r\nyou does the same.\r\n\r\n"
	// The CR LF the oracle shows before the speech is not part of this buffer:
	// the message arrives on a pulse while the player's prompt is showing, and
	// process_output prefixes that interruption with CR LF (comm.c:1620-1643),
	// which the terminal writer now reproduces for all output (DP-1307).
	return msg
}

func specNewbieZoneEntrance(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "south" {
		return false
	}

	if ch.GetLevel() >= newbieLevel && ch.GetLevel() < lvlImmort {
		sendToChar(ch, "Nah, you're too much of a badass to go in there!")
		return true
	}

	return false
}

func specSuckIn(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "look" {
		return false
	}

	what, _ := oneArgument(arg)
	if what != "painting" {
		return false
	}

	// C calls do_look with the first one_argument token before emitting the
	// transition bytes. Room specials receive no mob receiver, so use ch as
	// the act() actor and let TO_ROOM exclude the actor and substitute $n.
	w.doLook(ch, me, "look", what)
	// C's one send_to_char (src/spec_procs.c:2291). The look before it keeps
	// the painting's two trailing blank lines, as C's do_look does.
	ch.SendLiteral("\r\n\r\nYou suddenly feel very dizzy...\r\n\r\n")
	Act(w, false, ch, nil, nil, nil, "$n suddenly vanishes!", "", ToRoom)
	ch.SetRoom(paintingRoom)
	w.lookAtRoom(ch, true)
	return true
}

func specOroQuartersRoom(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// Room specials receive no mob receiver; C's IS_MOB(ch) gate is already
	// represented by the player-only handler boundary. A non-nil receiver is
	// retained as the equivalent NPC guard for focused direct-call tests.
	if (me != nil && me.IsNPC()) || cmd != "south" {
		return false
	}

	if ch.Name != "Orodreth" {
		Act(w, false, ch, nil, nil, nil,
			"A strong force jolts $n in $s attempt to leave south.", "", ToRoom)
		sendToChar(ch, "A strong force blocks your way and gives you a nasty jolt.")
		ch.SetHP(ch.GetHP() / 2)
		return true
	}

	return false
}

func specOroStudyRoom(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// Room specials receive no mob receiver; C's IS_MOB(ch) gate is already
	// represented by the player-only handler boundary. A non-nil receiver is
	// retained as the equivalent NPC guard for focused direct-call tests.
	if (me != nil && me.IsNPC()) || cmd != "north" {
		return false
	}

	if ch.Name != "Orodreth" {
		Act(w, false, ch, nil, nil, nil,
			"A strong force jolts $n in $s attempt to leave north.", "", ToRoom)
		sendToChar(ch, "A strong force blocks your way and gives you a nasty jolt.")
		ch.SetHP(ch.GetHP() / 2)
		return true
	}

	return false
}

func specBank(w *World, ch *Player, _ *MobInstance, cmd, arg string) bool {
	return runBankSpecial(w, ch, cmd, arg, ch.SendMessage)
}

type bankSpecialActor interface {
	Actor
	GetBankGold() int
	DepositGold(int) int
	WithdrawBankGold(int) int
}

func specActorBankObject(w *World, ctx CharacterSpecialContext, _ *ObjectInstance, cmd, arg string) SpecialResult {
	mob, ok := ctx.Actor.(*MobInstance)
	if !ok {
		return SpecialUnsupported
	}
	if runBankSpecial(w, mob, cmd, arg, ctx.PrivateOutput) {
		return SpecialHandled
	}
	return SpecialDeclined
}

// C's native bank (src/spec_procs.c:2345-2399) operates on the actual
// command actor. Its private output is routed through the actor's descriptor.
func runBankSpecial(w *World, ch bankSpecialActor, cmd, arg string, private func(string)) bool {
	reply := func(text string) {
		if private != nil {
			private(text + "\r\n")
		}
	}
	if cmd == "balance" {
		if balance := ch.GetBankGold(); balance > 0 {
			reply(fmt.Sprintf("Your current balance is %d coins.", balance))
		} else {
			reply("You currently have no money deposited.")
		}
		return true
	}

	if cmd == "deposit" {
		amount := common.AtoiC(arg)
		if amount <= 0 {
			reply("How much do you want to deposit?")
			return true
		}
		// Atomic check-and-move: a separate GetGold check followed by
		// SetGold/SetBankGold read-modify-writes lets two concurrent deposits
		// (heartbeat drain lane vs readPump fast lane) both pass the check and
		// both credit the bank (CWE-367).
		if ch.DepositGold(amount) == 0 {
			reply("You don't have that many coins!")
			return true
		}
		reply(fmt.Sprintf("You deposit %d coins.", amount))
		Act(w, true, ch, nil, nil, nil, "$n makes a bank transaction.", "", ToRoom)
		return true
	}

	if cmd == "withdraw" {
		amount := common.AtoiC(arg)
		if amount <= 0 {
			reply("How much do you want to withdraw?")
			return true
		}
		// Mirror of the deposit arm: one p.mu hold covers the check and both
		// writes, so two concurrent withdrawals cannot both pay out (CWE-367).
		if ch.WithdrawBankGold(amount) == 0 {
			reply("You don't have that many coins deposited!")
			return true
		}
		reply(fmt.Sprintf("You withdraw %d coins.", amount))
		Act(w, true, ch, nil, nil, nil, "$n makes a bank transaction.", "", ToRoom)
		return true
	}

	return false
}

// specHorn is retained in the common registry for compatibility with direct
// SpecFunc callers. The C object dispatch supplies the concrete object, so the
// faithful command path uses specHornObject below.
func specHorn(_ *World, _ *Player, _ *MobInstance, _ string, _ string) bool {
	return false
}

// sendToZoneExceptRoom mirrors comm.c send_to_zone for SPECIAL(horn): awake
// players in the same zone receive the message, except everyone in the
// actor's room (which also excludes the actor).
func (w *World) sendToZoneExceptRoom(roomVNum int, msg string) {
	room := w.GetRoomInWorld(roomVNum)
	if room == nil {
		return
	}
	zone := room.Zone

	deliver := func(body Actor) {
		if body == nil || body.GetPosition() <= combat.PosSleeping || body.GetRoom() == roomVNum {
			return
		}
		if listenerRoom := w.GetRoomInWorld(body.GetRoom()); listenerRoom != nil && listenerRoom.Zone == zone {
			sendLiteral(body, msg)
		}
	}
	// C's recipient is descriptor->character, not the controller's original
	// body (src/comm.c:2377-2386). Check the active body's room and position.
	if w.PlayingDescriptorBodies != nil {
		for _, body := range w.PlayingDescriptorBodies() {
			deliver(body)
		}
		return
	}
	for _, p := range w.playingPlayers() {
		deliver(p)
	}
}

func specHornObject(w *World, ch *Player, obj *ObjectInstance, cmd, arg string) bool {
	if cmd != "use" || ch == nil || obj == nil || ch.Equipment == nil {
		return false
	}
	held, _ := ch.Equipment.GetItemInSlot(SlotHold)
	return runHornSpecial(w, ch, ch.GetRoomVNum(), held, obj, arg, ch.SendMessage)
}

func specActorHornObject(w *World, ctx CharacterSpecialContext, obj *ObjectInstance, cmd, arg string) SpecialResult {
	if cmd != "use" || obj == nil {
		return SpecialDeclined
	}
	mob, ok := ctx.Actor.(*MobInstance)
	if !ok {
		return SpecialUnsupported
	}
	const cWearHold = 17 // src/structs.h:407; mobile slots use C indices
	if runHornSpecial(w, mob, mob.GetRoomVNum(), mob.Equipped(cWearHold), obj, arg, ctx.PrivateOutput) {
		return SpecialHandled
	}
	return SpecialDeclined
}

func runHornSpecial(w *World, ch Actor, room int, held, obj *ObjectInstance, arg string, private func(string)) bool {
	// C: skip_spaces then isname. A trailing space fails isname
	// (src/spec_procs.c:2406-2409).
	if held != obj || !cIsName(skipSpaces(arg), obj.GetKeywords()) {
		return false
	}

	w.sendToZoneExceptRoom(room, "You hear the blaring of a loud horn.\r\n")
	if private != nil {
		private("You inhale deeply then blow hard!\r\n")
		private("A blaring note resounds through the air.\r\n")
	}
	Act(w, true, ch, nil, nil, obj, "$n blows into $P.", "", ToRoom)
	Act(w, false, ch, nil, nil, obj, "$P lets out a blaring note...", "", ToRoom)
	return true
}
