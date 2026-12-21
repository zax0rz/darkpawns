package session

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

// GMCPDiscordConfig configures the External.Discord GMCP messages Mudlet uses
// for Discord Rich Presence (https://wiki.mudlet.org/w/Standards:Discord_GMCP).
// When both ApplicationID and InviteURL are empty, External.Discord is off.
type GMCPDiscordConfig struct {
	ApplicationID  string
	InviteURL      string
	Game           string
	SmallImage     string // comma-separated lowercase Discord art asset keys
	SmallImageText string
}

var gmcpDiscord struct {
	mu             sync.RWMutex
	applicationID  string
	inviteURL      string
	game           string
	smallImages    []string
	smallImageText string
}

// SetGMCPDiscord configures External.Discord.Info and External.Discord.Status.
// Passing an empty ApplicationID and InviteURL disables External.Discord.
func SetGMCPDiscord(cfg GMCPDiscordConfig) {
	appID := strings.TrimSpace(cfg.ApplicationID)
	inviteURL := strings.TrimSpace(cfg.InviteURL)
	gameName := strings.TrimSpace(cfg.Game)
	if (appID != "" || inviteURL != "") && gameName == "" {
		gameName = "Dark Pawns MUD"
	}
	var images []string
	for part := range strings.SplitSeq(cfg.SmallImage, ",") {
		if key := strings.ToLower(strings.TrimSpace(part)); key != "" {
			images = append(images, key)
		}
	}
	if len(images) == 0 && appID != "" {
		images = []string{"darkpawns"}
	}
	imageText := strings.TrimSpace(cfg.SmallImageText)
	if imageText == "" && len(images) > 0 {
		imageText = gameName
	}

	gmcpDiscord.mu.Lock()
	gmcpDiscord.applicationID = appID
	gmcpDiscord.inviteURL = inviteURL
	gmcpDiscord.game = gameName
	gmcpDiscord.smallImages = images
	gmcpDiscord.smallImageText = imageText
	gmcpDiscord.mu.Unlock()
}

type (
	gmcpDiscordInfo struct {
		ApplicationID string `json:"applicationid,omitempty"`
		InviteURL     string `json:"inviteurl,omitempty"`
	}
	gmcpDiscordStatus struct {
		Game           string   `json:"game"`
		StartTime      int64    `json:"starttime,omitempty"`
		SmallImage     []string `json:"smallimage,omitempty"`
		SmallImageText string   `json:"smallimagetext,omitempty"`
	}
	gmcpCharProgression struct {
		Exp       int    `json:"exp"`
		TNL       int    `json:"tnl"`
		BankGold  int    `json:"bank_gold"`
		Alignment int    `json:"alignment"`
		Position  string `json:"position"`
		Fighting  bool   `json:"fighting"`
	}
	gmcpCharAffects struct {
		Affects []string `json:"affects"`
	}
	gmcpCharCombat struct {
		Fighting     bool   `json:"fighting"`
		Target       string `json:"target,omitempty"`
		Condition    string `json:"condition,omitempty"`
		HealthBucket int    `json:"health_bucket,omitempty"`
	}
	gmcpItemEntry struct {
		Name string `json:"name"`
		VNum int    `json:"vnum"`
	}
	gmcpRoomPlayer struct {
		Name     string `json:"name"`
		Position string `json:"position"`
		Fighting bool   `json:"fighting"`
	}
	gmcpRoomMob struct {
		Name     string `json:"name"`
		Target   string `json:"target"`
		Fighting bool   `json:"fighting"`
	}
	gmcpRoomItem struct {
		Name   string `json:"name"`
		Target string `json:"target"`
	}
	gmcpRoomEntities struct {
		Num     int              `json:"num"`
		Players []gmcpRoomPlayer `json:"players"`
		Mobs    []gmcpRoomMob    `json:"mobs"`
		Items   []gmcpRoomItem   `json:"items"`
	}
	gmcpGroupMember struct {
		Name     string `json:"name"`
		Level    int    `json:"level"`
		Class    string `json:"class"`
		HP       int    `json:"hp"`
		MaxHP    int    `json:"maxhp"`
		MP       int    `json:"mp"`
		MaxMP    int    `json:"maxmp"`
		MV       int    `json:"mv"`
		MaxMV    int    `json:"maxmv"`
		Leader   bool   `json:"leader"`
		SameRoom bool   `json:"same_room"`
	}
	gmcpGroupInfo struct {
		Grouped bool              `json:"grouped"`
		Leader  string            `json:"leader,omitempty"`
		Members []gmcpGroupMember `json:"members"`
	}
	gmcpWorldTime struct {
		Hour     int    `json:"hour"`
		Day      int    `json:"day"`
		Month    int    `json:"month"`
		Year     int    `json:"year"`
		Sunlight string `json:"sunlight"`
		Sky      string `json:"sky,omitempty"`
	}
)

