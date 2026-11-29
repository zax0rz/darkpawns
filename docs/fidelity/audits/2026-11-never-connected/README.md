# Never-connected ports & Go-only carried state audit — 2026-11

Audit only (no code changes). Brief:
`docs/briefs/BRIEF-2026-11-28-neon-never-connected-scan.md`.
Audited commit: `origin/main` @ `207ed8e61`.

## Counts

Checked with `awk` against [`candidates.tsv`](candidates.tsv) (34 rows, 10 columns):

| Scan | `finding` | `inert` | `false-positive` | `unsure` | Total |
|---|---:|---:|---:|---:|---:|
| Scan 1 (constant-fed discriminators) | 0 | 5 | 17 | 0 | 22 |
| Scan 2 (state C doesn't have) | 2 | 4 | 6 | 0 | 12 |
| **Total** | **2** | **9** | **23** | **0** | **34** |

- **Player-visible findings (`player_visible: yes`)**: **1** (`NC-23`, Scan 2)
- **Non-player-visible findings (`player_visible: no`)**: **1** (`NC-24`, Scan 2)
- **Hand-checked false-positive rate**: **23 / 34 (67.6%)** overall — **17 / 22 (77.3%)** on Scan 1, **6 / 12 (50.0%)** on Scan 2.
- **Which scan found more**: **Scan 2** found both `finding` rows (2 vs 0), including the sole player-visible divergence. Scan 1 found 5 inert/unwired discriminator ports (`World.RawKill`, `DoStart`, `ParseClass`, `ParseRace`, `forceTargets(sameRoom=true)`) but 0 live constant-fed divergences against C.

## Methodology & blind spots

### Scan 1 — constant-fed discriminators

Started from `docs/research/function-index/index.tsv` (948 non-test Go functions paired with C functions) and extended to unindexed non-test functions in `pkg/game`, `pkg/combat`, `pkg/session`, `pkg/spells`, `pkg/command`, and `pkg/scripting`.

Discriminator parameters were detected via Go AST inspection using six signals:
1. `switch` tag on a parameter (including single-argument wrappers/casts).
2. `bool` parameter used directly in `if` / `!` / `&&` / `||` conditions.
3. Parameter compared against constant expressions in `if` conditions.
4. Parameter used as a slice/map index (`x[p]`).
5. Known enum/discriminator parameter types (`AttackType`, `SpellID`, `SkillID`, `Direction`, `Position`, `DamageType`, `ObjectType`, `EquipmentSlot`, `WearSlot`, `RoomFlag`, `ActTarget`, `CastType`).
6. Discriminator parameter names (`subcmd`, `cmd`, `mode`, `attack*`, `wtype`, `damtype`, `spell*`, `skill*`, `msg`, `type`, `kind`, `action`, `flag`, `silent`, `quiet`, `show`, `force`, `dir`, `pos`, `exact`, etc.).

Every live non-test call site across `pkg/` and `cmd/` (excluding `cmd/dp-oracle-diff` and `cmd/dp-play-lab`) was classified as constant (literals, `true`/`false`/`nil`, declared `const` identifiers, constant binary/unary/cast expressions) vs variable. Functions whose live callers passed only a single constant, a strict subset of switch/if constants, or zero live callers (unreferenced even as function values) were hand-checked against `src/` (R5g).

**What Scan 1 cannot see:**
- **Indirect / function-value dispatch**: command tables, `RegisterCommand`, `RegisterSpec`, and callback fields (`MessageFunc`, `DeathFunc`) pass values dynamically; static call-site matching skips functions referenced only as values.
- **Variable-wrapped constants**: if a caller assigns a constant to a local variable and passes that variable (or passes a struct option field), AST call-site classification marks the argument as variable unless dataflow is tracked across statements.
- **Partial constant-feeding**: a function with 1 variable caller and N hardcoded-constant callers (`varCalls > 0`) is only surfaced by the `MIXED_SWITCH` pass (3+ switch/if cases), not the `SINGLE_CONST` pass; a single-branch bug on one of several callers can hide behind another variable caller (as in PF-190 after `7accde6e6`).
- **Unindexed Go functions outside core packages** or C discriminators that Go split into separate zero-argument functions.

### Scan 2 — state C doesn't have

Scanned struct fields across `CombatEngine`, `CombatPair`, `Session`, `Manager`, `World`, `Player`, `MobInstance`, `MobRuntimeState`, and `ObjectRuntimeState`, plus mutated package-level `var`s across `pkg/combat`, `pkg/game`, `pkg/session`, `pkg/spells`, `pkg/command`, and `pkg/scripting`.

Flagged fields written in one non-test function and read in another (including struct-literal `CompositeLit` initializers on `CombatPair`), filtering for transient/carried-state fields and maps where C's equivalent is a parameter, local, or live recomputation. Each candidate was hand-checked for all writers, all readers, and whether any path reads without a fresh write.

**What Scan 2 cannot see:**
- **Short-lived local structs or closure captures** passed across helper calls within a single goroutine.
- **Persistent C fields repurposed in Go** for a slightly different lifetime (e.g., `CombatEngine.parried` mirrors C's `char_specials.parried`, though `stopCombatLocked` clears it whereas C's `stop_fighting` does not).
- **Dynamic `CustomData` / `Script` map keys** constructed at runtime from variables rather than string literals.

## Player-visible finding (`player_visible: yes`)

### `NC-23` — `CombatPair.DefenderNeedsStand` (`pkg/combat/engine.go:39`)

- **C path**: `src/fight.c:182-193` (`set_fighting`), `src/act.offensive.c:575-577` (`do_rescue`). C has no deferred-stand flag; `set_fighting(ch, vict)` immediately sets `GET_POS(ch) = POS_FIGHTING` whenever `GET_POS(ch) > POS_STUNNED`.
- **Go path**: `startCombatOpt` (`pkg/combat/engine.go:378-399`) sets `defender.SetFightingBody(attacker)` **without** setting `PosFighting`, and stores `DefenderNeedsStand: true` on the persistent `*CombatPair` in `ce.combatPairs`, expecting `performOneHit` (`pkg/combat/engine.go:1135-1138`) to stand the defender on the attacker's next swing.
- **Stale / skipped-stand reach**: Any `StartCombat` caller that does not immediately run `PerformInitialAttack` — notably `DoRescue` (`pkg/game/skill_combat.go:610`), `characterRescue` (`pkg/game/skill_actor_combat_next.go:301`), `mobprogs.go:593,602`, `spec_procs.go:957`, `spec_procs3.go:1581`, `damage_spells.go:392`, and `skill_commands.go:1420` — leaves the defender at `PosStanding` (not `PosFighting`) until the attacker swings. Because `startCombatOpt` prepends the defender *after* the attacker in `combatOrder`, the defender takes its violence-pulse turn *first*: any combat special gated on `me.GetPosition() != combat.PosFighting` (such as `SPECIAL(fighter)` at `pkg/game/spec_procs.go:524` or `SPECIAL(magic_user)` at `pkg/game/spec_procs.go:274`) sees `PosStanding != PosFighting` and skips its draw and skill completely. In addition, if the defender is knocked down before the attacker's first swing, stale `DefenderNeedsStand == true` stands the defender back up to `PosFighting`.
- **Proof (failing targeted census on `origin/main` @ `207ed8e61`)**:
  - Retained run: `~/Archives/darkpawns/oracle-runs/2026-11-28/neon-audit-defender-needs-stand-6`
  - Summary line:
    `neon-audit-defender-needs-stand-6 @207ed8e61: oracle-regression: scenarios=1 passed=0 expected=0 unpinnable=0 stale=0 failed=1 infra=0 timed_out=0 unstable=0 hollow_scenarios=0 hollow_steps=0 probe_setup_refusal_scenarios=0 probe_setup_refusal_steps=0 elapsed=69.014s started=2026-11-28T20:30:47-0500 finished=2026-11-28T20:31:56-0500 verdict=NOT_CLEAN | oracle-draw-parity: scenarios=1 draw_divergent=0`
  - Observed divergence: `Victimxo` attacks fighter mob 20020 (trollish dungeon guard, room 8105), `Rescugar` runs `rescue victimxo`, then `~dpclock pulse 25`. C enters `SPECIAL(fighter)` and draws `Number(0,10) = 5` at stream 4182 (`draw-parity MISMATCH stream=4182 c=Number(0,10) = 5 go=Number(0,500) = 264`); Go skips `specFighter` because the troll is still `PosStanding`, desynchronizing the RNG stream and producing a different player-visible miss message.

## Non-player-visible finding & inert rows

- **`NC-24` (`finding`, `player_visible: no`)**: `Session.switchedOriginalLevel` (`pkg/session/manager.go:2581`) caches `s.player.GetLevel()` at `cmdSwitch` (`pkg/session/wiz_player.go:134`) and serves it from `getEffectiveLevel` (`pkg/session/wizard_cmds.go:36-37`). C has no cached level and reads `GET_LEVEL(d->original)` directly. If another immortal runs `advance` or `set level` on the original body while switched, `getEffectiveLevel` reads the stale cached value until `return`. Immortal-only; not visible to Classic mortal players.
- **Inert Scan 1 rows (5)**: `(World).RawKill` (`pkg/game/gates.go:136`, 0 live callers, wrong numeric attack constants `1..4`), `DoStart` (`pkg/game/character.go:269`, 0 live callers), `ParseClass` (`pkg/game/class_tables.go:130`, 0 live callers), `ParseRace` (`pkg/game/time_utils.go:108`, 0 live callers), and `forceTargets(sameRoom=true)` (`pkg/session/wiz_communication.go:262`, dead branch superseded by `forceRoom`).
- **Inert Scan 2 rows (4)**: `CombatPair.DeferDefenderEnrollment` (`pkg/combat/engine.go:31`, 6 writes, 0 reads), `CombatPair.AllowRetiredDefender` (`pkg/combat/engine.go:46`, persisted and never cleared, but retired bodies are extracted before the next violence pulse), `Session.tempData` (`pkg/session/manager.go:2613`, 0 live callers), and `MobRuntimeState.DamrollBonus` (`pkg/game/runtime_state.go:80`, all 4 live writes assign `0`).
