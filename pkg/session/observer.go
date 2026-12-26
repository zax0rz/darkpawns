package session

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/observer"
	"github.com/zax0rz/darkpawns/pkg/observer/wire"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

// Only an admitted, unswitched mortal may have a feed. Hold immutable prompt
// copies by message identity so a delayed terminal never reads a later body.
type observation struct {
	src      *observer.Source
	player   *game.Player
	shown    atomic.Int64
	allowed  map[string]bool
	mu       sync.Mutex
	pending  map[*byte]*wire.Sheet
	practice atomic.Pointer[practiceCopy]
}

func (m *Manager) SetObserver(h *observer.Hub) {
	m.observer = h
	m.world.ObserverText = func(p *game.Player, text string) {
		if o, ok := m.observers.Load(p); ok {
			o.(*observation).allow(text)
		}
	}
}

func fingerprint(text string) string {
	return observer.Digest(strings.TrimSpace(NormalizeCRLF(wire.Plain(wire.Decode(text)))))
}

func (s *Session) allowObservation(text string) {
	if o := s.watch.Load(); o != nil {
		o.allow(text)
	}
}

func (o *observation) allow(text string) {
	if o.src.Active() && len(text) <= 16384 {
		key := fingerprint(text)
		o.mu.Lock()
		if o.allowed == nil || len(o.allowed) >= 256 {
			o.allowed = map[string]bool{}
		}
		o.allowed[key] = true
		o.mu.Unlock()
	}
}

func (o *observation) trusted(text string) bool {
	if len(text) > 16384 {
		return false
	}
	key := fingerprint(text)
	o.mu.Lock()
	defer o.mu.Unlock()
	ok := o.allowed[key]
	delete(o.allowed, key)
	return ok
}

func (s *Session) moveSheet(oldMsg, newMsg []byte) {
	if o := s.watch.Load(); o != nil && len(oldMsg) > 0 && len(newMsg) > 0 {
		o.mu.Lock()
		defer o.mu.Unlock()
		if st := o.pending[&oldMsg[0]]; st != nil {
			delete(o.pending, &oldMsg[0])
			o.pending[&newMsg[0]] = st
		}
	}
}

func (s *Session) beginObservation(kind string) {
	if s.manager == nil || s.manager.observer == nil {
		return
	}
	p := s.player
	if p == nil || s.isSwitched || p.GetLevel() >= game.LVL_IMMORT {
		return
	}
	if src := s.manager.observer.Start(p.GetName(), p.GetID(), kind); src != nil {
		s.endObservation("disconnected")
		o := &observation{src: src, player: p, pending: map[*byte]*wire.Sheet{}}
		s.manager.observers.Store(p, o)
		s.watch.Store(o)
	}
}

func (s *Session) endObservation(kind string) {
	if s != nil {
		if o := s.watch.Swap(nil); o != nil {
			s.manager.observers.CompareAndDelete(o.player, o)
			o.src.End(kind)
		}
		if src := s.detachedWatch.Swap(nil); src != nil {
			src.End(kind)
		}
	}
}

// A linkless character may later rent or reconnect. Retain only the handle
// for that final lifecycle marker. Never observe the descriptorless body.
func (s *Session) detachObservation() {
	if o := s.watch.Swap(nil); o != nil {
		s.manager.observers.CompareAndDelete(o.player, o)
		o.src.Send(wire.Event{Kind: "link-dead", Source: "server"})
		s.detachedWatch.Store(o.src)
	}
}

func (s *Session) observeAction(kind, source, line string) {
	if o := s.watch.Load(); o != nil && o.src.Active() {
		if cmd := wire.Action(line); cmd != "" {
			o.src.Send(wire.Event{Kind: kind, Source: source, Text: cmd})
		}
	}
}

func observedVitals(p *game.Player) *wire.Vitals {
	v := p.VitalsSnapshot()
	return &wire.Vitals{HP: v.Health, MaxHP: v.MaxHealth, Mana: v.Mana, MaxMana: v.MaxMana, Move: v.Move, MaxMove: v.MaxMove}
}

