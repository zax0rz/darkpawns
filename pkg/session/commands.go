package session

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/command"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/metrics"
	"github.com/zax0rz/darkpawns/pkg/scripting"
)

// commandNumber is a test seam for verifying command_interpreter draw parity.
// Production always uses the process-wide deterministic stream.
var commandNumber = dprng.Number

// positionFailMessage returns an appropriate rejection message when
// the player's position is too low for a command.
func positionFailMessage(pos int) string {
	switch pos {
	case combat.PosDead:
		return "Lie still; you are DEAD!!! :-(\r\n"
	case combat.PosMortally, combat.PosIncap:
		return "You are in a pretty bad shape, unable to do anything!\r\n"
	case combat.PosStunned:
		return "All you can do right now is think about the stars!\r\n"
	case combat.PosSleeping:
		return "In your dreams, or what?\r\n"
	case combat.PosResting:
		return "Nah... You feel too relaxed to do that..\r\n"
	case combat.PosSitting:
		return "Maybe you should get on your feet first?\r\n"
	case combat.PosFighting:
		return "No way!  You're fighting for your life!\r\n"
	default:
		return "You are in no position to do that!\r\n"
	}
}

// cmdRegistry is the global command registry, initialized on first use.
var cmdRegistry = command.NewRegistry()

// commandSession wraps a *Session to satisfy common.CommandSession.
// It adapts GetPlayer() *game.Player to GetPlayer() interface{}.
type commandSession struct {
	*Session
}

func (cs *commandSession) GetPlayer() interface{} {
	return cs.Session.GetPlayer()
}

