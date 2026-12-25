---
name: Dark Pawns Observer
description: A desktop app for watching a MUD character play, in warm dark and quiet light.
colors:
  paper: "#f4f1eb"
  paper-dark: "#1c1a19"
  side: "#eae6de"
  side-dark: "#242120"
  deep: "#e8e4dc"
  deep-dark: "#2b2826"
  pick: "#d9d3c7"
  pick-dark: "#3a3532"
  well: "#fbf9f5"
  well-dark: "#242120"
  ink: "#211d1a"
  ink-dark: "#e9e0cf"
  dim: "#5b544d"
  dim-dark: "#ada392"
  red: "#a3211b"
  red-dark: "#e76f60"
  fill: "#a3211b"
  fill-dark: "#a62a22"
  pressed: "#7f1813"
  pressed-dark: "#bf372d"
  onfill: "#fbf3e6"
  online: "#245a2c"
  online-dark: "#93c08a"
  highlight: "#e8d39e"
  highlight-dark: "#5c4a1e"
  crt: "#1d1a18"
  crt-dark: "#121110"
  crt-text: "#cfc3a9"
  crt-bold: "#ede5d3"
  crt-quiet: "#9c917f"
typography:
  display:
    fontFamily: "DM Serif Display, Georgia, serif"
    fontSize: "2rem"
    fontWeight: 400
    lineHeight: 1.15
  headline:
    fontFamily: "DM Serif Display, Georgia, serif"
    fontSize: "1.55rem"
    fontWeight: 400
    lineHeight: 1.15
  voice:
    fontFamily: "DM Serif Display, Georgia, serif"
    fontSize: "1.45rem"
    fontWeight: 400
    lineHeight: 1.15
  title:
    fontFamily: "system-ui, sans-serif"
    fontSize: "1rem"
    fontWeight: 600
    lineHeight: 1.3
  body:
    fontFamily: "system-ui, sans-serif"
    fontSize: "1rem"
    fontWeight: 400
    lineHeight: 1.4
  control:
    fontFamily: "system-ui, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 500
    lineHeight: 1.25
  label:
    fontFamily: "system-ui, sans-serif"
    fontSize: "0.75rem"
    fontWeight: 400
    lineHeight: 1.5
  mono:
    fontFamily: "JetBrains Mono Variable, monospace"
    fontSize: "0.85rem"
    fontWeight: 400
    lineHeight: 1.5
rounded:
  round: "6px"
  small: "4px"
  dot: "50%"
spacing:
  unit: "0.5rem"
  side-pad: "1rem"
components:
  button:
    backgroundColor: "transparent"
    textColor: "{colors.ink}"
    typography: "{typography.control}"
    rounded: "{rounded.round}"
    padding: "0.3rem 0.8rem"
  button-dark:
    backgroundColor: "transparent"
    textColor: "{colors.ink-dark}"
  button-hover:
    backgroundColor: "{colors.deep}"
  button-hover-dark:
    backgroundColor: "{colors.deep-dark}"
  button-primary:
    backgroundColor: "{colors.fill}"
    textColor: "{colors.onfill}"
    rounded: "{rounded.round}"
    padding: "0.3rem 0.8rem"
  button-primary-dark:
    backgroundColor: "{colors.fill-dark}"
    textColor: "{colors.onfill}"
  button-primary-hover:
    backgroundColor: "{colors.pressed}"
  button-primary-hover-dark:
    backgroundColor: "{colors.pressed-dark}"
  input:
    backgroundColor: "{colors.well}"
    textColor: "{colors.ink}"
    rounded: "{rounded.round}"
    padding: "0.42rem 0.65rem"
  input-dark:
    backgroundColor: "{colors.well-dark}"
    textColor: "{colors.ink-dark}"
  run-selected:
    backgroundColor: "{colors.pick}"
    rounded: "{rounded.round}"
    padding: "0.4rem 0.5rem"
  run-selected-dark:
    backgroundColor: "{colors.pick-dark}"
  game:
    backgroundColor: "{colors.crt}"
    textColor: "{colors.crt-text}"
    typography: "{typography.mono}"
    padding: "0.8rem 0.65rem"
  game-dark:
    backgroundColor: "{colors.crt-dark}"
---

# Design System: Dark Pawns Observer

## Overview

**Creative North Star: "The Haunted Paperback, by Candlelight"**

Observer is the same world as the website after dark, with the lamp turned down. The site is a printed book on cream paper. The app is a desk where someone watches a character play, often for an hour, beside other native windows. It keeps the book's serif, its warmth and its one red. It leaves the rest of the paperback on the shelf.

It should feel like an app that belongs on the computer. It follows the desktop's light or dark setting, uses the desktop's own font for its controls and lets the native menu bar run into the page without a seam. Nothing about it should read as a web page in a window.

