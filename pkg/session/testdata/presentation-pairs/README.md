# Paired screens

`pairs.json` holds invented scenes, each shown two ways. `reference` is the
screen a player at a terminal gets. `candidate` is the same scene as a viewer's
pane is meant to show it. All names, places and events are made up.

The file is generated. Do not edit it; see `mudcast_pairs_test.go`.

| Field | Meaning |
|---|---|
| `id` | Scene and layout, unique in the file |
| `surface` | `combat`, `prompt`, `equipment`, `inventory` or `room` |
| `layout` | `spaced`: a blank line before each prompt. `compact`: the player turned that off |
| `about` | What the scene shows |
| `text` | The exact text: printable ASCII, CRLF line endings, and the escapes `ESC[0m` and `ESC[31m` to `ESC[37m` |
| `rows` | The same text as shown: one list of runs per row, each with one `color` |
| `differences` | Every visible difference, with 0-based row numbers. Empty means the two look the same |

A comparator can use `rows` and never parse an escape. Colour on a space is not
a difference. The candidate ends its last prompt with a line ending; the same
one is added to the reference.

| `kind` | The candidate... |
|---|---|
| `color` | shows a printed character in another colour |
| `missing-text`, `added-text` | has only part of the row, or more than it |
| `missing-line`, `extra-line` | lacks a row, or has one more. A moved row gives one of each |
| `missing-blank-line`, `extra-blank-line` | the same, for blank rows |
| `indent`, `trailing-space` | has other spaces before or after the row's text |
| `letter-case` | differs only in capitals |

`differences` records what is, not what is acceptable. Some are deliberate.
