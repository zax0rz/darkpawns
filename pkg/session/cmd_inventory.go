package session

import (
	"log/slog"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/command"
	"github.com/zax0rz/darkpawns/pkg/game"
)

func cmdQuit(s *Session) error {
	return execQuit(s, false)
}

func cmdReallyQuit(s *Session) error {
	return execQuit(s, true)
}

// cmdQuiStub mirrors C do_quit's subcmd guard (src/act.other.c:114-116): the
// table's "qui" entry (interpreter.c:629) forces mortals to type quit in full
// — the exact refusal is player-facing surface. C's guard is level-gated, so
// immortals typing "qui" fall through to a real quit.
func cmdQuiStub(s *Session) error {
	if getEffectiveLevel(s) < LVL_IMMORT {
		s.Send("You have to type quit--no less, to quit!")
		return nil
	}
	return cmdQuit(s)
}

// cmdShutdowStub mirrors C do_shutdown's subcmd guard (src/act.wizard.c:
// 1079-1080) for the "shutdow" table entry (interpreter.c:698). Reachable only
// at LVL_IMPL-1+ via command_gates.tsv; below that, resolution skips it (law 3)
// and exact typing is gate-rejected, matching C's scan behavior.
func cmdShutdowStub(s *Session) error {
	s.Send("If you want to shut something down, say so!\r\n")
	return nil
}

// execQuit is the session-teardown half of C do_quit (src/act.other.c:72-181).
// The game layer (World.DoQuit) owns the safe-room gate, the refuse messages,
// and the equipment kept-vs-lost fork; this half performs the descriptor-side
// logout sequence only when the game layer approves the logout. reallyQuit
// mirrors C's SCMD_REALLY_QUIT subcmd.
func execQuit(s *Session, reallyQuit bool) error {
	outcome := s.manager.world.DoQuit(s.player, reallyQuit)
	if outcome != game.QuitLogoutKeepEQ && outcome != game.QuitLogoutLoseEQ {
		return nil
	}

	// C do_quit (src/act.other.c:134): act("$n has left the game.", TRUE,
	// ch, 0, 0, TO_ROOM) iff !GET_INVIS_LEV(ch). hide is TRUE, so viewers who
	// cannot see the quitter get nothing and sleepers are skipped. C's
	// close_socket path sends no such line (its only room act is
	// "has lost $s link", src/comm.c:2131), so generic disconnect cleanup
	// must not announce the departure either — there is no suppression flag
	// to set anymore.
	if s.player.GetInvisLevel() == 0 {
		game.Act(s.manager.world, true, s.player, nil, nil, nil,
			"$n has left the game.", "", game.ToRoom)
	}

	// C: InfoBarOff(ch) if the infobar is on.
	if s.infobarMode == InfobarOn {
		s.infobarMode = InfobarOff
	}

	// C: close_socket on every other descriptor sharing this character's
	// IDNUM (anti-dupe). Their saves run before ours so the quitting save —
	// with the equipment fork applied — is the final state.
	s.manager.closeDuplicateSessions(s)

	s.leaveGameToMenu(outcome == game.QuitLogoutKeepEQ)
	return nil
}