`website-astro/DESIGN.md` governs the website. This file governs everything inside `observer/`. Where the two disagree, each is right about its own surface.

**Key Characteristics:**
- Two complete shades, warm soot and quiet paper. Neither is an inversion of the other.
- Three typefaces, each with one speaker.
- Edge to edge panes with hairline dividers. No cards.
- The game stays on a dark ground in both shades.
- One red, spent rarely.

## Colors

Warm neutrals with a trace of brown, a parchment or charcoal ink, and one red. Every token below has a light value and a dark value, joined by `light-dark()` in `frontend/src/style.css`. The dark twin carries the `-dark` suffix in the frontmatter.

### Primary
- **Oxblood** (`red`, #a3211b light, #e76f60 dark): the word PAWNS in the logo, trouble, quiet text actions, the focus ring and your place on the timeline. It lightens in the dark so it can still be read as text.
- **Oxblood Fill** (`fill`, #a3211b light, #a62a22 dark): the one main button, checked boxes and text selection. It stays deep in the dark because parchment text (`onfill`, #fbf3e6) sits on it. Hover uses `pressed`.

### Neutral
- **Paper** (`paper`, #f4f1eb light, #1c1a19 dark): the page, the menu bar and the window before the page loads.
- **Side** (`side`, #eae6de light, #242120 dark): the runs column and open native menus.
- **Deep** (`deep`, #e8e4dc light, #2b2826 dark): hover, tracks and disabled main buttons.
- **Pick** (`pick`, #d9d3c7 light, #3a3532 dark): whatever is selected or pressed.
- **Well** (`well`, #fbf9f5 light, #242120 dark): places to type, and notices.
- **Ink** (`ink`, #211d1a light, #e9e0cf dark): text and the play button.
- **Dim** (`dim`, #5b544d light, #ada392 dark): times, places, headings over lists.
- **Line** and **Edge**: Ink at 13% for dividers and 26% for control borders.

### Functional
- **Online** (`online`, #245a2c light, #93c08a dark): connected, live and out on an errand. Words only.
- **Highlight** (`highlight`, #e8d39e light, #5c4a1e dark): search hits.
- **Game ground** (`crt`, #1d1a18 light, #121110 dark), **game text** (#cfc3a9), **bold** (#ede5d3) and **quiet** (#9c917f), with eight tuned ANSI classes, `.c30` to `.c37`.

### Named Rules
**The One Red Rule.** Red marks the main button, the logo and trouble. Text actions, the focus ring and the marker for your place on the timeline share it. If a screen shows red for any other reason, take it out. Never add a second accent.

**The Dark Ground Rule.** The game's colors were made for a dark screen, so the game pane is dark in both shades. Do not make a light version of it.

**The Whole Window Rule.** The menu bar and menus wear the page's colors. GTK draws them on Linux, so `look_linux.go` repeats five tokens. Change those tokens in both files or a seam appears. macOS and Windows draw their own.

## Typography

**Display:** DM Serif Display, with Georgia behind it. **App:** the system font. **Game:** JetBrains Mono, without ligatures.

The two bundled faces ship inside the app. Figures are tabular throughout, so changing numbers do not shift.

### Hierarchy
- **Display** (400, 2rem, 1.15): Settings, All runs, Connect to a game.
- **Headline** (400, 1.55rem, 1.15): the character or errand at the top of the stage.
- **Voice** (400, 1.45rem, 1.15): what the character is doing, in the bottom bar. The chosen move in the side panel is 1.7rem.
- **Title** (600, 1rem, 1.3): section headings and questions, in the system font. Smaller headings use 0.875rem in Dim.
- **Body** (400, 1rem, 1.4): sentences, at most 65ch.
- **Control** (500, 0.875rem, 1.25): buttons and fields. The main button is 600.
- **Label** (400, 0.75rem, 1.5): times, places and status.
- **Mono** (400, 0.85rem, 1.5): the game.

Sizes are fixed in rem. **View > Larger text** scales everything together.

### Named Rules
**The Three Voices Rule.** The serif is the character's: a name, a goal, a choice. The mono is the game's. Everything the app says is in the system font. Page titles and the logo are the only other places for the serif. A button, a label or a setting never wears it.

## Layout

One column, one stage, one bar.

- **Column** (15rem): who is playing, then past runs, each named by its goal.
- **Stage**: the game, with the character's choices beside it.
- **Bar**: everything that passes between a person and their character. Asking, answering, starting and stopping all happen here.

The window opens at 1360 by 860 and goes down to 760 by 540. It remembers its size and shade. The game gets room for 80 columns before anything else does, so the runs column folds into a drawer below 84rem beside a game, and below 56rem on other pages. The side panel takes what the game leaves, between 18rem and 26rem. Below 46rem the stage stacks: game, playback, details.

Spacing runs on `unit` (0.5rem) with `side-pad` (1rem) at the edges of every pane. Lists are dense. Settings and Connect sit in a single narrow column, 43rem and 27rem.

### Named Rules
**The Eighty Column Rule.** The game wrote its lines for 80 columns. At the sizes the app opens at, they do not wrap. Fold something else first.

## Elevation & Depth

Flat. Panes are told apart by a small change of tone and a 1px line. Only what floats has a shadow: a notice (`0 6px 24px rgb(0 0 0 / 28%)`). The drawer dims the page behind it. Native menus use whatever shadow the desktop gives them.

When the window loses focus, the selected row, the logo and the title step back a tone. The `.away` rules hold the only in-between tones.

## Shapes

Gently rounded controls (6px), a softer 4px for checkboxes and the current line of the game, and full circles for radio buttons and the timeline thumb. Panes have square corners and meet edge to edge. The window's own corners belong to the desktop.

## Components

### Buttons
Quiet until needed.
- **Default:** clear ground, Edge border, 6px corners, at least 2.1rem tall. Hover fills with Deep, press with Pick.
- **Primary:** Oxblood Fill with parchment text. One to a screen.
- **Flat and icon:** no border until hover. Icons are Lucide with a 1.7 stroke.
- **Text:** red words without an underline. The underline arrives on hover.
- **Disabled:** Dim text and a Line border.
- **Focus:** a 2px red outline, 2px away.

### Segmented choice
The three Appearance buttons share one Deep tray. The chosen one is filled with Pick.

### Run row
A goal in 500 weight over a line of Dim: how it ended, how many steps, when. The selected row fills with Pick and goes to 600. A right click opens the native menu.

### Inputs
Well ground, Edge border, 6px corners. The label sits above in 600 weight. Selects, checkboxes, radio buttons and the timeline are native controls with repainted surfaces, and they give the paint back under forced colors.

### The game pane
The signature. Mono on a dark ground, with the current line lifted by a 9% wash. Times are hidden while watching and shown when reading back. What the character sent is marked Input, Executed or Checks in the quiet mono, so a person can tell the game's words from the app's.

### Choices
The chosen move in the serif, what came of it, then the odds. Each option is a word, a bar and a percentage. The chosen one is in Ink and the rest are Dim. These bars never use red. The character's own health bar does when it runs low.

### The bar
The character's state in the serif: "Pippin is home", "Pippin is out", "Pippin is stuck". Only "is stuck" turns red. "May be done" is a question, not trouble. The question and field sit to the right, with the main button at the end.

### The app icon
The Dark Pawns mark from the website: a cream pawn (#EFE7D6) on flat oxblood (#A8201A). These are the printed mark's own colors, a hair away from the app's `red` and `ink`. One icon serves both shades, because the red block carries it on light and dark desktops alike.

- **Linux:** a rounded tile, 104 of 128 units wide with 16 unit corners and a clear margin. Six sizes from 32 to 512, and an SVG.
- **Windows:** the same tile, from 16 to 256.
- **macOS:** the full square, without a margin or rounded corners.

The pawn reads clearly from 24 pixels up. At 16 its collar and base blur together, and the pale figure on red does the work. Do not add detail, a gradient or a shadow. `scripts/generate_icons.py` draws every file, so change the script and run it again rather than editing a picture.

### Native menus
File, Edit and View, with their usual shortcuts. A menu item and a button run the same code. Nothing about a run can be done only from a menu.

### Motion
Small and brief. The odds bars glide to their new values (0.45s), a new choice or state rises a few pixels (0.32s), the drawer slides (0.22s) and hover fades (0.12s), on `cubic-bezier(0.16, 1, 0.3, 1)`. All of it is off under reduced motion.

## Do's and Don'ts

### Do:
- **Do** design every screen in both shades, and look at both.
- **Do** keep text at 4.5:1 or better in each shade. The browser test audits every screen twice.
- **Do** name a run by its goal in the person's own words.
- **Do** let text people may want to copy be selected: the game, sentences, values. Labels and buttons stay still.
- **Do** use the desktop's own dialogs, notifications, clipboard, menus and keyring.
- **Do** write buttons in sentence case and say plainly what is unknown or missing.

### Don't:
- **Don't** put the serif on a control or a setting.
- **Don't** use pure black, pure white or a cool gray.
- **Don't** add cards, gradients, blur or a second accent.
- **Don't** underline actions at rest. On the timeline an underline marks the character being followed.
- **Don't** bring the website's cream paper, broadsheet rules or depth rail into the app.
- **Don't** recolor or restyle the game's words beyond the ANSI classes. They are the game's.
- **Don't** use em dashes or en dashes in the app's own copy (`docs/brand-voice.md`).