// sendGMCPDiscordInfo sends External.Discord.Info when Discord Rich Presence
// is configured. Like Client.GUI, Mudlet expects this on connect without
// negotiating External.Discord in Core.Supports.
func (s *Session) sendGMCPDiscordInfo() {
	gmcpDiscord.mu.RLock()
	appID := gmcpDiscord.applicationID
	inviteURL := gmcpDiscord.inviteURL
	gmcpDiscord.mu.RUnlock()
	if appID == "" && inviteURL == "" {
		return
	}
	payload, err := json.Marshal(gmcpDiscordInfo{
		ApplicationID: appID,
		InviteURL:     inviteURL,
	})
	if err != nil {
		return
	}
	s.sendGMCPRaw("External.Discord.Info", string(payload))
}

// sendGMCPDiscordStatus sends External.Discord.Status when Discord Rich
// Presence is configured. Details/state are intentionally omitted so players
// running multi-character parties don't have windows fighting over presence.
func (s *Session) sendGMCPDiscordStatus() {
	gmcpDiscord.mu.RLock()
	appID := gmcpDiscord.applicationID
	inviteURL := gmcpDiscord.inviteURL
	gameName := gmcpDiscord.game
	images := append([]string(nil), gmcpDiscord.smallImages...)
	imageText := gmcpDiscord.smallImageText
	gmcpDiscord.mu.RUnlock()
	if appID == "" && inviteURL == "" {
		return
	}
	s.gmcp.mu.Lock()
	if s.gmcp.discordStartTime == 0 {
		s.gmcp.discordStartTime = time.Now().Unix()
	}
	startTime := s.gmcp.discordStartTime
	s.gmcp.mu.Unlock()

	payload, err := json.Marshal(gmcpDiscordStatus{
		Game:           gameName,
		StartTime:      startTime,
		SmallImage:     images,
		SmallImageText: imageText,
	})
	if err != nil {
		return
	}
	s.sendGMCPRaw("External.Discord.Status", string(payload))
}

// gmcpSyncRichLocked sends the extended character, group, and world state
// packages whose values changed since the last send. Caller must hold syncMu.
func (s *Session) gmcpSyncRichLocked() {
	p := s.player
	if p == nil {
		return
	}
	s.gmcpProgressionLocked(p)
	s.gmcpSkillsLocked(p)
	s.gmcpAffectsLocked(p)
	s.gmcpCombatLocked(p)
	s.gmcpItemsLocked(p)
	s.gmcpGroupLocked(p)
	s.gmcpWorldTimeLocked(p)
}

