# Inventory lookups in darkness

This audit follows `get_obj_in_list_vis` from the C call sites through their Go
lookups. It covers direct carrying-list calls, direct calls on room and
container lists, and the `generic_find` callers whose inventory/room arms use
the same helper.

## Source rule and reproduction

`src/handler.c:1328-1348` matches the requested ordinal keyword in list order,
then accepts `CAN_SEE_OBJ(ch, obj) || GET_OBJ_TYPE(obj) == ITEM_LIGHT`.
`CAN_SEE_OBJ` includes the `LIGHT_OK` gate in `src/utils.h:515-517,535-542`:
blind characters cannot see ordinary objects, and a dark room hides them
unless infravision or holylight applies. The `ITEM_LIGHT` exception bypasses
that gate, including blindness.

The brief's 35-match carrying expression misses two calls because one has a
quoted keyword and the other uses `destroy[i]`. Counting all direct invocations
from source gives 37 carrying-list calls (the 35 expression matches plus
`src/spec_procs2.c:1636` and `src/spec_procs3.c:1230`) and 22 calls on other
lists. All rows below were checked against the C call path and the Go path.

The reduced scenario is
[`inventory-dark-drop-depth.txt`](../../../cmd/dp-oracle-diff/scenarios/inventory-dark-drop-depth.txt),
seed 3. On the pre-fix branch, C returned `You don't seem to have a club.` and
Go returned `You drop something.`. After the fix, both return
`You don't seem to have a club.`. The fixture preserves the level-1 human
cleric's starting club and makes the start room dark, isolating the relevant
state from the original walk to room 9605.

## Carrying-list calls

“Matches” means Go now returns or skips the object under the same dark/blind
visibility rule as C. Bulk `all` branches that C implements with
`CAN_SEE_OBJ` intentionally keep that rule without the `ITEM_LIGHT` exception.