// leaveGameToMenu is do_quit's tail (act.other.c:155-181). A legal quit
// rents first: Crash_rentsave destroys what cannot be rented, writes the
// rest with the character, and takes it out of the world. Then
// extract_char queues the character; the next heartbeat's extraction drops
// whatever is still carried and returns this descriptor to the menu
// (Manager.ExtractPendingChars). The connection stays open: only menu
// choice 0 closes it.
func (s *Session) leaveGameToMenu(rent bool) {
	w := s.manager.world
	p := s.player
	if rent {
		w.RentOut(p)
		if w.ObjectSaver != nil {
			// C stores the last-exit code here: a PLR_NODELETE quitter takes
			// Crash_cryosave (RENT_CRYO, src/objsave.c:970-1005), everyone
			// else Crash_rentsave (RENT_RENTED, :912-940); do_quit picks
			// between them (src/act.other.c:164-165). The two object passes
			// are identical under free rent (cost is 0).
			kind := rentRented
			if p.GetFlags()&(1<<uint(game.PlrNODELETE)) != 0 {
				kind = rentCryo
			}
			if err := w.ObjectSaver(p, kind); err != nil {
				slog.Error("rent snapshot failed", "player", p.Name, "error", err)
			}
		}
		p.RentedOut = true
		// The rent save is also the extraction save (handler.c:1162): the
		// record carries the in-memory load room DoQuit just updated.
		s.saveCharacter("quit rent", p.GetLoadRoom())
	}
	w.QueuePlayerExtraction(p)
}

// saveCharacter writes the session's character to the game store, if there
// is one and the character is not a guest. loadRoom is C's save_char
// parameter — the room the record carries for a character without
// PLR_LOADROOM (extraction saves: the in-memory load room; entry saves:
// NOWHERE).
//
// The result distinguishes a successful write, a skipped write (no store,
// no character, guest) and a failure: the DP-1365 save seam reports it back
// to the game layer, whose crash-save sites keep PLR_CRASH set on anything
// but success so the next autosave retries. A skipped save is never a
// successful one.
func (s *Session) saveCharacter(why string, loadRoom int) game.SaveResult {
	m := s.manager
	m.mu.RLock()
	p, switched := s.player, s.activePCSwitch()
	m.mu.RUnlock()
	if switched {
		if owner, ok := m.GetSession(p.GetName()); ok && owner != s {
			m.mu.RLock()
			owned := owner.player == p || (owner.activePCSwitch() && owner.switchedOriginal == p)
			m.mu.RUnlock()
			if owned {
				return owner.savePlayer(p, why, loadRoom)
			}
		}
	}
	return s.savePlayer(p, why, loadRoom)
}

func (s *Session) savePlayer(p *game.Player, why string, loadRoom int) game.SaveResult {
	m := s.manager
	if !m.hasDB || p == nil || p.ID <= 0 {
		return game.SaveSkipped
	}
	rec, err := s.playerRecordForSave(p, loadRoom)
	if err != nil {
		slog.Error("character save: build record", "player", p.Name, "why", why, "error", err)
		return game.SaveFailed
	}
	// C char_to_store runs inside save_char (src/db.c:2366, 2547-2639): the
	// stored array is built first, then the live affect list is stripped and
	// re-add reversed. The record above holds the pre-strip order.
	p.ApplyCharToStoreSideEffects()
	if err := m.db.SavePlayer(rec); err != nil {
		slog.Error("character save", "player", p.Name, "why", why, "error", err)
		return game.SaveFailed
	}
	return game.SaveSucceeded
}

// SaveToStore is saveCharacter exported for the server's World.PlayerSaver
// wiring: the game layer's save seam reaches the session through it.
func (s *Session) SaveToStore(p *game.Player, why string, loadRoom int) game.SaveResult {
	// The caller has checked concrete ownership. Snapshot/save this body rather
	// than rereading a descriptor that may attach to another PC concurrently.
	return s.savePlayer(p, why, loadRoom)
}

func cmdInventoryBody(ctx command.ExecutionContext, _ []string) error {
	if ctx.World != nil && ctx.Body != nil {
		ctx.World.DoInventory(ctx.Body)
		// Structural MUDcast capture: the same carried items as typed
		// entries, for a stream granted the inventory category
		// (mudcast_inventory.go). The player's bytes above are unchanged.
		if p, ok := ctx.Body.(*game.Player); ok {
			commandSessionFromContext(ctx).captureMUDcastStatsInventory(p)
		}
	}
	return nil
}

// cmdEquipment shows the player's equipped items.
// Delegates to the game-layer DoEquipment for C-faithful formatting.
func cmdEquipment(s *Session, args []string) error {
	s.manager.world.DoEquipment(s.player)
	return nil
}

