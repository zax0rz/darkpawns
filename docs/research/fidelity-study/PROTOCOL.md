# The port-fidelity study: case study protocol

*Written by Claude, 2026-12-06. **Approved by Zach 2026-12-09.** [`STUDY.md`](STUDY.md) and this file now govern the study together: STUDY.md for the questions and coding definitions, this file for method. Changes to either go to Zach and are logged here.*

[`STUDY.md`](STUDY.md) says **what** we're studying: the research questions and the coding definitions. This file says **how**: what the case is, where the data comes from, how it's analyzed, what could make the conclusions wrong, and how the paper will be laid out.

It follows Runeson and Höst, "Guidelines for conducting and reporting case study research in software engineering", *Empirical Software Engineering* 14(2):131–164, 2009 (doi:10.1007/s10664-008-9102-8), cited below as **R&H** with page numbers. Their plan elements (p. 139), ethics factors (p. 142), validity aspects (pp. 153–154) and reporting structure (Table 9, p. 157) give this file its sections. Their researcher's checklist (Appendix A, items 1–38) is the review list for this protocol; section 11 maps the reader's checklist (Appendix B) to this file.

R&H treat a protocol as a living document, kept under version control, that also logs changes to the plan (p. 141). This file is that log: every change goes in *Changes* at the end, and git keeps each version.

Once approved, this file becomes the paper's *case study design* section, and section 7 becomes the core of its validity evaluation.

## 1. Why a case study

R&H define a case study as an empirical method for investigating contemporary phenomena in their context, often where the boundary between phenomenon and context is unclear and there's no experimental control (p. 134). That fits Dark Pawns. The migration wasn't an experiment: nothing was randomized, the tools changed as the work went on, and the people running it were learning from it. A controlled experiment could isolate one variable, but not "what happens over eight months when agents port a real system against a running reference".

**Purpose.** R&H, after Robson, name four purposes: exploratory, descriptive, explanatory and improving (p. 135). This study is mostly **descriptive** (RQ1, RQ2: what happened, what kinds of mistakes) and **exploratory** (RQ3: how the checking misled, a question without a settled theory). RQ4 leans **explanatory**, but section 7 explains why its claims stay descriptive.

**Design.** A case study is a *flexible* design: the plan may change as the study goes, within limits (p. 136). R&H also warn that if the objectives change, it becomes a new case study (p. 138). Our research questions were set on 2026-11-01, more than six months into the case. Section 7 (reliability) treats that as a threat; it isn't hidden.

## 2. The plan elements (R&H p. 139, after Robson)

| Element | This study |
|---|---|
| **Objective** | Describe how an agent-driven migration's checking said "done" when it wasn't, what agents got wrong, and what exposed it. Mostly descriptive and exploratory (section 1). |
| **The case** | The Dark Pawns C-to-Go migration, from the first commit to the `v1.0.0` tag (section 3). |
| **Theory (frame of reference)** | Pan et al., "Lost in Translation" (ICSE 2024): its research questions and its taxonomy of translation bugs. Differential testing, which the oracle is an instance of. And, as R&H allow when theory is thin (p. 140), the viewpoint and background of the researchers, stated in section 7. |
| **Research questions** | The four in STUDY.md (section 4). |
| **Methods** | Mostly archival and captured data, plus one proposed interview (section 5). |
| **Selection strategy** | Records chosen per research question from the sources in section 5. The units are listed in section 3. |

## 3. The case

**Context.** A volunteer, open-source project with one human (Zach), who isn't a professional programmer, directing a changing team of AI coding agents from several model makers. The system is Dark Pawns, a 1994 MUD on CircleMUD 3.0 (`src/config.c:249`). Its C source is 66 files; the port is about 165K lines of Go plus 196K lines of tests (AGENTS.md, measured 2026-11-05).