// init registers all built-in commands at package initialization.
func init() {
	// Movement
	registerCommand("north", wrapMove("north"), "Move north.")
	registerCommand("east", wrapMove("east"), "Move east.")
	registerCommand("south", wrapMove("south"), "Move south.")
	registerCommand("west", wrapMove("west"), "Move west.")
	registerCommand("up", wrapMove("up"), "Move up.")
	registerCommand("down", wrapMove("down"), "Move down.")
	// do_move for a mobile body: perform_move(ch, dir, 0) — the interpreter's
	// special() pass already ran (src/interpreter.c:947, act.movement.c:365).
	for _, dir := range []struct {
		name string
		idx  int
	}{{"north", 0}, {"east", 1}, {"south", 2}, {"west", 3}, {"up", 4}, {"down", 5}} {
		registerActorCommand(dir.name, func(idx int) characterActorHandler {
			return func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
				return game.CharacterMove(ctx, idx)
			}
		}(dir.idx))
	}
	registerCommand("enter", wrapArgs(cmdEnter), "Enter a nearby doorway or indoor area.")
	registerActorCommand("enter", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterEnter(ctx)
	})
	registerCommand("leave", wrapNoArgs(cmdLeave), "Leave for the outdoors.")
	registerActorCommand("leave", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterLeave(ctx)
	})

	// Look
	registerCommand("look", wrapBodyArgs(cmdLookBody), "Look around the room.")
	registerActorCommand("look", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		mob, ok := ctx.Actor.(*game.MobInstance)
		if !ok || ctx.World == nil {
			return game.CharacterCommandUnsupported
		}
		return ctx.World.NPCLookCommand(mob, ctx.RawArgs)
	})
	registerCommand("read", wrapBodyArgs(cmdReadBody), "Read a nearby object or room feature.")

	// Communication
	registerCommand("say", wrapArgs(cmdSay), "Say something to the room.")
	registerActorCommand("say", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCSayCommand(mob, arg) }))
	registerCommand("'", wrapArgs(cmdSay), "Say something to the room.")
	registerActorCommand("'", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCSayCommand(mob, arg) }))
	registerCommand("rsay", wrapBodyArgs(cmdRaceSayBody), "Say something in your racial tongue.")
	registerCommand("tell", wrapArgs(cmdTell), "Send a private message to a player.")
	registerActorCommand("tell", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCTellCommand(mob, arg) }))
	registerCommand("emote", wrapArgs(cmdEmote), "Perform a roleplay action.")
	registerActorCommand("emote", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCEmoteCommand(mob, arg) }))
	registerCommand(":", wrapArgs(cmdEmote), "Perform a roleplay action.")
	registerActorCommand(":", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCEmoteCommand(mob, arg) }))
	registerCommand("shout", wrapArgs(cmdShout), "Shout to everyone in your zone.")
	registerActorCommand("shout", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCShoutCommand(mob, arg) }))
	registerCommand("holler", wrapBodyArgs(cmdHollerBody), "Holler to everyone in the world.")
	registerCommand("gtell", wrapBodyArgs(cmdGtellBody), "Send a message to your group.", "gsay")
	registerCommand("think", wrapBodyArgs(cmdThinkBody), "Think a thought, optionally aloud.")
	registerCommand("insult", wrapBodyArgs(cmdInsultBody), "Insult a target in the room.")
	registerCommand("dream", wrapArgs(cmdDream), "Dream — only does anything while asleep.")
	registerActorCommand("dream", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterDream(ctx)
	})

	// Combat
	registerCommand("hit", wrapArgs(cmdHit), "Attack a target.")
	// C's command_interpreter runs the same do_hit body for NPCs under "hit"
	// and its "murder" alias, and do_kill delegates to do_hit for every NPC
	// (src/act.offensive.c:134-137), so force/order reach the actor lane for
	// all three names (R2e; taught by the teleport_victim NPC-refusal probe,
	// whose forced stalker swing was dropped as unsupported).
	hitActor := func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterHit(ctx)
	}
	registerActorCommand("hit", hitActor)
	registerCommand("murder", wrapArgs(cmdHit), "Attack a target (C alias of hit).")
	registerActorCommand("murder", hitActor)
	registerCommand("parry", wrapArgs(cmdParry), "Enter a defensive parry position.")
	registerActorCommand("parry", combatSkillActorHandler)
	registerCommand("kill", wrapArgs(cmdKill), "Kill a target (immortal instakill).")
	registerActorCommand("kill", hitActor)
	registerCommand("flee", wrapNoArgs(cmdFlee), "Attempt to flee from combat.")
	registerActorCommand("flee", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterFlee(ctx)
	})
	registerCommand("escape", wrapNoArgs(cmdRetreat), "Attempt to escape from combat.")
	registerActorCommand("escape", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterRetreat(ctx)
	})
	// C maps both "escape" and "retreat" to do_retreat (src/interpreter.c:434, 652).
	registerCommand("retreat", wrapNoArgs(cmdRetreat), "Attempt to retreat from combat.")
	registerActorCommand("retreat", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterRetreat(ctx)
	})

	// Position / Movement
	registerCommand("stand", wrapNoArgs(cmdStand), "Stand up.")
	registerActorCommand("stand", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterStand(ctx)
	})
	registerCommand("sit", wrapNoArgs(cmdSit), "Sit down.")
	registerActorCommand("sit", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterSit(ctx)
	})
	registerCommand("rest", wrapNoArgs(cmdRest), "Rest.")
	registerActorCommand("rest", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterRest(ctx)
	})
	registerCommand("sleep", wrapNoArgs(cmdSleep), "Go to sleep.")
	registerActorCommand("sleep", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterSleep(ctx)
	})
	registerCommand("wake", wrapArgs(cmdWake), "Wake up or wake someone else.")
	registerActorCommand("wake", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterWake(ctx)
	})

	// Items
	registerCommand("inventory", wrapBodyArgs(cmdInventoryBody), "Show your inventory.")
	registerCommand("equipment", wrapBodyArgs(cmdEquipmentBody), "Show your equipped items.")
	registerCommand("wear", wrapArgs(cmdWear), "Wear an item from your inventory.")
	registerActorCommand("wear", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterWear(ctx)
	})
	registerCommand("remove", wrapArgs(cmdRemove), "Remove an equipped item.")
	registerActorCommand("remove", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterRemove(ctx)
	})
	registerCommand("wield", wrapArgs(cmdWield), "Wield a weapon.")
	registerActorCommand("wield", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterWield(ctx)
	})
	registerCommand("hold", wrapArgs(cmdHold), "Hold an item.")
	registerActorCommand("hold", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterGrab(ctx)
	})
	// C gives grab and hold distinct level gates despite sharing do_grab.
	registerCommand("grab", wrapArgs(cmdHold), "Hold an item.")
	registerActorCommand("grab", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterGrab(ctx)
	})
	registerCommand("get", wrapArgs(cmdGet), "Pick up an item from the room, container, or corpse.", "take")
	registerActorCommand("get", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterGet(ctx)
	})
	registerCommand("give", wrapArgs(cmdGive), "Give an item or gold to another character.")
	registerActorCommand("give", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCGiveCommand(mob, arg) }))
	registerCommand("put", wrapArgs(cmdPut), "Put an item into a container.")
	registerActorCommand("put", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterPut(ctx)
	})
	registerCommand("drop", wrapArgs(cmdDrop), "Drop an item from your inventory.")
	registerActorCommand("drop", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterDrop(ctx)
	})
	registerCommand("junk", wrapArgs(cmdJunk), "Destroy an item for a small experience reward.")
	registerCommand("donate", wrapArgs(cmdDonate), "Donate an item to the donation room.")
	registerCommand("eat", wrapBodyArgs(cmdEat), "Eat some food.")
	registerActorCommand("eat", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterEat(ctx, commandName)
	})
	registerCommand("taste", wrapBodyArgs(cmdTaste), "Nibble a little bit of some food.")
	registerActorCommand("taste", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterEat(ctx, commandName)
	})
	registerCommand("drink", wrapBodyArgs(cmdDrink), "Drink from a container.")
	registerActorCommand("drink", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterDrink(ctx, commandName)
	})
	registerCommand("sip", wrapBodyArgs(cmdSip), "Sip from a container without drinking it.")
	registerActorCommand("sip", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterDrink(ctx, commandName)
	})
	registerCommand("pour", wrapBodyArgs(cmdPour), "Pour liquid from one container to another.")
	registerActorCommand("pour", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterPour(ctx, commandName)
	})
	registerCommand("fill", wrapBodyArgs(cmdFill), "Fill a container from a fountain.")
	registerActorCommand("fill", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterPour(ctx, commandName)
	})
	registerCommand("quaff", wrapArgs(cmdQuaff), "Quaff a potion.")
	registerActorCommand("quaff", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterItemMagic(ctx, commandName)
	})

	// Info
	registerCommand("score", wrapBodyArgs(cmdScoreBody), "Show your character stats.")
	registerCommand("who", wrapBodyArgs(cmdWhoBody), "List all online players.")
	registerCommand("where", wrapArgs(cmdWhere), "Show player locations.")
	registerCommand("gold", wrapBodyArgs(cmdCoinsBody), "Display your gold and bank balance (C alias of coins).")
	registerCommand("abilities", wrapBodyArgs(cmdAbilsBody), "Show your ability scores.")
	registerCommand("levels", wrapNoArgs(cmdLevels), "Show XP table for your class.")
	registerCommand("review", wrapBodyArgs(cmdReviewBody), "Show recent gossip history.")
	registerCommand("whois", wrapArgs(cmdWhois), "Look up a player's info.")
	registerCommand("finger", wrapArgs(cmdWhois), "Look up a player's info (C alias of whois).")
	registerCommand("help", wrapBodyArgs(cmdHelpBody), "Show available commands or help for a topic.")
	registerCommand("?", wrapBodyArgs(cmdHelpBody), "Show available commands or help for a topic.")
	registerCommand("credits", wrapArgs(cmdCredits), "Show who built this game.")
	registerCommand("news", wrapArgs(cmdNews), "Show current game news.")
	registerCommand("info", wrapArgs(cmdInfoText), "Show game information.")
	registerCommand("policy", wrapArgs(cmdPolicy), "Show the game's policies.")
	registerCommand("handbook", wrapArgs(cmdHandbook), "Show the immortal handbook.")
	registerCommand("future", wrapArgs(cmdFuture), "Show planned future content.")
	registerCommand("motd", wrapArgs(cmdMotd), "Show the message of the day.")
	registerCommand("imotd", wrapArgs(cmdImotd), "Show the immortal MOTD.")
	registerCommand("wizlist", wrapArgs(cmdWizlist), "Show the list of wizards.")
	registerCommand("immlist", wrapArgs(cmdImmlist), "Show the list of immortals.")
	registerCommand("tedit", wrapArgs(cmdTedit), "Edit the game's text files.")
	registerCommand("luaedit", wrapArgs(cmdLuaEdit), "Edit Lua scripts.")
	registerCommand("olc", wrapArgs(cmdOlc), "List or save unsaved OLC components.")
	registerCommand("redit", wrapArgs(cmdRedit), "Edit a room.")
	registerCommand("medit", wrapArgs(cmdMedit), "Edit a mobile with the OLC mobile editor.")
	registerCommand("oedit", wrapArgs(cmdOedit), "Edit an object with the OLC object editor.")
	registerCommand("zedit", wrapArgs(cmdZedit), "Edit zone reset commands.")
	registerCommand("sedit", wrapArgs(cmdSedit), "Edit a shop with the OLC shop editor.")
	registerCommand("string", wrapArgs(cmdString), "Edit the strings of live mobs and objects.")
	registerCommand("players", wrapArgs(cmdPlayers), "Show all registered players.")
	registerCommand("clear", wrapArgs(cmdClear), "Clear the screen.", "cls")
	registerCommand("whoami", wrapBodyArgs(cmdWhoamiBody), "Show your own name.")
	registerCommand("version", wrapBodyArgs(cmdVersionBody), "Show the game version.")

	// Group
	registerCommand("follow", wrapArgs(cmdFollow), "Follow another player.")
	registerActorCommand("follow", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterFollow(ctx)
	})
	registerCommand("shadow", wrapArgs(cmdShadow), "Follow another player quietly (shadow skill).")
	registerActorCommand("shadow", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterShadow(ctx)
	})
	registerCommand("group", wrapArgs(cmdGroup), "Manage your group.")
	registerCommand("ungroup", wrapArgs(cmdUngroup), "Disband or leave a group.")
	registerActorCommand("ungroup", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterUngroup(ctx)
	})

	// Skills — Dark Pawns has exactly ONE skill command: `practice`
	// (src/act.other.c do_practice; interpreter.c:618). `skills`/`spells`/`learn`/
	// `forget`/`listskills` were Go inventions (retired: DP-1116/1128/1129). No-arg
	// `practice` lists the catalog; a named arg directs to the guild.
	registerCommand("practice", wrapArgs(cmdPractice), "List your skills / practice at your guild.")

	// Shop
	registerCommand("list", wrapArgs(cmdList), "List items for sale at a shop.")
	registerCommand("buy", wrapArgs(cmdBuy), "Buy an item from a shop.")
	registerCommand("sell", wrapArgs(cmdSell), "Sell an item to a shop.")
	registerCommand("value", wrapArgs(cmdValue), "Ask a shopkeeper for an item's sale price.")
	for _, shopCmd := range []string{"list", "buy", "sell", "value"} {
		registerActorCommand(shopCmd, func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
			// When a shopkeeper is in the room, specShopKeeperActor handles it first.
			if ctx.Actor != nil {
				ctx.Actor.SendMessage("Sorry, but you cannot do that here!\r\n")
			}
			return game.CharacterCommandHandled
		})
	}
	// C registers these names under do_not_here (act.other.c:208). Room
	// special procedures intercept them first; these handlers preserve C's
	// generic fallback when no matching special procedure is present.
	for _, name := range []string{
		"balance", "check", "collect", "deposit", "hire", "mail",
	} {
		registerCommand(name, wrapArgs(cmdNotHere), "Unavailable outside its special procedure.")
	}
	registerCommand("offer", wrapArgs(cmdNotHere), "Unavailable outside its special procedure.")
	for _, name := range []string{
		"recharge", "receive", "remort", "rent", "retrieve", "stable",
		"withdraw",
	} {
		registerCommand(name, wrapArgs(cmdNotHere), "Unavailable outside its special procedure.")
	}
	registerCommand("use", wrapArgs(cmdUse), "Use a wand/staff or a skill.")
	registerActorCommand("use", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterItemMagic(ctx, commandName)
	})

	// Combat skills (delegated to pkg/command)
	registerCommand("backstab", wrapSkill(command.CmdBackstab), "Backstab a target with a piercing weapon.")
	registerActorCommand("backstab", combatSkillActorHandler)
	registerCommand("spike", wrapSkill(command.CmdSpike), "Spike a werewolf with a spiked weapon.")
	registerActorCommand("spike", combatSkillActorHandler)
	registerCommand("stake", wrapSkill(command.CmdStake), "Stake a vampire with a wooden stake.")
	registerActorCommand("stake", combatSkillActorHandler)
	registerCommand("bash", wrapSkill(command.CmdBash), "Bash a target, potentially stunning them.")
	registerActorCommand("bash", combatSkillActorHandler)
	registerCommand("circle", wrapSkill(command.CmdCircle), "Circle behind a target for a piercing attack.")
	registerActorCommand("circle", combatSkillActorHandler)
	registerCommand("charge", wrapSkill(command.CmdCharge), "Charge a target with a sword or lance.")
	registerActorCommand("charge", combatSkillActorHandler)
	registerCommand("kick", wrapSkill(command.CmdKick), "Kick a target for damage.")
	registerCommand("trip", wrapSkill(command.CmdTrip), "Trip a target, knocking them down.")
	registerCommand("headbutt", wrapSkill(command.CmdHeadbutt), "Headbutt a target for high damage.")
	registerActorCommand("headbutt", combatSkillActorHandler)
	registerActorCommand("kick", combatSkillActorHandler)
	registerActorCommand("trip", combatSkillActorHandler)
	registerCommand("rescue", wrapSkill(command.CmdRescue), "Rescue someone from combat.")
	registerActorCommand("rescue", combatSkillActorHandler)
	registerCommand("sneak", wrapSkill(command.CmdSneak), "Attempt to move silently.")
	registerActorCommand("sneak", utilitySkillActorHandler)
	registerCommand("hide", wrapSkill(command.CmdHide), "Attempt to hide in the shadows.")
	registerActorCommand("hide", utilitySkillActorHandler)
	registerCommand("kabuki", wrapSkill(command.CmdKabuki), "Practice the art of kabuki (hide variant).")
	registerActorCommand("kabuki", utilitySkillActorHandler)
	// C do_dig (src/new_cmds2.c:818) is the LVL_BUILDER OLC exit-creator. The
	// unrelated mortal foraging skill remains available only through its game
	// layer API; the command name belongs to the C OLC surface.
	registerCommand("dig", wrapArgs(cmdDig), "Create a room exit.")
	registerCommand("steal", wrapSkill(command.CmdSteal), "Steal from a target.")
	registerActorCommand("steal", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterSteal(ctx, args)
	})
	registerCommand("berserk", wrapSkill(command.CmdBerserk), "Summon your battle rage for a hitroll/damroll boost.")
	registerActorCommand("berserk", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		return game.CharacterBerserk(ctx, args)
	})
	registerCommand("rin", wrapSkill(command.CmdKujiKiri(game.SkillKkRin)), "Kuji-kiri seal: harden body for an AC bonus and metalskin.")
	registerCommand("kyo", wrapSkill(command.CmdKujiKiri(game.SkillKkKyo)), "Kuji-kiri seal: focus battle rage for a hitroll bonus.")
	registerCommand("toh", wrapSkill(command.CmdKujiKiri(game.SkillKkToh)), "Kuji-kiri seal: focus inner strength for a damroll/AC bonus.")
	registerCommand("kai", wrapSkill(command.CmdKujiKiri(game.SkillKkKai)), "Kuji-kiri seal: fortify your body, lowering damroll/AC.")
	registerCommand("jin", wrapSkill(command.CmdKujiKiri(game.SkillKkJin)), "Kuji-kiri seal: focus on recuperation for faster HP regen.")
	registerCommand("retsu", wrapSkill(command.CmdKujiKiri(game.SkillKkRetsu)), "Kuji-kiri seal: attempt to teleport away.")
	registerCommand("zai", wrapSkill(command.CmdKujiKiri(game.SkillKkZai)), "Kuji-kiri seal: fade from view.")
	registerCommand("zhen", wrapSkill(command.CmdKujiKiri(game.SkillKkZhen)), "Kuji-kiri seal: focus on endurance for faster movement regen.")
	registerCommand("sha", wrapSkill(command.CmdKujiKiri(game.SkillKkSha)), "Kuji-kiri seal: heal your wounds.")
	registerActorCommand("rin", kujiKiriActorHandler(game.SkillKkRin))
	registerActorCommand("kyo", kujiKiriActorHandler(game.SkillKkKyo))
	registerActorCommand("toh", kujiKiriActorHandler(game.SkillKkToh))
	registerActorCommand("kai", kujiKiriActorHandler(game.SkillKkKai))
	registerActorCommand("jin", kujiKiriActorHandler(game.SkillKkJin))
	registerActorCommand("retsu", kujiKiriActorHandler(game.SkillKkRetsu))
	registerActorCommand("zai", kujiKiriActorHandler(game.SkillKkZai))
	registerActorCommand("zhen", kujiKiriActorHandler(game.SkillKkZhen))
	registerActorCommand("sha", kujiKiriActorHandler(game.SkillKkSha))
	registerCommand("pick", wrapArgs(cmdPick), "Pick a lock on a container or exit.")

	// Doors
	registerCommand("open", wrapArgs(cmdOpen), "Open a container or exit.")
	registerActorCommand("open", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterDoor(ctx, commandName)
	})
	registerCommand("close", wrapArgs(cmdClose), "Close a container or exit.")
	registerActorCommand("close", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterDoor(ctx, commandName)
	})
	registerCommand("lock", wrapArgs(cmdLock), "Lock a container or exit with its key.")
	registerActorCommand("lock", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterDoor(ctx, commandName)
	})
	registerCommand("unlock", wrapArgs(cmdUnlock), "Unlock a container or exit with its key.")
	registerActorCommand("unlock", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterDoor(ctx, commandName)
	})
	registerActorCommand("pick", func(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterDoor(ctx, commandName)
	})

	// Wizard commands
	registerCommand("goto", wrapArgs(cmdGoto), "Teleport to a room by VNum.")
	registerCommand("at", wrapArgs(cmdAt), "Execute a command at another room.")
	registerCommand("load", wrapArgs(cmdLoad), "Load a mob or object by VNum.")
	registerCommand("purge", wrapArgs(cmdPurge), "Remove all mobs/items from a room.")
	registerCommand("transfer", wrapArgs(cmdTransfer), "Transfer another character to your room.")
	registerCommand("teleport", wrapArgs(cmdTeleport), "Teleport another player to a room.")
	registerCommand("restore", wrapArgs(cmdRestore), "Restore all stats of a target.")
	registerCommand("set", wrapArgs(cmdSet), "Set character fields.")
	registerCommand("switch", wrapArgs(cmdSwitch), "Enter another character's body.")
	registerCommand("return", wrapArgs(cmdReturn), "Return from switched body.")
	registerCommand("invis", wrapArgs(cmdInvis), "Become invisible to players.")
	registerCommand("gecho", wrapArgs(cmdGecho), "Echo a message to all players.")
	registerActorCommand("gecho", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCGechoCommand(mob, arg) }))
	registerCommand("echo", wrapArgs(cmdEcho), "Echo a message to the room.")
	registerActorCommand("echo", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCEchoCommand(mob, arg) }))
	registerCommand("send", wrapArgs(cmdSend), "Send a message to another character.")
	registerCommand("force", wrapArgs(cmdForce), "Force a command on another character.")
	registerCommand("shutdown", wrapArgs(cmdShutdown), "Shutdown the server.")
	registerCommand("snoop", wrapArgs(cmdSnoop), "Spy on a player's input.")
	registerCommand("admobs", wrapNoArgs(cmdAdmobs), "Adjust all mob prototypes.")
	registerCommand("advance", wrapArgs(cmdAdvance), "Advance a player's level.")
	registerCommand("skillset", wrapArgs(cmdSkillset), "Set a player's skill value.")
	registerCommand("reload", wrapArgs(cmdReload), "Reload world data.")

	// Wizard — stat/info
	registerCommand("stat", wrapArgs(cmdStat), "Inspect a character, room, or object.")
	registerCommand("vnum", wrapArgs(cmdVnum), "Search for vnums by keyword.")
	registerCommand("vstat", wrapArgs(cmdVstat), "Show detailed prototype info by vnum.")
	registerCommand("wizlock", wrapArgs(cmdWizlock), "Toggle wizard-only login.")
	registerCommand("dc", wrapArgs(cmdDc), "Disconnect a player.")
	registerCommand("home", wrapArgs(cmdHome), "Teleport to home room or specified room.")
	registerCommand("date", wrapArgs(cmdDate), "Show current system time or uptime.")
	registerCommand("uptime", wrapArgs(cmdUptime), "Show server uptime.")
	registerCommand("last", wrapArgs(cmdLast), "Show last login info for a player.")
	// real C top-level names for wizutil's sub-actions (src/interpreter.c), stricter-gated than the wizutil meta-command itself.
	registerCommand("reroll", wrapArgs(cmdReroll), "Reroll a player's ability scores.")
	registerCommand("unaffect", wrapArgs(cmdUnaffect), "Remove all spell affects from a player.")
	registerCommand("freeze", wrapArgs(cmdFreeze), "Freeze a player.")
	registerCommand("thaw", wrapArgs(cmdThaw), "Thaw a frozen player.")
	registerCommand("pardon", wrapArgs(cmdPardon), "Pardon a player's outlaw flag.")
	registerCommand("notitle", wrapArgs(cmdNotitle), "Toggle a player's notitle flag.")
	registerCommand("mute", wrapArgs(cmdMute), "Toggle a player's squelch (PLR_NOSHOUT) flag.")
	registerCommand("show", wrapArgs(cmdShow), "Show system info (players/uptime/stats/reset).")
	registerCommand("dark", wrapArgs(cmdDark), "Stop combat in the current room.")
	registerCommand("syslog", wrapArgs(cmdSyslog), "Toggle system logging level.")
	registerCommand("dns", wrapArgs(cmdDns), "Manage the DNS cache.")
	registerCommand("idlist", wrapArgs(cmdIdlist), "Dump object ID list to file.")
	registerCommand("checkload", wrapArgs(cmdCheckload), "Check zone load info for a mob/obj.")
	registerCommand("poofin", wrapArgs(cmdPoofin), "Set your poof-in message.")
	registerCommand("poofout", wrapArgs(cmdPoofout), "Set your poof-out message.")
	registerCommand("wiznet", wrapArgs(cmdWiznet), "Send message on wizard net.")
	registerCommand(";", wrapArgs(cmdWiznet), "Send message on wizard net.")
	registerCommand("zreset", wrapArgs(cmdZreset), "Reset a zone by number.")
	registerCommand("zlist", wrapArgs(cmdZlist), "List zones matching a filter.")
	registerCommand("rlist", wrapArgs(cmdRlist), "List rooms matching a keyword.")
	registerCommand("olist", wrapArgs(cmdOlist), "List objects matching a keyword.")
	registerCommand("mlist", wrapArgs(cmdMlist), "List mobiles matching a keyword.")
	registerCommand("sysfile", wrapArgs(cmdSysfile), "Show system file path.")
	registerCommand("sethunt", wrapArgs(cmdSethunt), "Set hunt target for a character.")
	registerCommand("tick", wrapArgs(cmdTick), "Show current tick info.")
	registerCommand("wnewbie", wrapArgs(cmdNewbie), "Give newbie equipment to a player (C name).")

	// Informative
	registerCommand("consider", wrapBodyArgs(cmdConsiderBody), "Compare yourself to a target.")
	registerCommand("examine", wrapBodyArgs(cmdExamineBody), "Examine something in detail.")
	registerCommand("exits", wrapBodyArgs(cmdExitsBody), "List obvious exits.")
	registerCommand("time", wrapArgs(cmdTime), "Show the current time.")
	registerCommand("weather", wrapBodyArgs(cmdWeatherBody), "Show the current weather.")
	registerCommand("title", wrapArgs(cmdTitle), "Set your title.")

	// Quit — two explicit entries mirroring C's SCMD_QUIT / SCMD_REALLY_QUIT
	// subcmds of do_quit (src/interpreter.c:630,657): quit is safe-room gated
	// and keeps equipment; reallyquit logs out anywhere but loses equipment
	// outside a safe room. Both delegate to one game-owned logout op.
	registerCommand("quit", wrapNoArgs(cmdQuit), "Quit the game.")
	// C abbreviation stubs (interpreter.c:629, :698): the table entries that
	// force exact typing. Their refusal messages are player-facing surface.
	registerCommand("qui", wrapNoArgs(cmdQuiStub), "You have to type quit in full.")
	registerCommand("shutdow", wrapNoArgs(cmdShutdowStub), "Type shutdown in full.")
	registerCommand("reallyquit", wrapNoArgs(cmdReallyQuit), "Quit the game, losing your equipment.")

	// Offensive commands — delegated to pkg/command (C-10: real damage formulas)
	registerCommand("assist", wrapArgs(cmdAssist), "Assist a target in combat.")
	registerActorCommand("assist", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCAssistCommand(mob, arg) }))
	registerCommand("disembowel", wrapSkill(command.CmdDisembowel), "Disembowel a target with a piercing weapon.")
	registerActorCommand("disembowel", combatSkillActorHandler)
	registerCommand("dragon", wrapSkill(command.CmdDragonKick), "Dragon-style kick attack.")
	registerActorCommand("dragon", combatSkillActorHandler)
	registerCommand("tiger", wrapSkill(command.CmdTigerPunch), "Tiger-style punch attack (bare hands).")
	registerActorCommand("tiger", combatSkillActorHandler)
	registerCommand("shoot", wrapSkill(command.CmdShoot), "Shoot a target with a ranged weapon.")
	registerActorCommand("shoot", combatSkillActorHandler)
	registerCommand("subdue", wrapSkill(command.CmdSubdue), "Subdue a target (non-lethal).")
	registerActorCommand("subdue", combatSkillActorHandler)
	registerCommand("sleeper", wrapSkill(command.CmdSleeper), "Apply a sleeper hold to a target.")
	registerActorCommand("sleeper", combatSkillActorHandler)
	registerCommand("neckbreak", wrapSkill(command.CmdNeckbreak), "Break a target's neck (bare hands).")
	registerActorCommand("neckbreak", combatSkillActorHandler)
	registerCommand("ambush", wrapSkill(command.CmdAmbush), "Ambush a target from hiding.")
	registerActorCommand("ambush", combatSkillActorHandler)

	// Port completion: skill handlers that were implemented in pkg/command but
	// never registered, leaving them unreachable by players. Positions/levels
	// mirror src/interpreter.c. See docs/port-reachability-map.md (Bucket A).
	registerCommand("bearhug", wrapSkill(command.CmdBearhug), "Crush a target in a bear hug.")
	registerActorCommand("bearhug", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		return game.CharacterBearhug(ctx, args)
	})
	registerCommand("behead", wrapSkill(command.CmdBehead), "Attempt to behead a target with a slashing weapon.")
	registerCommand("bite", wrapSkill(command.CmdBite), "Bite a target.")
	registerActorCommand("behead", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		return game.CharacterBehead(ctx, args)
	})
	registerActorCommand("bite", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		return game.CharacterBite(ctx, args)
	})
	registerCommand("carve", wrapSkill(command.CmdCarve), "Carve a corpse.")
	registerActorCommand("carve", utilitySkillActorHandler)
	registerCommand("compare", wrapSkill(command.CmdCompare), "Compare two items.")
	registerActorCommand("compare", utilitySkillActorHandler)
	registerCommand("cutthroat", wrapSkill(command.CmdCutthroat), "Slit a target's throat.")
	registerActorCommand("cutthroat", combatSkillActorHandler)
	registerCommand("search", wrapSkill(command.CmdDetect), "Search for hidden exits.")
	registerActorCommand("search", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		return game.CharacterDetect(ctx, args)
	})
	registerCommand("disarm", wrapSkill(command.CmdDisarm), "Disarm a target's weapon.")
	registerActorCommand("disarm", combatSkillActorHandler)
	registerCommand("groinrip", wrapSkill(command.CmdGroinrip), "Rip a target's groin.")
	registerActorCommand("groinrip", combatSkillActorHandler)
	registerCommand("mindlink", wrapSkill(command.CmdMindlink), "Form a psychic mind link.")
	registerActorCommand("mindlink", utilitySkillActorHandler)
	registerCommand("mold", wrapSkill(command.CmdMold), "Mold a clay item.")
	registerCommand("palm", wrapSkill(command.CmdPalm), "Palm an item discreetly.")
	registerActorCommand("palm", utilitySkillActorHandler)
	registerCommand("point", wrapSkill(command.CmdPoint), "Point out something.")
	registerActorCommand("point", utilitySkillActorHandler)
	registerCommand("scrounge", wrapSkill(command.CmdScrounge), "Scrounge for useful items.")
	registerActorCommand("scrounge", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		return game.CharacterScrounge(ctx, args)
	})
	registerCommand("sharpen", wrapSkill(command.CmdSharpen), "Sharpen a bladed weapon.")
	registerActorCommand("sharpen", utilitySkillActorHandler)
	registerCommand("slug", wrapSkill(command.CmdSlug), "Slug a target with a heavy blow.")
	registerActorCommand("slug", combatSkillActorHandler)
	registerCommand("smackheads", wrapSkill(command.CmdSmackheads), "Smack two targets' heads together.")
	registerActorCommand("smackheads", combatSkillActorHandler)
	registerCommand("strike", wrapSkill(command.CmdStrike), "Strike a target with a focused blow.")
	registerActorCommand("strike", combatSkillActorHandler)
	registerCommand("tag", wrapSkill(command.CmdTag), "Tag a target.")
	registerActorCommand("tag", combatSkillActorHandler)
	registerCommand("turn", wrapSkill(command.CmdTurn), "Turn undead.")
	registerActorCommand("turn", utilitySkillActorHandler)
	registerCommand("aid", wrapSkill(command.CmdFirstAid), "Administer first aid to a target.")
	registerCommand("alter", wrapSkill(command.CmdFleshAlter), "Alter flesh.", "flesh")
	registerActorCommand("aid", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		return game.CharacterFirstAid(ctx, args)
	})
	registerActorCommand("alter", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		return game.CharacterFleshAlter(ctx, args)
	})
	registerCommand("serpent", wrapSkill(command.CmdSerpentKick), "Serpent-style kick attack.")
	registerActorCommand("serpent", combatSkillActorHandler)

	registerCommand("order", wrapArgs(cmdOrder), "Order a pet or follower.")
	registerCommand("orgasm", wrapArgs(cmdOrgasm), "Touch someone into orgasm.")

	// Informative commands (act_informative.go)
	registerCommand("color", wrapArgs(cmdColor), "Toggle ANSI color.")
	registerCommand("commands", wrapBodyArgs(cmdCommandsBody), "List available commands.")
	registerCommand("socials", wrapBodyArgs(cmdSocialsBody), "List available socials.")
	registerCommand("wizhelp", wrapBodyArgs(cmdWizhelpBody), "List privileged (immortal) commands.")
	// "glance" is src/interpreter.c's other top-level name for do_diagnose — identical handler.
	registerCommand("diagnose", wrapBodyArgs(cmdDiagnoseBody), "Diagnose health status of a target.", "glance")
	registerCommand("toggle", wrapArgs(cmdToggle), "Toggle a player preference.")
	// C do_toggle returns immediately for an NPC body (src/act.informative.c:2500-2505);
	// the actor lane is handled with no output. Player bodies keep cmdToggle.
	registerActorCommand("toggle", func(game.CharacterCommandContext, string, []string) game.CharacterCommandResult {
		return game.CharacterCommandHandled
	})
	registerCommand("lines", wrapArgs(cmdLines), "Set your screen line count (7-50).")
	registerCommand("infobar", wrapArgs(cmdInfoBar), "Toggle the bottom status infobar.")
	registerCommand("users", wrapArgs(cmdUsers), "Show connected players.")

	// Other commands (act_other.go)
	registerCommand("save", wrapBodyArgs(cmdSave), "Save your character.")
	registerCommand("report", wrapBodyArgs(cmdReport), "Show report of your surroundings.")
	registerActorCommand("report", npcActorHandler(func(w *game.World, mob *game.MobInstance, _ string) { w.NPCReportCommand(mob) }))
	// C's do_force hands the line to command_interpreter for any body, so a
	// mobile can be forced or ordered to run group exactly as a player can
	// (src/act.wizard.c:1869-1880; src/act.other.c:685-740). The port's mobile
	// surface had no group, so the command was accepted and then dropped (F9).
	// The bool is C's print_group branch, whose output is TO_CHAR to the mobile
	// and therefore has no descriptor to reach.
	registerActorCommand("group", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) {
		w.GroupCommand(mob, arg)
	}))
	registerCommand("split", wrapBodyArgs(cmdSplit), "Split gold with your group.")
	registerCommand("wimpy", wrapBodyArgs(cmdWimpy), "Set your wimpy threshold.")
	registerCommand("display", wrapBodyArgs(cmdDisplay), "Set display preferences.")
	registerCommand("transform", wrapBodyArgs(cmdTransform), "Transform your appearance.")
	// "mount" is src/interpreter.c's other top-level name for do_ride — identical handler, same subcmd.
	registerCommand("ride", wrapBodyArgs(cmdRide), "Ride a mount.", "mount")
	registerActorCommand("ride", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterMount(ctx)
	})
	registerCommand("dismount", wrapBodyArgs(cmdDismount), "Dismount from your mount.")
	registerActorCommand("dismount", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterDismount(ctx)
	})
	registerCommand("yank", wrapBodyArgs(cmdYank), "Yank someone from a mount or chair.")
	registerCommand("peek", wrapBodyArgs(cmdPeek), "Peek at another player's inventory.")
	registerActorCommand("peek", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterPeek(ctx)
	})
	registerCommand("recall", wrapBodyArgs(cmdRecall), "Recall to your home city.")
	registerCommand("stealth", wrapSkill(command.CmdStealth), "Enter stealth mode.")
	registerActorCommand("stealth", utilitySkillActorHandler)
	registerCommand("appraise", wrapBodyArgs(cmdAppraise), "Appraise an item's value.")
	registerActorCommand("appraise", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterAppraise(ctx)
	})
	registerCommand("scout", wrapBodyArgs(cmdScout), "Scout ahead for danger.")
	registerCommand("roll", wrapBodyArgs(cmdRoll), "Roll a random number.")
	registerActorCommand("roll", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterRoll(ctx)
	})
	registerCommand("visible", wrapBodyArgs(cmdVisible), "Make yourself visible again.")
	registerActorCommand("visible", func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterVisible(ctx)
	})
	// do_track lives in graph.c; its class gate is in the handler (graph.go).
	registerCommand("track", wrapArgs(cmdTrack), "Sense which way a target went.")
	registerActorCommand("track", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterTrack(ctx)
	})
	registerCommand("inactive", wrapBodyArgs(cmdInactive), "Toggle inactive status.")
	registerCommand("auto", wrapBodyArgs(cmdAuto), "Toggle automatic exits, looting, gold, and split.")
	// Preference toggles (act.other.c do_gen_tog) — each is its own top-level
	// command in the original C, not a unified dispatcher; src/interpreter.c
	// lines 366-666.
	registerCommand("nosummon", wrapToggle("nosummon"), "Toggle summon protection.")
	registerCommand("nohassle", wrapToggle("nohassle"), "Toggle nohassle mode.")
	registerCommand("brief", wrapToggle("brief"), "Toggle brief room descriptions.")
	registerCommand("compact", wrapToggle("compact"), "Toggle compact display mode.")
	registerCommand("notell", wrapToggle("notell"), "Toggle deafness to tells.")
	registerCommand("noauction", wrapToggle("noauction"), "Toggle deafness to auctions.")
	registerCommand("noshout", wrapToggle("noshout"), "Toggle deafness to shouts.")
	registerCommand("nogossip", wrapToggle("nogossip"), "Toggle deafness to gossip.")
	registerCommand("nograts", wrapToggle("nograts"), "Toggle congratulation messages.")
	registerCommand("nowiz", wrapToggle("nowiz"), "Toggle deafness to the wiz channel.")
	registerCommand("quest", wrapToggle("quest"), "Toggle quest announcements.")
	registerCommand("roomflags", wrapToggle("roomflags"), "Toggle room flag display.")
	registerCommand("norepeat", wrapToggle("norepeat"), "Toggle communication echo.")
	registerCommand("holylight", wrapToggle("holylight"), "Toggle holylight mode.")
	registerCommand("nonewbie", wrapToggle("nonewbie"), "Toggle newbie channel.")
	registerCommand("noctell", wrapToggle("noctell"), "Toggle deafness to clan tells.")
	registerCommand("nobroadcast", wrapToggle("nobroadcast"), "Toggle deafness to broadcasts.")
	registerCommand("ident", wrapToggle("ident"), "Toggle ident lookups.")
	registerCommand("slowns", wrapToggle("slowns"), "Toggle nameserver resolution.")
	registerCommand("bug", wrapGenWrite("bug"), "Report a bug.")
	registerCommand("typo", wrapGenWrite("typo"), "Report a typo.")
	registerCommand("idea", wrapGenWrite("idea"), "Submit an idea.")
	registerCommand("todo", wrapGenWrite("todo"), "Submit a todo suggestion.")
	registerCommand("afk", wrapBodyArgs(cmdAFK), "Toggle away-from-keyboard status.")

	// Ban system (ported from ban.c)
	registerCommand("ban", wrapArgs(cmdBan), "Ban a site (admin only).")
	registerCommand("unban", wrapArgs(cmdUnban), "Unban a site (admin only).")

	// WHOD (ported from whod.c)
	registerCommand("whod", wrapArgs(cmdWhod), "Toggle WHOD display mode (admin only).")

	// Clan system (ported from clan.c)
	registerCommand("clan", wrapArgs(cmdClan), "Clan management commands.")

	// Houses (ported from house.c)
	registerCommand("house", wrapArgs(cmdHouse), "House management commands.")
	registerCommand("hcontrol", wrapArgs(cmdHcontrol), "Admin house control.")
	registerCommand("gossip", wrapArgs(cmdGossip), "Gossip on the channel.")
	registerActorCommand("gossip", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCGossipCommand(mob, arg) }))
	registerCommand("auction", wrapArgs(cmdAuction), "Auction an item to the channel.")
	registerActorCommand("auction", npcActorHandler(func(w *game.World, mob *game.MobInstance, arg string) { w.NPCAuctionCommand(mob, arg) }))
	registerCommand("grats", wrapBodyArgs(cmdGratsBody), "Congratulate someone on the channel.")
	registerCommand("newbie", wrapBodyArgs(cmdNewbieChannelBody), "Ask a question on the newbie channel.")
	registerCommand("ctell", wrapBodyArgs(cmdCTellBody), "Send a message to your clan.")
	registerCommand("prompt", wrapBodyArgs(cmdPrompt), "Set your prompt.")
	registerCommand("reply", wrapArgs(cmdReply), "Reply to the last tell.")
	registerCommand(".", wrapArgs(cmdReply), "Reply to the last tell.")
	registerActorCommand("reply", game.CharacterReply)
	registerActorCommand(".", game.CharacterReply)
	registerActorCommand("mute", mobWizutilBody("mute"))
	registerActorCommand("pardon", mobWizutilBody("pardon"))
	registerActorCommand("infobar", mobInfoBarBody)
	registerCommand("write", wrapArgs(cmdWrite), "Write on an object.")
	registerActorCommand("write", func(ctx game.CharacterCommandContext, _ string, args []string) game.CharacterCommandResult {
		ctx = withCharacterCommandArgs(ctx, args)
		return game.CharacterWrite(ctx)
	})
	registerCommand("page", wrapArgs(cmdPage), "Page a player.")
	registerCommand("whisper", wrapBodyArgs(cmdWhisperBody), "Whisper to someone in your room.")
	registerCommand("ask", wrapBodyArgs(cmdAskBody), "Ask someone a question.")
	registerCommand("qsay", wrapBodyArgs(cmdQsayBody), "Say something to quest participants.")
	registerCommand("qecho", wrapArgs(cmdQecho), "Echo text to quest participants (immortal).")
	// Social (act_social.go)

	// Alias (game pkg)
	registerCommand("alias", wrapArgs(cmdAlias), "Manage command aliases.")
	registerNPCRefusals()

	// Admin commands (game pkg bans) — duplicate of whod.c port; let the first one win
	// (no re-register here to avoid overwriting minPosition)
}