func (s *Session) observeVitals(kind string) {
	if o := s.watch.Load(); o != nil && o.src.Active() {
		o.src.Send(wire.Event{Kind: kind, Source: "server", Vitals: observedVitals(o.player)})
	}
}

func (m *Manager) observeRound() {
	if m.observer == nil {
		return
	}
	m.observers.Range(func(_, entry any) bool {
		o := entry.(*observation)
		if o.src.Active() && o.player.IsFighting() {
			o.src.Send(wire.Event{Kind: "round", Source: "server", Vitals: observedVitals(o.player)})
		}
		return true
	})
}

func (s *Session) rememberSheet(msg []byte, text string) {
	o := s.watch.Load()
	if o == nil || !o.src.Active() || strings.TrimSpace(text) == "]" || len(msg) == 0 {
		return
	}
	p := o.player
	if s.player != p || s.isSwitched || p.GetLevel() >= game.LVL_IMMORT || !s.manager.observer.Enabled(p.GetName(), p.GetID()) {
		s.endObservation("revoked")
		return
	}
	st := s.observerSheet(o)
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.pending) >= 256 {
		clear(o.pending)
	}
	o.pending[&msg[0]] = st
}

// ObserveTerminal runs after TrackPrompt in terminal FIFO order. Never send
// entry, editor, GMCP, channel or unclassified bytes to the observer queue.
func (s *Session) ObserveTerminal(msg []byte, f TerminalFrame) {
	o := s.watch.Load()
	if o == nil || !o.src.Active() || len(msg) == 0 {
		return
	}
	e := wire.Event{Source: "terminal"}
	switch f.Kind {
	case FramePrompt:
		o.mu.Lock()
		e.State = o.pending[&msg[0]]
		delete(o.pending, &msg[0])
		o.mu.Unlock()
		if e.State == nil {
			return
		}
		e.Kind = "prompt"
		e.Text = wire.Decode(f.Text)
	case FrameText:
		if o.trusted(f.Text) || wire.Output(f.Text) {
			e.Kind = "output"
			e.Text = wire.Decode(f.Text)
		} else {
			e.Kind = "omitted"
		}
	default:
		return
	}
	o.src.Send(e)
}

type practiceCopy struct {
	class, level, count int
	flags               uint64
	skills              []int
	text                string
}

var practiceKeys = sync.OnceValue(func() []string {
	var keys []string
	for n := 1; n < spells.SkillCatalogSize(); n++ {
		if k := game.SkillStorageName(n); k != "" {
			keys = append(keys, k)
		}
	}
	return keys
})

// RenderSkillList sorts the catalog and resolves spell costs. Reuse its
// player-visible result only for an exact match of every input. A cache miss
// renders the captured values, never a second read of a changing player.
func (o *observation) practiceText() string {
	p := o.player
	keys := practiceKeys()
	cur := practiceCopy{class: p.GetClass(), level: p.GetLevel(), count: p.GetPractices(), flags: p.GetFlags(), skills: make([]int, len(keys))}
	for i, k := range keys {
		cur.skills[i] = p.GetSkill(k)
	}
	if prev := o.practice.Load(); prev != nil && prev.class == cur.class && prev.level == cur.level && prev.count == cur.count && prev.flags == cur.flags && slices.Equal(prev.skills, cur.skills) {
		return prev.text
	}
	copyPlayer := &game.Player{Level: cur.level, Class: cur.class, Practices: cur.count, Flags: cur.flags}
	for i, v := range cur.skills {
		if v != 0 {
			copyPlayer.SetSkill(keys[i], v)
		}
	}
	cur.text = wire.Plain(game.RenderSkillList(copyPlayer))
	o.practice.Store(&cur)
	return cur.text
}

