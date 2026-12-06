# The port-fidelity study: case study protocol

*Draft, Claude, 2026-12-06, for Zach. Not approved. Until Zach approves it, [`STUDY.md`](STUDY.md) governs and this file is a proposal.*

[`STUDY.md`](STUDY.md) says **what** we're studying: the research questions and the coding definitions. This file says **how**: what the case is, where the data comes from, how it's analyzed, what could make the conclusions wrong, and how the paper will be laid out. It follows Runeson and Höst, "Guidelines for conducting and reporting case study research in software engineering", *Empirical Software Engineering* 14(2), 2009 (doi:10.1007/s10664-008-9102-8). Their protocol and reporting outline give this file its sections. Once approved, this file becomes the paper's method section, and its validity section becomes the paper's threats to validity.

## 1. Why a case study

The guidelines define a case study as studying a contemporary phenomenon in its real context, where the phenomenon and the context can't be cleanly separated. That fits Dark Pawns. The migration wasn't an experiment: nothing was randomized, the tools changed as the work went on, and the people running it were also learning from it. A controlled experiment could isolate one variable, but not "what happens over eight months when agents port a real system against a running reference".

**Purpose.** The guidelines name four purposes: exploratory, descriptive, explanatory and improving. This study is mostly **descriptive** (RQ1, RQ2: what happened, what kinds of mistakes) and **exploratory** (RQ3: how the checking misled, a question without a settled theory). RQ4 leans **explanatory**, but section 7 explains why its claims stay descriptive.

## 2. The case

**Context.** A volunteer, open-source project with one human (Zach), who is not a professional programmer, directing a changing team of AI coding agents from several model makers. The system is Dark Pawns, a 1994 MUD on CircleMUD 3.0 (`src/config.c:249`). Its C source is 66 files; the port is about 165K lines of Go plus 196K lines of tests (AGENTS.md, measured 2026-11-05).

**The case.** The migration of Dark Pawns from C to Go, **from the first commit (`3e11aca83`, 2026-04-17) to the `v1.0.0` tag**. The tag is the case's end. Work after it is outside the case, except where section 4 says otherwise.

**Why this case (case selection).** It is a convenience case, chosen because we have it, and the paper says so. It is also an unusual one, and that's what makes it worth reporting: the original C still compiles and runs, so every claim of faithfulness could be checked against a live reference. Few migrations have that. The guidelines call a case like this *revelatory*: it shows something most projects can't observe. Here, that is how often the agents, the tests and the reference itself were wrong.

**Units of analysis.** This is a single case with several embedded units, each one the unit for one research question:

| Unit | Research question | Source |
|---|---|---|
| A claim of completion, and what disproved it | RQ1 | [`timeline/timeline.tsv`](../timeline/timeline.tsv) (PF-093) |
| A mistake an agent introduced | RQ2 | [`slop-track/slop.tsv`](slop-track/slop.tsv) |
| An incident where a check misled (groups A, B, C) | RQ3 | [`screening/register.tsv`](screening/register.tsv) (PF-094) |
| A process change: a rule amendment, a new check, playtesting | RQ4 | the amendment log in `docs/fidelity/RULEBOOK.md`, plus the timeline |

Package, agent, model and date are **attributes** of these units, not units in their own right. Comparisons across them stay descriptive (section 7).

## 3. Research questions

Unchanged from [`STUDY.md`](STUDY.md) (Zach, 2026-11-01), framed as an extension of Pan et al., "Lost in Translation" (ICSE 2024):

1. **Working vs faithful:** what did each claim of completion miss?
2. **The mistakes:** what kinds of mistakes did agents introduce, labelled with Pan et al.'s categories, and which are new since 2024?
3. **The checks:** how did the checking itself mislead?
4. **The fixes:** did each process change stop its class of mistake from recurring?

## 4. Data collection

**Most of this study looks back.** This protocol is dated 2026-12-06, near the end of the case, so most of its data already existed when the study was designed. The guidelines expect the protocol to come first. This study reverses that order, and the paper must say so plainly (section 7, reliability).

Some of the data was set up in advance, before its outcome was known. Those are the strongest pieces, and the paper should mark them:

| Set up in advance | What was fixed before the result | Evidence |
|---|---|---|
| Random mutation samples | the sample and the counting rule | PF-102, PF-117, PF-118; Round 4, PF-186 |
| The stopping rule | the targets for "done", set 2026-11-11, before the final measurement | [`frozen-lists-2026-11-11/`](../frozen-lists-2026-11-11/README.md) |
| Blind multi-model test audits | the brief, and written predictions before the frontier-model pass | [`../test-audit/pilot-combat/PREDICTIONS-sol.md`](../test-audit/pilot-combat/PREDICTIONS-sol.md), PF-103, PF-104 |
| Slop-track predictions | the expected categories, before coding | [`slop-track/predictions.md`](slop-track/predictions.md) |