**The case** is the migration of Dark Pawns from C to Go, **from the first commit (`3e11aca83`, 2026-04-17) to the `v1.0.0` tag**. The tag is the case's end. Work after it is outside the case, except where section 5 says otherwise.

**Why this case (case selection).** R&H note that many cases are, in practice, chosen by availability (p. 140). This one was, and the paper says so. They also name *revelatory* cases among the reasons to choose one (p. 140), and this case is revelatory: the original C still compiles and runs, so every claim of faithfulness could be checked against a live reference. Few migrations have that. It shows how often the agents, the tests and the reference itself were wrong, which most projects can't observe.

**Units of analysis.** This is an *embedded* single case: one case, studied through several units (R&H Fig. 1, p. 139). Each unit serves one research question:

| Unit | Research question | Source |
|---|---|---|
| A claim of completion, and what disproved it | RQ1 | [`timeline/timeline.tsv`](../timeline/timeline.tsv) (PF-093) |
| A mistake an agent introduced | RQ2 | [`slop-track/slop.tsv`](slop-track/slop.tsv) |
| An incident where a check misled (groups A, B, C) | RQ3 | [`screening/register.tsv`](screening/register.tsv) (PF-094) |
| A process change: a rule amendment, a new check, playtesting | RQ4 | the amendment log in `docs/fidelity/RULEBOOK.md`, plus the timeline |

Package, agent, model and date are **attributes** of these units, not units in their own right. Comparisons across them stay descriptive (section 7).

## 4. Research questions

Unchanged from [`STUDY.md`](STUDY.md) (Zach, 2026-11-01), framed as an extension of Pan et al.:

1. **Working vs faithful:** what did each claim of completion miss?
2. **The mistakes:** what kinds of mistakes did agents introduce, labelled with Pan et al.'s categories, and which are new since 2024?
3. **The checks:** how did the checking itself mislead?
4. **The fixes:** did each process change stop its class of mistake from recurring?

## 5. Data collection

**Most of this study looks back.** This protocol is dated 2026-12-06, near the end of the case, so most of its data already existed when the study was designed. R&H expect the protocol and research questions to come first (pp. 137–138). This study reverses that order, and the paper must say so plainly (section 7, reliability).

Some of the data was set up in advance, before its outcome was known. Those are the strongest pieces, and the paper should mark them:

| Set up in advance | What was fixed before the result | Evidence |
|---|---|---|
| Random mutation samples | the sample and the counting rule | PF-102, PF-117, PF-118; Round 4, PF-186 |
| The stopping rule | the targets for "done", set 2026-11-11, before the final measurement | [`frozen-lists-2026-11-11/`](../frozen-lists-2026-11-11/README.md) |
| Blind multi-model test audits | the brief, and written predictions before the frontier-model pass | [`../test-audit/pilot-combat/PREDICTIONS-sol.md`](../test-audit/pilot-combat/PREDICTIONS-sol.md), PF-103, PF-104 |
| Slop-track predictions | the expected categories, before coding | [`slop-track/predictions.md`](slop-track/predictions.md) |

**Sources, by degree.** R&H, after Lethbridge et al., sort data collection into three degrees (pp. 144–145):
- **first degree:** the researcher is in direct contact with the subjects (interviews, think-aloud);
- **second degree:** the researcher collects raw data directly but without interacting (tool instrumentation, recording);
- **third degree:** independent analysis of artifacts that already exist.

They warn that third-degree data was recorded for another purpose, so its quality and completeness can't be assumed (p. 145, p. 148). Most of this study is third degree. The project captured some data with research already in mind, and that counts as second degree.