func npcActorHandler(run func(*game.World, *game.MobInstance, string)) characterActorHandler {
	return func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		mob, ok := ctx.Actor.(*game.MobInstance)
		if !ok || ctx.World == nil {
			return game.CharacterCommandUnsupported
		}
		run(ctx.World, mob, ctx.RawArgs)
		return game.CharacterCommandHandled
	}
}

func combatSkillActorHandler(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
	return game.CharacterCombatSkill(ctx, commandName, args)
}

func utilitySkillActorHandler(ctx game.CharacterCommandContext, commandName string, args []string) game.CharacterCommandResult {
	return game.CharacterUtilitySkill(ctx, commandName, args)
}

func kujiKiriActorHandler(seal string) characterActorHandler {
	return func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
		return game.CharacterKujiKiri(ctx, seal)
	}
}

func withCharacterCommandArgs(ctx game.CharacterCommandContext, args []string) game.CharacterCommandContext {
	if ctx.RawArgs == "" && len(args) > 0 {
		ctx.RawArgs = strings.Join(args, " ")
	}
	return ctx
}

func registerNPCRefusals() {
	for _, refusal := range []struct{ name, message string }{
		{"alias", ""},
		{"brief", ""},
		{"bug", "Monsters can't have ideas - Go away.\r\n"},
		{"cast", ""},
		{"color", ""},
		{"compact", ""},
		{"display", "Monsters don't need displays.  Go away.\r\n"},
		{"idea", "Monsters can't have ideas - Go away.\r\n"},
		{"levels", "You ain't nothin' but a hound-dog.\r\n"},
		{"noauction", ""},
		{"nobroadcast", ""},
		{"noctell", ""},
		{"nogossip", ""},
		{"nograts", ""},
		{"nonewbie", ""},
		{"norepeat", ""},
		{"noshout", ""},
		{"nosummon", ""},
		{"notell", ""},
		{"prompt", "Monsters don't need displays.  Go away.\r\n"},
		{"quest", ""},
		{"qui", ""},
		{"quit", ""},
		{"reallyquit", ""},
		{"recall", "This command is not available for someone of your experience!\r\n"},
		{"save", ""},
		{"split", ""},
		{"title", "Your title is fine... go away.\r\n"},
		{"typo", "Monsters can't have ideas - Go away.\r\n"},
		{"will", ""},
	} {
		message := refusal.message
		registerActorCommand(refusal.name, func(ctx game.CharacterCommandContext, _ string, _ []string) game.CharacterCommandResult {
			if ctx.Actor == nil || !ctx.Actor.IsNPC() {
				return game.CharacterCommandUnsupported
			}
			if message != "" && ctx.PrivateOutput != nil {
				ctx.PrivateOutput(message)
			}
			return game.CharacterCommandHandled
		})
	}
}

