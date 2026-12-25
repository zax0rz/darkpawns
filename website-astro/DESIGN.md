---
name: Dark Pawns
description: A dark-fantasy MUD from 1994, presented as a haunted paperback archiving a game that refuses to die.
colors:
  paper: "#EFE7D6"
  paper-deep: "#E5DAC1"
  ink: "#1A1614"
  ink-muted: "#56504A"
  oxblood: "#A8201A"
  oxblood-deep: "#7A1812"
  oxblood-on-dark: "#D04E45"
  registration: "#0F0F0F"
  online: "#3A8A3A"
  online-text: "#2B662B"
  highlight: "#E8D39E"
  crt: "#0A0908"
  crt-ink: "#C8B896"
  crt-dim: "#8D8474"
  crt-select: "#3A2A1A"
  crt-mark: "#2A1D12"
typography:
  display:
    fontFamily: "DM Serif Display, Georgia, serif"
    fontSize: "clamp(2.5rem, 5vw + 1rem, 3rem)"
    fontWeight: 400
    lineHeight: 1.1
  headline:
    fontFamily: "DM Serif Display, Georgia, serif"
    fontSize: "clamp(1.75rem, 3vw + 0.5rem, 2rem)"
    fontWeight: 400
    lineHeight: 1.15
  title:
    fontFamily: "DM Serif Display, Georgia, serif"
    fontSize: "clamp(1.25rem, 2vw + 0.5rem, 1.5rem)"
    fontWeight: 400
    lineHeight: 1.2
  body:
    fontFamily: "Source Serif 4, Georgia, serif"
    fontSize: "1rem"
    fontWeight: 400
    lineHeight: 1.6
  label:
    fontFamily: "DM Serif Display, Georgia, serif"
    fontSize: "0.8rem"
    fontWeight: 400
    letterSpacing: "0.08em"
  mono:
    fontFamily: "JetBrains Mono, Fira Code, monospace"
    fontSize: "0.9rem"
    fontWeight: 400
    lineHeight: 1.5
  micro:
    fontFamily: "JetBrains Mono, Fira Code, monospace"
    fontSize: "0.7rem"
    fontWeight: 400
    lineHeight: 1.5
    letterSpacing: "0.08em"
  scale:
    micro: "0.7rem"
    xs: "0.8rem"
    sm: "0.9rem"
    base: "1rem"
    md: "1.15rem"
    lg: "1.25rem"
    xl: "1.375rem"
    2xl: "1.75rem"
    3xl: "2rem"
    title: "clamp(1.25rem, 2vw + 0.5rem, 1.5rem)"
    quote: "clamp(1.25rem, 2.2vw, 1.75rem)"
    headline: "clamp(1.75rem, 3vw + 0.5rem, 2rem)"
    feature: "clamp(1.75rem, 3vw, 2.5rem)"
    display: "clamp(2.5rem, 5vw + 1rem, 3rem)"
    cover: "clamp(2.5rem, 4.6vw, 4rem)"
rounded:
  sharp: "0"
  micro: "2px"
rule:
  hair: "1px"
  frame: "2px"
spacing:
  2xs: "0.125rem"
  xs: "0.25rem"
  sm: "0.5rem"
  sm-plus: "0.75rem"
  md: "1rem"
  md-plus: "1.5rem"
  lg: "2rem"
  xl: "4rem"
breakpoints:
  phone: "640px"
  tablet: "800px"
  wide: "960px"
motion:
  ease: "cubic-bezier(0.22, 1, 0.36, 1)"
  press: "60ms"
  fast: "120ms"
  base: "200ms"
  panel: "250ms"
layers:
  below: -1
  raised: 1
  hud: 10
  panel: 20
  drawer: 30
  tooltip: 40
  modal: 100
  skip: 110
components:
  button-primary:
    backgroundColor: "{colors.oxblood}"
    textColor: "{colors.paper}"
    rounded: "{rounded.sharp}"
  button-primary-hover:
    backgroundColor: "{colors.oxblood-deep}"
    textColor: "{colors.paper}"
  button-secondary:
    backgroundColor: "transparent"
    textColor: "{colors.ink}"
    rounded: "{rounded.sharp}"
  button-secondary-hover:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.paper}"
  card:
    backgroundColor: "{colors.paper-deep}"
    textColor: "{colors.ink}"
    rounded: "{rounded.micro}"
