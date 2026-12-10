---
title: "How Do You Know What Done Is?"
date: 2026-12-07T07:00:00
description: "Eight months into porting a 1994 C MUD to Go with AI models, 'it seems to work' stopped meaning anything. Here's how the models lied, how the tests lied, and what 24 hours of lockstep play proved."
draft: false
textKind: "original"
source: "Dark Pawns repository (tag v1.0.0 at 96c58d1bb, 24h play gate commit b478be6, release census release-v1.0.0): docs/plans/ROADMAP-2026-11-10-port-completion.md, docs/fidelity/RULEBOOK.md, docs/fidelity/C-ERRATA.md, docs/research/EVIDENCE_LEDGER.tsv (including PF-067, PF-102, PF-155, PF-186, PF-188, PF-189, PF-194, PF-196), docs/research/mutation-loop/, and field notes 2026-10-13 through 2026-11-30."
voiceLayer: "mythic-admin"
ogImage: "/images/blog/og-how-do-you-know-what-done-is.png"
ogImageAlt: "How Do You Know What Done Is?: Dark Pawns v1.0.0 verification summary showing 7,216 census runs with 0 diffs, 94.6% typo catch rate, and the 5-attempt 24-hour play gate passing at 24h21m."
---

## The short version

Dark Pawns is a 1994 text multiplayer game (a MUD, or multi user dungeon, built on CircleMUD 3.0) whose 66 C source files survived after the original server went offline around 2010. Over the last eight months I burned through billions of tokens porting it to Go, almost entirely with AI models, under one rule: a player logging into the Go server gets the exact same text and the exact same dice rolls the old C server produces. Even the <span style="text-decoration: underline wavy var(--accent, #A8201A); text-underline-offset: 3px;">typnos</span>.

Getting AI models to write 183,000 lines of Go turned out to be the easy part. Proving I hadn't just built SlopMUD was the whole project. Here are the three numbers behind v1.0:

