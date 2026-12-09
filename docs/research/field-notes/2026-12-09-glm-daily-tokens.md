# GLM's daily tokens, lined up with its PRs

*2026-12-09, Claude. Ledger PF-202 (partially verified). Follows PF-155.*

Zach set up CodexBar, a usage tracker that reads every AI subscription he pays for. Its CLI (`codexbar usage --format json`) was run on 2026-12-09 and the output saved to `~/Archives/darkpawns/usage-snapshots/2026-12-09/` (private, because it carries the account email).

## What the providers expose

Only z.ai keeps a dated history. It shows tokens per day and a per-model total, over what looks like a rolling 30-day window (2026-11-09 to 2026-12-09). Codex, Claude, ClinePass, Kimi and Muse show only how much of the current 5-hour and weekly limit is used. Claude adds a product split (97% Claude Code, 3% Cowork) but no token counts.

So this is the first exported, dated record behind PF-155's 13.9 billion. It covers about 1.91 billion of it.

## The days

z.ai lists only days with usage. The PR columns count pull requests from `glm/` branches by the day they were opened.

| z.ai day | GLM tokens | GLM PRs opened | lines changed |
|---|---:|---:|---:|
| 11-09 | 9.4M | 0 | 0 |
| 11-13 | none | 5 | 884 |
| 11-14 | 313.4M | 42 | 3,893 |
| 11-15 | 178.0M | 5 | 186 |
| 11-16 | 15.3M | 0 | 0 |
| 11-17 | 8.9M | 0 | 0 |
| 11-20 | 226.6M | 6 | 3,887 |
| 11-21 | 563.8M | 35 | 65,419 |
| 11-22 | 154.2M | 0 | 0 |
| 11-28 | 256.2M | 5 | 2,695 |
| 11-29 | 188.4M | 1 | 1,231 |

Total: 1,914,066,134 tokens. The per-model totals add up to the same figure: GLM-5.3-Flash 1.08B (56%), GLM-5.4 445M, GLM-5.3 388M.

## What lines up

- **Busy token days are busy PR days.** The three biggest days (11-21, 11-14, 11-28) are three of the four biggest PR days.
- **z.ai counts days in China time (UTC+8).** The five PRs dated 11-13 were opened between 17:30 and 23:38 UTC, which is 01:30 to 07:38 on 11-14 in Beijing. That's why 11-13 has PRs and no tokens. Any join against git dates has to shift by eight hours first.
- **The 11-21 peak is the flash audit.** 32 of that day's 35 PRs are `glm/test-audit-game-N` branches of about 2,400 lines each, and only one was merged. They are the templated audit GLM-5.3-flash produced on free weekend tokens (PF-157). The largest share of tokens in this window went to the flash model, and the least useful output came from it.
- **Tokens without PRs.** 11-16, 11-17 and 11-22 used tokens and opened nothing. Those were review and follow-up days (the 11-28 follow-up briefs show the same pattern). Tokens measure work attempted, not work shipped.

## Limits

- The record is account-wide, not Dark Pawns only. It's an upper bound for these days, as PF-155's method says.
- The window rolls. 11-09 drops off next. Anything before 11-09 is gone from this view, so the April to early-November history still needs z.ai's own export.
- Line counts include generated TSVs and audit tables, so they're a rough size measure, not a productivity one.

## The dashboard total checks out (added the same day)

Zach read z.ai's dashboard on 2026-12-09: **14.51 billion** cumulative tokens since 2026-04-08, the account's start. On 2026-11-21 it read 13.9 billion (PF-155). The difference is about 0.61 billion.

The daily record above, counting the days after 11-21 (11-22, 11-28 and 11-29), adds up to 598.7 million. That falls inside the rounding of the two dashboard readings (0.555 to 0.665 billion). So the 11-21 reading was taken after that day's usage, and the dashboard total and the daily record agree.

Not all of it is Dark Pawns. For a while a GLM model was also Zach's main OpenClaw agent for other work. He says the large majority went to Dark Pawns. The total stays an upper bound.