---

# Design System: Dark Pawns

## Overview

**Creative North Star: "The Haunted Paperback"**

Dark Pawns is a dark-fantasy world first built in 1994 and left for dead around 2010. This site is what you find when you pull that world off a dusty shelf: a warm, yellowed mass-market paperback with a newspaper folded inside it, still faintly warm, still running. The whole system points at one feeling — an archive of a game that refuses to die. Every surface should read like print that outlived its era, not like software chasing this one.

The look is cream paper and charcoal ink, structured with the stark hairline logic of a broadsheet and marked with a single oxblood accent used like a librarian's stamp. There are no gradients, no shadows, no soft glows. Depth comes from the weight of a rule and the faint tonal shift between two creams, the way it would on a printed page. Warmth carries the reading; brutalist structure carries the navigation. The literary, "mythic" voice is reserved for actual game content (lore, classes, rooms) — the site's own chrome stays factual and dry.

The first visitor to design for is a **person who might play** (see `PRODUCT.md`): a newcomer who has never seen a text game, or a veteran coming back. Persuasion, when it comes, is the depth of the world itself, never a product pitch.

**Key Characteristics:**
- Warm cream paper, charcoal ink, one oxblood stamp.
- Flat by physical law: hairline rules and tonal cream layering, never shadow.
- Serif for reading and headlines; monospace only for game and machine chrome. No sans-serif anywhere.
- Sharp corners (≤2px). The page is printed, not rounded.
- Editorial/archival register. Never SaaS.
- Sourced or silent: nothing asserted on a surface without a primary source.

## Colors

A warm print palette: two creams, two inks, and one rare oxblood stamp. Green appears only as a live-status signal.

### Primary
- **Oxblood** (`#A8201A`): the single accent. Links, primary CTAs, active nav, the pawn mark, and error/offline status. On dark surfaces (the CRT client) it lightens to **Oxblood-on-Dark** (`#D04E45`, 4.6:1 on the CRT) for contrast; pressed/hover state deepens to **Oxblood-Deep** (`#7A1812`).

### Neutral
- **Paper** (`#EFE7D6`): the default page background. Warm cream, never white.
- **Paper-Deep** (`#E5DAC1`): elevated surfaces — cards, the terminal chassis, sidebars. The only "elevation" the system has.
- **Ink** (`#1A1614`): body text, headings, and every hairline rule and border (`--rule` is Ink).
- **Ink-Muted** (`#56504A`): secondary text, captions, metadata, and unknown/loading status.
- **Registration** (`#0F0F0F`): the "black plate" for the densest body copy on cream.

### Functional
- **Online** (`#3A8A3A`): forest green, used *only* for online/success status. It is a signal color, not a palette color — never decorative. At 3.5:1 it is for dots and marks only; when the same signal is words, use **Online-Text** (`#2B662B`, 5.6:1 on Paper, 5.0:1 on Paper-Deep). Status is three tokens: `--online`, `--offline` (Oxblood), `--unknown` (Ink-Muted). There is no warning color; a caution is a heavier rule, not a new hue.
- **Highlight** (`#E8D39E`): a search match, like a pencil highlighter on the page. Ink on it reads at 12:1. It marks matched text and nothing else.
- **Vital-Mana** (`#3E5C8A`, `--vital-mana`): the mana meter fill on `/play`, paired with Oxblood (`--accent`) for hit points and Online-Text (`--online-text`) for movement. Used only on the character vitals bar.

### The CRT canvas
The one dark surface has its own small palette, in `global.css`, used by `/play`, the log screen, `.mud-log` blocks in posts and the home-page log excerpt, and by nothing else: **CRT** (`#0A0908`), **CRT-Ink** (`#C8B896`, default game text, 10.2:1), **CRT-Dim** (`#8D8474`), **CRT-Select** (`#3A2A1A`) and **CRT-Mark** (`#2A1D12`, a cited log line). The cursor is Oxblood-on-Dark. Eight `--ansi-*` colors, tuned for this canvas, are the only ANSI palette: the web client passes them to xterm.js at mount, so the live game, the recorded logs and the snippets in posts all render the same bytes the same way.