// wrapArgs adapts a func(*Session, []string) error to command.Handler.
func wrapArgs(fn func(*Session, []string) error) command.Handler {
	return func(ctx command.ExecutionContext, _cmd string, args []string) error {
		return fn(commandSessionFromContext(ctx), args)
	}
}

func wrapBodyArgs(fn func(command.ExecutionContext, []string) error) command.Handler {
	return func(ctx command.ExecutionContext, _cmd string, args []string) error {
		return fn(ctx, args)
	}
}

// wrapNoArgs adapts a func(*Session) error to command.Handler.
func wrapNoArgs(fn func(*Session) error) command.Handler {
	return func(ctx command.ExecutionContext, _cmd string, args []string) error {
		return fn(commandSessionFromContext(ctx))
	}
}

// wrapMove adapts cmdMove to the registry handler signature.
func wrapMove(direction string) command.Handler {
	return func(ctx command.ExecutionContext, _cmd string, args []string) error {
		return cmdMove(commandSessionFromContext(ctx), direction)
	}
}

// wrapToggle adapts a named player-preference toggle (brief, compact, notell,
// etc. — src/interpreter.c each registers do_gen_tog under its own command
// name, not a unified "toggle <name>" dispatcher) to command.Handler.
func wrapToggle(key string) command.Handler {
	return func(ctx command.ExecutionContext, _cmd string, args []string) error {
		player, mob := executionBodyParts(ctx)
		ctx.World.ExecGenTog(player, mob, key)
		return nil
	}
}