**Sources.** The guidelines sort data by how close the researcher was to it:
- **first degree:** the researcher talks to the people involved;
- **second degree:** the researcher captures the work as it happens, without interacting;
- **third degree:** the researcher studies records that already exist.

| Degree | Source | Where |
|---|---|---|
| Third (records) | Git history (7,583 commits on `main` at 2026-12-06), PRs and reviews | the repository; `gh` |
| Third | Issue tracker | Linear (DP-*), GitHub issues |
| Third | The evidence ledger and field notes | `docs/research/EVIDENCE_LEDGER.tsv`, `docs/research/field-notes/` |
| Third | Rules and their amendment log | `docs/fidelity/RULEBOOK.md` |
| Third | Agent briefs and reports | `docs/briefs/`, PR descriptions |
| Second (captured) | Oracle census runs: both engines' transcripts, draw logs, manifests | `~/Archives/darkpawns/oracle-runs/` |
| Second | Agent play windows and the v1.0 gate window | `~/Archives/darkpawns/play-windows/` |
| Second | Agent session logs, for attribution | private; see section 8 |
| First (direct) | **Proposed:** one structured interview with Zach | not yet done; section 10 |
| First | **Proposed, with permission:** short written accounts from returning players | not yet done; section 8 |

**The snapshot.** At the `v1.0.0` tag, freeze the evidence: the repository at the tag, the ledger, the screening register, the timeline, the slop track, and the census and play-window summaries the results cite. Archive it with a DOI (Zenodo or similar), so the paper cites a fixed snapshot rather than a moving `main` (roadmap section 7).

## 5. Analysis