| Degree | Source | Where |
|---|---|---|
| Third (made for the project) | Git history (7,583 commits on `main` at 2026-12-06), PRs and reviews | the repository; `gh` |
| Third | Issue tracker | Linear (DP-*), GitHub issues |
| Third | Rules and their amendment log | `docs/fidelity/RULEBOOK.md` |
| Third | Agent briefs and reports | `docs/briefs/`, PR descriptions |
| Third | Oracle census runs: both engines' transcripts, draw logs, manifests | `~/Archives/darkpawns/oracle-runs/` |
| Third | Agent session logs, for attribution only | private; see section 8 |
| Second (captured with research in mind) | The evidence ledger and field notes, kept as research records since 2026-05 | `docs/research/EVIDENCE_LEDGER.tsv`, `docs/research/field-notes/` |
| Second | Pre-registered mutation samples, blind test audits, the timeline and screening work | `docs/research/` (paths above) |
| Second | Agent play windows, including the v1.0 gate window | `~/Archives/darkpawns/play-windows/` |
| First (direct) | **Approved 2026-12-09:** one semi-structured interview with Zach | not yet done; section 10 |
| First | **Approved 2026-12-09, with consent:** short written accounts from returning players | not yet done; section 8 |

**The interview** follows R&H's guidance (pp. 145–147): semi-structured, with a written guide built from the research questions; recorded and transcribed; and the transcript sent back to Zach to correct before it's analyzed. Its job is what the records can't show: why a rule was added, and what Zach believed at each "done".

**Who interviews.** Claude writes the guide but doesn't ask the questions, because Claude helped make many of the decisions the interview asks about. An outside software engineer asks them if Zach finds one in time; otherwise a model from another lab does (Zach suggested Neon, Google's Gemini 4 Neon). Neon is also a study subject: it ran many of the port's jobs. So it gets a fresh session with only the guide and no project memory, and it may follow up on Zach's answers but not argue with them. The paper names the interviewer and this limit.

**Player accounts.** Returning players (Egon, Lucci, and any others who come forward) are asked for a short written account of how the Go port compares with the game they remember. Each account needs the player's explicit consent, is cited by handle only, and goes back to its author before it's used (section 8).

**The snapshot.** At the `v1.0.0` tag, freeze the evidence: the repository at the tag, the ledger, the screening register, the timeline, the slop track, and the census and play-window summaries the results cite. Archive it with a DOI (Zenodo or similar), so the paper cites a fixed snapshot rather than a moving `main` (roadmap section 7).

