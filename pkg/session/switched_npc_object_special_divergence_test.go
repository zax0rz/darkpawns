package session

import (
	"strconv"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/command"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// DP-1624: the switched command uses the mobile instance, not the descriptor owner.
func TestSwitchedNPCBankUsesBodyBalance(t *testing.T) {
	for _, objectVNum := range []int{8034, 18224} {
		t.Run(strconv.Itoa(objectVNum), func(t *testing.T) {
			ctx, body, owner := switchedNPCWithObjectSpecial(t, objectVNum, false)
			body.SetGold(100)
			owner.SetGold(900)
			owner.SetBankGold(700)
			var seen strings.Builder
			ctx.PrivateOutput = func(text string) { seen.WriteString(text) }
			for _, tc := range []struct {
				line, reply string
				gold, bank  int
			}{
				{"balance", "You currently have no money deposited.\r\n", 100, 0},
				{"deposit 50", "You deposit 50 coins.\r\n", 50, 50},
				{"balance", "Your current balance is 50 coins.\r\n", 50, 50},
				{"withdraw 100", "You don't have that many coins deposited!\r\n", 50, 50},
				{"withdraw 25", "You withdraw 25 coins.\r\n", 75, 25},
			} {
				seen.Reset()
				got := dispatchCharacterCommand(ctx, tc.line, func(min, _ int) int { return min })
				if got != game.CharacterCommandHandled || seen.String() != tc.reply {
					t.Fatalf("%q = %v, output %q; want handled with %q", tc.line, got, seen.String(), tc.reply)
				}
				if body.GetGold() != tc.gold || body.GetBankGold() != tc.bank {
					t.Fatalf("%q left NPC gold=%d bank=%d, want %d/%d", tc.line, body.GetGold(), body.GetBankGold(), tc.gold, tc.bank)
				}
				if owner.GetGold() != 900 || owner.GetBankGold() != 700 {
					t.Fatalf("%q changed the controller's coins", tc.line)
				}
			}
		})
	}
}

func TestSwitchedNPCHornUsesHeldObject(t *testing.T) {
	ctx, _, _ := switchedNPCWithObjectSpecial(t, 14415, true)
	var seen strings.Builder
	ctx.PrivateOutput = func(text string) { seen.WriteString(text) }
	if got := runCharacterSpecials(ctx, "use", "wrongkeyword"); got != game.SpecialDeclined || seen.Len() != 0 {
		t.Fatalf("wrong horn keyword = %v, output %q", got, seen.String())
	}
	got := dispatchCharacterCommand(ctx, "use silver", func(min, _ int) int { return min })
	const want = "You inhale deeply then blow hard!\r\nA blaring note resounds through the air.\r\n"
	if got != game.CharacterCommandHandled || seen.String() != want {
		t.Fatalf("use silver = %v, output %q; want handled with %q", got, seen.String(), want)
	}
}

func switchedNPCWithObjectSpecial(t *testing.T, objectVNum int, equip bool) (command.ExecutionContext, *game.MobInstance, *game.Player) {
	t.Helper()
	world, err := game.NewWorld(&parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Special Room", Zone: 1}},
		Mobs: []parser.Mob{{
			VNum: 99002, Keywords: "switched body", ShortDesc: "a switched body",
			Level: 50, Position: combat.PosStanding, DefaultPos: combat.PosStanding,
			HP: parser.DiceRoll{Plus: 100},
		}},
		Objs: []parser.Obj{
			{VNum: 8034, Keywords: "kd atm bank", ShortDesc: "a KD ATM"},
			{VNum: 18224, Keywords: "kir oshi atm bank", ShortDesc: "a Kir Oshi ATM"},
			{VNum: 14415, Keywords: "silver horn", ShortDesc: "a silver horn", WearFlags: [4]int{1 << 14}},
		},
	})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(world.StopAITicker)
	manager := newTestManager(t, world, nil)
	owner := game.NewPlayer(1, "Switchowner", 1001)
	owner.SetLevel(LVL_IMPL)
	if err := world.AddPlayer(owner); err != nil {
		t.Fatalf("AddPlayer owner: %v", err)
	}
	body, err := world.SpawnMob(99002, 1001)
	if err != nil {
		t.Fatalf("SpawnMob: %v", err)
	}
	switched := &Session{
		manager: manager, player: owner, isSwitched: true,
		switchedOriginal: owner, switchedMob: body,
	}
	ctx := characterCommandContextForSession(switched)
	if ctx.Body != body {
		t.Fatalf("switched command body = %T, want NPC %p", ctx.Body, body)
	}

	object, err := world.SpawnObject(objectVNum, -1)
	if err != nil {
		t.Fatalf("SpawnObject(%d): %v", objectVNum, err)
	}
	if equip {
		if err := world.MoveObject(object, game.LocEquippedMob(body.ID, game.SlotHold)); err != nil {
			t.Fatalf("hold object %d: %v", objectVNum, err)
		}
	} else if err := world.MoveObjectToMobInventoryFront(object, body); err != nil {
		t.Fatalf("carry object %d: %v", objectVNum, err)
	}

	return ctx, body, owner
}