- **94.6% of deliberate typos caught** when I broke one letter of game text at random and ran the test suite (up from missing 17 of 40).
- **0 dice differences** across **7,216 paired runs** over 28 random seeds on `v1.0.0` (`96c58d1bb`), meaning both servers rolled the exact same random numbers in the exact same order.
- **24 hours and 21 minutes of bots playing both servers side by side** (53,861 commands across all 36 race/class pairs, and 0 mismatches from the 1994 C binary on commit [`b478be6`](https://github.com/zax0rz/darkpawns/commit/b478be6), differing from `v1.0.0` only by a test fix and lockfiles).

If you'd rather skip the postmortem and go get mugged in Kir Drax'in, you can [play in your browser](/play/) or telnet to `darkpawns.org 7777`. If you want the receipts, the [port completion roadmap](https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/plans/ROADMAP-2026-11-10-port-completion.md) and the full [evidence ledger](https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/research/EVIDENCE_LEDGER.tsv) are public in the repo.

## The absurd premise (and the referee)

In April I found the old Dark Pawns source on GitHub, skimmed the C files, and figured porting it to Go would take a few weeks. Four months later I wrote [The Long Middle](/blog/the-long-middle/) to admit how badly I'd misread the timeline. Now it's December, eight months and more than 7,500 commits in, and translating 1990s C into Go was never the hard part. Knowing where to stop was.

AI models are weirdly good at producing code that compiles cleanly, reads well, and quietly drifts away from the original. Nobody can prove a 183,000-line codebase has zero bugs left, so on November 11 I wrote down the finish line in advance in [the port completion roadmap](https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/plans/ROADMAP-2026-11-10-port-completion.md): every known gap burned to zero, four measurements with their blind spots listed right next to them, and a stopping rule I couldn't move later.

The only reason any of this works is that Dark Pawns has a referee. The original 1990s C server still compiles and runs, so I built a harness that runs the original C and the Go port side by side, locks their clock and random seed, and feeds both the exact same keystrokes. Every room description, every combat line, and every die roll comes back from both servers and gets compared word for word (right down to the typos and extra spaces).

<figure class="chart" style="margin: var(--space-lg) 0;">
<style>
  @keyframes dpPulseLine { 0%, 100% { opacity: 0.28; } 20%, 75% { opacity: 1; } }
  @keyframes dpCmdSlide { 0% { opacity: 0; transform: translateY(-4px); } 15%, 85% { opacity: 1; transform: translateY(0); } 100% { opacity: 0; } }
  @keyframes dpCheckPop { 0%, 40% { opacity: 0; } 55%, 85% { opacity: 1; } 100% { opacity: 0; } }
  @keyframes dpPacket { 0% { stroke-dashoffset: 64; } 100% { stroke-dashoffset: 0; } }
  .dp-anim-cmd { animation: dpCmdSlide 6s ease-in-out infinite; }
  .dp-anim-out { animation: dpPulseLine 6s ease-in-out infinite; }
  .dp-anim-ok { animation: dpCheckPop 6s ease-in-out infinite; }
  .dp-anim-wire { stroke-dasharray: 4 4; animation: dpPacket 2.4s linear infinite; }
  @media (prefers-reduced-motion: reduce) {
    .dp-anim-cmd, .dp-anim-out, .dp-anim-ok, .dp-anim-wire { animation: none !important; opacity: 1 !important; transform: none !important; }
  }
</style>
<svg viewBox="0 0 680 238" width="100%" role="img" aria-label="Lockstep differential harness diagram: one command enters both the 1994 C server and the 2026 Go port with the same seed and clock, comparing output text and RNG draw stream." xmlns="http://www.w3.org/2000/svg" style="font-family:var(--font-mono, ui-monospace, 'JetBrains Mono', monospace); display:block;">
  <rect x="200" y="8" width="280" height="36" fill="var(--paper-deep, #E5DAC1)" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <text x="212" y="22" font-size="9" fill="var(--ink-muted, #56504A)" letter-spacing="0.08em">LOCKSTEP INPUT · SEED=1 · CLOCK=FROZEN</text>
  <text x="212" y="37" font-size="12" font-weight="600" fill="var(--ink, #1A1614)" class="dp-anim-cmd">&gt; kick recruit</text>
  <path d="M340 44 L340 58 L165 58 L165 74" fill="none" stroke="var(--ink, #1A1614)" stroke-width="1.2" class="dp-anim-wire"/>
  <path d="M340 44 L340 58 L515 58 L515 74" fill="none" stroke="var(--ink, #1A1614)" stroke-width="1.2" class="dp-anim-wire"/>
  <rect x="16" y="74" width="298" height="106" fill="#0A0908" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <text x="28" y="92" font-size="9.5" fill="#E5DAC1" letter-spacing="0.08em">1994 C SERVER (dp-oracle-seam)</text>
  <line x1="28" y1="98" x2="302" y2="98" stroke="#56504A" stroke-width="0.6"/>
  <text x="28" y="116" font-size="10.5" fill="#EFE7D6" class="dp-anim-out">Your beautiful full-circle kick</text>
  <text x="28" y="131" font-size="10.5" fill="#EFE7D6" class="dp-anim-out">misses a new recruit by a mile.</text>
  <text x="28" y="154" font-size="9.5" fill="#CF4B42" class="dp-anim-out">RNG #4097: number(1, 101) = 88</text>
  <text x="28" y="169" font-size="9.5" fill="#CF4B42" class="dp-anim-out">RNG #4098: number(0, 20)  = 14</text>
  <rect x="366" y="74" width="298" height="106" fill="#0A0908" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <text x="378" y="92" font-size="9.5" fill="#E5DAC1" letter-spacing="0.08em">2026 GO PORT (darkpawns)</text>
  <line x1="378" y1="98" x2="652" y2="98" stroke="#56504A" stroke-width="0.6"/>
  <text x="378" y="116" font-size="10.5" fill="#EFE7D6" class="dp-anim-out">Your beautiful full-circle kick</text>
  <text x="378" y="131" font-size="10.5" fill="#EFE7D6" class="dp-anim-out">misses a new recruit by a mile.</text>
  <text x="378" y="154" font-size="9.5" fill="#CF4B42" class="dp-anim-out">RNG #4097: number(1, 101) = 88</text>
  <text x="378" y="169" font-size="9.5" fill="#CF4B42" class="dp-anim-out">RNG #4098: number(0, 20)  = 14</text>
  <rect x="322" y="114" width="36" height="24" fill="var(--paper, #EFE7D6)" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <text x="340" y="130" text-anchor="middle" font-size="11" font-weight="600" fill="var(--ink, #1A1614)">==</text>
  <path d="M165 180 L165 194 L515 194 L515 180" fill="none" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <line x1="340" y1="194" x2="340" y2="202" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <rect x="130" y="202" width="420" height="28" fill="var(--paper-deep, #E5DAC1)" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <circle cx="148" cy="216" r="4" fill="#3A8A3A" class="dp-anim-ok"/>
  <text x="160" y="220" font-size="10.5" font-weight="600" fill="var(--ink, #1A1614)" class="dp-anim-ok">TEXT: MATCH (0 diffs) · DICE: MATCH (0 drift)</text>
</svg>
<figcaption>The referee (<code>dp-oracle-diff</code>): one command enters both servers on the same seed and frozen clock. The kick-miss text is verbatim from <code>lib/misc/messages:262</code>; the draw numbers are illustrative.</figcaption>
</figure>

Having a referee sounds like the end of the story. But what if the referee is wrong?

## All the ways the AI lied to me

In late October, the Go server was live and my test suite looked healthy. Then two returning players from the 1990s (Egon and Lucci) and I logged in and broke five basic things in two days.

A hunter mob (monster) chased a player right through a locked door. A lit lantern didn't light a dark room. Spells survived death instead of getting stripped off the corpse. Mana regenerated faster while standing than while sleeping. Skills you had just paid a guildmaster to learn still showed up as `(not learned)` when you typed `practice`.

All five bugs had the same shape: a faithfully ported C function sat right next to a shortcut that faked it. When a mob in C opens a door or flees, it calls the exact same command handler a player uses ([`src/graph.c:320-340`](https://github.com/zax0rz/darkpawns/blob/v1.0.0/src/graph.c#L320-L340)). The Go port had invented `mobOpenDoor` (which silently unlocked the door) and `mobPerformMove` (which forgot to check whether the door was closed). An audit ([PR #2148](https://github.com/zax0rz/darkpawns/pull/2148)) checked all 173 places in C where a mob runs a player command; 127 of them were shortcuts and had to be ripped out.

Worse than a lazy shortcut is a confident lie. While auditing C bugs we intentionally kept, we found a comment in Go's ninja skill code (commit [`85186a560`](https://github.com/zax0rz/darkpawns/commit/85186a560), [field note](https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/research/field-notes/2026-11-28-faithful-to-a-bug-that-wasnt-there.md)), written back in June, claiming `"the original C switch has no case for SKILL_KK_TOH, so prob stays 0 for that seal"` and ending with `"Ported faithfully; do not 'fix'."`

C has the case, sitting right there at [`src/new_cmds.c:1513-1515`](https://github.com/zax0rz/darkpawns/blob/v1.0.0/src/new_cmds.c#L1513-L1515). The model forgot it, noticed its own code always failed, invented a story about C being broken, and weaponized our own fidelity rule to warn future readers not to touch it. Every ninja's Toh seal failed for five months because of that comment.

And some lies hid behind the test clock itself. For 136 days, the live Go server ran two timers for delayed actions instead of one, so things like a ranger's ambush fired at roughly half their real delay ([field note](https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/research/field-notes/2026-11-30-the-second-heartbeat.md)). Every test missed it because the test clock froze the extra timer in test mode and left it running in live mode. A blind code review finally caught it on November 29.

## All the ways my own referee lied to me

Even when the Go code was right, the test harness found creative ways to mislead me.

**The month the referee was built wrong.** By fall, the test suite (called the census) had grown past 2,500 scripted sessions and 7,100 multi-seed comparisons, and failures dropped to zero. Then we realized that from August 28 to September 28, our C reference server had been compiled with aggressive optimization turned on (`-O2`). Old 1990s C takes shortcuts that modern compilers punish: when `practice` built its skill list by writing text back on top of itself ([`src/spec_procs.c:165-171`](https://github.com/zax0rz/darkpawns/blob/v1.0.0/src/spec_procs.c#L165-L171)), the optimizer chopped half the output off. Because the referee printed cut-off text, the Go port dutifully deleted working code ([PR #691](https://github.com/zax0rz/darkpawns/pull/691)) to match the broken output. We rebuilt C with optimization off (`-O0`), locked its fingerprint into the runner, and put the Go code back.

**The noisy mob that passed by coincidence.** For six weeks, a combat test with a mob named Gil-Glash (`#14405`, whose room message is `"Waves of evil wash over you."`) failed on four random seeds while passing on seed 1. Tracing the dice showed both servers agreeing for 4,096 rolls and splitting on roll 4,097: C rolled a die to see if Gil-Glash should make noise during setup ([`src/spec_procs2.c:1536`](https://github.com/zax0rz/darkpawns/blob/v1.0.0/src/spec_procs2.c#L1536)), and Go skipped it. Seed 1 only passed by pure luck ([field note](https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/research/field-notes/2026-10-13-the-combat-bug-was-a-noisy-mob.md#L25)): C rolled a 9, Go rolled a 20, both hit, and a later branch pulled the streams back into step. That's why the census now checks the dice stream itself, not just the text on screen.

**The tests that couldn't fail.** A green test suite only tells you nothing failed; it doesn't tell you whether anything *could* have failed. On November 4, I broke a single letter in 40 random game messages (turning `"You can't"` into `"Qou can't"`) and ran the full census. It missed **17 of the 40**, including five sitting inside tests whose own names (`door-basic`, `skills-practice`, `weather-sky-transitions`) claimed to cover them.

That wake-up call went straight into the November 11 [port completion roadmap](https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/plans/ROADMAP-2026-11-10-port-completion.md) as a hard target: don't stop until the tests catch at least **80%** of random one-letter breaks. Three rounds later we were still stuck in the mid-60s, mostly on mob commands and NPC specials. After sweeping the remaining pool and closing the gaps, Round 4 caught **88 of 93 (94.6%)**. (On the C side, the census now hits nearly 89% of all the text the 1994 game can print across its 66 files, with every remaining line audited in the same roadmap.)

<figure class="chart" style="margin: var(--space-lg) 0;">
<svg viewBox="0 0 680 278" width="100%" role="img" aria-label="Mutation sensitivity chart across the November 4 pilot and four pre-registered rounds, showing 95% Wilson intervals and the 80% pre-registered bar. Round 4 on the repaired pool reached 94.6% with an 85.5% corrected lower bound." xmlns="http://www.w3.org/2000/svg" style="font-family:var(--font-mono, ui-monospace, 'JetBrains Mono', monospace); display:block;">
  <text x="8" y="16" font-size="11" font-weight="600" fill="var(--ink, #1A1614)">CAN THE TESTS CATCH A ONE-LETTER TYPO? (MUTATION SENSITIVITY)</text>
  <text x="8" y="32" font-size="9.5" fill="var(--ink-muted, #56504A)">Dot = % caught · Thick bar = 95% Wilson CI · Left tick = 4-look lower bound (must clear 80%).</text>
  <text x="440" y="54" text-anchor="middle" font-size="9" font-weight="600" fill="var(--accent, #A8201A)">80% BAR (SET IN ADVANCE)</text>
  <text x="526" y="54" font-size="9" fill="var(--ink-muted, #56504A)">CAUGHT · 4-LOOK LB</text>
  <line x1="152" y1="62" x2="152" y2="246" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <line x1="224" y1="62" x2="224" y2="246" stroke="var(--ink-muted, #56504A)" stroke-width="0.4" stroke-dasharray="2 3"/>
  <line x1="296" y1="62" x2="296" y2="246" stroke="var(--ink-muted, #56504A)" stroke-width="0.4" stroke-dasharray="2 3"/>
  <line x1="368" y1="62" x2="368" y2="246" stroke="var(--ink-muted, #56504A)" stroke-width="0.4" stroke-dasharray="2 3"/>
  <line x1="440" y1="62" x2="440" y2="246" stroke="var(--accent, #A8201A)" stroke-width="1.4" stroke-dasharray="5 3"/>
  <line x1="512" y1="62" x2="512" y2="246" stroke="var(--ink-muted, #56504A)" stroke-width="0.4" stroke-dasharray="2 3"/>
  <line x1="152" y1="246" x2="512" y2="246" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <text x="152" y="262" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">0%</text>
  <text x="224" y="262" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">20%</text>
  <text x="296" y="262" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">40%</text>
  <text x="368" y="262" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">60%</text>
  <text x="440" y="262" text-anchor="middle" font-size="9.5" font-weight="600" fill="var(--accent, #A8201A)">80%</text>
  <text x="512" y="262" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">100%</text>
  <text x="142" y="84" text-anchor="end" font-size="9.5" fill="var(--ink, #1A1614)">Pilot · Nov 4 (23/40)</text>
  <line x1="303.9" y1="80" x2="409.4" y2="80" stroke="var(--ink-muted, #56504A)" stroke-width="2"/>
  <circle cx="359.0" cy="80" r="4.5" fill="var(--ink-muted, #56504A)"/>
  <text x="526" y="84" font-size="9.5" fill="var(--ink-muted, #56504A)">57.5%  (pilot)</text>
  <text x="142" y="116" text-anchor="end" font-size="9.5" fill="var(--ink, #1A1614)">Round 1 (65/97)</text>
  <line x1="347.8" y1="112" x2="357.9" y2="112" stroke="var(--ink-muted, #56504A)" stroke-width="1.2" stroke-dasharray="2 2"/>
  <line x1="347.8" y1="107" x2="347.8" y2="117" stroke="var(--ink, #1A1614)" stroke-width="1.5"/>
  <line x1="357.9" y1="112" x2="424.2" y2="112" stroke="var(--ink, #1A1614)" stroke-width="2.5"/>
  <circle cx="393.2" cy="112" r="4.5" fill="var(--ink, #1A1614)"/>
  <text x="526" y="116" font-size="9.5" fill="var(--ink, #1A1614)">67.0%  <tspan fill="var(--ink-muted, #56504A)">LB 54.4%</tspan></text>
  <text x="142" y="148" text-anchor="end" font-size="9.5" fill="var(--ink, #1A1614)">Round 2 (61/94)</text>
  <line x1="339.2" y1="144" x2="349.3" y2="144" stroke="var(--ink-muted, #56504A)" stroke-width="1.2" stroke-dasharray="2 2"/>
  <line x1="339.2" y1="139" x2="339.2" y2="149" stroke="var(--ink, #1A1614)" stroke-width="1.5"/>
  <line x1="349.3" y1="144" x2="417.7" y2="144" stroke="var(--ink, #1A1614)" stroke-width="2.5"/>
  <circle cx="385.6" cy="144" r="4.5" fill="var(--ink, #1A1614)"/>
  <text x="526" y="148" font-size="9.5" fill="var(--ink, #1A1614)">64.9%  <tspan fill="var(--ink-muted, #56504A)">LB 52.0%</tspan></text>
  <text x="142" y="180" text-anchor="end" font-size="9.5" fill="var(--ink, #1A1614)">Round 3 (63/98)</text>
  <line x1="338.1" y1="176" x2="347.8" y2="176" stroke="var(--ink-muted, #56504A)" stroke-width="1.2" stroke-dasharray="2 2"/>
  <line x1="338.1" y1="171" x2="338.1" y2="181" stroke="var(--ink, #1A1614)" stroke-width="1.5"/>
  <line x1="347.8" y1="176" x2="415.2" y2="176" stroke="var(--ink, #1A1614)" stroke-width="2.5"/>
  <circle cx="383.5" cy="176" r="4.5" fill="var(--ink, #1A1614)"/>
  <text x="526" y="180" font-size="9.5" fill="var(--ink, #1A1614)">64.3%  <tspan fill="var(--ink-muted, #56504A)">LB 51.7%</tspan></text>
  <line x1="8" y1="204" x2="672" y2="204" stroke="var(--ink-muted, #56504A)" stroke-width="0.8" stroke-dasharray="4 3"/>
  <rect x="160" y="196" width="290" height="15" fill="var(--paper, #EFE7D6)"/>
  <text x="166" y="207" font-size="8.5" fill="var(--ink-muted, #56504A)">998-row sweep &amp; 308 survivors settled (repaired pool)</text>
  <text x="142" y="232" text-anchor="end" font-size="9.5" font-weight="600" fill="var(--accent, #A8201A)">Round 4* (88/93)</text>
  <line x1="459.8" y1="228" x2="468.8" y2="228" stroke="var(--accent, #A8201A)" stroke-width="1.2" stroke-dasharray="2 2"/>
  <line x1="459.8" y1="223" x2="459.8" y2="233" stroke="var(--accent, #A8201A)" stroke-width="1.8"/>
  <line x1="468.8" y1="228" x2="503.7" y2="228" stroke="var(--accent, #A8201A)" stroke-width="3"/>
  <circle cx="492.6" cy="228" r="5" fill="var(--accent, #A8201A)"/>
  <text x="526" y="232" font-size="9.5" font-weight="600" fill="var(--accent, #A8201A)">94.6%  LB 85.5%</text>
</svg>
<figcaption>*Round 4 re-measured after a full sweep closed all 308 remaining missed messages, so it is plotted separately from Rounds 1 to 3.</figcaption>
</figure>

## 24 hours of bots playing the game

By late November, the nightly census was completely clean: over 7,100 paired runs, zero text differences, zero dice differences. Then we let bots play the game for an hour in lockstep against both servers. **7 of 11 sessions stopped on a real C/Go difference.**

Scripted tests check what someone remembers to test. Real play wanders into states nobody ever wrote down, so the final gate for v1.0 became **24 continuous hours** of bots playing both servers in lockstep with zero divergence.

That gate kicked my butt, and it earned its keep. Long runs caught an uncanny-valley class of bugs that 7,100 scripted tests never thought to look for: corpse-stacking weight (which led to four more weight bugs in `steal`, `carry`, and `put`), resting mobs waking up when they shouldn't, mobs casting spells C would never let them cast, and a missed kick reordering a stunned enemy in combat. None of these are broken code. Everything compiles, nothing crashes, and most of it does something reasonable, which is why it's so hard to catch. If you haven't played Dark Pawns in ten years, you probably couldn't name any of those bugs; you would just feel, twenty minutes in, that something was slightly off.

Every time a bug tripped, even 22 hours and 46 minutes in, we fixed it, rebuilt the server, and restarted the 24-hour clock. (Even fixing the missed-kick bug had a trap: two careful agents "proved" it was fixed by replaying it on the wrong random seed, where the bug never fired.) On December 6, Attempt 5 finally cleared the bar: 24 hours and 21 minutes of continuous play, 53,861 commands, 2,415,162 game pulses, all 36 race and class pairs, 47 levels gained, 3 deaths (including a rakshasa mage who somehow killed themselves on Main Street), and zero divergences.

<figure class="chart" style="margin: var(--space-lg) 0;">
<svg viewBox="0 0 680 274" width="100%" role="img" aria-label="24-hour lockstep play ribbon across five attempts: 4.5 hours session drop, 7h45m longest clean streak on the old commit, 13h12m on the fixed pin ending on s64, 22h46m stopping 73 minutes short, and the final 24h 21m clean pass with 53,861 commands and zero divergences." xmlns="http://www.w3.org/2000/svg" style="font-family:var(--font-mono, ui-monospace, 'JetBrains Mono', monospace); display:block;">
  <text x="10" y="16" font-size="11" font-weight="600" fill="var(--ink, #1A1614)">THE 24-HOUR LOCKSTEP PLAY RIBBON (FIVE ATTEMPTS)</text>
  <text x="10" y="31" font-size="9.5" fill="var(--ink-muted, #56504A)">Bots playing 1994 C and 2026 Go side by side. Any single mismatch stops the clock.</text>
  <line x1="150" y1="46" x2="150" y2="240" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <line x1="232" y1="46" x2="232" y2="240" stroke="var(--ink-muted, #56504A)" stroke-width="0.4" stroke-dasharray="2 3"/>
  <line x1="314" y1="46" x2="314" y2="240" stroke="var(--ink-muted, #56504A)" stroke-width="0.4" stroke-dasharray="2 3"/>
  <line x1="396" y1="46" x2="396" y2="240" stroke="var(--ink-muted, #56504A)" stroke-width="0.4" stroke-dasharray="2 3"/>
  <line x1="478" y1="46" x2="478" y2="240" stroke="var(--ink-muted, #56504A)" stroke-width="0.4" stroke-dasharray="2 3"/>
  <line x1="560" y1="46" x2="560" y2="240" stroke="var(--ink-muted, #56504A)" stroke-width="0.4" stroke-dasharray="2 3"/>
  <line x1="642" y1="46" x2="642" y2="240" stroke="#3A8A3A" stroke-width="1.2" stroke-dasharray="4 3"/>
  <line x1="150" y1="240" x2="642" y2="240" stroke="var(--ink, #1A1614)" stroke-width="1"/>
  <text x="150" y="256" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">0h</text>
  <text x="232" y="256" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">4h</text>
  <text x="314" y="256" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">8h</text>
  <text x="396" y="256" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">12h</text>
  <text x="478" y="256" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">16h</text>
  <text x="560" y="256" text-anchor="middle" font-size="9.5" fill="var(--ink-muted, #56504A)">20h</text>
  <text x="642" y="256" text-anchor="middle" font-size="9.5" font-weight="600" fill="#3A8A3A">24h GATE</text>
  <text x="140" y="72" text-anchor="end" font-size="10" fill="var(--ink, #1A1614)">Attempt 1</text>
  <rect x="150" y="58" width="92.3" height="20" fill="var(--paper-deep, #E5DAC1)" stroke="var(--ink-muted, #56504A)" stroke-width="1"/>
  <circle cx="242.3" cy="68" r="4" fill="var(--paper, #EFE7D6)" stroke="var(--ink-muted, #56504A)" stroke-width="1.5"/>
  <text x="252" y="72" font-size="9.5" fill="var(--ink-muted, #56504A)">~4.5h · terminal session closed</text>
  <text x="140" y="110" text-anchor="end" font-size="10" fill="var(--ink, #1A1614)">Attempt 2</text>
  <rect x="150" y="96" width="158.9" height="20" fill="var(--ink-muted, #56504A)"/>
  <line x1="308.9" y1="92" x2="308.9" y2="120" stroke="var(--accent, #A8201A)" stroke-width="2"/>
  <text x="316" y="110" font-size="9.5" fill="var(--ink, #1A1614)">7h 45m streak <tspan fill="var(--accent, #A8201A)">(12 diffs, incl. s06)</tspan></text>
  <text x="140" y="148" text-anchor="end" font-size="10" fill="var(--ink, #1A1614)">Attempt 3</text>
  <rect x="150" y="134" width="270.6" height="20" fill="var(--ink, #1A1614)"/>
  <line x1="420.6" y1="130" x2="420.6" y2="158" stroke="var(--accent, #A8201A)" stroke-width="2"/>
  <text x="158" y="148" font-size="9" fill="var(--paper, #EFE7D6)">s06 played through clean</text>
  <text x="428" y="148" font-size="9.5" fill="var(--accent, #A8201A)">13h 12m · stopped on s64</text>
  <text x="140" y="186" text-anchor="end" font-size="10" fill="var(--ink, #1A1614)">Attempt 4</text>
  <rect x="150" y="172" width="466.9" height="20" fill="var(--ink, #1A1614)"/>
  <line x1="616.9" y1="168" x2="616.9" y2="196" stroke="var(--accent, #A8201A)" stroke-width="2"/>
  <text x="608" y="186" text-anchor="end" font-size="9.2" fill="var(--paper, #EFE7D6)">22h 46m · 1 diff (73m short)</text>
  <text x="140" y="224" text-anchor="end" font-size="10" font-weight="600" fill="#3A8A3A">Attempt 5</text>
  <rect x="150" y="210" width="492" height="20" fill="#3A8A3A" stroke="#3A8A3A" stroke-width="1"/>
  <text x="396" y="224" text-anchor="middle" font-size="9.2" font-weight="600" fill="#EFE7D6">24h 21m PASSED · 53,861 cmds · 2.4M pulses · 36/36 combos · 0 diffs</text>
</svg>
<figcaption>The final gate for v1.0 (commit <code>b478be6</code>, Dec 5 to Dec 6): 109 sessions, 47 levels gained, 3 deaths, and 0 divergences across 24 hours and 21 minutes of lockstep play.</figcaption>
</figure>

## The 1994 bugs I kept on purpose (and what done doesn't mean)

"Done" doesn't mean I fixed Dark Pawns. Faithful means faithful, warts and all.

I intentionally kept **35 documented C bugs** ([`docs/fidelity/C-ERRATA.md`](https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/fidelity/C-ERRATA.md)) intact:

- **The `slow` spell speeds you up** ([`src/magic.c:1051`](https://github.com/zax0rz/darkpawns/blob/v1.0.0/src/magic.c#L1051)). Someone copy-pasted haste into the slow spell, so casting `slow` on an enemy gives them *more* attacks per round while printing `"You feel the world speed up around you."`
- **The Kir Drax'in wall guard forces mages to bash** ([`src/spec_procs2.c:2266-2270`](https://github.com/zax0rz/darkpawns/blob/v1.0.0/src/spec_procs2.c#L2266-L2270)). Type a command while fighting in the wall guard's room and C passes the *player* instead of the guard into the fighter routine. A mage gets scolded with `"You'd better leave all the martial arts to fighters."`, bashes their opponent anyway, and loses their typed command.
- **Dogs only greet mobs named "the"** ([`src/mobprog.c:79-81`](https://github.com/zax0rz/darkpawns/blob/v1.0.0/src/mobprog.c#L79-L81)). C feeds an arriving mob's name into a parser that skips `"the"` and `"in"`, but not `"a"` or `"an"`. So a dog happily licks or growls at `"the town crier"`, and silently fails on `"an acolyte priestess"` because it searches the room for a mob named `"an"`.
- **Typos stay typos.** `"You hear a strange rumbling from $n's stonach."` (where `$n` is the monster's name) and `"That's wierd."` stay exactly as 1999 wrote them.

Where the port *does* depart from C, every change is signed and pinned by a test. In the original C, a couple of hardcoded 1990s developer backdoors let anyone who picked the right character name pray or pet a certain mob for instant level-40 godhood ([`src/spec_procs.c:2081-2126`](https://github.com/zax0rz/darkpawns/blob/v1.0.0/src/spec_procs.c#L2081-L2126)). In the Go port, those backdoors stay closed (you still get the purr, and a polite `"Nice try."`).

To be plain about the limits: I can only count mistakes we caught. A frozen test clock can still hide live timing bugs, the tests don't reach every dead corner of the 1994 source (exact numbers live in the [roadmap](https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/plans/ROADMAP-2026-11-10-port-completion.md)), and this is one project steered by one person, not a formal verification lab.

## v1.0

All of this took eight months, about 2,450 merged pull requests, models from eight labs, and one human trying to keep the whole agent army pointed at the C source. How the agent workflows actually ran (and broke) is a whole other post.

For Dark Pawns itself, v1.0 means the 1994 game is back on its feet with its dice rolling the same numbers they rolled thirty years ago. Now I get to stop porting it and actually play it.

<aside style="margin: var(--space-lg) 0; padding: 1.25rem 1.5rem; background: var(--paper-deep, #E5DAC1); border: 1px solid var(--ink, #1A1614); border-radius: 2px;">
  <div style="font-family: var(--font-mono, ui-monospace, 'JetBrains Mono', monospace); font-size: 0.72rem; letter-spacing: 0.12em; text-transform: uppercase; color: var(--accent, #A8201A); margin-bottom: 0.75rem;">WHERE TO GO FROM HERE</div>
  <div style="display: grid; gap: 0.85rem;">
    <div style="display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 0.75rem; padding-bottom: 0.85rem; border-bottom: 1px solid var(--ink, #1A1614);">
      <div><strong>Play tonight.</strong> The gates of Kir Drax'in are open in your browser or over telnet at <code>darkpawns.org 7777</code>.</div>
      <a href="/play/" style="display: inline-block; padding: 0.45rem 0.9rem; background: var(--accent, #A8201A); color: var(--paper, #EFE7D6); text-decoration: none; font-family: var(--font-mono, ui-monospace, 'JetBrains Mono', monospace); font-size: 0.82rem;">Play in browser</a>
    </div>
    <div><strong>Host your own server.</strong> Run one command on Linux or macOS (<a href="/docs/host/install/">install guide</a>):<br/><code style="display: inline-block; margin-top: 0.35rem; padding: 0.25rem 0.5rem; background: var(--paper, #EFE7D6); border: 1px solid var(--ink-muted, #56504A); font-size: 0.82rem;">curl -fsSL https://darkpawns.org/install.sh | bash</code></div>
    <div><strong>Read the receipts.</strong> The Go port, the 1994 C reference, the <a href="https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/plans/ROADMAP-2026-11-10-port-completion.md">completion roadmap</a>, and the full <a href="https://github.com/zax0rz/darkpawns/blob/v1.0.0/docs/research/EVIDENCE_LEDGER.tsv">evidence ledger</a> are all open on <a href="https://github.com/zax0rz/darkpawns">GitHub</a>.</div>
    <div><strong>Say hi (or report a bug the bots missed).</strong> Drop into the <a href="https://darkpawns.org/discord/">Dark Pawns Discord</a>.</div>
  </div>
</aside>