**Done (PF-203):** archived on Zenodo as [doi:10.5281/zenodo.25027287](https://doi.org/10.5281/zenodo.25027287), assembled 2026-12-08 from tag `v1.0.0` (`96c58d1bb`). It holds the source at the tag, the release census, its coverage, the three gate windows (including the two that broke) and the summaries of every census run the ledger cites. The snapshot's README lists what was left out and why. Three cited runs (2026-10-17, DP-1371) no longer existed on the workstation; they're listed in its `cited-runs/MISSING.txt`.

## 6. Analysis

**Approach.** R&H describe qualitative analysis as coding, then generating hypotheses from the coded material, then confirming them (pp. 150–152), and they recommend *template* or *editing* approaches for software engineering (p. 153). This study uses both:
- **template coding** where codes exist before the analysis: A, B, C and uncovered (STUDY.md), and Pan et al.'s categories;
- **editing**, for mistakes the taxonomy doesn't fit. These become candidate new categories, each needing at least two examples, or they stay single cases.

**Per question.**
- **RQ1:** pair each "done" claim on the timeline with what later disproved it, and report the pairs, not a success rate. Read the stages as a pattern over time; the overlaps between stages are part of the finding (STUDY.md).
- **RQ2:** code each mistake as above. Report prevalence as **caught mistakes only**.
- **RQ3:** code each incident A, B, C or uncovered, using STUDY.md's definitions. Report what the project noticed separately from what the audits found it missed (PF-095, PF-096); the gap between the two is a result.
- **RQ4:** for each process change, list the incidents of its class before and after it landed. Report "no recurrence observed in N later incidents of that class", not "the change caused the drop" (section 7, internal validity).

**Negative case analysis.** R&H recommend looking for evidence that contradicts each emerging conclusion (pp. 151, 154). Concretely:
- for RQ4, actively search for recurrences after each change;
- for RQ1, look for "done" claims that held;
- for RQ3, look for checks that worked as claimed.

All of these are reported.

**Numbers.** Descriptive only, except the pre-registered mutation samples, which report their stated interval (PF-186: 88 of 93, one-sided Wilson lower bound 85.5%). No significance tests on unrandomized comparisons. R&H note that single-case quantitative sets are small (p. 150).

**More than one analyst.** R&H recommend several researchers analyzing separately, then merging, to reduce individual bias (p. 151). A sample of the screening and slop-track records gets coded again, blind, by a second coder, and the paper reports the agreement (Cohen's kappa). The test-audit pilot already showed this works and what it costs (PF-103, PF-104). The second coder (Zach, 2026-12-09) is a model from a different lab than whoever did the original coding, run in a fresh session that sees only STUDY.md's codebook and the records to code. Every model maker in the study also worked on the port, so "didn't do the original coding" is the bar, not "never touched the project". If a person joins later, they code a sample too, and the paper reports model and person agreement separately.

## 7. Validity

R&H use four aspects: construct validity, internal validity, external validity and reliability (pp. 153–154). Their countermeasures (p. 154) are triangulation, a maintained protocol, peer review of the design, reviewing results with the case's subjects, enough time with the case, and negative case analysis. This section names the threats we already know about and, for each, which countermeasure applies.

### Triangulation

R&H list four kinds (p. 136). This case has all four:

- **Data sources.** An incident counts as verified only when a ledger row ties it to a primary artifact: a commit, a run directory, a file and line. Agent prose and chat count as field notes until then (`docs/research/README.md`).
- **Observers.** Claude reviewed and re-ran every agent result before it counted. Three models audited tests blind. A returning player sensed a difference the checks hadn't measured, and the v1.0 gate window then found divergences of that kind (PF-201).
- **Methods.** Four kinds of check looked at the same port: the byte-and-draw census, random mutation samples, test audits, and lockstep agent play. Where they disagree, the paper reports it, for example a clean census beside a divergence that play found (PF-194).
- **Theory.** Pan et al.'s 2024 taxonomy is the outside lens for RQ2, so the categories weren't invented to fit this data.

**The chain of evidence.** R&H require that a reader can follow every conclusion back to the data (pp. 150–151). Every sentence in the results cites a ledger ID, and every ledger ID cites a primary artifact at a recorded revision. Only `verified` rows can carry a result. `partially-verified` and `needs-verification` rows can appear only as open questions. The chain already exists: about 250 ledger rows at 2026-12-06, most of them verified.

### Construct validity: do we measure what we claim?

- *"Faithful" is operationalized as byte and draw equality on the scenarios run.* What the scenarios don't reach goes unmeasured. **Countermeasure:** report reach next to every fidelity claim (PF-188: 88.4% of C output segments), plus sensitivity, the share of random one-letter breaks the census catches (PF-186).
- *A mutation that gets caught stands in for "a real bug would get caught".* One-letter output breaks are not a random sample of real bugs. **Countermeasure:** say what the sample is, and pair it with play-found divergences, which are real.
- *Prevalence counts caught mistakes only.* **Countermeasure:** say so wherever a count appears (STUDY.md).

### Internal validity: could a third factor explain it?

- *Changes overlapped.* The oracle and the incident-taught rules arrived ten days apart; models, harnesses and agents changed throughout. **Countermeasure:** no causal claims; RQ4 reports what was and wasn't seen after each change, with negative cases.
- *Tasks weren't randomized across agents.* Different agents got different kinds of work. **Countermeasure:** attribution is descriptive only (STUDY.md), and the harness is named as a confound.
- *The checks changed during the case.* Later checks were stricter, so later stages find more. That's part of RQ1's story, not something to correct for, and the paper says so.

### External validity: how far does it generalize?

- *One system, one human, one language pair, and a game with a runnable reference.* **Countermeasure:** generalize analytically, as R&H recommend for case studies (p. 154), to migrations where the old system can still run beside the new one. Describe the case by its internal characteristics (R&H p. 155) so readers can judge the fit to their own.

### Reliability: would another researcher get the same result?

- *The researchers were participants.* Zach directed the migration and now studies it. Claude wrote the briefs, reviewed and merged the work, and kept the ledger, and Claude is also one of the AI agents whose behavior the study describes. In R&H's terms, both were participants in the work before they were its observers (p. 148). **Countermeasures:** state this as the researchers' viewpoint (section 2); rest results on the ledger and primary artifacts rather than on memory; have a second coder who didn't run the work (section 6); keep refuted claims and failed predictions in the record (STUDY.md rule).
- *The protocol and research questions came late* (sections 1 and 5). **Countermeasures:** date both, mark what was set up in advance, and publish the frozen snapshot so others can re-run the analysis.
- *No outside review yet.* R&H recommend peer review of the protocol, even where no review board is required (pp. 142, 154). **Countermeasure:** have one outside reader, ideally the academic co-author the roadmap plans for, review this protocol before results are drafted. Until a person is found, the second-coder model also reads the protocol and its comments are logged under *Changes*; the person, when found, does both jobs (Zach, 2026-12-09). A model's review is reported as a model's review, not as peer review.
- *Evidence lives partly on one workstation* (oracle runs, play windows). **Countermeasure:** the DOI snapshot includes the summaries and manifests the paper cites.

## 8. Ethics

R&H's key ethical factors (p. 142), applied here:

- **Informed consent.** Zach is a participant and gives consent by approving this protocol. Returning players are named by handle only, and any first-degree account from one needs their explicit consent; Zach approved asking Egon, Lucci and other returning players on 2026-12-09 (section 5). The AI agents can't consent in any meaningful sense; the paper reports their behavior by model and harness, not as people.
- **Review board.** There's no institution, so no review board. R&H note that where none is required, colleagues should review the protocol (p. 142); section 7 commits to that.
- **Confidentiality.** Agent session logs can contain credentials and private material. They're used for attribution only, never published, and excluded from the snapshot. The outreach list and the NUC transcripts stay private. Player speech in the decision log and research corpus is out of scope for this paper.
- **Sensitive results.** Findings name model makers and harnesses. Report them descriptively, with their confounds, and never as a ranking (STUDY.md).
- **Inducements.** None. No one was paid to take part, and the project sells nothing.
- **Feedback.** The interview transcript goes back to Zach to correct before analysis (section 5), and any player account goes back to its author.

## 9. Reporting

R&H recommend Yin's linear-analytic structure for academic reports, adapted in their Table 9 (pp. 156–157). Mapped to what exists:

| Section (R&H Table 9) | Subsections | Built from |
|---|---|---|
| Title, authorship, structured abstract | | written last |
| Introduction | problem statement, research objectives, context | the frame in STUDY.md: each check said done, and the next proved it wasn't |
| Related work | earlier studies; theory | Pan et al.; differential testing; the literature in Zach's Zotero library (every reference checked before use) |
| Case study design | research questions; case and subjects selection; data collection, analysis and validity procedures | **this protocol** |
| Results | case and subjects description; one subsection per research question; evaluation of validity | RQ1 timeline; RQ2 slop track; RQ3 screening and audits; RQ4 amendment log; the v1.0 completion report for the final numbers; section 7, updated |
| Conclusions and future work | summary; relation to existing evidence; impact; limitations; future work | Pan et al. comparison; the agents-playing-the-MUD paper as future work |

**Two choices R&H leave open:**
- **Where validity goes.** In Table 9 the evaluation of validity sits inside Results, not in a section of its own. Follow that.
- **How Results is ordered.** R&H allow a longitudinal study to order results by time (p. 158). RQ1 is a story over time, so its subsection follows the timeline's stages; the others follow their coding schemes.

**History of the inquiry.** Robson, via R&H (pp. 155–156), asks that the report say what was done, by whom and how. This case has an unusually complete history: git, the agent roster and the ledger. The design section should give a short version (who did what, with which models, when), not the full record.

**Other audiences.** R&H note that reports may need to be rewritten for each audience (p. 154). The blog post and the completion report are for players and practitioners and lead with the numbers. They cite this study's evidence; they don't replace the paper. Tests never get their own section in either (roadmap section 7).

## 10. Decisions for Zach

Ruled by Zach on 2026-12-09. The original questions are kept in git history.

1. **Case boundaries.** Approved as written: first commit (2026-04-17) to the `v1.0.0` tag, matching the Zenodo snapshot.
2. **The interview.** Approved. Claude writes the guide. An outside software engineer asks the questions if Zach finds one (Zach may have one of their personal agents look for prospects to email); otherwise a model from another lab does, Neon suggested, under the limits in section 5.
3. **The second coder.** A model from another lab now, in a fresh session; a person spot-checks a sample later if one joins (section 6).
4. **The outside protocol reviewer.** Follows decision 3: the person, if found, also reviews this protocol; until then the second-coder model reads it, reported as a model's review (section 7).
5. **Player accounts.** Approved, with each player's explicit consent, handles only (sections 5 and 8).
6. **STUDY.md upkeep.** Done 2026-12-09, when Zach approved the protocol: STUDY.md points here and its status sections are current.

## 11. Reader's checklist (R&H Appendix B, items 39–50)

The paper's reviewers will likely ask these twelve questions. Where this protocol answers each, and what's still open:

| # | Reader's question (paraphrased) | Answered in | Open |
|---|---|---|---|
| 39 | Objective, questions, hypotheses clear and relevant? | 2, 4 | |
| 40 | Case and units well defined? | 3 | |
| 41 | Case suitable for the questions, and motivated? | 3 | |
| 42 | Based on theory or existing literature? | 2, 9 | related work not yet written |
| 43 | Data collection sufficient? | 5 | interview guide written ([`INTERVIEW-GUIDE.md`](INTERVIEW-GUIDE.md)); interview and player accounts not yet done |
| 44 | Enough raw data presented? | 9 | depends on the draft |
| 45 | Analysis repeatable and transparent? | 6, the DOI snapshot | |
| 46 | Clear chain of evidence? | 7 | |
| 47 | Validity threats analyzed, with countermeasures? | 7 | |
| 48 | Triangulation applied? | 7 | second coder chosen (another lab's model), coding not yet done |
| 49 | Ethics addressed? | 8 | player accounts approved; each player's consent still to collect |
| 50 | Conclusions and implications reported for the audience? | 9 | depends on the draft |

## Changes

- 2026-12-06: first draft (Claude), written from memory of R&H because the article page needed a login.
- 2026-12-06: revised against the paper itself (Zach supplied the PDF). Added:
  - the plan-elements table (theory as frame of reference);
  - page citations;
  - the protocol-as-living-log note;
  - reclassified data degrees (oracle runs are third degree; the ledger, samples and play windows are second);
  - semi-structured interview with transcript review;
  - template and editing coding, and negative case analysis;
  - R&H's validity countermeasures, including outside protocol review;
  - all six ethics factors;
  - Table 9's reporting structure, with validity inside Results and the longitudinal option for RQ1;
  - "history of the inquiry";
  - the reader's checklist map.
- 2026-12-09: recorded the v1.0.0 evidence snapshot's DOI (section 5).
- 2026-12-09: recorded Zach's rulings on section 10 and carried them into sections 5–8 and the checklist map.
- 2026-12-09: approved by Zach. STUDY.md brought current; interview guide added ([`INTERVIEW-GUIDE.md`](INTERVIEW-GUIDE.md)).