### Terrain
The map's sector key is data, not decoration, and lives in `global.css` as `--terrain-*` (inside, city, field, forest, hills, mountain, water, deep water, underwater, flying, desert, fire, earth, wind, swamp). The map script reads these at mount; the legend uses the same tokens. City is Oxblood. These colors never leave the map.

### Veils
Transparency is mixed from the palette with `color-mix()`, never from black: `--scrim` (Ink behind a modal), `--rule-faint` (row dividers inside a panel), `--veil-paper` and `--veil-ink` (chips over the map) with `--ink-on-veil` and `--rule-on-veil`. `rgba(0, 0, 0, …)` does not appear.

### Named Rules
**The One Oxblood Rule.** Oxblood is the only accent and appears on roughly ≤10% of any screen. Its rarity is the entire point; the moment a second accent shows up, or oxblood becomes a fill instead of a mark, the system is broken.

**The Paper-Not-White Rule.** Pure `#FFFFFF` and `#000000` never appear, with one exception: the CRT canvas (`#0a0908`), wherever The Paper Theme Lock allows it. Every other surface is Paper or Paper-Deep; every "black" is Ink.

**The Paper Theme Lock.** The site is one theme, chosen once: warm paper, light. No per-section theme flips, no dark-mode toggle. The only dark surface is the CRT canvas, and it holds only real game output: the game at `/play`, the log screen at `/archive/logs/`, `.mud-log` passages in posts, and the one log excerpt on the home page. It is a component, not a theme. (Consistency lock, adapted from tasteskill.dev, alongside The One Oxblood Rule for color and The 2px Rule for shape.)

## Typography

**Display Font:** DM Serif Display (Georgia fallback)
**Body Font:** Source Serif 4 (Georgia fallback)
**Mono Font:** JetBrains Mono (Fira Code fallback)

**Character:** A paperback cover meeting a wire-service dispatch. The display serif has the high-contrast drama of a genre-fiction title; the body serif is a comfortable, bookish read; the mono is the machine speaking in its own voice. Nothing here is sans-serif.