func (s *Session) gmcpProgressionLocked(p *game.Player) {
	if !s.gmcpWants("Char.Progression") {
		return
	}
	tnl := 0
	if p.GetLevel() < game.LVL_IMMORT {
		if needed := game.ExpNeededForLevel(p) - p.GetExp(); needed > 0 {
			tnl = needed
		}
	}
	pos := p.GetPosition()
	posName := "unknown"
	if pos >= 0 && pos < len(game.PositionNames) {
		posName = game.PositionNames[pos]
	}
	s.sendGMCPChanged("Char.Progression", gmcpCharProgression{
		Exp:       p.GetExp(),
		TNL:       tnl,
		BankGold:  p.GetBankGold(),
		Alignment: p.GetAlignment(),
		Position:  posName,
		Fighting:  p.IsFighting(),
	}, &s.gmcp.lastProgression)
}

// gmcpSkillsLocked mirrors the list bare practice prints (do_practice →
// list_skills): the same entries, order and words, including any mana cost
// column. how_good's word is sent and the percent behind it never is (R4).
func (s *Session) gmcpSkillsLocked(p *game.Player) {
	if !s.gmcpWants("Char.Skills") {
		return
	}
	s.sendGMCPChanged("Char.Skills", game.SkillListState(p), &s.gmcp.lastSkills)
}

// gmcpAffectsLocked mirrors the visible spell-affect list do_score prints
// (cmd_info.go): internal bits (sneak, dodge, berserk, robbed, zero-modifier
// kuji-kiri) and hidden durations are never exposed to mortals (R4).
func (s *Session) gmcpAffectsLocked(p *game.Player) {
	if !s.gmcpWants("Char.Affects") {
		return
	}
	const (
		affSneakBit    uint64 = 1 << 18
		affDodgeBit    uint64 = 1 << 17
		affBerserkBit  uint64 = 1 << 20
		affRobbedBit   uint64 = 1 << 38
		affKujiKiriBit uint64 = 1 << 24
	)
	affects := make([]string, 0)
	for _, aff := range p.GetMasterAffects() {
		bv := uint64(aff.Bitvector)
		if bv == affSneakBit || bv == affDodgeBit || bv == affBerserkBit || bv == affRobbedBit {
			continue
		}
		if bv == affKujiKiriBit && aff.Modifier == 0 {
			continue
		}
		if name := spells.GetSpellName(aff.Type); name != "" {
			affects = append(affects, name)
		}
	}
	for _, aff := range p.ActiveAffects {
		bv := scoreActiveAffectCBitvector(aff.Flags)
		if bv == affSneakBit || bv == affDodgeBit || bv == affBerserkBit || bv == affRobbedBit {
			continue
		}
		if bv == affKujiKiriBit && aff.Magnitude == 0 {
			continue
		}
		if name := spells.GetSpellName(aff.SpellID); name != "" {
			affects = append(affects, name)
		}
	}
	s.sendGMCPChanged("Char.Affects", gmcpCharAffects{Affects: affects}, &s.gmcp.lastAffects)
}

// gmcpCombatLocked reports the current combat target using only the eight
// qualitative condition bands from C's diag_char_to_char (R4).
func (s *Session) gmcpCombatLocked(p *game.Player) {
	if !s.gmcpWants("Char.Combat") {
		return
	}
	if s.manager == nil || s.manager.combatEngine == nil {
		s.sendGMCPChanged("Char.Combat", gmcpCharCombat{Fighting: false}, &s.gmcp.lastCombat)
		return
	}
	target, fighting := s.manager.combatEngine.GetCombatTarget(p)
	if !fighting || target == nil {
		s.sendGMCPChanged("Char.Combat", gmcpCharCombat{Fighting: false}, &s.gmcp.lastCombat)
		return
	}
	targetName := target.GetName()
	if actor, ok := target.(game.Actor); ok && !game.ChCanSee(p, actor) {
		targetName = "Someone"
	}
	hp, maxHP := target.GetHP(), target.GetMaxHP()
	s.sendGMCPChanged("Char.Combat", gmcpCharCombat{
		Fighting:     true,
		Target:       targetName,
		Condition:    game.DiagCondition(hp, maxHP),
		HealthBucket: diagBucket(hp, maxHP),
	}, &s.gmcp.lastCombat)
}