func wrapGenWrite(cmd string) command.Handler {
	return func(ctx command.ExecutionContext, _cmd string, args []string) error {
		player, mob := executionBodyParts(ctx)
		arg := ctx.RawArgs
		if arg == "" {
			arg = strings.Join(args, " ")
		}
		ctx.World.ExecGenWrite(player, mob, cmd, strings.ReplaceAll(arg, "$", "$$"))
		return nil
	}
}

// wrapSkill adapts a skill command (which uses command.SessionInterface) to command.Handler.
func wrapSkill(fn func(command.SessionInterface, []string) error) command.Handler {
	return func(ctx command.ExecutionContext, _cmd string, args []string) error {
		return fn(commandSessionFromContext(ctx), args)
	}
}

func commandSessionFromContext(ctx command.ExecutionContext) *Session {
	switch session := ctx.Session.(type) {
	case *commandSession:
		return session.Session
	case *commandSessionWrapper:
		return session.session
	default:
		return nil
	}
}

func executionBodyParts(ctx command.ExecutionContext) (*game.Player, *game.MobInstance) {
	switch body := ctx.Body.(type) {
	case *game.Player:
		return body, nil
	case *game.MobInstance:
		// These legacy world bridges use the player argument for descriptor
		// delivery and the mob argument for the acting body. Keep the owner
		// available for output while deriving the actor solely from ctx.Body.
		if ctx.Session != nil {
			if player, ok := ctx.Session.GetPlayer().(*game.Player); ok {
				return player, body
			}
		}
		return nil, body
	default:
		return nil, nil
	}
}

