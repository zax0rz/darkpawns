package session

import (
	"strconv"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// DP-1624, approved divergence for v1.0; fix after v1.0 (Zach, 2026-11-30).
// C invokes the bank object special for switched NPCs (src/spec_procs.c:2345-2399;
// src/spec_assign.c:535,558), while the current Go object lane refuses its
// named commands until it has an actor-aware callback.
func TestSwitchedNPCBankCommandsKeepApprovedRefusal(t *testing.T) {
	for _, objectVNum := range []int{8034, 18224} {
		for _, tc := range []struct {
			command string
			args    string
		}{
			{command: "balance"},
			{command: "deposit", args: "1"},
			{command: "withdraw", args: "1"},
		} {
			t.Run(strconv.Itoa(objectVNum)+"/"+tc.command, func(t *testing.T) {
				assertSwitchedNPCObjectSpecialRefusal(t, objectVNum, tc.command, tc.args, false)
			})
		}
	}
}

// DP-1624, approved divergence for v1.0; fix after v1.0 (Zach, 2026-11-30).
// C's assigned horn special intercepts `use` on the held object for a switched
// NPC (src/spec_procs.c:2401-2419; src/spec_assign.c:561).
func TestSwitchedNPCHornUseKeepsApprovedRefusal(t *testing.T) {
	assertSwitchedNPCObjectSpecialRefusal(t, 14415, "use", "silver", true)
}

func assertSwitchedNPCObjectSpecialRefusal(t *testing.T, objectVNum int, commandName, args string, equip bool) {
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

	if got := runCharacterSpecials(ctx, commandName, args); got != game.SpecialUnsupported {
		t.Fatalf("switched NPC object special %d %s = %v, want approved unsupported refusal", objectVNum, commandName, got)
	}
	line := commandName
	if args != "" {
		line += " " + args
	}
	if got := dispatchCharacterCommand(ctx, line, func(min, _ int) int { return min }); got != game.CharacterCommandUnsupported {
		t.Fatalf("switched NPC command %q = %v, want unsupported", line, got)
	}
}
