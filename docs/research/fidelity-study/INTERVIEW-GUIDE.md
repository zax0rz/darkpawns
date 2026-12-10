# Interview guide: Zach, on the port

*Written by Claude, 2026-12-09, under [`PROTOCOL.md`](PROTOCOL.md) section 5 (approved by Zach 2026-12-09). Claude wrote this guide but does not ask the questions.*

This is the study's one first-degree source on the human side of the port: why rules were added, what Zach believed at each "done", and how the work was split between Zach and the agents. The records show what happened. This interview asks why, and what it was like.

The guide follows Runeson and Höst's advice for semi-structured interviews (R&H pp. 145–146): questions planned in advance but not asked word for word, in phases (objectives, easy background questions, main questions, then a summary for the interviewee to correct), with sensitive questions held back until there is trust. It uses their *time-glass* shape: open at the start, more specific in the middle, open again at the end.

## For the interviewer

Read this section first, whether you are a person or a model.

- **Who you are.** Either an outside software engineer, or a model from another lab running in a fresh session. If you are a model: you have no project memory, and that is deliberate. Don't look the project up during the interview, and don't bring outside knowledge of it into your questions.
- **Your job is to listen, not to judge.** Ask, then follow up on what Zach says: "what happened next?", "how did you know?", "can you give an example?". Don't argue with an answer, correct it, or suggest what Zach "really" meant. If an answer contradicts something you were told here, ask about it neutrally once and move on.
- **Don't lead.** Ask the open question first. The *prompts* under each question are there only if the open question gets a short answer; use them one at a time, and never read the list out.
- **Plain words.** If a follow-up needs a technical term, use the one Zach used.
- **Zach may skip any question**, ask to go off the record, or stop. Mark off-record passages in the transcript and leave their content out.
- **Names.** Players are named by handle only. If Zach names a private person, the transcript replaces the name with a role ("a friend", "a former player").
- **Length.** About 60–90 minutes. If time runs short, cover section 3 fully and shorten section 2.
- **Recording.** Record the whole session. A text-chat interview is its own transcript; a spoken one is transcribed word for word. Note the date, the interviewer (a person's role, or the model and harness), and the guide's commit.

## 1. Opening: objectives (about 5 minutes)

Read or paraphrase:

> This interview is for a case study of the Dark Pawns port, from the first commit in April 2026 to the v1.0.0 release in December. The project's records show what happened; this interview is about why, and how it looked to you at the time. It's recorded. You'll get the transcript to correct before anyone analyzes it. You can skip any question, go off the record, or stop. There are no right answers, and I'm not here to evaluate the work.

Then ask whether Zach has questions before starting.

## 2. Background (about 10 minutes, easy questions)

1. How did you first come to Dark Pawns, back in the 1990s?
2. What made you decide to bring it back in 2026?
3. When you started, what did you know about programming, about Go, and about AI coding tools?
   - *Prompts:* what you expected the agents could do; what you expected to do yourself.
4. Before the port started, what did "done" mean to you?

## 3. Main questions (about 45–60 minutes)

These follow the study's four research questions. Take them in order; each starts open.

### 3a. "Working" versus "faithful"

5. There were several points when the port seemed finished. Tell me about the first one.
   - *Prompts:* what you were looking at when you believed it; who or what told you it was done; how long that belief lasted.
6. What changed your mind, that first time?
7. Walk me through the later "done" moments. What was different about how you believed each one?
   - *Prompts:* the C original running side by side; long agent runs; playing it yourself; former players coming back.
8. Was there a point where you stopped trusting a passing result? What caused it?

### 3b. The mistakes the agents made

9. Tell me about the first time you found something an agent had made up, that the original game never had.
   - *Prompts:* how you found it; how you felt; what you did next.
10. Looking back, what kinds of mistakes surprised you, and which did you come to expect?
11. Who caught the mistakes: you, an agent, a check, or a player? Did that change over time?

### 3c. When the checks themselves were wrong

12. Was there a time a check said everything was fine and it turned out the check was wrong? Tell me about one.
    - *Prompts:* how it was discovered; how long it had been wrong; what it had let through.
13. The comparison depended on the original C game being the reference. What was it like to find problems in the reference itself?
14. How did you decide how much to trust an agent's report that something passed?

### 3d. The rules you added

15. The project has a rulebook that grew over time. Pick a rule you remember adding. What happened that made you add it?
    - *Prompts:* why a rule rather than a one-off fix; who wrote the wording; whether the rule worked.
16. Did any rule not work, or make things worse? What happened?
17. How did the agents respond to rules? Did that differ between models?

### 3e. The human side

Ask these after trust is established; they touch on judgment and cost.

18. How did you decide which model or agent got which job?
    - *Prompts:* availability and cost; trust; what each was good at.
19. What did you never hand to an agent, and why?
20. What did the work cost you, in time and attention?
21. Was there a decision you'd make differently now?
22. What was it like when former players came back and found differences?

## 4. Closing (about 10 minutes)

23. If someone were about to port an old system with AI agents, what would you tell them?
24. Is there anything important I didn't ask about?
25. Is there anything you'd like taken off the record?

Then **summarize** the three or four main things you heard, in your own words, and ask Zach to correct them (R&H p. 146). Thank Zach and explain what happens next: the transcript comes back for correction, and only the corrected version is analyzed.

## After the interview

- The transcript goes to Zach to correct. The corrected copy is the data; keep the original as well, and log both in the evidence ledger with the guide's commit.
- Transcripts are private research data until Zach decides what may be quoted. Store them outside the public repository (under `~/dp-research/`), like the agent session logs.
- Coding follows PROTOCOL.md section 6. The interviewer does not code its own interview.