func cmdEquipmentBody(ctx command.ExecutionContext, _ []string) error {
	if ctx.World != nil && ctx.Body != nil {
		ctx.World.DoEquipment(ctx.Body)
		if p, ok := ctx.Body.(*game.Player); ok {
			commandSessionFromContext(ctx).captureMUDcastStatsEquipment(p)
		}
	}
	return nil
}

// cmdWear equips an item from inventory.
func cmdWear(s *Session, args []string) error {
	s.manager.world.DoWear(s.player, strings.Join(args, " "))
	s.markDirty(VarInventory, VarEquipment)
	return nil
}

// cmdRemove unequips an item.
func cmdRemove(s *Session, args []string) error {
	s.manager.world.DoRemove(s.player, strings.Join(args, " "))
	s.markDirty(VarInventory, VarEquipment)
	return nil
}

// cmdWield equips a weapon.
func cmdWield(s *Session, args []string) error {
	s.manager.world.DoWield(s.player, strings.Join(args, " "))
	s.markDirty(VarInventory, VarEquipment)
	return nil
}

// cmdHold holds an item.
func cmdHold(s *Session, args []string) error {
	s.manager.world.DoGrab(s.player, strings.Join(args, " "))
	s.markDirty(VarInventory, VarEquipment)
	return nil
}

// cmdGet picks up an item from the room, container, or corpse.
// Delegates to game-layer doGet which handles:
//
//	get <item>, get all, get all.<item>, get <item> <container>
func cmdGet(s *Session, args []string) error {
	arg := strings.Join(args, " ")
	s.manager.world.DoGet(s.player, arg)
	s.markDirty(VarInventory, VarRoomItems)
	return nil
}

// cmdGive gives an item or gold to another character.
// Delegates to game-layer doGive which handles:
//
//	give <item> <player>, give <N> coins <player>, give <N> <player>
func cmdGive(s *Session, args []string) error {
	arg := strings.Join(args, " ")
	s.manager.world.DoGive(s.player, arg)
	s.markDirty(VarInventory)
	return nil
}

// cmdPut puts an item into a container.
// Delegates to game-layer doPut which handles:
//
//	put <item> <container>, put all <container>, put all.<item> <container>
func cmdPut(s *Session, args []string) error {
	arg := strings.Join(args, " ")
	s.manager.world.DoPut(s.player, arg)
	s.markDirty(VarInventory, VarRoomItems)
	return nil
}

// cmdDrop drops an item from inventory.
func cmdDrop(s *Session, args []string) error {
	s.manager.world.DoDrop(s.player, strings.Join(args, " "))
	s.markDirty(VarInventory, VarRoomItems)
	return nil
}

// cmdJunk destroys carried item(s) or gold for a small experience reward.
// Delegates to game-layer DoJunk which handles:
//
//	junk <item>, junk all.<item>, junk <N> coins
func cmdJunk(s *Session, args []string) error {
	actor, ok := s.combatBody().(game.Actor)
	if !ok || actor == nil {
		return nil
	}
	arg := strings.Join(args, " ")
	s.manager.world.DoJunk(actor, arg)
	s.markDirty(VarInventory, VarRoomItems)
	return nil
}

// cmdDonate donates carried item(s) or gold to the donation room.
// Delegates to game-layer DoDonate which handles:
//
//	donate <item>, donate all.<item>, donate <N> coins
func cmdDonate(s *Session, args []string) error {
	actor, ok := s.combatBody().(game.Actor)
	if !ok || actor == nil {
		return nil
	}
	arg := strings.Join(args, " ")
	s.manager.world.DoDonate(actor, arg)
	s.markDirty(VarInventory, VarRoomItems)
	return nil
}

// cmdFollow sets the player to follow another player.
// Source: act.movement.c do_follow() lines 883–951
