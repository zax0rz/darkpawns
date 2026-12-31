package game

import (
	"log/slog"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// ---------------------------------------------------------------------------
// act_informative.go — ported from act.informative.c
// Player-level commands of an informative nature: look, exa, who, score, etc.
// ---------------------------------------------------------------------------

// dirList is the canonical direction order.
var dirList = []string{"north", "east", "south", "west", "up", "down"}

// DirList exposes the C direction order for session-layer exit feeds.
func DirList() []string { return dirList }

// ---------------------------------------------------------------------------
// doLook — ACMD(do_look) — room, target, direction, or "read"
// ---------------------------------------------------------------------------

func splitArg(arg string) (string, string) {
	arg = strings.TrimSpace(arg)
	parts := strings.SplitN(arg, " ", 2)
	if len(parts) == 0 || parts[0] == "" {
		return "", ""
	}
	if len(parts) == 1 {
		return parts[0], ""
	}
	return parts[0], strings.TrimSpace(parts[1])
}

// actorIsAbsent reports whether ch is no body at all: a nil Actor, or an Actor
// holding a typed nil pointer. A nil *Player or *MobInstance stored in the
// interface is not == nil, so a plain nil test is defeated and the first
// field read on it dereferences nil (canSeeObject's holy light). No caller
// passes one today; a visibility predicate answers, and never takes the
// caller down with it.
func actorIsAbsent(ch Actor) bool {
	switch body := ch.(type) {
	case nil:
		return true
	case *Player:
		return body == nil
	case *MobInstance:
		return body == nil
	}
	return false
}

// ChCanSee is the exported CAN_SEE char check for session-layer feeds
// (agents must see the room exactly as the mortal sees it, R4). No player
// sees nothing.
func ChCanSee(ch *Player, target any) bool {
	if ch == nil {
		return false
	}
	return chCanSee(ch, target)
}

func chCanSee(ch *Player, target any) bool {
	return !ch.IsAffected(affBlind)
}

func chCanSeeObj(ch Actor, obj *ObjectInstance) bool {
	if actorIsAbsent(ch) || obj == nil {
		return false
	}
	// C's CAN_SEE_OBJ grants no level-based bypass; visibility comes from
	// DETECT_INVIS or PRF_HOLYLIGHT (src/utils.h:538-541).
	return canSeeObject(ch, obj)
}

// ChCanSeeInDark is the exported dark-vision check (infravision/immortal).
// No player has no dark vision.
func ChCanSeeInDark(ch *Player) bool {
	if ch == nil {
		return false
	}
	return chCanSeeInDark(ch)
}

func chCanSeeInDark(ch Actor) bool {
	// CAN_SEE_IN_DARK(ch) is exactly AFF_INFRAVISION or PRF_HOLYLIGHT
	// (src/utils.h:451-452). Immortal level alone does not grant dark vision;
	// the first-player God reaches LVL_IMPL through init_char without the
	// advance_level() holy-light assignment (src/db.c:3014-3074).
	holyLight := false
	if viewer, ok := ch.(holyLightSubject); ok {
		holyLight = viewer.GetHolyLight()
	}
	affected := false
	if viewer, ok := ch.(interface{ IsAffected(int) bool }); ok {
		affected = viewer.IsAffected(affInfravision)
	}
	return holyLight || affected
}

func (w *World) isRoomDark(vnum int) bool {
	// Delegate to the full IS_DARK implementation which checks
	// room light counter, ROOM_DARK flag, and nighttime.
	return w.IsRoomDark(vnum)
}

func (w *World) roomIsDeath(room *parser.Room) bool {
	for _, f := range room.Flags {
		if f == "death" {
			return true
		}
	}
	return false
}

// findCharInRoom resolves a character in the room the way C does: do_ride and
// do_yank both look their target up with get_char_room_vis (src/act.other.c:1564,
// :1630 → src/handler.c:1277-1300), so "me"/"self", N.<name> ordinals,
// 0.<name>, CAN_SEE and the combined room order apply. Returns the player and
// mob — exactly one will be non-nil.
func (w *World) findCharInRoom(ch *Player, roomVNum int, name string) (*Player, *MobInstance) {
	t, ok := w.resolveCharInRoomAt(ch, roomVNum, name)
	if !ok {
		return nil, nil
	}
	return t.Player, t.Mob
}

// ---------------------------------------------------------------------------
// Under-ported helpers (from act.informative.c / act.wizard.c / spec_procs2.c)
// ---------------------------------------------------------------------------

// KenderSteal ports kender_steal() and its NPC do_steal(..., subcmd=1)
// follow-up (spec_procs2.c:594-650). It is called after look_at_char has
// rendered, matching the C call order. Player victims return before this
// procedure is entered in C; this boundary therefore accepts only mobs.
func (w *World) KenderSteal(ch *Player, mob *MobInstance) {
	if ch == nil || mob == nil || ch.GetRace() != RaceKender ||
		ch.GetLevel() >= LVL_IMMORT || mob.GetLevel() >= LVL_IMMORT {
		return
	}

	// C walks a linked list while do_steal may unlink the selected object. A
	// pointer snapshot preserves the same next-object traversal without letting
	// slice removal skip the following object.
	items := append([]*ObjectInstance(nil), mob.Inventory...)
	for _, obj := range items {
		if obj == nil || obj.Prototype == nil || !chCanSeeObj(ch, obj) {
			continue
		}
		if !mobCarriesObject(mob, obj) {
			continue
		}
		if dprng.Number(0, 600) >= ch.GetLevel() {
			continue
		}
		// kender_steal computes this roll even though the NPC branch passes
		// through to do_steal, whose own percent roll is authoritative.
		_ = dprng.Number(1, 101) - dexAppSkill(ch.GetDex()).PPocket
		if w.roomHasFlag(ch.GetRoom(), "peaceful") || isShopKeeper(mob) ||
			ch.GetLevel() <= 10 || mob.GetLevel() <= 10 {
			return
		}
		if ch.GetLevel() <= 5 {
			continue
		}
		w.kenderStealItem(ch, mob, obj)
	}
}

func mobCarriesObject(mob *MobInstance, wanted *ObjectInstance) bool {
	for _, item := range mob.Inventory {
		if item == wanted {
			return true
		}
	}
	return false
}

// kenderStealItem is the NPC carrying-object arm of do_steal. The caller has
// already consumed kender_steal's outer selection and pocket rolls.
func (w *World) kenderStealItem(ch *Player, mob *MobInstance, obj *ObjectInstance) {
	percent := dprng.Number(1, 101) - dexAppSkill(ch.GetDex()).PPocket
	if mob.GetLevel() >= LVL_IMMORT || w.roomHasFlag(ch.GetRoom(), "peaceful") || isShopKeeper(mob) {
		percent = 101
	}
	if ch.GetLevel() > LVL_IMMORT && mob.GetLevel() < ch.GetLevel() {
		percent = -1
	}
	percent += obj.GetTotalWeight()
	if mob.GetLevel() > ch.GetLevel() {
		percent += mob.GetLevel() - ch.GetLevel()
	}

	if percent > ch.GetSkill(SkillSteal) {
		Act(w, false, ch, mob, nil, nil, "$N catches you trying to steal something...", "", ToChar)
		Act(w, false, ch, mob, nil, nil, "$n tried to steal something from you!", "", ToVict)
		Act(w, true, ch, mob, nil, nil, "$n tries to steal something from $N.", "", ToNotVict)
		if mob.GetPosition() > combat.PosSleeping && w.combatEngine != nil {
			// C: hit(vict, ch, TYPE_UNDEFINED) when a caught steal leaves an
			// awake NPC victim (act.other.c:528-529) — the mob's first swing
			// draws and runs damage()'s gates before enrolment. Focused spec
			// vehicles without the deferred entry keep the plain enrolment.
			if hitter, ok := w.combatEngine.(interface {
				PerformDeferredInitialAttack(combat.Combatant, combat.Combatant) error
			}); ok {
				if err := hitter.PerformDeferredInitialAttack(mob, ch); err != nil {
					slog.Error("kender steal retaliation failed", "mob", mob.GetName(), "player", ch.GetName(), "error", err)
				}
			} else if err := w.combatEngine.StartCombat(mob, ch); err != nil {
				slog.Error("kender steal retaliation failed", "mob", mob.GetName(), "player", ch.GetName(), "error", err)
			}
		}
		ch.SetWaitState(1)
		return
	}

	if ok, message := canCarryStolenItem(ch, obj); !ok {
		if message != "" {
			ch.SendMessage(message + "\r\n")
		}
		ch.SetWaitState(1)
		return
	}
	if !mob.RemoveFromInventory(obj) {
		ch.SetWaitState(1)
		return
	}
	if err := ch.Inventory.AddItem(obj); err != nil {
		mob.AddToInventory(obj)
		if !mobCarriesObject(mob, obj) {
			slog.Error("kender steal rollback failed", "mob", mob.GetName(), "player", ch.GetName(), "item", obj.GetShortDesc(), "error", err)
		}
		ch.SetWaitState(1)
		return
	}
	obj.Location = LocInventoryPlayer(ch.Name)
	// C's kender_steal hands the object over with obj_to_char(tmp_obj, ch)
	// (spec_procs2.c:631): PLR_CRASH is set (handler.c:569-571).
	ch.MarkCrashNeeded()
	Act(w, true, ch, nil, obj, nil, "Somehow $p makes it's way into your pack.", "", ToChar)
	ImproveSkill(ch, SkillSteal)
	ch.SetWaitState(1)
}

// FindClassBitvector moved to class_tables.go (with ranger/mystic support).