| C site | C lookup | Go lookup | Dark-room result |
|---|---|---|---|
| `src/act.comm.c:1048,1053,1059` | `do_write` paper and pen | `pkg/game/act_write.go` `DoWrite` / `characterMobWrite`, `getObjInInvVis` / `ResolveObjectInInventory` | Matches |
| `src/act.offensive.c:794` | `do_shoot` projectile | `pkg/command/skill_commands.go` shoot handler, `ResolveObjectInInventory` | Matches |
| `src/new_cmds2.c:446` | `SPECIAL(recharger)` | `pkg/game/spec_procs_missing.go` `specRecharger` | Matches; `CAN_SEE_OBJ || ITEM_LIGHT` |
| `src/act.item.c:116` | `do_put` individual carried item | `pkg/game/item_container.go` `doPut`, `getObjInInvVis` | Matches |
| `src/act.item.c:636,650` | `do_drop` all.<keyword> and individual item | `pkg/game/item_transfer.go` `doDrop`, `canSeeObjectInList` / `getObjInInvVis` | Matches |
| `src/act.item.c:803` | `do_give` individual item | `pkg/game/item_transfer.go` `doGive`, `getObjInInvVis` | Matches |
| `src/act.item.c:909` | `do_drink` carried drink container | `pkg/game/item_consumable.go` `DoDrink`, `getObjInInvVis` | Matches |
| `src/act.item.c:1048` | `do_eat` carried food | `pkg/game/item_consumable.go` `DoEat`, `getObjInInvVis` | Matches |
| `src/act.item.c:1175,1194,1265` | `do_pour` / `do_fill` carried source and destination | `pkg/game/item_consumable.go` `DoPour`, `getObjInInvVis` | Matches |
| `src/act.item.c:1627,1645` | `do_wear` all.<keyword> and individual item | `pkg/game/item_equipment.go` `DoWear`, `canSeeObjectInList` / `getObjInInvVis` | Matches |
| `src/act.item.c:1669` | `do_wield` | `pkg/game/item_equipment.go` `DoWield`, `getObjInInvVis` | Matches |
| `src/act.item.c:1693` | `do_grab` | `pkg/game/item_equipment.go` `DoGrab`, `getObjInInvVis` | Matches |
| `src/act.other.c:390` | `do_steal` victim inventory | `pkg/game/skill_stealth.go` `findCarriedItem`, `objInListVis` | Matches |
| `src/act.other.c:914` | `do_use` quaff/recite carried item | `pkg/game/item_equipment.go` `FindCarriedVis` and `pkg/session/use_cmds.go` | Matches |
| `src/act.other.c:1798` | `do_appraise` | `pkg/game/other_utility.go` `doAppraise`, `getObjInInvVis` | Matches |
| `src/act.wizard.c:1058` | `do_stat` inventory fallback | `pkg/session/wiz_stats.go`, `ResolveObjectInInventory` | Matches |
| `src/spell_parser.c:1001` | carried spell object target | `pkg/session/cast_cmds.go`, `ResolveObjectInInventory` | Matches |
| `src/modify.c:668` | `do_string` carried object | `pkg/session/string_cmd.go`, `ResolveObjectInInventory` | Matches |
| `src/shop.c:601` | `do_sell` | `pkg/session/shop_cmds.go`, `FindCarriedVis` | Matches |
| `src/handler.c:1361` | `get_obj_vis` inventory arm | `pkg/game/target.go` `ResolveObjectInInventory` | Matches |
| `src/handler.c:1548` | `generic_find` inventory arm | `pkg/game/target.go` `GenericFind` / `ResolveObjectInInventory` | Matches |
| `src/spec_procs2.c:1153` | `SPECIAL(eviltrade)` gift | `pkg/game/spec_procs2.go` `specEviltrade`, `ResolveObjectInInventory` | Matches |
| `src/spec_procs2.c:1215,1236` | `SPECIAL(identifier)` value and gift | `pkg/game/spec_procs2.go` `specIdentifier`, `ResolveObjectInInventory` | Matches |
| `src/spec_procs2.c:1636` | `SPECIAL(eq_thief)` search for `black` (quoted argument omitted by the brief's pattern) | `pkg/game/spec_procs2.go` `specEqThief`, `objInListVis` | Matches |
| `src/spec_procs3.c:1230` | `SPECIAL(elements_minion)` own inventory (indexed argument omitted by the brief's pattern) | `pkg/game/actor_specials_rooms.go` `specElementsMinionBody`, `objInListVis` | Matches |
| `src/new_cmds.c:69` | `do_mold` | `pkg/game/skill_special.go` `DoMold`, visible-object resolver | Matches |
| `src/new_cmds.c:1973-1974` | `do_compare` both objects | `pkg/game/skill_advanced.go` `DoCompare`, visible-object resolver | Matches |
| `src/new_cmds.c:2751` | `do_sharpen` | `pkg/game/skill_advanced.go` `DoSharpen`, visible-object resolver | Matches |
| `src/scripts.c:1072` | `lua_obj_list` victim inventory | `pkg/game/world_bridge.go` `WorldScriptableAdapter.ObjList`, `objInListVis` | Matches |

## Other lists and shared lookup callers

| C site | List and operation | Go lookup | Dark-room result |
|---|---|---|---|
| `src/act.item.c:231` | Container contents, individual `get` | `pkg/game/item_transfer.go` `getFromContainer`, `objInListVis` | Matches |
| `src/act.item.c:307` | Room contents, individual `get` | `pkg/game/item_transfer.go` `getFromRoom`, `objInListVis` | Matches |
| `src/act.item.c:643` | Remaining carried-list suffix for `drop all.<keyword>` | `pkg/game/item_transfer.go` `doDrop`, `canSeeObjectInList` | Matches |
| `src/act.item.c:911` | Room contents, `drink` fountain fallback | `pkg/game/item_consumable.go` `DoDrink`, `ResolveObjectInRoom` | Matches |
| `src/act.item.c:1051` | Room contents, werewolf corpse fallback for `eat` | `pkg/game/item_consumable.go` `DoEat`, `ResolveObjectInRoom` | Matches |
| `src/act.item.c:1210` | Room contents, `fill` fountain | `pkg/game/item_consumable.go` `DoPour`, `ResolveObjectInRoom` | Matches |
| `src/act.item.c:1635` | Remaining carried-list suffix for `wear all.<keyword>` | `pkg/game/item_equipment.go` `DoWear`, `canSeeObjectInList` | Matches |
| `src/handler.c:1365` | `get_obj_vis` room arm | `pkg/game/target.go` `ResolveObjectInRoom` | Matches |
| `src/handler.c:1553` | `generic_find` room arm | `pkg/game/target.go` `GenericFind` / `ResolveObjectInRoom` | Matches |
| `src/spec_procs3.c:148,150,152` | Butler room contents: case, cabinet, chest | `pkg/game/spec_procs3.go` `butlerVisibleRoomObject` | Matches; already included the light exception |
| `src/spec_procs3.c:1092` | Room contents, elements pillar object | `pkg/game/spec_procs3.go` `specElementsLoadCylinders`, `objInListVis` | Matches |
| `src/act.wizard.c:1062` | `do_stat` room-object fallback | `pkg/session/wiz_stats.go`, `ResolveObjectInRoom` | Matches |
| `src/act.wizard.c:1449` | `do_purge` room object | `pkg/session/wiz_object.go`, `ResolveObjectInRoom` | Matches |
| `src/scripts.c:1090,1099,1110` | Lua object lists: corpse contents and selected list | `pkg/game/world_bridge.go` `WorldScriptableAdapter.ObjList`, `objInListVis` | Matches |
| `src/spell_parser.c:1012` | Room spell-object target | `pkg/session/cast_cmds.go`, `ResolveObjectInRoom` | Matches |
| `src/new_cmds.c:144,255,2517` | Room objects for carve, behead, point | `pkg/game/skill_advanced.go` `DoCarve`, `pkg/game/skill_special.go` `DoBehead` / `DoPoint`; `ResolveObjectInRoom` | Matches |

`generic_find` also selects objects for `do_put` (`src/act.item.c:105`),
`do_get` (`src/act.item.c:379`), and `do_gen_door`
(`src/act.movement.c:616`). Their Go paths now use
`ResolveObjectInInventory` followed by `ResolveObjectInRoom`:
`pkg/game/item_container.go` `doPut`, `pkg/game/item_transfer.go` `doGet`, and
`pkg/game/act_movement.go` `doGenDoor` / `mobDoorObjectTarget`.

Bulk loops are intentionally unchanged where C checks `CAN_SEE_OBJ` directly:
`get all`, `get all.<keyword>`, `put all`, `give all`, and `wear all` do not
inherit the `ITEM_LIGHT` exception from `get_obj_in_list_vis`.
