package session

import (
	"fmt"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

// Native stat surfaces for a MUDcast stream: the broadcaster's own score,
// prompt and equipment, restated for viewers from the same typed fields the
// game prints. Nothing here reads the player's output buffer. Each surface
// builds its text from character fields and hands it to captureMUDcastEvent
// (the policy lane: sanitize, trusted colours, policy AND per-stream opt-in,
// mask). The text is plain: it carries no escape sequence, so the only
// colour a viewer can receive is one that lane adds itself.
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
	s.captureMUDcastEvent(p, mudcastStatsCatEquipment, mudcastStatsEquipmentText(p))
}

// captureMUDcastStatsPrompt streams one prompt line built from p's vitals
// and combat condition. Call it when the player's own prompt pass flushes
// output, so the stream never carries more prompts than the game printed.
func (s *Session) captureMUDcastStatsPrompt(p *game.Player) {
	if !s.mudcastStatsOwnBody(p) {
		return
	}
	s.captureMUDcastEvent(p, mudcastStatsCatPrompt, mudcastStatsPromptText(p))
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

// mudcastStatsPromptText is make_prompt's vitals and combat fields as one
// CRLF-terminated line (src/comm.c:1083-1147), built from p's typed values
// with the game's own promptVital and promptCombatSegment, so the target and
// tank conditions are the same coarse buckets and the same visibility-
// resolved names the player reads. It is the same line whatever the
// broadcaster's prompt preferences and infobar mode, and it never carries
// make_prompt's wizinvis prefix, the AFK and INACTIVE markers, or any input.
func mudcastStatsPromptText(p *game.Player) string {
	if p == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(promptVital(p.GetHP(), p.GetMaxHP(), "H", false))
	b.WriteString(promptVital(p.GetMana(), p.GetMaxMana(), "M", false))
	b.WriteString(promptVital(p.GetMove(), p.GetMaxMove(), "V", false))
	if target := p.GetFightingBody(); target != nil {
		name, _ := game.OneArgument(game.PersName(target, p))
		if len(name) > 0 && name[0] >= 'a' && name[0] <= 'z' {
			name = string(name[0]-'a'+'A') + name[1:]
		}
		b.WriteString(promptCombatSegment(name, target, false))
		if tank := target.GetFightingBody(); tank != nil {
			b.WriteString(promptCombatSegment(game.PersName(tank, p), tank, false))
		}
	}
	return strings.TrimRight(b.String(), " ") + " >\r\n"
}

// mudcastStatsWearWhere is the fixed-width label do_equipment prints before
// each item, by C WEAR_ position (src/constants.c; the same table as the
// game layer's cWearWhere). Trailing spaces are load-bearing there; the
// stream keeps the alignment and trims the line's end instead.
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

// mudcastStatsEquipmentText renders do_equipment (src/act.informative.c:
// 1470-1495) for the player's own body: C's WEAR_ order, the item the player
// can see by its short description, "Something." otherwise. The equipment
// flag annotations ((glowing), (covered), ...) are left out: the stream
// names what is worn, not how the game decorates it.
func mudcastStatsEquipmentText(p *game.Player) string {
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
			if game.ChCanSeeObj(p, item) {
				b.WriteString(strings.TrimRight(item.GetShortDesc(), " "))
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