- **RQ1:** pair each "done" claim on the timeline with what later disproved it, and report the pairs, not a success rate. Read the stages as a pattern over time; the overlaps between stages are part of the finding (STUDY.md).
- **RQ2:** code each mistake with Pan et al.'s categories. Mistakes the taxonomy doesn't fit become candidate new categories, each with at least two examples, or they stay single cases. Report prevalence as **caught mistakes only**.
- **RQ3:** code each incident A, B, C or uncovered, using STUDY.md's definitions, which already govern. Report what the project noticed separately from what the audits found it missed (PF-095, PF-096); the gap between the two is a result.
- **RQ4:** for each process change, list the incidents of its class before and after it landed. Report "no recurrence observed in N later incidents of that class", not "the change caused the drop" (section 7, internal validity).
- **Numbers.** Descriptive only, except the pre-registered mutation samples, which report their stated interval (PF-186: 88 of 93, one-sided Wilson lower bound 85.5%). No significance tests on unrandomized comparisons.
- **A second coder.** A sample of the screening and slop-track records gets coded again, blind, by a second coder, and the paper reports the agreement (Cohen's kappa). The test-audit pilot already showed this works and what it costs (PF-103, PF-104). Who the second coder is, a person or a model, is a decision for Zach (section 10).

## 6. Triangulation: no claim rests on one source

The guidelines ask that important conclusions be confirmed more than one way. This case has unusually good material for that:

- **Data sources.** An incident counts as verified only when a ledger row ties it to a primary artifact: a commit, a run directory, a file and line. Agent prose and chat count as field notes until then (`docs/research/README.md`).
- **Observers.** Claude reviewed and re-ran every agent result before it counted. Three models audited tests blind. A returning player sensed a difference the checks hadn't measured, and the v1.0 gate window then found divergences of that kind (PF-201).
- **Methods.** Four kinds of check looked at the same port: the byte-and-draw census, random mutation samples, test audits, and lockstep agent play. Where they disagree, the paper reports the disagreement, for example a clean census beside a divergence that play found (PF-194).
- **Theory.** Pan et al.'s 2024 taxonomy is the outside lens for RQ2, so the categories weren't invented to fit this data.

**The chain of evidence.** Every sentence in the results cites a ledger ID, and every ledger ID cites a primary artifact at a recorded revision. Only `verified` rows can carry a result. `partially-verified` and `needs-verification` rows can appear only as open questions. That chain already exists: about 250 ledger rows at 2026-12-06, most of them verified.

## 7. Threats to validity

The guidelines use four aspects. These are the threats we already know about, each with what we do about it. The paper's version will be this section, updated.

**Construct validity: do we measure what we claim?**
- *"Faithful" is operationalized as byte and draw equality on the scenarios run.* What the scenarios don't reach goes unmeasured. **Mitigation:** report reach next to every fidelity claim (PF-188: 88.4% of C output segments), plus sensitivity, the share of random one-letter breaks the census catches (PF-186).
- *A mutation that gets caught stands in for "a real bug would get caught".* One-letter output breaks are not a random sample of real bugs. **Mitigation:** say what the sample is, and pair it with play-found divergences, which are real.
- *Prevalence counts caught mistakes only.* **Mitigation:** say so wherever a count appears (STUDY.md).

**Internal validity: could something else explain the result?**
- *Changes overlapped.* The oracle and the incident-taught rules arrived ten days apart; models, harnesses and agents changed throughout. **Mitigation:** no causal claims. RQ4 reports what was and wasn't seen after each change.
- *Tasks weren't randomized across agents.* Different agents got different kinds of work. **Mitigation:** attribution is descriptive only (STUDY.md), and the harness is named as a confound.
- *The checks changed during the case.* Later checks were stricter, so later stages find more. That is part of RQ1's story, not something to correct for, and the paper says so.

**External validity: how far does it generalize?**
- *One system, one human, one language pair, and a game with a runnable reference.* **Mitigation:** generalize analytically rather than statistically, to migrations where the old system can still run beside the new one. Describe the context fully (section 2) so readers can judge the fit to their own case.

**Reliability: would another researcher reach the same result?**
- *The researchers were participants.* Zach directed the migration and now studies it. Claude wrote the briefs, reviewed and merged the work, and kept the ledger, and Claude is itself one of the AI agents whose behavior the study describes. **Mitigation:** say this in the method section; rest results on the ledger and primary artifacts rather than on memory; have the second coder (section 5) be someone who didn't run the work; keep refuted claims and failed predictions in the record (STUDY.md rule).
- *The protocol came late* (section 4). **Mitigation:** date it, mark the parts set up in advance, and publish the frozen snapshot so others can re-run the analysis.
- *Evidence lives partly on one workstation* (oracle runs, play windows). **Mitigation:** the DOI snapshot includes the summaries and manifests the paper cites.

## 8. Ethics and privacy

- **Players** appear by handle only. Asking Egon and Lucci for permission is already a pending decision for Zach (STUDY.md). Any first-degree account from a player needs their explicit consent.
- **Agent session logs** can contain credentials and private material (memory: BRENDA69/OpenClaw logs). They are used for attribution only; they are never published, and the snapshot excludes them.
- **Player speech** in the decision log and research corpus is out of scope for this paper.
- **The outreach list and the NUC transcripts** stay private.

## 9. Reporting

The guidelines' linear-analytic structure for an academic report, mapped to what exists:

| Paper section | Built from |
|---|---|
| Title, abstract | written last |
| Introduction | the frame in STUDY.md: each check said done, and the next proved it wasn't |
| Related work | Pan et al.; the literature in Zach's Zotero library (every reference checked before use) |
| Case study design: questions, case, data, analysis, validity procedure | **this protocol** |
| Results, one per research question | RQ1 timeline; RQ2 slop track; RQ3 screening and audits; RQ4 amendment log; the v1.0 completion report for the final numbers |
| Threats to validity | section 7, updated |
| Conclusions, future work | the agents-playing-the-MUD paper is the future work |

**Other audiences.** The guidelines expect reports to be adapted to their readers. The blog post and the completion report are written for players and practitioners and lead with the numbers. They cite this study's evidence; they don't replace the paper. Tests never get their own section in either (roadmap section 7).

## 10. Decisions for Zach

1. **Case boundaries.** Start at the first commit (2026-04-17), end at the `v1.0.0` tag. Approve, or name different ends.
2. **The interview.** One structured interview with you, recorded and transcribed, about decisions the records don't explain (why a rule was added, what you believed at each "done"). It is cheap first-degree data and the paper's only firsthand view of the human side. Who asks the questions: Claude, from a written guide, or an outside researcher?
3. **The second coder.** A person (a future academic co-author would be ideal, roadmap section 7) or a model that didn't do the original coding. A person is stronger evidence; a model is available now.
4. **Player accounts.** Whether to ask returning players for short written accounts, which needs their consent.
5. **STUDY.md upkeep.** Its "Next steps" and "Done so far" date from 2026-11-01. Once you approve this protocol, Claude updates STUDY.md to point here and brings those sections current.

## Changes

- 2026-12-06: first draft (Claude).