func (s *Session) gmcpItemsLocked(p *game.Player) {
	if s.gmcpWants("Char.Items.Inv") && p.Inventory != nil {
		items := p.Inventory.Snapshot()
		inv := make([]gmcpItemEntry, 0, len(items))
		for _, item := range items {
			inv = append(inv, gmcpItemEntry{Name: item.GetShortDesc(), VNum: item.VNum})
		}
		s.sendGMCPChanged("Char.Items.Inv", inv, &s.gmcp.lastInv)
	}
	if s.gmcpWants("Char.Items.Eq") && p.Equipment != nil {
		equipped := p.Equipment.GetEquippedItems()
		eq := make(map[string]gmcpItemEntry, len(equipped))
		for slot, item := range equipped {
			eq[slot.String()] = gmcpItemEntry{Name: item.GetShortDesc(), VNum: item.VNum}
		}
		s.sendGMCPChanged("Char.Items.Eq", eq, &s.gmcp.lastEq)
	}
}

func (s *Session) gmcpGroupLocked(p *game.Player) {
	if !s.gmcpWants("Group.Info") {
		return
	}
	if !p.IsInGroup() || s.manager == nil || s.manager.world == nil {
		s.sendGMCPChanged("Group.Info", gmcpGroupInfo{Grouped: false, Members: []gmcpGroupMember{}}, &s.gmcp.lastGroup)
		return
	}
	world := s.manager.world
	leader := p
	if masterName := p.GetFollowing(); masterName != "" {
		if m, ok := world.GetPlayer(masterName); ok && m != nil {
			leader = m
		}
	}
	myRoom := p.GetRoom()
	toMember := func(member *game.Player, isLeader bool) gmcpGroupMember {
		v := member.VitalsSnapshot()
		return gmcpGroupMember{
			Name:     member.GetName(),
			Level:    member.GetLevel(),
			Class:    gmcpTableName(game.PCClassTypes, member.GetClass()),
			HP:       v.Health,
			MaxHP:    v.MaxHealth,
			MP:       v.Mana,
			MaxMP:    v.MaxMana,
			MV:       v.Move,
			MaxMV:    v.MaxMove,
			Leader:   isLeader,
			SameRoom: member.GetRoom() == myRoom,
		}
	}

	members := []gmcpGroupMember{toMember(leader, true)}
	for _, follower := range world.GetFollowers(leader.GetName()) {
		if follower != nil && follower.IsInGroup() && follower != leader {
			members = append(members, toMember(follower, false))
		}
	}
	s.sendGMCPChanged("Group.Info", gmcpGroupInfo{
		Grouped: true,
		Leader:  leader.GetName(),
		Members: members,
	}, &s.gmcp.lastGroup)
}

func (s *Session) gmcpWorldTimeLocked(p *game.Player) {
	if !s.gmcpWants("World.Time") {
		return
	}
	snap := game.TimeWeatherSnapshot()
	wt := gmcpWorldTime{
		Hour:     snap.Time.Hours,
		Day:      snap.Time.Day,
		Month:    snap.Time.Month,
		Year:     snap.Time.Year,
		Sunlight: gmcpSunlightName(snap.Weather.Sunlight),
	}
	// R4: do_weather hides the sky indoors ("You can't see the sky indoors.").
	if s.manager != nil && s.manager.world != nil && s.manager.world.IsOutside(p.GetRoom()) {
		wt.Sky = gmcpSkyName(snap.Weather.Sky)
	}
	s.sendGMCPChanged("World.Time", wt, &s.gmcp.lastWorldTime)
}

func gmcpSunlightName(sun int) string {
	switch sun {
	case game.SunDark:
		return "dark"
	case game.SunRise:
		return "rise"
	case game.SunLight:
		return "light"
	case game.SunSet:
		return "set"
	default:
		return "unknown"
	}
}