const cCommandWhitespace = " \t\n\v\f\r"

// splitCommandInput mirrors command_interpreter's command tokenization. A
// non-letter first character is always a one-character command, so punctuation
// commands do not require a separating space (for example, "'hello").
func splitCommandInput(input string) (string, []string) {
	input = strings.TrimLeft(input, cCommandWhitespace)
	if input == "" {
		return "", nil
	}

	first := input[0]
	isLetter := (first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z')
	if !isLetter {
		return input[:1], strings.Fields(input[1:])
	}

	if idx := strings.IndexAny(input, cCommandWhitespace); idx >= 0 {
		return input[:idx], strings.Fields(input[idx+1:])
	}
	return input, nil
}

// SplitCommandInput exposes the C-faithful tokenization for input layers that
// pre-split raw lines (the telnet listener). Without this, attached punctuation
// forms ("'hello", ":grins") are split on whitespace upstream and arrive here
// as unknown multi-char commands — caught by the command-surface-punctuation
// oracle scenario, invisible to direct ExecuteCommand unit tests.
func SplitCommandInput(input string) (string, []string) {
	return splitCommandInput(input)
}

// CommandArgumentText returns the argument remainder after C's command-word
// scan. It skips leading command whitespace but preserves internal and
// trailing whitespace, matching command_interpreter's pointer passed to a
// handler after any_one_arg.
func CommandArgumentText(input string) string {
	input = strings.TrimLeft(input, cCommandWhitespace)
	if input == "" {
		return ""
	}
	if first := input[0]; (first < 'A' || first > 'Z') && (first < 'a' || first > 'z') {
		return strings.TrimLeft(input[1:], cCommandWhitespace)
	}
	idx := strings.IndexAny(input, cCommandWhitespace)
	if idx < 0 {
		return ""
	}
	return strings.TrimLeft(input[idx+1:], cCommandWhitespace)
}

// commandInputLine reconstructs a complete line for protocol clients that do
// not provide RawLine. Non-letter commands in the C interpreter consume their
// first character without requiring a separating space (notably /h in the
// improved editor).
func commandInputLine(command string, args []string) string {
	line := command
	if len(args) == 0 {
		return line
	}
	if len(command) == 1 && !isASCIICommandLetter(command[0]) {
		return line + strings.Join(args, " ")
	}
	return line + " " + strings.Join(args, " ")
}

func isASCIICommandLetter(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

// ExecuteCommand processes a game command.
func ExecuteCommand(s *Session, cmdStr string, args []string) error {
	return executeCommandRaw(s, cmdStr, args, true, "")
}

// executeCommand mirrors comm.c's aliased flag. A normal input line may
// expand one player alias; commands placed at the front of the queue by a
// complex alias are executed with alias expansion disabled to prevent
// recursive aliases.
func executeCommand(s *Session, cmdStr string, args []string, allowAlias bool) error {
	return executeCommandRaw(s, cmdStr, args, allowAlias, "")
}

// executeCommandRaw is the transport-aware command path. rawArgs is retained
// only for command handlers whose C implementation consumes the original
// argument remainder instead of tokenized words.
func executeCommandRaw(s *Session, cmdStr string, args []string, allowAlias bool, rawArgs string) error {
	aliased := !allowAlias
	// Split command from arguments if args were not provided separately.
	if len(args) == 0 {
		cmdStr, args = splitCommandInput(cmdStr)
	}
	cmd := strings.ToLower(cmdStr)

	// C performs alias expansion before command_interpreter, so the command
	// interpreter's leading RNG draw belongs to the resolved command, not to
	// the alias trigger itself.
	if cmdStr != "" && allowAlias && s.player != nil && len(s.player.Aliases) > 0 {
		// C's alias machinery works on the typed raw line (PF-193):
		// prefer the untouched remainder when the typed line carried one.
		fullInput := cmd
		if rawArgs != "" {
			fullInput = cmdStr + " " + rawArgs
		} else if len(args) > 0 {
			fullInput = cmd + " " + strings.Join(args, " ")
		}
		if expanded, ok := game.ExpandAlias(s.player.Aliases, fullInput); ok {
			// An order or force can define an alias, and the alias table keeps
			// no author, so nothing it expands to is streamed as the player's
			// own speech. The mark follows deferred lines onto the queue.
			defer markMUDcastCommanded(s.player)()
			if len(expanded) == 0 {
				return nil
			}
			if len(expanded) > 1 {
				for i, command := range expanded {
					if i > 0 && s.descriptorWaitState() > 0 {
						s.prependAliasedInputs(expanded[i:])
						return nil
					}
					nextCmd, nextArgs := splitCommandInput(command)
					// C's alias machinery preserves the replacement's spacing
					// (PF-193): threaded as the raw remainder.
					nextRawArgs := CommandArgumentText(command)
					// C's perform_complex_alias pushes the expansion onto the
					// descriptor input queue, so a later command is consumed by
					// an editor an earlier one opened (comm.c:614-627). An
					// editor-consumed line still gets C's per-line prompt flush.
					if s.routeDescriptorLine(nextCmd, nextArgs, "") {
						if i < len(expanded)-1 {
							s.SendPrompt()
						}
						continue
					}
					if err := executeCommandRaw(s, nextCmd, nextArgs, false, nextRawArgs); err != nil {
						return err
					}
					// C processes the queued entries one per game-loop pass and
					// flushes the descriptor's prompt after each (comm.c:626-642).
					// Emit that prompt here; the transport prompt that follows the
					// whole command covers the last entry.
					if i < len(expanded)-1 {
						s.SendPrompt()
					}
				}
				return nil
			}
			aliased = true
			cmdStr, args = splitCommandInput(expanded[0])
			// The alias replay must see the replacement text as typed
			// (PF-193), not the tokens it re-split into.
			rawArgs = CommandArgumentText(expanded[0])
			cmd = strings.ToLower(cmdStr)
		}
	}

	if s != nil && s.watch.Load() != nil {
		source := "interpreter"
		if aliased {
			source = "alias"
		}
		s.observeAction("executed", source, commandInputLine(cmdStr, args))
	}
	// Resolve the command body once, after descriptor alias expansion. C's
	// command_interpreter uses d->character for the command body and the
	// descriptor itself for output, paging, aliases, and editor state.
	ctx := characterCommandContextForSession(s)
	ctx.RawArgs = rawArgs

	// C command_interpreter draws number(0,3) at the top of every playing
	// character command and clears AFF_HIDE on 0 (interpreter.c:889-890). It
	// draws *before* skip_spaces and the empty-argument return
	// (interpreter.c:893-895), so a bare RETURN — and an alias whose
	// replacement is empty — draws too. This must follow alias expansion and
	// precede command lookup.
	// #nosec G404 — game RNG, not cryptographic
	if ctx.Body != nil {
		clearCharacterHideOnDraw(ctx.Body, commandNumber)
	}

	if cmdStr == "" {
		// C: skip_spaces(&argument); if (!*argument) return; — no output, and
		// nothing for the decision log to count.
		return nil
	}

	// Counted here, after the empty line is discarded and before any of the
	// special-cased text branches below return early, so every path that runs a
	// command is covered by one deferred call rather than thirty call sites.
	// classifyCommand is reused rather than inventing a second taxonomy: the
	// decision log already groups commands this way, and two groupings that
	// disagree would be worse than none.
	cmdStart := time.Now()
	defer func() { metrics.CommandProcessed(classifyCommand(cmd), time.Since(cmdStart)) }()

	// R2d: C prefix/abbreviation resolution. Scan the ordered C table (law 2:
	// table order wins), level-filter DURING the scan (law 3 — load-bearing: a
	// mortal typing `go` must resolve to gossip, not the earlier goto which is
	// immortal-gated). First prefix match wins; typed-longer-than-entry never
	// matches. The exact-match registry below holds no Go-only names (audited
	// 2026-11-20, docs/research/go-only-commands-2026-11-20.tsv), so a prefix
	// that only matches a non-C name ends at Huh?!? like C (interpreter.c:916,
	// R4). Position/frozen gating stays in commandGateRejected,
	// post-resolution; not duplicated here.
	// Resolution filters by the body level before choosing a prefix, matching
	// src/interpreter.c:910-916. The context has already captured the body.
	resolved := resolveCharacterCommand(cmd, commandLevel(ctx))
	cmd = resolved.Name
	entry, ok := resolved.Entry, resolved.Found
	if !ok {
		// Socials are C command rows (do_action); a social the socials file
		// defines but the command table does not list is "Huh?!?" in C.
		if _, found := game.Socials[cmd]; found && isCSocial(cmd) {
			if commandGateRejected(ctx, mustCommandGate(cmd)) {
				return nil
			}
			if runSpecials(ctx, cmd, args, rawArgs) {
				return nil
			}
			argument := strings.Join(args, " ")
			if _, isMobile := ctx.Body.(*game.MobInstance); isMobile {
				argument = rawArgs
			}
			game.DoAction(s.manager.world, ctx.Body, cmd, argument)
			return nil
		}
		// C: interpreter.c:916 send_to_char("Huh?!?\r\n", ch) for any unmatched command.
		// Terminated literals ride Send, not sendText: sendText's MsgText render
		// appends another "\r\n" unconditionally, which the missing prompt frame
		// used to cancel (PF-063 cluster 5).
		s.Send("Huh?!?\r\n")
		return nil
	}

	if commandGateRejected(ctx, commandGate{MinLevel: entry.MinLevel, MinPosition: entry.MinPosition}) {
		return nil
	}
	// C runs special() only after the command resolves and clears its refusal
	// ladder (interpreter.c:910-949), and it passes CMD_NAME — the resolved
	// name, never the typed abbreviation — so a typed "s" reaches no_move_south
	// as "south". A word C answers with "Huh?!?" never reaches a special.
	if runSpecials(ctx, cmd, args, rawArgs) {
		return nil
	}
	if cmd == "send" {
		return cmdSendText(s, args, rawArgs)
	}
	// do_say, do_tell, do_reply, do_echo and do_gen_comm print their argument
	// verbatim (PF-193): prefer the raw argument text when the typed line
	// carried one, keeping the tokenized Join for programmatic callers.
	// These lanes speak as s.player, so they run only when the session's own
	// player is the body. A session switched into a mobile speaks through the
	// mobile's actor handler (entry.Execute), which already reads ctx.RawArgs.
	// C's $n is the switched body ch (do_say act(buf, ..., ch, ..., TO_ROOM),
	// src/act.comm.c:801; perform_tell, :876-878), never the immortal.
	ownRawLine := rawArgs != "" && bodyIsSessionPlayer(ctx, s)
	if cmd == "say" && ownRawLine {
		return cmdSayText(s, rawArgs)
	}
	if cmd == "emote" && ownRawLine {
		return cmdEmoteText(s, rawArgs)
	}
	if cmd == "tell" && ownRawLine {
		return cmdTellText(s, rawArgs)
	}
	if cmd == "reply" && ownRawLine {
		return cmdReplyText(s, rawArgs)
	}
	if cmd == "shout" && ownRawLine {
		return cmdChannelText(s, rawArgs, "shout")
	}
	if cmd == "gossip" && ownRawLine {
		return cmdChannelText(s, rawArgs, "gossip")
	}
	if cmd == "auction" && ownRawLine {
		return cmdChannelText(s, rawArgs, "auction")
	}
	if cmd == "echo" && ownRawLine {
		return cmdEchoText(s, rawArgs)
	}
	if cmd == "title" && ownRawLine {
		return cmdTitleText(s, rawArgs)
	}
	if cmd == "alias" && ownRawLine {
		return cmdAliasText(s, rawArgs)
	}
	if cmd == "set" {
		return cmdSetText(s, args, rawArgs)
	}
	if cmd == "string" {
		// do_string's inline string is the raw line remainder (quad_arg copies
		// it verbatim), so the transport's untouched text is required.
		return cmdStringText(s, args, rawArgs)
	}
	if cmd == "force" && rawArgs != "" {
		return cmdForceText(s, rawArgs)
	}
	if (cmd == "wiznet" || cmd == ";") && rawArgs != "" {
		return cmdWiznetText(s, rawArgs)
	}
	if (cmd == "help" || cmd == "?") && rawArgs != "" {
		if ctx.Body != nil {
			return cmdHelpTextForBody(s, ctx.Body.GetLevel(), ctx.Body.GetName(), rawArgs)
		}
		return cmdHelpText(s, rawArgs)
	}
	if (cmd == "gtell" || cmd == "gsay") && rawArgs != "" {
		return cmdGtellBody(ctx, args)
	}
	if cmd == "gecho" && rawArgs != "" {
		return cmdGechoText(s, rawArgs)
	}
	if cmd == "rsay" && rawArgs != "" {
		return cmdRaceSayBody(ctx, args)
	}
	if cmd == "qsay" && rawArgs != "" {
		return cmdQsayBody(ctx, args)
	}
	if cmd == "qecho" && rawArgs != "" {
		return cmdQechoText(s, rawArgs)
	}
	if cmd == "page" && rawArgs != "" {
		return cmdPageText(s, rawArgs)
	}
	if (cmd == "poofin" || cmd == "poofout") && rawArgs != "" {
		// C do_poofset receives the complete post-command remainder after
		// skip_spaces; preserve internal spacing instead of rebuilding it from
		// tokenized Args (act.wizard.c:1721-1729).
		direction := "in"
		if cmd == "poofout" {
			direction = "out"
		}
		return cmdPoofsetText(s, direction, rawArgs)
	}

	// NOTE: C's WAIT_STATE no longer gates commands here. comm.c:603's game-loop
	// drain short-circuits get_from_q while wait>0 — the command STAYS QUEUED
	// and drains later, with NO message. The invented "You're too busy!" gate
	// (plus its bypass allowlist) was R4 surface invention and has been deleted.
	// The wait gate now lives in the heartbeat's per-pulse drain
	// (Manager.DrainInputQueues), which queues wait>0 commands at the
	// handleCommand funnel (session_login.go) and drains one per pulse.
	//
	// The registry gives every handler the same resolved body/descriptor pair.
	// Descriptor-owned operations still use ctx.Session; body-aware handlers and
	// actor adapters use ctx.Body.
	return entry.Execute(ctx, cmd, args)
}

// bodyIsSessionPlayer reports whether the command's body is the session's
// own player, not a mobile the session is switched into.
func bodyIsSessionPlayer(ctx command.ExecutionContext, s *Session) bool {
	if ctx.Body == nil {
		return true
	}
	player, ok := ctx.Body.(*game.Player)
	return ok && player == s.player
}

// commandLevel returns the level the C ladder searches and gates with
// (interpreter.c:910-916). It reads the resolved body, the same ch passed to
// command_interpreter in C; permission checks outside the command ladder keep
// their separate effective-level helpers.
func commandLevel(ctx command.ExecutionContext) int {
	if ctx.Body == nil {
		return 0
	}
	return ctx.Body.GetLevel()
}

// commandGateRejected mirrors C interpreter.c:910-947 after a command row is
// found: level/lookup hiding, frozen, switched-NPC immortal denial, position.
// The level and position come from the shared body context; the switched-NPC
// immortal denial is C's own step (interpreter.c:920-921): a high-level mobile
// reaches it, while a low-level mobile misses lookup and answers Huh?!?.
func commandGateRejected(ctx command.ExecutionContext, gate commandGate) bool {
	actorLevel := commandLevel(ctx)
	if actorLevel < gate.MinLevel {
		ctx.SendPrivate("Huh?!?\r\n")
		return true
	}
	if ctx.Body == nil {
		return false
	}
	// C checks PLR_FROZEN on the body. NPCs have no player flags.
	if player, ok := ctx.Body.(*game.Player); ok && player.GetFlags()&(1<<uint(game.PlrFrozen)) != 0 && actorLevel < LVL_IMPL-1 {
		ctx.SendPrivate("You try, but the mind-numbing cold prevents you...\r\n")
		return true
	}
	if ctx.Body.IsNPC() && gate.MinLevel >= LVL_IMMORT {
		ctx.SendPrivate("You can't use immortal commands while switched.\r\n")
		return true
	}
	bodyPosition := ctx.Body.GetPosition()
	if bodyPosition < gate.MinPosition {
		ctx.SendPrivate(positionFailMessage(bodyPosition))
		return true
	}
	return false
}

// specialScriptText is C's sprintf(buf, "%s%s", CMD_NAME, arg) for oncmd
// scripts (src/interpreter.c:1419, 1440, 1459): the resolved command name
// followed by the argument text as typed. A one-character non-alphabetic
// command has no separating space, because C's line starts at the character
// right after it ("'hi" reaches the script as "'hi").
func specialScriptText(name string, args []string, rawArgs string) string {
	if rawArgs != "" {
		if len(name) == 1 && !isASCIICommandLetter(name[0]) {
			return name + rawArgs
		}
		return name + " " + rawArgs
	}
	return commandInputLine(name, args)
}

// warnedUnsupportedSpecials logs each spec name's missing NPC lane once per
// process: the gap must stay visible without flooding the log (DP-1474).
var (
	warnedUnsupportedMu   sync.Mutex
	warnedUnsupportedSpec = map[string]bool{}
)

func warnUnsupportedSpecialOnce(specName string) {
	warnedUnsupportedMu.Lock()
	defer warnedUnsupportedMu.Unlock()
	if warnedUnsupportedSpec[specName] {
		return
	}
	warnedUnsupportedSpec[specName] = true
	slog.Warn("special has no NPC lane; a switched body falls through to the command handler", "spec", specName)
}

// runSpecials mirrors C's special() (src/interpreter.c:1407-1481) for one
// resolved command and reports whether it consumed the command. name is
// CMD_NAME — the resolved command name — and arg is the tokenized remainder,
// which is what the port's specials have always been given.
//
// C's order, first TRUE wins: room special; room oncmd; worn objects in WEAR_
// order; carried objects; the room's mobiles in people-list order, skipping
// MOB_EXTRACT; the room's objects. Every oncmd script is gated on !IS_NPC(ch)
// except the room-object one, so a session switched into a mobile runs only the
// specials and the room-object script.
func runSpecials(ctx command.ExecutionContext, name string, args []string, rawArgs string) bool {
	if ctx.Body == nil || ctx.World == nil || ctx.Session == nil {
		return false
	}
	w := ctx.World
	// C's special() is offered the descriptor's character (src/interpreter.c:
	// 1407-1481 walks ch = d->character): the switched mobile or player when a
	// session is switched, never the owning player. Every special below
	// receives that acting body through CharacterSpecialContext.Actor, and the
	// walk reads that body's room, worn and carried lists (DP-1474).
	actorIsNPC := ctx.Body.IsNPC()
	var actorMob *game.MobInstance
	actorPlayer, _ := ctx.Body.(*game.Player)
	actorMob, _ = ctx.Body.(*game.MobInstance)
	var pageOutput func(string)
	if session := commandSessionFromContext(ctx); session != nil {
		pageOutput = func(text string) { PageString(session, text) }
	}
	specialCtx := game.CharacterSpecialContext{
		Actor:         ctx.Body,
		PrivateOutput: ctx.Session.Send,
		PageOutput:    pageOutput,
	}
	var roomVNum int
	var wornList, carriedList []*game.ObjectInstance
	if actorMob != nil {
		roomVNum = actorMob.GetRoomVNum()
		wornList = game.COrderedMobWorn(actorMob)
		carriedList = actorMob.InventorySnapshot()
	} else if actorPlayer != nil {
		roomVNum = actorPlayer.GetRoomVNum()
		wornList = game.COrderedWorn(actorPlayer)
		carriedList = game.COrderedCarrying(actorPlayer)
	} else {
		return false
	}
	// C's argument reaches specials exactly as typed (post skip_spaces):
	// prefer the raw remainder. Specials' gates (#3119's skipSpaces
	// tracking) must see a trailing space the way C's do, e.g. "couch ".
	// runSpecials derives arg from rawArgs when present; specialScriptText
	// uses the same remainder for its line.
	arg := rawArgs
	if arg == "" {
		arg = strings.Join(args, " ")
	}
	scriptText := specialScriptText(name, args, rawArgs)
	// run_script's ch and me for the object oncmd sites: the acting player
	// body, or nil for a switched mobile (C passes the acting character both
	// times, interpreter.c:1433, 1446, 1473). The legacy non-bridged Ch is nil
	// for a switched mobile actor, whose ch is the mobile.
	var actorRef *scripting.CharRef
	actorPC := actorPlayer
	if actorIsNPC {
		actorRef = &scripting.CharRef{NPC: true, ID: actorMob.GetID()}
		actorPC = nil
	} else {
		actorRef = &scripting.CharRef{ID: actorPlayer.ID}
	}
	// C's special() TRUE consumes the command. A player body keeps the legacy
	// lane's skip semantics (an unassigned handler is not a block). For a
	// mobile body SpecialUnsupported must not consume either: an unported NPC
	// lane would otherwise swallow every command of a switched session —
	// including `return`, trapping the immortal in the body. It is treated as
	// a decline and logged once per spec name so the gap stays visible; the
	// census exposes unported NPC lanes as divergences (DP-1474 follow-up).
	specialConsumes := func(specName string, result game.SpecialResult) bool {
		if result == game.SpecialHandled {
			return true
		}
		if result == game.SpecialUnsupported && actorIsNPC {
			warnUnsupportedSpecialOnce(specName)
		}
		return false
	}

	if roomVNum > 0 {
		// 1. special in room?
		if specName, assigned := game.GetRoomSpecName(roomVNum); assigned {
			if specialConsumes(specName, game.DispatchCharacterSpecial(specName, w, specialCtx, nil, name, arg)) {
				return true
			}
		}
		// 2. script in room? C interpreter.c:1419-1423 — !IS_NPC(ch), the
		// room flagged RS_ONCMD; a TRUE return consumes the command.
		if !actorIsNPC {
			if handled := w.RunRoomOnCmdScript(actorPlayer, scriptText); handled {
				return true
			}
		}
	}

	// 3. special in equipment list? C walks WEAR_ 0..NUM_WEARS-1, playing each
	// worn object's special and then its oncmd script.
	for _, item := range wornList {
		if specName, assigned := game.GetObjSpecName(item.VNum); assigned {
			if specialConsumes(specName, game.DispatchCharacterObjectSpecial(specName, w, specialCtx, item, name, arg)) {
				return true
			}
		}
		// C interpreter.c:1430-1435 — RNUM != NOTHING, the object's script
		// flagged OS_ONCMD, !IS_NPC(ch).
		if !actorIsNPC {
			if handled := w.RunObjOnCmdScript(actorRef, actorPC, item, roomVNum, scriptText); handled {
				return true
			}
		}
	}

	// 4. special in inventory? ch->carrying order, special then oncmd.
	for _, item := range carriedList {
		if item == nil {
			continue
		}
		if specName, assigned := game.GetObjSpecName(item.VNum); assigned {
			if specialConsumes(specName, game.DispatchCharacterObjectSpecial(specName, w, specialCtx, item, name, arg)) {
				return true
			}
		}
		// C interpreter.c:1443-1448 — RNUM != NOTHING, the object's script
		// flagged OS_ONCMD, !IS_NPC(ch).
		if !actorIsNPC {
			if handled := w.RunObjOnCmdScript(actorRef, actorPC, item, roomVNum, scriptText); handled {
				return true
			}
		}
	}

	if roomVNum > 0 {
		// 5. special in mobile present? People-list order, MOB_EXTRACT skipped,
		// each mobile's special before its oncmd script.
		for _, mob := range w.COrderedRoomMobs(roomVNum) {
			if mob == nil || mob.HasMobFlag(game.MobFlagExtract) {
				continue
			}
			specName, assigned := game.GetMobSpecName(mob.VNum)
			// src/shop.c:1232-1243 assign_the_shopkeepers installs the native
			// shop_keeper special for every keeper loaded from .shp data. The Go
			// assignment table is static, so recover that C boot-time assignment
			// from the world's shop index at this dispatch boundary.
			if !assigned {
				if _, isShopKeeper := w.GetShopByKeeper(mob.VNum); isShopKeeper {
					specName, assigned = "shop_keeper", true
				}
			}
			if assigned {
				if specialConsumes(specName, game.DispatchCharacterSpecial(specName, w, specialCtx, mob, name, arg)) {
					return true
				}
			}
			// src/shop.c:958-963 sees keeper == ch when a player has switched
			// into that shopkeeper. Its safety reset runs after any secondary
			// special declines the command.
			if actorIsNPC && actorMob == mob {
				w.ResetShopStockSort(mob.GetVNum())
			}
			if !actorIsNPC && mob.HasScript("oncmd") {
				ctx := mob.CreateScriptContext(actorPlayer, nil, scriptText)
				handled, err := mob.RunScript("oncmd", ctx)
				if err != nil {
					slog.Error("error running oncmd script", "mob_vnum", mob.GetVNum(), "error", err)
				}
				if handled {
					return true
				}
			}
		}

		// 6. special in object present? Room contents order; the oncmd script
		// here has no IS_NPC gate in C.
		for _, item := range w.GetItemsInRoom(roomVNum) {
			if item == nil {
				continue
			}
			if specName, assigned := game.GetObjSpecName(item.VNum); assigned {
				if specialConsumes(specName, game.DispatchCharacterObjectSpecial(specName, w, specialCtx, item, name, arg)) {
					return true
				}
			}
			// C interpreter.c:1470-1476 — RNUM != NOTHING, the object's
			// script flagged OS_ONCMD. No IS_NPC gate: a switched mobile's
			// session runs this one, with the mobile as ch and me.
			if handled := w.RunObjOnCmdScript(actorRef, actorPC, item, roomVNum, scriptText); handled {
				return true
			}
		}
	}

	return false
}

// cmdSocial performs a social emote.
// Based on the original ROM: act.social.c do_action()
var directions = map[string]string{
	"north": "north", "n": "north",
	"east": "east", "e": "east",
	"south": "south", "s": "south",
	"west": "west", "w": "west",
	"up": "up", "u": "up",
	"down": "down", "d": "down",
}

// resolveDirection returns the full direction name or empty string if invalid.
func resolveDirection(input string) string {
	if dir, ok := directions[input]; ok {
		return dir
	}
	return ""
}

// cmdUse handles using an item through C's do_use path. The original command
// has no skill-use fallback: an unmatched target is reported by do_use.
func cmdUse(s *Session, args []string) error {
	if s.player == nil {
		return fmt.Errorf("not logged in")
	}
	s.manager.world.DoUse(s.player, strings.Join(args, " "))
	return nil
}

// cmdSave saves the player's character.

// isCSocial reports whether name is one of the command table's do_action rows.
func isCSocial(name string) bool {
	_, ok := game.SocialMinPosition(name)
	return ok
}
