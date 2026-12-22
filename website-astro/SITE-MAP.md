# Site map

Where everything on darkpawns.org lives, and which page owns each topic. Check here before adding a page. If a topic already has an owner, extend that page.

The route-by-route list is generated: `content-inventory.csv`. This page is the plan behind it.

## The menu

| Menu | Answers | Main pages |
|---|---|---|
| **Play** | Let me in. | `/play/` |
| **World** | What's in the game? | `/world/`, `/map/`, `/database/`, and the zone, room, mob and item records |
| **Archive** | What survives from back then? | `/archive/`, `/archive/logs/` |
| **Host** | How do I run my own? | `/download/` |
| **Blog** | What's new, and what did we learn? | `/blog/` |
| **Docs** | How do I do this? | `/docs/`: Play, Support, Host, Build, Reference, Project, Releases |
| **About** | What is this, and who made it? | `/about/`, `/credits/` |
| **Support** | Who can help me? | `/docs/support/`, `/contact/`, `/discord/` |

## One owner per topic

| Topic | Owner | Everyone else |
|---|---|---|
| Server address and ports | `/docs/play/connect-client/` | may show the address; links here for setup |
| Mudlet | `/docs/play/mudlet/` | links here |
| A new player's first steps | `/docs/play/first-hour/` | links here |
| Can't connect, lost password | `/docs/support/cannot-connect/` | links here |
| Installing a server | `/docs/host/install/` | `/download/` has the commands and files, then links here |
| Commands, spells and help text | `/docs/reference/commands/` | quotes it exactly, with a link |
| Classes, races, skills, zones | `/world/` | links here |
| The timeline | `/about/` | links here |
| Other Dark Pawns servers | `/about/#which-dark-pawns` | links here |
| Original documents | `/archive/` | a page that reprints one names the archive copy as canonical |
| How the port is checked | `/docs/project/port-fidelity/` | links here |

## Rules

1. **Moving or removing a page needs a redirect** in `astro.config.mjs`, or in `scripts/docs-redirects.json` for a docs page. The web server's own list is `website/deploy/redirects.caddy`, which is generated and installed separately from a site deploy.
2. **A redirect goes straight to the final page**, never to another redirect.
3. **Titles say what the page is to someone who has never heard of it.** On the home page that includes the word MUD.
4. **Structured data tells the truth.** Things in the game are never marked up as products, places to visit or real people.
5. **Room pages stay out of search engines.** They are for the map and for links between records. Each is marked `noindex` and left out of the sitemap, and must not be blocked in `robots.txt`, or search engines can't read the mark.
6. **Generated files are committed fresh.** `make check-generated` fails when the committed world data, search index or redirect list no longer matches its source.