func gmcpSkyName(sky int) string {
	switch sky {
	case game.SkyCloudless:
		return "cloudless"
	case game.SkyCloudy:
		return "cloudy"
	case game.SkyRaining:
		return "raining"
	case game.SkyLightning:
		return "lightning"
	default:
		return "unknown"
	}
}

// gmcpRoomEntitiesForPlayer reports the visible players, mobs, and floor items
// in roomVNum right after Room.Info renders. Only called when look_at_room
// actually rendered the room (never in darkness or blindness), and every
// occupant/item is filtered through ChCanSee / ChCanSeeObj (R4).
func (s *Session) gmcpRoomEntitiesForPlayer(roomVNum int, player *game.Player) {
	if player == nil || !s.gmcpWants("Room.Entities") || s.manager == nil || s.manager.world == nil {
		return
	}
	world := s.manager.world

	// Visible other players in room.
	otherPlayers := world.GetPlayersInRoom(roomVNum)
	players := make([]gmcpRoomPlayer, 0, len(otherPlayers))
	for _, other := range otherPlayers {
		if other == nil || other == player || !game.ChCanSee(player, other) {
			continue
		}
		pos := other.GetPosition()
		posName := "unknown"
		if pos >= 0 && pos < len(game.PositionNames) {
			posName = game.PositionNames[pos]
		}
		players = append(players, gmcpRoomPlayer{
			Name:     other.GetName(),
			Position: posName,
			Fighting: other.IsFighting(),
		})
	}
	sort.Slice(players, func(i, j int) bool { return players[i].Name < players[j].Name })

	// Visible mobs in room (disambiguated target keywords match look/agent_vars).
	rawMobs := world.COrderedRoomMobs(roomVNum)
	visMobs := make([]*game.MobInstance, 0, len(rawMobs))
	for _, mob := range rawMobs {
		if game.ChCanSee(player, mob) {
			visMobs = append(visMobs, mob)
		}
	}
	mobKeywords := make([]string, len(visMobs))
	for i, mob := range visMobs {
		kw := ""
		if mob.Proto() != nil {
			kw = firstMeaningfulKeyword(mob.Proto().Keywords)
		}
		if kw == "" || kw == "unknown" {
			kw = fmt.Sprintf("mob%d", mob.VNum)
		}
		mobKeywords[i] = kw
	}
	mobTargets := disambiguatedTargetStrings(mobKeywords)
	mobs := make([]gmcpRoomMob, len(visMobs))
	for i, mob := range visMobs {
		mobs[i] = gmcpRoomMob{
			Name:     mob.GetShortDesc(),
			Target:   mobTargets[i],
			Fighting: mob.IsFighting(),
		}
	}

	// Visible floor items in room.
	rawItems := world.GetItemsInRoom(roomVNum)
	visItems := make([]*game.ObjectInstance, 0, len(rawItems))
	for _, item := range rawItems {
		if game.ChCanSeeObj(player, item) {
			visItems = append(visItems, item)
		}
	}
	itemKeywords := make([]string, len(visItems))
	for i, item := range visItems {
		kw := ""
		if item.Prototype != nil {
			kw = firstMeaningfulKeyword(item.Prototype.Keywords)
		}
		if kw == "" || kw == "unknown" {
			kw = fmt.Sprintf("obj%d", item.VNum)
		}
		itemKeywords[i] = kw
	}
	itemTargets := disambiguatedTargetStrings(itemKeywords)
	items := make([]gmcpRoomItem, len(visItems))
	for i, item := range visItems {
		items[i] = gmcpRoomItem{
			Name:   item.GetShortDesc(),
			Target: itemTargets[i],
		}
	}

	s.sendGMCP("Room.Entities", gmcpRoomEntities{
		Num:     roomVNum,
		Players: players,
		Mobs:    mobs,
		Items:   items,
	})
}