func (s *Session) observerSheet(o *observation) *wire.Sheet {
	p := o.player
	st := &wire.Sheet{
		Vitals: observedVitals(p), Level: p.GetLevel(), XP: p.GetExp(), Gold: p.GetGold(),
		Race: gmcpTableName(game.PCRaceTypes, p.GetRace()), Class: gmcpTableName(game.PCClassTypes, p.GetClass()),
		Position: positionText(p.GetPosition()), Practice: o.practiceText(),
		Inventory: []string{}, Equipment: []string{}, Effects: []string{},
	}
	if a, ok := p.GetFightingBody().(game.Actor); ok {
		st.Target = game.PersName(a, p)
	}
	// Same qualitative values as cmdAbils. Numeric internal scores are private.
	for i, v := range []int{p.GetStr(), p.GetDex(), p.GetInt(), p.GetWis(), p.GetCon(), p.GetCha()} {
		if i < 5 {
			v = cDisplayAbility(v)
		}
		st.Abilities = append(st.Abilities, []string{"Strength", "Dexterity", "Intelligence", "Wisdom", "Constitution", "Charisma"}[i]+" · "+getAbilName(v))
	}
	p.RLock()
	st.Wimpy = p.WimpLevel
	// cmdScore's spell-node visibility, including the separate engine bit layout.
	add := func(id int, bits uint64, zero bool) {
		switch bits {
		case 1 << 18, 1 << 17, 1 << 20, 1 << 38:
			return
		case 1 << 24:
			if zero {
				return
			}
		}
		st.Effects = append(st.Effects, spells.GetSpellName(id))
	}
	for _, a := range p.MasterAffects {
		if a != nil {
			add(a.Type, uint64(a.Bitvector), a.Modifier == 0)
		}
	}
	for _, a := range p.ActiveAffects {
		if a != nil {
			add(a.SpellID, scoreActiveAffectCBitvector(a.Flags), a.Magnitude == 0)
		}
	}
	p.RUnlock()
	// Mirror score's second pass for visible effects without spell nodes.
	for bit, name := range scoreEquipmentAffectNames {
		switch bit {
		case 8, 25, 32:
			continue
		}
		if !p.IsAffected(bit) {
			continue
		}
		p.RLock()
		hasNode := scoreAffectHasNode(p, bit)
		p.RUnlock()
		if !hasNode || bit == game.AffWerewolf || bit == game.AffVampire || bit == game.AffMount || bit == game.AffBlind {
			st.Effects = append(st.Effects, name)
		}
	}
	for _, obj := range p.GetInventory() {
		if obj != nil && game.ChCanSeeObj(p, obj) {
			st.Inventory = append(st.Inventory, wire.Decode(obj.GetShortDesc()))
		}
	}
	if p.Equipment != nil {
		for slot, obj := range p.Equipment.Snapshot() {
			if obj == nil {
				continue
			}
			desc := "Something."
			if game.ChCanSeeObj(p, obj) {
				desc = wire.Decode(obj.GetShortDesc())
			}
			st.Equipment = append(st.Equipment, fmt.Sprintf("%s · %s", slot, desc))
		}
		sort.Strings(st.Equipment)
	}
	world := s.manager.world
	n := p.GetRoomVNum()
	if int64(n) == o.shown.Load() && n > 0 && !p.IsAffected(game.AffBlind) && (!world.IsRoomDark(n) || game.ChCanSeeInDark(p)) {
		if room := world.GetRoomInWorld(n); room != nil {
			st.Room = wire.Decode(room.Name)
			st.Exits = []string{}
			for dir := range gmcpVisibleExits(room, false) {
				st.Exits = append(st.Exits, dir)
			}
			sort.Strings(st.Exits)
		}
	}
	if game.GroupedActor(p) {
		lead := p
		// Match printGroup's body identity lookup. A same-named mobile
		// is not a player's group, even when both are in the same room.
		if leader := world.FollowingActor(p); leader != nil {
			lead, _ = leader.(*game.Player)
		}
		if lead != nil && lead.GetID() > 0 && game.GroupedActor(lead) {
			st.Party = s.manager.observer.Group(lead.GetID())
		}
	}
	return st
}