### Scale
Every font size is a token. There are six fluid steps for headings and display text: `--text-cover` (a title page: home, DPReturns), `--text-display` (`h1` on pages and records), `--text-feature` (a front-page section title or figure), `--text-headline` (`h2`, and the compact titles on `/play` and the log screen), `--text-title` (`h3`) and `--text-quote` (epigraphs, pull quotes, a letter's opening line). Everything else uses the fixed steps: `--text-micro` 0.7rem (print furniture), `--text-xs` 0.8rem (labels, meta), `--text-sm` 0.9rem (mono, quotes, secondary text), `--text-base` 1rem, `--text-md` 1.15rem (ledes), `--text-lg` 1.25rem (a record title in a list), `--text-xl` 1.375rem (a section title inside an index), `--text-2xl` 1.75rem (figures), `--text-3xl` 2rem. Nothing is smaller than Micro. A page that needs a size between steps is a page that needs a design decision, not a new literal. Every uppercase run, serif or mono, tracks at `--tracking-caps` (0.08em).

DM Serif Display ships one weight. It is never set bold; a browser asked for 600 or 700 fakes it by smearing the outline. Emphasis in the display face comes from size or Oxblood. Source Serif 4 carries 400 and 600; JetBrains Mono carries 400, 500 and 700.

### Hierarchy
- **Display** (400, `clamp(2.5rem, 5vw + 1rem, 3rem)`, 1.1): the DARK PAWNS wordmark, page titles, splash. The paperback-cover register (the splash wordmark amplifies this to `clamp(3.5rem, 8vw + 1rem, 5rem)`). The home-page title takes the title-page cut, `--text-cover` (`clamp(2.5rem, 4.6vw, 4rem)`, stepping down to `clamp(2rem, 8.5vw, 3rem)` under 640px), and breaks to two lines on desktop.
- **Headline** (400, `clamp(1.75rem, 3vw + 0.5rem, 2rem)`, 1.15): section titles (h2).
- **Title** (400, `clamp(1.25rem, 2vw + 0.5rem, 1.5rem)`, 1.2): sub-sections (h3).
- **Body** (400, `1rem`, 1.6): reading copy. Optimal measure 45–75ch.
- **Label** (400, `0.8rem`, letter-spacing `0.08em`, uppercase): the section bar, in the display serif.
- **Mono** (400, `~0.9rem`, 1.5): game chrome only — terminal output, command logs, in-game stats, install commands, commit hashes.
- **Micro** (400, `0.7rem`, mono, letter-spacing `0.08em`, uppercase when used as a label): print furniture only: source lines, figure labels, captions, timestamps. The smallest step in the system; never used for reading copy.

### Named Rules
**The Two-Serif-and-a-Terminal Rule.** Display serif for headings and the wordmark, body serif for reading, monospace *only* for game and machine chrome. No sans-serif font enters this system, and no font is loaded that isn't used: the three families are DM Serif Display, Source Serif 4, and JetBrains Mono.

## Layout

A centered broadsheet. The global container is `--max-width: 72rem`; editorial reading columns narrow to `--content-width: 42rem` (≈45–75ch). Spacing follows a fixed scale: `2xs 0.125rem`, `xs 0.25rem`, `sm 0.5rem`, `sm-plus 0.75rem`, `md 1rem`, `md-plus 1.5rem`, `lg 2rem`, `xl 4rem` — density is tight and print-like, not airy SaaS whitespace. Control padding (buttons, chips, tabs) uses the small steps; page rhythm uses `md` and up. The persistent section bar sits at `--nav-height: 3.5rem`. Section hubs use the shared card grid; the home page uses the front-page sequence described below.

**Breakpoints:** three, and only three, in CSS and in script alike: phone `640px` (single column; the section bar collapses behind a hamburger, still no JS), tablet `800px` (Starlight's own 50rem switch; sidebars stack), wide `960px` (split app layouts such as `/database` open up). Write max-width queries as `640px`, `799px`, `959px`. Breakpoints cannot be custom properties, so this list is the token.

The mobile section bar was a horizontally-scrolling row until 2026-09-16. It was
replaced because it failed in practice: ten items in a 375px bar clipped at the
sixth, and `scrollbar-width: none` removed the only cue that the rest existed, so
Archive, Blog, Search, Docs and About were unreachable. The replacement is a
standard hamburger, built on `<details>`/`<summary>` so the no-JS half of the
original rule survives: the element toggles itself and is keyboard-accessible
natively. Two gotchas that rule out the naive implementation. Chrome wraps
details content in a `::details-content` pseudo-element carrying
`content-visibility: hidden`, so the desktop panel must opt back in or it holds
layout without ever painting. And `.nav-disclosure > summary` outranks a bare
`.nav-toggle` class, so the mobile override has to match that selector shape
rather than rely on the media query to win.

### Hero discipline (adapted from tasteskill.dev)
For any landing or hero surface: headline **two lines maximum** on desktop; subtext **≤20 words and 4 lines**; the primary action is **visible without scrolling**; the section bar stays a **single line, ≤80px tall**. A hero that needs a scroll cue has failed, and there are no scroll cues here.

### The front page

The home page has one job before all others: answer three questions at once (Zach, 2026-12-22).

**The first screen**, all visible at 1280×800 without scrolling:

1. **What this is.** The title, and a lede that says it plainly: a 1994 MUD, resurrected.
2. **How to play.** The browser button, and `telnet darkpawns.org 7777` as text a visitor can select. The TLS port (`7778`) sits beside it.
3. **How to host.** The one-line install command, with its copy button.

Discord and GitHub links are on that screen too. Connecting and hosting come directly after the title and the log, with nothing else between them.

On a phone the log follows the title, then how to play and how to host, in that order (Zach, 2026-12-22). The page source uses the same order. The Discord and GitHub links stay with the title.

**The log excerpt.** The title says the world answers, so the page shows it answering: a short passage from a recorded session, on the CRT canvas. It is the only picture the page needs. It is verbatim, from a single scene, and any cut is marked on screen. It names the recorder and links to its place in the full log. It is colored as `color complete` would have shown it, by the same colorizer the log pages use, so a returning player recognizes it at a glance. It holds still, with no typing effect. On a wide screen it never pushes one of the three answers off the first screen; on a phone it comes before the connect and install commands.

**Below the first screen**, in this order: the latest posts, the world (its counts, and the ways into the map, database and handbooks, in one section), the world in its own words, and the archive. Each links to its own page and stops. The full timeline belongs to `/about/`, not here.

Every figure is read at build time from the data the map and database pages ship. A home-page excerpt is a quotation: reproduced exactly, labelled with its source, and linked to the canonical copy. A paraphrase presented as an excerpt is a lie about the archive.

The world section is four figures, and each figure is the link to what it counts. Quotations from the game are cut from its own files when the site is built, and the build fails if the words are not there.

## Imagery

**The No Generated Art Rule.** No AI-generated illustration, texture or photograph goes on this site (Zach, 2026-12-22). A picture here is one of these:

- the game's own words, set in type or shown from a real log
- a screenshot of the real game or console
- a map, chart or diagram drawn from data
- a scan, photograph or drawing whose maker or source is known and credited

Two posts published before the rule keep their header art, by Zach's decision: "The Long Middle" and "Welcome Back, Serapis". They are the only exceptions, and the art stays with those posts.

If none of those fits, the page does without. Record the source of every raster file beside it, as `src/assets/paper/README.md` does.

**Paper.** The home page carries a faint scan of a real blank page from a 1902 book (`src/assets/paper/`). It is a material, not decoration: it stays faint enough that text contrast is unaffected, and it is dropped in forced-colors mode. No other page uses it.

## Elevation & Depth

**The system is flat.** There are no box-shadows, no blurs, no glows anywhere. Depth is conveyed two ways, both drawn from print: **hairline rules** (1–2px Ink borders) and **tonal cream layering** (Paper-Deep sits "above" Paper). That is the entire elevation vocabulary.

### Named Rules
**The Flat-Ink Rule.** Surfaces are flat at rest and flat on interaction. If something needs to feel raised, it gets a rule or a shift to Paper-Deep — never a shadow. State changes (hover, active) are conveyed by color and border, not by lifting. Paper and Paper-Deep sit only 1.13:1 apart, so Paper-Deep never appears without its hairline.

### Rules
Two weights: `--rule-hair` (1px) for every border and divider, `--rule-frame` (2px) for frames: the CRT, a figure, a Caution or Danger aside. Rule color is Ink; inside a panel, `--rule-faint`.

### Layers
Stacking order is a token, not a number: `--z-below`, `--z-raised` (a cell over its neighbour's rule), `--z-hud` (controls floating on a map or canvas), `--z-panel`, `--z-drawer`, `--z-tooltip`, `--z-modal`, `--z-skip` (the skip link outranks everything).

## Motion

Motion confirms a state change. Nothing animates into existence on load, and nothing moves for decoration. One curve, `--ease-out-expo`, and four durations: `--dur-press` 60ms (the letterpress depress), `--dur-fast` 120ms (hover color and border), `--dur-base` 200ms (a toggle or reveal), `--dur-panel` 250ms (a drawer). Reduced motion turns all of it off.

## Shapes

Sharp, printed geometry. Corners are square by default; the maximum radius anywhere is `2px` (`--rounded-micro`), used on cards, inputs, and small frames to soften a hairline join, never to look "rounded." The pawn mark and the brutalist rules reinforce a stamped, letterpress silhouette.

### Named Rules
**The 2px Rule.** Nothing on this site is rounder than 2px, with one exception: a true circle (`50%`) for a genuine dot (status indicator) or avatar. The `9999px` pill and `20px` radius that the old Hugo stylesheet carried are gone with it; the live stylesheets are the reference, and they hold the rule.

## Identity

### The mark

The pawn is five shapes on a `24 8 52 88` viewBox, filled with `currentColor`:

```
circle   cx=50 cy=23 r=12
rect     x=37 y=38 width=26 height=5
polygon  points=43,46 57,46 62,75 38,75
rect     x=31 y=77 width=38 height=6
rect     x=26 y=85 width=48 height=7
```

### The lockup

Pawn in Ink, then the name in the display serif, uppercase, two lines,
`line-height: 0.82`, `letter-spacing: 0.01em`. **DARK** is Ink. **PAWNS** is
Oxblood. Pawn and lettering sit in a flex row, vertically centred, `gap:
--space-sm`. The site header sets the pawn at `3.2rem` and the lettering at
`2rem`; smaller chrome scales both together.

The two words always share a left edge. DARK and PAWNS are different
lengths, so a centred parent will centre them against each other, which
reads as a different mark. The lettering pins its own alignment rather
than inheriting one; the lockup as a whole may sit wherever the layout
needs it.

### Named Rules

**The Wordmark Lockup Rule.** There is one mark and one lockup. The pawn is
always those five shapes at those coordinates: scale it and translate it
freely, but a redraw, a simplification, or a Unicode chess glyph is a
different mark, not the same mark smaller. The lettering is always stacked
with Oxblood on PAWNS alone — never one line, never a single colour, never
Oxblood on DARK. The mark is drawn in four runtimes that cannot share a
component (Astro, React, static HTML, and the favicon), so nothing but a check
keeps the copies identical: `make check-wordmark` enforces both halves, and it
exists because on 2026-09-16 the tree held three different pawn drawings and
two different lockups at once.

## Components

### Buttons
- **Shape:** sharp (radius `0`), sentence-case display serif. The button says what happens ("Enter the game"), in the same register as the page; the all-caps treatment belongs to the section bar.
- **Primary (`.btn-primary`):** Oxblood background, Paper text. Hover deepens to Oxblood-Deep.
- **Secondary (`.btn-secondary`):** transparent background, Ink text, 1px Ink border. Hover inverts to an Ink fill with Paper text.
- **Large (`.btn-lg`):** add to either for the one call to action on a title page (`--text-md`).
- **Disabled:** Paper-Deep fill, Ink-Muted text and border, no press.
- Both classes live in `global.css`, work on `<a>` and `<button>`, and stand at least 44px tall. A page never restyles them; it only places them. One primary per screen.

### Cards / Containers (`.card`)
- **Corner:** micro (`2px`). **Background:** Paper-Deep. **Border:** 1px Ink hairline. **Shadow:** none (see Elevation). Used for list items, section portals, guides.

### Inputs / Fields
- Warm Paper background, 1px Ink border, `2px` corners, at least 44px tall, Ink-Muted placeholder. Focus is an **oxblood outline**, not a glow or a shift to blue. Set globally at zero specificity (`:where()`), so the map, database and search can tune their own fields without fighting it.

### Status dot (`.status-dot`)
- A 0.6rem circle: Online green, Oxblood offline, Ink-Muted unknown or connecting. The state class (`online`/`offline`, `connected`/`disconnected`) goes on the parent, beside words that say the same thing. Only for genuine live status: the footer's server line and the `/play` connection.

### Touch targets
- Every link in navigation (the section bar, breadcrumbs, a docs version link) and every control is at least 24px tall on a phone; buttons and fields are 44px.

### Navigation
- **Section bar:** one shared, ruled bar (hairline top and bottom, newspaper style). On the left, what people come for: Play · World · Archive · Host · Blog. On the right, utility: Search · Docs · About · Support. Support is a section of the docs. Pages without an entry of their own mark the section they belong to: the map, database and zone, room, mob and item pages mark World, and the game logs mark Archive. A section page links to those near its top, since the bar no longer does. All-caps, letter-spaced; active section marked in Oxblood. Mobile: the bar collapses behind the `<details>` hamburger described under Layout, not a scrolling row.
- **Breadcrumbs:** one shared partial, `Section » Subsection » Page`; ancestors are Ink-Muted links that turn oxblood on hover, current page plain. Not shown on section indexes or top-level leaves.
- **Section card grid:** one shared card-grid pattern for all section indexes (title, description, meta count, oxblood hover) from a single partial and CSS block. **MUST** extend these shared patterns — no bespoke per-section nav, breadcrumbs, or index layouts.

### The Web Client (`/play`) — signature component
A physical CRT console in a paper housing. The `.terminal-frame` places a Paper control bar above the dark CRT canvas (`#0a0908`), and `#terminal` keeps its crisp 2px Ink border. Controls and connectivity dots use Oxblood and Ink. This is the ONE legitimate "terminal UI" on the site (see Don'ts) because it is the actual game.

The playable view borrows Mudlet's proportions: the game transcript dominates the left, and a narrow Paper dock holds the Dark Pawns mark, numeric vitals, the local map, and available room/character panels. The dock uses structured state beside the canonical text; it never paraphrases or reprints game output. Screen reader mode is an explicit, remembered xterm setting; the dock's numbers and room name remain readable without its map or color bars.

**One command line, at every width.** All typing happens in a real text field under the game text, so the browser's own editing, paste and assistive technology work. The canvas is for reading: typing or pasting while it has focus moves to the field, and a click that selects nothing does too. Up and Down walk earlier commands and give an unfinished one back; Page Up and Page Down scroll the game text. The field's label and placeholder say what the game is asking for, and it masks a password. Names and passwords never enter the history.

**The arrival guide explains the question the game is asking.** While someone signs in or makes a character, the dock holds one short panel per question: what it means, the original's limits, and buttons that type the answer. The game's own text stays the record of what happened, and typing always works. The guide recognizes the original wording, so a question it doesn't know simply has no panel. The control bar fills in the character as it's made. A new character then gets a short, hideable list of first things to try; a returning player doesn't. On a phone the guide sits between the game and the command line, never takes more than 46% of that space, and offers choices by name only. Chat, Directions and the phone tabs appear once there's a character to use them.

**Connection state is said in words, next to the field.** A drop shows what happened, what to do, and one filled Reconnect button above the command line, and the field keeps whatever was typed. After a reconnect it offers the last character's name. The canvas prints no connection address of its own.

**Phones (800px and under)** show one view at a time behind the bottom tabs. Status, Screen reader and Quit sit in a bar above the game until sign-in, then behind the Options button beside the vitals. Room descriptions broken by hand at 75 columns are rejoined into paragraphs before they wrap; prompts, speech, tables and maps keep the server's line breaks. This happens in the browser, and the server's bytes never change.

### The Log Screen (`/archive/logs/<slug>/`)
A recorded session from the original server, laid out like `/play`: the capture fills a CRT canvas under the same Paper control bar, and a narrow Paper dock beside it lists who is on screen and the log's provenance. The page fits the viewport and the log scrolls inside its own region, which takes keyboard focus; a `#L<n>` link scrolls that line into the region without moving the page. The text is the capture, line for line; the color is rebuilt from the C source, and each colored run carries the `color` level the server gated it on. The control bar offers only the game's own `color off / sparse / normal / complete` setting. The eight ANSI colors (`--ansi-*` in `src/pages/archive/logs/[slug].astro`) are tuned for the canvas and never appear outside it. At narrow widths the dock follows the screen, and on a phone the lines wrap with a hanging indent so each still starts at the left edge.

### The Interactive Map (`/map`) — signature component
Vintage ink-and-parchment cartography. Paper-Deep canvas, room nodes and connection lines stroked in Ink or Oxblood, brutalist `.btn-secondary` controls, cream inputs with oxblood focus. Rooms fill with the terrain tokens. NOTE: the graph view draws on a dark canvas with a second, lighter terrain palette and about thirty hardcoded colors in `src/scripts/map.js`. It is a dark surface the Paper Theme Lock does not sanction; settle that before tokenizing it.

### The Codex Database (`/database`) — signature component
A full-viewport, monospace codex browser for every mob and item the server loads (data from `/data/database.json`). A split layout (`#db-page`) sits under an ink top-rule; it opens with a "skyline" strip of Paper-Deep stat panels (`.skyline-panel`), then a searchable, filterable index. Monospace throughout: this is machine-readable game data on display, not editorial prose. Along with `/play` and `/map`, it is one of the three app-like surfaces where structure outranks expression.

## Do's and Don'ts

Concrete guardrails. These are enforceable by `impeccable detect` and by review; the anti-slop bans below are as binding as the palette.

### Do:
- **Do** lead with the specificity of the world. The archive is the pitch (see `PRODUCT.md`).
- **Do** keep Oxblood rare (The One Oxblood Rule) and every "black" as Ink (The Paper-Not-White Rule).
- **Do** convey depth with rules and cream layering only (The Flat-Ink Rule).
- **Do** write all public copy in `docs/brand-voice.md` Layer 3 (Frontline's Mythic Admin register).
- **Do** say what the page is, and what the visitor can do there, before anything else on it.
- **Do** make every path work with a keyboard and a screen reader, `/play` included.
- **Do** keep monospace for game and machine chrome exclusively.
- **Do** quote the world verbatim and label the source; derive any count from the shipped data at build time.

### Don't:
- **Don't** use em-dashes in UI copy — headlines, buttons, labels, nav, captions. (Sentence-level prose in long-form articles may, sparingly; chrome may not.)
- **Don't** use section-numbering eyebrows ("01 · Features", decorative "PART I" counters) or decorative colophons and filler tags. The `FILED UNDER … SEE ALSO` line is banned.
- **Don't** set a font size, spacing value, color, duration or z-index as a literal in a page or component. Use the token; if none fits, the system needs a decision, not a one-off.
- **Don't** put an eyebrow (a kicker) above a heading. The breadcrumb already says where you are, the heading says what this is, and the lede carries the counts. An eyebrow that repeats any of them is template decoration, and the site has none. The one surviving label is the record line in the `/database` sheet (`Mob Record · VNUM #… · zone`), which sits in a pane with no breadcrumb and carries the identifier: it is Micro in Ink-Muted, not Oxblood. If a new page seems to need an eyebrow, it needs a breadcrumb or a better heading.
- **Don't** build three-equal-card feature rows. Use asymmetric or two-column editorial layouts instead.
- **Don't** build fake terminal or dashboard UIs. The only real terminal is the game client at `/play`. The log screen and the home-page excerpt show the game's own recorded output, with no invented terminal chrome and no typing animation.
- **Don't** use gradients, box-shadows, glows, or any border radius > 2px (kill the `9999px` and `20px` offenders).
- **Don't** use pure `#FFFFFF`/`#000000` (except the CRT canvas and its ANSI colors), sans-serif fonts, or any color outside these tokens. A new hex value in a page or component is a bug; add a token or use one. Status is Oxblood (offline/error), Online green (success), Ink-Muted (unknown).
- **Don't** use gimmicky "spooky" assets (bats, cobwebs, dripping-blood text, flaming dividers). Cohesion comes from typography and editorial layout, not costume.
- **Don't** adopt SaaS marketing patterns: hero-with-gradient, "Get Started free" funnels, pills-on-images, mesh-blob backgrounds, testimonial carousels.
- **Don't** assert any fact, stat, or lore without a primary source (The Sourced-or-Silent Rule; see `PRODUCT.md`).
- **Don't** put version labels ("v2.0"), locale/time/weather strips, scroll cues, or down-arrow icons on a hero or marketing surface (tasteskill.dev).
- **Don't** use AI-generated art (The No Generated Art Rule).
- **Don't** float labels, tags, or photo-credit captions on top of images.
- **Don't** hand-roll `window.addEventListener('scroll')`; use `IntersectionObserver` or CSS scroll-driven animation. Most of this site needs no scroll JS at all.
- **Don't** double-rule list rows (border-top *and* border-bottom on every item); one hairline between items is the newspaper way.
- **Don't** use status dots decoratively; they appear only for genuine live status (server online/offline).

### Named Rules
**The Sourced-or-Silent Rule.** No claim, number, date, or piece of lore appears on any surface unless it traces to a primary source. When there is no source, the surface stays silent rather than plausible. (This is why the hallucinated "First Age" and the drifting room counts were slop.)

**The Archive-Is-The-Pitch Rule.** Marketing surfaces persuade through the depth, age, and specificity of the world, never through product-launch conventions. A 30-year-old world does not need a gradient hero.

## Posting News

- **Dispatch posts are manual:** a news post is a Markdown file in `website-astro/src/content/blog/`. `make new-post TITLE="..."` writes the draft scaffold; the blog collection schema fails the build if `title`, `date`, `description`, `textKind`, `source`, or `voiceLayer` is missing.
- **No changelog page:** `/changelog` redirects to the home page. Release history lives in git and in the blog, not in a generated feed.

## History facts

All dates, founders, and lineage are governed by `website/data/history.toml` (the single source of truth) and `src/content/archive/history.md` (the primary source). Never hardcode a founding fact anywhere else. Canonical: founded **September 1994**, ran to ~2010, Go rewrite 2026.
