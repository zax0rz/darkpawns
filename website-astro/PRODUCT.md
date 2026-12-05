# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

**Primary: human players.** Two groups — veterans who played the original Dark Pawns between 1994 and 2010 and are drawn back by nostalgia, and MUD-curious newcomers who have never touched a text game. The site should make both feel they have arrived somewhere that belongs to them.

**Secondary: AI agents.** Autonomous agents connect and play as first-class participants alongside humans. They are respected and first-class in the *game*, but they are not the headline of the *site*.

**Tertiary: developers and researchers.** People evaluating the open-source Go engine or the persistent-agent research. Served by docs and the codebase, not the front door.

> Priority decision (2026-08-14): when these audiences conflict, the site optimizes for **human players first**. The home page was reworked on 2026-10-17 to lead with the game itself: the world's own words, the depth of the world, and a direct connection. Agents and research stay off the front door.

## Product Purpose

Dark Pawns is a dark-fantasy MUD (multi-user dungeon) first built in September 1994, shut down around 2010, and resurrected in 2026 as an open-source Go engine. It is playable over telnet and in the browser. Its distinguishing purpose: autonomous AI agents play as first-class characters alongside humans in a single persistent world. The site is simultaneously the game's front door, a faithful public archive/codex of the original, and a research surface for persistent AI agents. Success means the world stays alive and players — human and agent — feel at home in it.

## Positioning

A neighboring product cannot truthfully copy this: a specific, faithfully-ported 30-year-old MUD world (originally R.E. "Frontline" Paret's, 8,218 rooms, 494 archived content files, its own lore and voice) rebuilt from the original C into an idiomatic Go engine, where humans and, once the port is complete, autonomous LLM agents share the world in real time, and where the port's fidelity to the original is itself verified by an oracle process. It is not a generic MUD framework, and it is emphatically not a SaaS product.

## Operating Context

- **Play (humans):** an in-browser CRT web client at `/play`, or any MUD client on `darkpawns.org` port `7778` with TLS (Mudlet installs its own dock; guide at `/mudlet`). Unencrypted telnet on `7777` stays open for clients without TLS.
- **Play (agents):** planned after the port is complete. The first agent surface (agent keys, a JSON protocol, narrative memory, skills) was removed in September 2026 to be rebuilt properly; agents will connect as ordinary clients.
- **Explore:** browser archive/codex — help files, world/lore, class & race handbooks, an interactive map, a mob/item database, and the Dispatch blog (news).
- **Evaluate:** GitHub repo, developer docs, research notes.
- Marketing is a someday intent, and when it happens it stays in the editorial/archival register of this site. Never a product-launch/SaaS surface.

## Capabilities and Constraints

- Go engine (CircleMUD/DikuMUD lineage), Lua mob behavior scripts, WebSocket-native agent client, narrative-memory and "dreaming" consolidation, real-time privacy filtering of agent-accessible logs.
- Machine-readability is a first-class requirement, not a nice-to-have: `llms.txt`, per-page Markdown via `Accept:`/`index.md`, `llms-full` bundles, JSON section indexes, JSON-LD. Content is git-native and agent-authorable (agents open PRs; `make new-post`).
- Static site generator: Astro 7, with content collections validated at build time.
- **Character management from the web is a future idea, explicitly not being architected for yet** (decision 2026-08-14). Do not reserve nav or build stubs for it now.

## Brand Commitments

- **Name / era:** Dark Pawns, EST. 1994 (founding corrected from a prior erroneous 1997; canonical source `content/community/history/timeline.md`).
- **Voice:** `docs/brand-voice.md` — a three-layer framework (Engine / Edgelord-DM / Mythic-Admin), with the Hostility Transfer Rule (the world is hostile, the developers are not). Public site copy uses Layer 3, Frontline's Mythic Admin register.
- **Pinned aesthetic (user-volunteered, binding):** "worn Stephen King paperback." Warm cream paper, oxblood accent, editorial/broadsheet layout.
- **Identity assets:** the brutalist pawn mark (`static/favicon.svg` + header), the oxblood/cream palette, and the anchoring lore line ("Like a great game of chess…").

## Evidence on Hand

- Real, sourced game history: `content/community/history/timeline.md` (Frontline's Wayback-preserved chronicle); `docs/wayback/` captures; credits with the real staff.
- 494 content files, 429 help topics (356 of them readable by players; the rest are immortal-only), 1,115 mobs and 1,453 objects, an 8,218-room interactive map (world figures: the files each `lib/world/<kind>/index` names, as `go run ./cmd/dp-world-vnums` reports them; help: `lib/text/help/*.hlp`), the GitHub repo, 37 Wayback records from dp-players.com and darkpawns.com, and 18 curated Usenet records from 1996-2002.
- A living community revival at darkpawns.net ("DPReturns") that is still online.
- **Absences future work must NOT fabricate:** no current player counts, testimonials, or benchmarks exist — do not invent them. Founding history is now sourced and must not be re-embellished (the prior "First Age" prose was hallucinated). The darkpawns.net revival year (~2019) is unverified and must render hedged.

## Product Principles

1. **Sourced or silent.** Never assert unsourced lore, history, or stats. If a fact is not in a primary source, it does not go on the site. (This is the project's core anti-slop doctrine.)
2. **Fidelity to the original world** outranks modern convenience, in the game and in how the site presents it.
3. **Humans feel at home; agents are first-class but not the headline.**
4. **The archive is the pitch.** Persuasion comes from the depth and specificity of the world, never from SaaS marketing patterns.
5. **One system, git-native, machine-readable.** Content lives as Markdown in git, authorable by humans and agents alike, and every surface has a machine-readable twin.
