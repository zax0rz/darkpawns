package session

import (
	"fmt"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

// Native stat surfaces for a MUDcast stream: the broadcaster's own score,
// prompt and equipment, restated for viewers from the same typed fields the
// game prints. Nothing here reads the player's output buffer. Each surface
// builds its text from character fields and hands it to the capture lane
// (the policy lane: own body, trusted colours, policy AND per-stream opt-in,
// mask, private room). The score is plain text for captureMUDcastEvent, which
// sanitizes, trims and repaints it. The prompt and the equipment are rendered
// by the presentation helpers (mudcast_present.go) and captured through
// captureMUDcastStyled as they were rendered: the prompt carries the game's
// own colour for each vital and the blank line the game put before it, and
// the equipment keeps do_equipment's spacing and glow colours (the inventory,
// mudcast_inventory.go, is captured the same way). Either way the only escapes a
// viewer can receive are the stream palette's, checked at the capture lane.
//
// What is deliberately never streamed, whichever category is on:
//   - another body. A switched immortal's mobile, a borrowed body and a
//     foreign player all fail mudcastStatsOwnBody, so their score,
//     equipment and prompt are never described.
//   - staff state. make_prompt's wizinvis prefix (comm.c:1062-1065) and the
//     editor prompt are not part of the stream prompt; cmdScoreMob has no
//     capture at all.
//   - player-authored free text. The title (a free string shown by who) is
//     left out of the stream's rank line, and the custom prompt layout is
//     never echoed: the stream prompt is built from vitals only.
//   - a name the game wrote into an item at run time. A worn item is named
//     by its prototype's short description, and only while nothing has
//     rewritten the instance's name (mudcastStatsEquipmentName): the mold
//     skill's text, the name an item takes from its wearer, a script's or a
//     builder's string, and every object made without a prototype are
//     "Something.".
//
// Wealth and clan membership are their own category, "score_full", so the
// standard "score" policy never carries them.

const (
	mudcastStatsCatScore     = "score"
	mudcastStatsCatScoreFull = "score_full"
	mudcastStatsCatPrompt    = "prompt"
	mudcastStatsCatEquipment = "equipment"
)

// mudcastStatsOwnBody reports whether the stream may describe player: a
// stream is live, the session is playing, it is not switched, and player is
// the session's own character. It is captureMUDcastRoomView's body gate.
// Callers must not hold Manager.mu.
func (s *Session) mudcastStatsOwnBody(player *game.Player) bool {
	if s == nil || player == nil || !s.mudcast.active.Load() {
		return false
	}
	body := s.mudcastBodySnapshot()
	return body.playing && !body.switched && player == body.owner
}

// captureMUDcastStatsScore streams the score cmdScore just printed for p.
func (s *Session) captureMUDcastStatsScore(p *game.Player) {
	if !s.mudcastStatsOwnBody(p) {
		return
	}
	for _, ev := range mudcastStatsScoreEvents(s, p) {
		s.captureMUDcastEvent(p, ev.category, ev.text)
	}
}

// captureMUDcastStatsEquipment streams p's equipped items in C's WEAR_
// order. Call it after the game has printed the equipment command for p.
func (s *Session) captureMUDcastStatsEquipment(p *game.Player) {
	if !s.mudcastStatsOwnBody(p) {
		return
	}
	s.captureMUDcastStyled(p, mudcastStatsCatEquipment, mudcastStatsEquipmentStyled(p))
}

// captureMUDcastPromptFlush is the prompt pass's share of a flush: call it
// when the player's own prompt pass flushed output that included something
// the stream carried, so the stream never carries more prompts than the game
// printed. It offers the stream prompt or, on a stream that was paired with
// a scope and withheld the prompt, the blank line the game put before it and
// nothing else (captureMUDcastRoundBreak): a combat-only stream keeps the
// separation between rounds that the player's screen has, and learns no
// vital. A legacy room-only pairing is offered nothing, as before
// (mudcastScoped).
//
// framed is whether that pass put process_output's blank line between the
// flushed text and the prompt (src/comm.c:1630-1632): it did unless the
// player plays compact.
func (s *Session) captureMUDcastPromptFlush(p *game.Player, framed bool) {
	if !s.mudcastStreamAllows(mudcastStatsCatPrompt) {
		if s.mudcastScoped() {
			s.captureMUDcastRoundBreak(p, framed)
		}
		return
	}
	s.captureMUDcastStatsPrompt(p, framed)
}

// mudcastScoped reports whether the stream was paired with a sharing
// object: a scope the player asked for, narrowed by the policy in force. The
// zero scope is the legacy room-only pairing, which predates scopes; its
// text is the room view alone, and it is what it was. It is the one place
// the stream's own framing asks how the stream was paired: the blank line
// belongs to streams that chose what to carry, not to a pairing that never
// chose anything.
func (s *Session) mudcastScoped() bool {
	if s == nil {
		return false
	}
	s.mudcast.mu.Lock()
	defer s.mudcast.mu.Unlock()
	return s.mudcast.sharing != (MUDcastSharing{})
}

// captureMUDcastStatsPrompt streams one prompt line built from p's vitals
// and combat condition, framed as the flush that showed it was: the blank
// line first when framed, as on the player's screen, and not for a compact
// player. It is the prompt category alone: with the category not in the
// stream's scope nothing is published, here or anywhere else.
func (s *Session) captureMUDcastStatsPrompt(p *game.Player, framed bool) {
	if !s.mudcastStatsOwnBody(p) {
		return
	}
	s.captureMUDcastStyled(p, mudcastStatsCatPrompt, mudcastStatsPromptStyled(p, framed))
}

// mudcastStatsEvent is one category's line block, handed to
// captureMUDcastEvent as one text.
type mudcastStatsEvent struct {
	category string
	text     string
}

// mudcastStatsScoreEvents renders cmdScore's player branch from the same
// fields and helpers (src/act.informative.c:1184-1412), in the game's order
// and wording, split into the two score categories. "score" is class, level,
// combat statistics, experience and progress; "score_full" carries only the
// extra fields, wealth and clan membership. Blocks interleave in game order,
// so a viewer with both categories on reads the game's line order.
//
// Differences from the player's bytes, each deliberate: no colour (the
// policy lane owns it), the title is left out of the rank line, and every
// line ends in CRLF where the game has one bare LF (its "\n\r" race line)
// or leaves an odd spell column unterminated.
func mudcastStatsScoreEvents(s *Session, p *game.Player) []mudcastStatsEvent {
	var events []mudcastStatsEvent
	std := func(format string, args ...any) {
		events = append(events, mudcastStatsEvent{mudcastStatsCatScore, fmt.Sprintf(format, args...) + "\r\n"})
	}
	full := func(format string, args ...any) {
		events = append(events, mudcastStatsEvent{mudcastStatsCatScoreFull, fmt.Sprintf(format, args...) + "\r\n"})
	}

	// 1. Name + Age
	years, months, days, _ := p.GetAgeParts()
	line := fmt.Sprintf("%s                           Age: %d years", p.Name, years)
	if months == 0 && days == 0 {
		line += " (It's your birthday today.)"
	}
	std("%s", line)

	// 2. HP/Mana/Move
	std("Hit points: %d(%d)  %s points: %d(%d)  Movement points: %d(%d)",
		p.GetHP(), p.GetMaxHP(), scoreManaLabel(p.Class), p.GetMana(), p.GetMaxMana(), p.GetMove(), p.GetMaxMove())

	// 3-4. Alignment and AC
	std("%s", alignmentText(p.Alignment))
	std("%s", acText(p.GetAC()))

	// 5. Experience
	std("Experience:    %d points", p.Exp)

	// 6. Wealth: the full category only
	full("Coins carried: %d gold coins    Coins in bank: %d gold coins", p.Gold, p.BankGold)

	// 7. Kills/PKs/Deaths
	std("Kills: %d  Pks: %d  Deaths: %d", p.Kills, p.PKs, p.Deaths)

	// 8. XP to next level
	if p.Level < game.LVL_IMMORT-1 {
		std("You need %d exp to reach your next level.", game.FindExp(p.Class, p.Level)-p.Exp)
	}

	// 9-10. Play time and veteran status
	pt := p.PlayingTime()
	std("You have been playing for %d days and %d hours.", pt.Day, pt.Hours)
	if pt.Day >= 30 && p.Kills >= 10000 {
		std("You are a veteran of many battles.")
	}

	// 11. Citizenship
	std("You are a citizen of %s.", game.HometownName(p.Hometown))

	// 12. Clan: the full category only
	if p.ClanID != 0 && p.ClanRank != 0 && s != nil && s.manager != nil && s.manager.world != nil {
		if _, clan := s.manager.world.Clans.FindClanByID(p.ClanID); clan != nil &&
			p.ClanRank > 0 && p.ClanRank <= len(clan.RankName) && clan.RankName[p.ClanRank-1] != "" {
			full("You are a %s of %s.", clan.RankName[p.ClanRank-1], clan.Name)
		}
	}

	// 13. Rank, without the player-authored title
	std("This ranks you as %s (level %d).", p.Name, p.Level)

	// 14. Race + Class
	raceName := game.PCRaceTypes[p.Race]
	std("You are %s %s %s.", articleFor(raceName), raceName, game.PCClassTypes[p.Class])

	// 15. Pack weight
	if text := mudcastStatsPackWeightText(p.CarriedWeight(), p.MaxCarryWeight()); text != "" {
		std("%s", text)
	}

	// 16. Chosen
	if p.HasPLRFlag(game.PlrChosen) {
		std("You are a chosen of the gods.(BadMuthaFucker)")
	}

	// 17-18. Position and status conditions
	std("%s", scorePositionText(p))
	if p.Drunk > 10 {
		std("You are intoxicated.")
	}
	if p.Hunger == 0 {
		std("You are hungry.")
	}
	if p.Thirst == 0 {
		std("You are thirsty.")
	}

	// 19. Active affects
	if p.IsAffected(game.AffBlind) {
		std("You have been blinded!")
	}
	if p.Flags&(1<<game.PrfSummonable) != 0 {
		std("You are summonable by other players.")
	}
	if p.IsAffected(game.AffWerewolf) {
		std("You're a lycanthrope!")
	}
	if p.IsAffected(game.AffVampire) {
		std("You're a vampire!")
	}
	if p.IsAffected(game.AffMount) {
		std("You're mounted.")
	}
	if p.IsAffected(game.AffFleshAlter) {
		std("Your hand is a %s!", game.FleshAlterWeapon(p.GetLevel()))
	}

	// Spell affects: the game's two columns, each stream line terminated.
	if names := mudcastStatsSpellAffects(p); len(names) > 0 {
		std("Spells affecting you:")
		var row strings.Builder
		for i, name := range names {
			row.WriteString("     " + name)
			if (i+1)%2 == 0 {
				std("%s", strings.TrimRight(row.String(), " "))
				row.Reset()
			}
		}
		if row.Len() > 0 {
			std("%s", strings.TrimRight(row.String(), " "))
		}
	}
	if names := mudcastStatsEquipmentSpells(p); len(names) > 0 {
		std("Equipment spells affecting you:")
		for _, name := range names {
			std("%s", name)
		}
	}
	return events
}

// mudcastStatsPromptStyled is make_prompt's vitals and combat fields
// (src/comm.c:1083-1147), built from p's typed values with the game's own
// promptVital and promptCombatSegment at full colour: numbers green, yellow
// or red by the game's thresholds, target and tank conditions red, with the
// same coarse buckets and visibility-resolved names the player reads. It is
// the same line whatever the broadcaster's prompt preferences, colour level
// and infobar mode, and it never carries make_prompt's wizinvis prefix, the
// AFK and INACTIVE markers, or any input.
//
// framed is whether the prompt pass put process_output's blank line between
// the flushed text and the prompt (src/comm.c:1630-1632). The stream keeps
// that frame: the leading CRLF is there for a player who does not play
// compact, as on the player's own screen, and absent for one who does. The
// trailing CRLF is the one the game sends when more output interrupts the
// prompt (src/comm.c:1637-1642).
func mudcastStatsPromptStyled(p *game.Player, framed bool) mudcastStyledText {
	if p == nil {
		return mudcastStyledText{}
	}
	var b strings.Builder
	if framed {
		b.WriteString("\r\n")
	}
	b.WriteString(promptVital(p.GetHP(), p.GetMaxHP(), "H", true))
	b.WriteString(promptVital(p.GetMana(), p.GetMaxMana(), "M", true))
	b.WriteString(promptVital(p.GetMove(), p.GetMaxMove(), "V", true))
	if target := p.GetFightingBody(); target != nil {
		name, _ := game.OneArgument(mudcastPromptName(target, p))
		if len(name) > 0 && name[0] >= 'a' && name[0] <= 'z' {
			name = string(name[0]-'a'+'A') + name[1:]
		}
		b.WriteString(promptCombatSegment(name, target, true))
		if tank := target.GetFightingBody(); tank != nil {
			b.WriteString(promptCombatSegment(mudcastPromptName(tank, p), tank, true))
		}
	}
	b.WriteString("> \r\n")
	return mudcastStyledText{b.String()}
}

// mudcastStatsWearWhere is the fixed-width label do_equipment prints before
// each item, by C WEAR_ position (src/constants.c; the same table as the
// game layer's cWearWhere). Trailing spaces are load-bearing there: they put
// every item name in the same column, and the stream keeps them.
var mudcastStatsWearWhere = [...]string{
	"<used as light>      ",
	"<worn on finger>     ",
	"<worn on finger>     ",
	"<worn around neck>   ",
	"<worn around neck>   ",
	"<worn on body>       ",
	"<worn on head>       ",
	"<worn on legs>       ",
	"<worn on feet>       ",
	"<worn on hands>      ",
	"<worn on arms>       ",
	"<worn as shield>     ",
	"<worn about body>    ",
	"<worn about waist>   ",
	"<worn around wrist>  ",
	"<worn around wrist>  ",
	"<wielded>            ",
	"<held>               ",
	"<held>               ",
	"<worn about legs>    ",
	"<worn on face>       ",
	"<hovering near head> ",
}

// mudcastStatsEquipmentText is do_equipment's listing (src/act.informative.c:
// 1470-1495) for the player's own body, line by line as the game writes it:
// C's WEAR_ order, the label, then the item; " Nothing." (the game's leading
// space included) when nothing is worn.
//
// An item the player cannot see is the game's own "Something."
// (src/act.informative.c:1488), one line each, and nothing more: its glow
// would describe it. An item the player can see is named by
// mudcastStatsEquipmentName — the rule the carried-items lane established
// (mudcastInventoryName, mudcast_inventory.go): its prototype's short
// description, and only while nothing has rewritten the instance's name —
// and, when the stream may not name it, is "Something." as well: what the
// player's own screen calls it is not the rule for what a name may say.
//
// A named item keeps the glow show_obj_to_char appends to it — (blue glow),
// (yellow glow), (glowing), each as the player's own affects reveal it, in
// C's order (game.ObjectGlowAnnotations). The other annotations are left
// out: (invisible), (humming) and (covered) state an extra flag or how the
// item is worn, and no lane has been granted them.
func mudcastStatsEquipmentText(p *game.Player) string {
	return mudcastStatsEquipmentListing(p, game.ObjectGlowAnnotations)
}

// mudcastStatsEquipmentListing is that listing with the glow annotations glow
// renders, so the plain and the painted form cannot differ in anything else.
func mudcastStatsEquipmentListing(p *game.Player, glow func(combat.Combatant, *game.ObjectInstance) string) string {
	var b strings.Builder
	b.WriteString("You are using:\r\n")
	found := false
	if p != nil && p.Equipment != nil {
		for slot := range game.SlotMax {
			item, ok := p.Equipment.GetItemInSlot(slot)
			if !ok || item == nil {
				continue
			}
			found = true
			b.WriteString(mudcastStatsWearWhere[slot])
			// A named item is one the player can see: the gate is inside
			// mudcastStatsEquipmentName, so the glow only ever follows a name
			// the player reads.
			if name, named := mudcastStatsEquipmentName(p, item); named {
				// The name, then the glow the player reads after it
				// (show_obj_to_char, src/act.informative.c:124-176).
				b.WriteString(mudcastSanitize(name))
				b.WriteString(glow(p, item))
			} else {
				b.WriteString("Something.")
			}
			b.WriteString("\r\n")
		}
	}
	if !found {
		b.WriteString(" Nothing.\r\n")
	}
	return b.String()
}

// mudcastStatsEquipmentStyled is the equipment listing as the stream prints
// it: the text above in the pane's default colour, as do_equipment sends it,
// with the glow words alone in show_obj_to_char's colours. The label's padding
// and the leading space of " Nothing." are kept.
//
// The text does not go through mudcastStyleLines, which would strip the glow
// colours: every other part of it is a constant of this file or a name with no
// control byte, and the capture lane checks the result against the palette.
func mudcastStatsEquipmentStyled(p *game.Player) mudcastStyledText {
	return mudcastStyledText{mudcastStatsEquipmentListing(p, game.ObjectGlowAnnotationsStyled)}
}

// mudcastStatsEquipmentName is the name the stream may give an item p wears,
// and ok whether it may give one at all.
//
// do_equipment names an item the player can see by the instance's short
// description as it stands, and that field is not world text: the mold skill
// writes the player's own words into it; an item that takes its wearer's
// name, a script's table_to_obj, a builder's string command and the making
// of a severed head write their own; and money, corpses and mail are made
// without a prototype. So the stream does not restate that field. Its one
// name for an item is the one the inventory stream gives a carried item
// (mudcastInventoryName): the prototype's short description, and only
// while nothing has rewritten the instance's.
//
// ok is false for no player, for no item, for an item p cannot see — and then
// the glow must not follow either (game.ObjectGlowAnnotations) — and for
// every item mudcastInventoryName does not name. Nothing else is written in
// the name's place: there is no fallback to the instance's own name,
// whatever it holds.
//
// The name is returned as the world file stores it, not trimmed, so the
// glow follows it at the game's spacing: a stored trailing space is the
// game's double space. It can differ from mudcastInventoryName's trimmed
// name by spaces and tabs only. A stored name with a line break or a
// control byte at either end would not stay on one line, and is not named.
func mudcastStatsEquipmentName(p *game.Player, item *game.ObjectInstance) (name string, ok bool) {
	// The field the player reads is short_description as it stands: mode 1
	// of show_obj_to_char copies it (src/act.informative.c:102-104).
	// A gate must close, not fail: no player and no item are checked first,
	// because game.ChCanSeeObj does not take a nil player.
	if p == nil || item == nil || !game.ChCanSeeObj(p, item) {
		return "", false
	}
	if _, named := mudcastInventoryName(item); !named || mudcastMultiline(item.Prototype.ShortDesc) {
		return "", false
	}
	return item.Prototype.ShortDesc, true
}

// The three helpers below restate cmdScore's derived lines from the same
// fields and the same rules (pack weight, src/act.informative.c:1304-1315;
// the spell list, :1371-1412; the equipment affect pass, :1416-1448). They
// are kept out of cmdScore so that function's player-facing bytes are not
// touched; TestMUDcastStatsScoreMatchesPlayerScore fails if either drifts.

func mudcastStatsPackWeightText(carriedW, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	rat := -1
	if carriedW > 0 {
		rat = min(maxW/carriedW, 4)
	}
	if rat < -1 {
		rat = -1
	}
	switch {
	case rat >= 4:
		return "Your pack is light."
	case rat == 3:
		return "Your pack is fairly light."
	case rat == 2:
		return "Your pack is fairly heavy."
	case rat == 1:
		return "Your pack is heavy."
	case rat == 0:
		return "Your pack is almost too heavy to lift."
	default:
		return "Your pack is empty."
	}
}

func mudcastStatsSpellAffects(p *game.Player) []string {
	const (
		affSneakBit    uint64 = 1 << 18
		affDodgeBit    uint64 = 1 << 17
		affBerserkBit  uint64 = 1 << 20
		affRobbedBit   uint64 = 1 << 38
		affKujiKiriBit uint64 = 1 << 24
	)
	var names []string
	for _, aff := range p.MasterAffects {
		bv := uint64(aff.Bitvector)
		if bv == affSneakBit || bv == affDodgeBit || bv == affBerserkBit || bv == affRobbedBit {
			continue
		}
		if bv == affKujiKiriBit && aff.Modifier == 0 {
			continue
		}
		names = append(names, fmt.Sprintf("%-24.24s", spells.GetSpellName(aff.Type)))
	}
	for _, aff := range p.ActiveAffects {
		bv := scoreActiveAffectCBitvector(aff.Flags)
		if bv == affSneakBit || bv == affDodgeBit || bv == affBerserkBit || bv == affRobbedBit {
			continue
		}
		if bv == affKujiKiriBit && aff.Magnitude == 0 {
			continue
		}
		names = append(names, fmt.Sprintf("%-24.24s", spells.GetSpellName(aff.SpellID)))
	}
	return names
}

func mudcastStatsEquipmentSpells(p *game.Player) []string {
	var names []string
	for bit, name := range scoreEquipmentAffectNames {
		if bit == 8 || bit == 25 || bit == game.AffWerewolf || bit == game.AffMount || bit == 28 || bit == 32 {
			continue
		}
		if !p.IsAffected(bit) || scoreAffectHasNode(p, bit) {
			continue
		}
		names = append(names, name)
	}
	return names
}
