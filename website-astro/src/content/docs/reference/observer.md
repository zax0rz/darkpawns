---
title: "Observer events and replay"
description: "Look up Dark Pawns Observer v1 permissions, event IDs, clocks, snapshot fields, reconnect rules, replay limits and recording formats."
type: reference
audience: developers
verified: v0.1.0
---

Observer v1 uses read-only HTTP requests under `/observer` and one ordered event stream per character session.

| Request | Required permission and result |
| --- | --- |
| [GET /capabilities](/docs/reference/api/observer/operations/get-capabilities/) | Returns `Version`, `Run` and `Build` without authentication when enabled. A restart creates a new run. |
| [GET /roster](/docs/reference/api/observer/operations/get-roster/) | `Roster`. Lists only the exact name and player ID pairs on this grant. Each session carries its own ID and retained range. |
| [GET /snapshot](/docs/reference/api/observer/operations/get-snapshot/) | `Live` on a current session. Returns the latest visible sheet, the event that invalidated it, or an empty event list. |
| [GET /history](/docs/reference/api/observer/operations/get-history/) | `History`, plus `Live` while active. Returns up to 64 events after the exclusive `after` cursor for `id`. |
| [GET /export](/docs/reference/api/observer/operations/get-export/) | Same as history, plus `Export`. Supplies permitted events for local recording. The desktop's redacted file is a separate operation. |
| [GET /live](/docs/reference/api/observer/operations/observer-live/) | `Live`. Server-sent events for one `id`. Set `record=1` to require `History` and `Export` throughout the connection. |
| `GET /openapi.json` | Public when enabled. The schema describes the paths relative to `/observer`. |

| Connection | Rule |
| --- | --- |
| Authorization | Send `Authorization: Bearer <token>` on protected requests. Use [one observer grant](/docs/host/observer/) per viewer. HTTPS is required off loopback. |
| Renewal | A stream runs for up to 18 seconds. Reopen it with `Last-Event-ID` set to the last committed ID. Only history access permits replay. A live-only stream starts at the current end and can send a newer snapshot or loss marker at connection time. |
| Stream frame | The SSE `id` must match the JSON event's `ID` in `data`. A blank line completes the frame. Ignore comments. Never advance a cursor for a partial frame. |
| Permission change | The server checks grants every second and checks access between streamed events. A new request with an invalid token returns 401. Insufficient scope returns 403. |
| Limits | The producer queue holds 1,024 packets. The server retains up to 64 sessions, each up to 8,192 events or 4 MiB. Ended sessions expire after an hour or sooner under pressure. |

| Event field | Meaning |
| --- | --- |
| `ID` | Increasing integer within a session. The desktop scopes it to the server origin, run, session and character. A moment link contains the local track key and ID. It grants no access. |
| `At`, `Tick`, `Pulse` | Unix milliseconds in UTC, microseconds since the run began and the game pulse when available. Order events by ID. A missing time sample doesn't establish elapsed time. |
| `Kind` | `received` marks client input and `executed` marks dispatch to the command interpreter. `pager` marks input consumed by a pager. `automatic` marks a server action. Later output establishes the observed result. |
| `Source` | The reporting component, such as `client`, `interpreter`, `alias`, `server` or `terminal`. Client input alone can't distinguish a person from a script. |
| `Text` | Filtered terminal text, prompt or permitted action. `omitted` withholds content. Login secrets, editor input and private channels have no transcript text. |
| `State` | Full visible sheet. Includes vitals and maxima, level, experience, carried gold, wimpy setting, race, class, position, effects, qualitative abilities, practice list, inventory and equipment by slot. Room, exits and target depend on visibility. |
| `Vitals`, `SheetID` | A later sample can replace hit points, mana and movement without updating other fields. A combined snapshot retains the original full sheet ID in `SheetID`. |
| `State.Party` | Opaque membership key for an actual group. Align authorized perspectives by origin, run, group and tick. Match at or before the selected time. Independent sessions stay separate. |
| `Decision`, `Ref` | Optional recorded goal, candidates, choice, confidence, escalation, policy and model. The source reference preserves an upstream step or sequence where available. Notes stay separate. |

| Replay or file | Rule |
| --- | --- |
| Seek | Read the latest full sheet or invalidation at or before the cursor. Apply only later vital samples through that cursor. An ID absent from retained history has no exact match. |
| Missing data | Gaps and lifecycle boundaries clear the prior sheet. A backward clock sample gets a reset marker. An interval of at least 60 seconds between ticks gets an idle marker. Elapsed time alone says nothing about intent. |
| Display and search | Each view reads up to 140 events. The timeline samples up to 180 points. Full-text queries return up to 50 matches per page. Text categories are search aids. |
| Temporary viewing | In-memory window of up to 4,096 event IDs or 1 MiB of event content per perspective. Signing out discards the window. |
| Saved recordings | SQLite schema 3. Up to 2,000,000 event IDs or 2 GiB of event content per perspective, before database and index overhead. The default retention is 30 days without new events. |
| Capture v1 | A JSONL `type=header` with `schema=1` starts a segment. Input resumes after a `type=session` record with `detail=login` or `detail=reconnect`, or a recognized gameplay prompt. A party label alone can't align files. |
| Play session | A JSONL `kind=session` header starts one character's step history. Choose the individual session file. The window manifest has no transcript. A recorded decision stays separate from automation and observed output. |
| Import | **Import JSONL** reads up to 128 regular files of at most 2 GiB each. Reopening a file picks up a partial line once complete. If an earlier event with the same ID differs from the retained event after filtering, import stops. Originals stay unchanged. |
| Interval export | **Source → Export JSONL** writes a new file for an inclusive ID range. It retains permitted source IDs, builds, times, event types, command verbs and vitals. It drops names, arguments, transcript text, notes and decision details. |
