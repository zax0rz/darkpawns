# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## What Dark Pawns is

A 1994 MUD, resurrected. Dark Pawns is a dark-fantasy, text-based multiplayer game that opened in September 1994, closed around 2010, and came back in 2026 as an open-source Go server. The Go server is a faithful port: it sends players the same text the original C game did.

darkpawns.org is the game's front door, its manual, and its archive.

## Three things every visitor sees first

The home page answers these before anything else (Zach, 2026-12-22):

1. **What this is:** a 1994 MUD, resurrected.
2. **How to play:** in the browser, or `telnet darkpawns.org 7777`.
3. **How to host it:** the one-line install command.

Discord and GitHub links sit above the fold with them. Layout rules are in `DESIGN.md`, under The front page.

## Users

The site serves everyone below. When their needs collide on one page, the order here decides.

| Who | What they came for | Where the site answers |
|---|---|---|
| **New players**, many of whom have never seen a text game | What is this, and what do I type? | Home, `/play/`, Your first hour |
| **Former players**, 1994 to 2010 | Is it really the same game? Is anyone I knew in here? | `/archive/`, game logs, `/credits/`, `/docs/play/connect-client/` |
| **Self-hosters** | Install it, run it, keep it running | `/download/`, Host docs |
| **Anyone who is stuck** | A person or a fix | Discord, `/contact/`, troubleshooting docs |
| **Tinkerers**: MUD people, developers, researchers | How the port works and how it is proven | Project docs, blog, GitHub |
| **Bots and agents that read** | Clean, structured, citable text | `llms.txt`, Markdown copies, JSON records |

**Disabled players are in every row, not a row of their own.** Text games have long had blind players, so screen reader and keyboard use are core paths through the site and `/play/`. The target is WCAG 2.2 AA.

**Readers are not players.** Bots may read everything here, as `robots.txt` says. The game at darkpawns.org is the Classic server and it is for people. The site does not offer or promote agent play.

## Positioning

Dark Pawns is one specific world with its own history, builders and voice, brought back from its own source code. Its claim is that the port is faithful, and that anyone can check: the original C server is run beside the Go server and their output is compared.

It is not a MUD framework, a remake, or a SaaS product. The community revival at darkpawns.net is a separate game with its own history, and the site credits it.

## Ways in

- **Browser:** `/play/`. A new name at the prompt starts making a character. There is no guest login: the original never had one, and v1.0.0 removed it.
- **Any MUD client or telnet:** `darkpawns.org`, port `7777`. Unencrypted, so a password sent there can be read on the way.
- **Encrypted:** the same host, port `7778` with TLS. Recommended for anyone with a password to protect.
- **Your own server:** the install command on the home page and `/download/`, for macOS, Linux and Windows.

Show `telnet darkpawns.org 7777` as the famous front door, with the encrypted port beside it.

## Capabilities and constraints

- Astro and Starlight, static, deployed from this repository. Content is Markdown in git. There is no CMS and no plan for one.
- World, map, database and help pages are generated from the files the server loads.
- Every page has a machine-readable form where one makes sense: Markdown copies, JSON records, JSON-LD, `llms.txt`.
- Character management from the web is a future idea. Don't reserve navigation or build stubs for it.

## Brand commitments

- **Voice:** `docs/brand-voice.md`. Public site copy uses Layer 3, Frontline's Mythic Admin register. The world is hostile; the developers are not.
- **Look:** a worn Stephen King paperback. Cream paper, one oxblood accent, editorial layout. See `DESIGN.md`.
- **Identity:** the pawn mark, the two-line wordmark, and "Like a great game of chess…".
- **No AI-generated art.** The game is text, and the site shows it (Zach, 2026-12-22). The rule and its two exceptions are in `DESIGN.md`, under Imagery.

## Evidence on hand

- **History:** `website/data/history.toml` holds dates and founders with sources; `src/content/archive/history.md` is Frontline's own account.
- **The record:** recovered site pages, forum threads and Usenet posts, plus the game logs Vargus donated. `ARCHIVE-POLICY.md` says what may be published.
- **The world:** `lib/world/` and `lib/text/help/`. The surviving files are the game as it stood when it closed, not as it opened in 1994. Never call them "the 1994 files".

Counts of rooms, mobs, items, help topics, logs and archive records are derived at build time. Don't type them into a page, or into this file.

**Never fabricate:** player counts, testimonials, benchmarks, lore, or history. The 2019 start of the darkpawns.net revival is sourced to its October 2019 announcement; the gaps after it are still gaps.

## Product principles

1. **Say what it is first.** A visitor who has never heard of a MUD should know within seconds what this is, how to play, and how to host.
2. **Show the game.** One real exchange from a log does more than a paragraph about it.
3. **Sourced or silent.** If a fact is not in a primary source, it does not go on the site.
4. **The game is the game.** Fidelity to the original outranks modern convenience.
5. **The archive is the pitch.** The depth of the world persuades. Marketing patterns do not.
6. **One fact, one home.** Counts are derived, instructions live on one page, and other pages link there.
