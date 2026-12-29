#!/usr/bin/env python3
"""
Dark Pawns Unified Search Index Generator (Astro version)
Parses:
  1. Astro Content Collections (src/content/):
     - help/ (commands, spells, socials, info, wizhelp)
     - docs/ (Play, Host, Build, Reference, Project)
     - world/
     - blog/
     - archive/
  2. Game Database (data/database.json):
     - Mobs (every loaded mob, linked to /mobs/[vnum]/ and /database)
     - Items (every loaded object, linked to /items/[vnum]/ and /database)
  3. World Zones (map/world.json):
     - Zones (linked to /zones/[id]/ and /map)
     - Rooms (one entry per name in each zone, linked to /rooms/[vnum]/)
  4. Core Static Pages:
     - /play/, /map/, /database/, /about/, /credits/, /contact/, /privacy/

Outputs:
  website/static/data/search-index.json (served as /data/search-index.json by Astro)
"""

import os
import re
import json
import sys
import subprocess
from pathlib import Path

# Base paths
SCRIPTS_DIR = Path(__file__).resolve().parent
ASTRO_ROOT = SCRIPTS_DIR.parent
PROJECT_ROOT = ASTRO_ROOT.parent
CONTENT_DIR = ASTRO_ROOT / "src" / "content"
STATIC_DIR = PROJECT_ROOT / "website" / "static"
DATA_DIR = STATIC_DIR / "data"
MAP_DIR = STATIC_DIR / "map"
OUTPUT_FILE = DATA_DIR / "search-index.json"

def searchable_body(text: str) -> str:
    """The whole document as one lowercase line of words.

    Search previously matched titles, descriptions and slug-derived keywords
    only, so a phrase from inside a 2004 forum post, a help file or a blog post
    was unfindable. This is the text those queries need. It is never displayed;
    the description is still what a result shows.
    """
    text = re.sub(r'^---.*?^---', ' ', text, flags=re.S | re.M)
    # MDX component imports are build instructions, not page prose.
    text = re.sub(r'^import\s+.*$', ' ', text, flags=re.M)
    text = re.sub(r'`{1,3}[^`]*`{1,3}', ' ', text)
    text = re.sub(r'!?\[([^\]]*)\]\([^)]*\)', r'\1', text)
    text = re.sub(r'<[^>]+>', ' ', text)
    text = re.sub(r'[#>*_|\\]', ' ', text)
    return re.sub(r'\s+', ' ', text).strip().lower()


def yaml_list(content: str, key: str) -> list[str]:
    """Read a YAML block list of scalars, e.g.

        cast:
          - "Aiko"
          - "Vargus"

    The generic frontmatter parser only collects `- key: value` pairs, so the
    logs collection's plain string lists need their own reader."""
    m = re.search(rf"^{re.escape(key)}:\s*(.*)$", content, re.M)
    if not m:
        return []
    inline = m.group(1).strip()
    if inline.startswith('[') and inline.endswith(']'):
        inner = inline[1:-1].strip()
        return [item.strip().strip('"\'') for item in inner.split(',') if item.strip()]
    items: list[str] = []
    for line in content[m.end():].splitlines():
        if not line.strip():
            continue
        if not line[:1].isspace():
            break
        stripped = line.strip()
        if stripped.startswith('- '):
            items.append(stripped[2:].strip().strip('"\''))
        else:
            break
    return items


def clean_text(text: str, max_len: int = 200) -> str:
    """Strip markdown, html, newlines, and truncate."""
    if not text:
        return ""
    text = re.sub(r'```[\s\S]*?```', '', text)
    text = re.sub(r'<[^>]+>', '', text)
    text = re.sub(r'\[([^\]]+)\]\([^)]+\)', r'\1', text)
    text = re.sub(r'[#*`_~]', '', text)
    text = re.sub(r'\s+', ' ', text).strip()
    if len(text) > max_len:
        text = text[:max_len].rsplit(' ', 1)[0] + "…"
    return text

def parse_frontmatter(content: str):
    """Simple YAML frontmatter parser for Astro markdown files."""
    if not content.startswith('---'):
        return {}, content
    
    parts = content.split('---', 2)
    if len(parts) < 3:
        return {}, content
    
    fm_raw = parts[1]
    body = parts[2]
    
    meta = {}
    nested = []
    for raw_line in fm_raw.splitlines():
        if not raw_line.strip() or raw_line.lstrip().startswith('#'):
            continue
        indented = raw_line[:1].isspace() or raw_line.lstrip().startswith('- ')
        line = raw_line.strip()
        if ':' in line:
            key, val = line.split(':', 1)
            key = key.strip().lstrip('- ')
            val = val.strip().strip('"\'')
            if indented:
                # A list item under participants/topics. Collected for search
                # keywords, never allowed to shadow a top-level field.
                if key in ('name', 'title', 'author') and val:
                    nested.append(val)
                continue
            if val.lower() == 'true':
                val = True
            elif val.lower() == 'false':
                val = False
            meta[key] = val
    if nested:
        meta['_nested'] = nested

    return meta, body

def index_markdown_content():
    """Index help, docs, world, blog, and archive content."""
    entries = []

    taxonomy = json.loads(subprocess.run(
        ["node", str(ASTRO_ROOT / "scripts" / "command-taxonomy.mjs")],
        cwd=ASTRO_ROOT, check=True, capture_output=True, text=True,
    ).stdout)
    help_targets = {
        (topic["category"], topic["slug"]): (
            f"/docs/reference/commands/{group['slug']}/#{topic['anchor']}"
        )
        for group in taxonomy["groups"]
        for topic in group["topics"]
    }
    
    # 1. Help: the in-game help files the server loads (lib/text/help/*.hlp),
    # through the same parsed topics the grouped reference pages are built from.
    category_map = {
        "commands": "Command",
        "spells": "Spell",
        "socials": "Social",
        "info": "Info & Lore",
        "wizhelp": "Wizard Help"
    }
    for group in taxonomy["groups"]:
        for topic in group["topics"]:
            cat, slug, body = topic["category"], topic["slug"], topic["body"]
            target = help_targets[(cat, slug)]
            first_line = next((line.strip() for line in body.splitlines() if line.strip()), "")
            keywords = [slug.replace("-", " ")]
            if cat == "spells":
                keywords.extend(["spell", "magic", "cast"])
            elif cat == "commands":
                keywords.extend(["command", "syntax", "how to"])
            entries.append({
                "t": topic["title"],
                "c": "help",
                "s": category_map.get(cat, cat.title()),
                "u": target,
                # Deduplicated but order-stable. A bare set reorders on
                # every run, because Python randomises string hashing per
                # process, so 261 entries changed on every regeneration
                # with identical keywords in a different order. That churn
                # dirtied the tree after every build and buried real diffs.
                "k": " ".join(dict.fromkeys(keywords)),
                "d": clean_text(first_line, 160),
                # Plain game text, not Markdown: "<subject>" is a word to find.
                "b": re.sub(r"\s+", " ", body).strip().lower(),
                "v": 0
            })

    # 2. Docs Collection
    docs_dir = CONTENT_DIR / "docs"
    if docs_dir.exists():
        # Docs pages may be .md or .mdx; both publish the same routes.
        doc_files = sorted(
            path
            for pattern in ("*.md", "*.mdx")
            for path in docs_dir.rglob(pattern)
        )
        for md_file in doc_files:
            if md_file.name.startswith("_"):
                continue
            rel_path = md_file.relative_to(docs_dir)
            parts = rel_path.parts
            section = parts[0] if len(parts) > 1 else ""
            slug = md_file.stem
            doc_path = rel_path.with_suffix("").as_posix()
            doc_path = re.sub(r"(^|/)index$", "", doc_path).strip("/")
            url = f"/docs/{doc_path}/" if doc_path else "/docs/"
            
            try:
                content = md_file.read_text(encoding='utf-8', errors='ignore')
                meta, body = parse_frontmatter(content)
                if meta.get("draft") is True:
                    continue
                title = meta.get("title", slug.replace("-", " ").title())
                desc = meta.get("description", clean_text(body, 160))
                
                entries.append({
                    "t": title,
                    "c": "docs",
                    "s": f"Docs · {section.title()}" if section else "Docs",
                    "u": url,
                    "k": f"documentation {section} {slug.replace('-', ' ')}",
                    "d": desc,
                    "b": searchable_body(body),
                    "v": 0
                })
            except Exception as e:
                print(f"Warning parsing docs file {md_file}: {e}", file=sys.stderr)

    # 3. World Collection
    world_dir = CONTENT_DIR / "world"
    if world_dir.exists():
        for md_file in sorted(world_dir.glob("*.md")):
            if md_file.name.startswith("_"):
                continue
            slug = md_file.stem
            try:
                content = md_file.read_text(encoding='utf-8', errors='ignore')
                meta, body = parse_frontmatter(content)
                if meta.get("draft") is True:
                    continue
                title = meta.get("title", slug.replace("-", " ").title())
                desc = meta.get("description", clean_text(body, 160))
                
                entries.append({
                    "t": title,
                    "c": "world",
                    "s": "World Lore",
                    "u": f"/world/{slug}/",
                    "k": f"world lore {slug.replace('-', ' ')}",
                    "d": desc,
                    "b": searchable_body(body),
                    "v": 0
                })
            except Exception as e:
                print(f"Warning parsing world file {md_file}: {e}", file=sys.stderr)

    # 4. Blog Collection
    blog_dir = CONTENT_DIR / "blog"
    if blog_dir.exists():
        for md_file in sorted(blog_dir.glob("*.md")):
            if md_file.name.startswith("_"):
                continue
            slug = md_file.stem
            try:
                content = md_file.read_text(encoding='utf-8', errors='ignore')
                meta, body = parse_frontmatter(content)
                if meta.get("draft") is True:
                    continue
                title = meta.get("title", slug.replace("-", " ").title())
                desc = meta.get("description", clean_text(body, 160))
                
                entries.append({
                    "t": title,
                    "c": "docs",
                    "s": "Blog · Dispatch",
                    "u": f"/blog/{slug}/",
                    "k": f"blog dispatch article {slug.replace('-', ' ')}",
                    "d": desc,
                    "b": searchable_body(body),
                    "v": 0
                })
            except Exception as e:
                print(f"Warning parsing blog file {md_file}: {e}", file=sys.stderr)

    # 5. Archive Collection
    archive_dir = CONTENT_DIR / "archive"
    if archive_dir.exists():
        for md_file in sorted(archive_dir.glob("*.md")):
            if md_file.name.startswith("_"):
                continue
            slug = md_file.stem
            try:
                content = md_file.read_text(encoding='utf-8', errors='ignore')
                meta, body = parse_frontmatter(content)
                if meta.get("draft") is True:
                    continue
                title = meta.get("title", slug.replace("-", " ").title())
                desc = meta.get("description", clean_text(body, 160))
                
                # Who spoke, and which board. These are the keys a returning
                # player actually types, and they exist nowhere in the prose.
                people = " ".join(meta.get("_nested", []))
                board = meta.get("board", "")
                kind = meta.get("kind", "").replace("-", " ")
                section_map = {
                    "dp-players.com": "dp-players.com, 2004",
                    "darkpawns.com": "darkpawns.com, 2002-2005",
                }
                entries.append({
                    "t": title,
                    "c": "archive",
                    "s": section_map.get(meta.get("sourceSite", ""), "Community Archive"),
                    "u": f"/archive/{slug}/",
                    "k": f"archive {kind} {board} {people}".strip(),
                    "d": desc,
                    "b": searchable_body(body),
                    "v": 0
                })
            except Exception as e:
                print(f"Warning parsing archive file {md_file}: {e}", file=sys.stderr)

    # 6. Logs Collection
    logs_dir = CONTENT_DIR / "logs"
    if logs_dir.exists():
        characters: dict[str, dict] = {}
        for md_file in sorted(logs_dir.glob("*.md")):
            if md_file.name.startswith("_"):
                continue
            slug = md_file.stem
            try:
                content = md_file.read_text(encoding='utf-8', errors='ignore')
                meta, _ = parse_frontmatter(content)
                title = meta.get("title", slug)
                recorded_by = yaml_list(content, "recordedBy")
                # The cast is what a returning player types into the search box,
                # so it becomes keywords and the description. Mirrors
                # describeLog in src/lib/mudlog/entry.ts.
                cast = yaml_list(content, "cast")
                for name in cast:
                    key = name.lower()
                    row = characters.setdefault(key, {"name": name, "logs": []})
                    row["logs"].append(title)
                on_screen = [n for n in cast if n not in recorded_by]
                lines = int(meta.get("lines", "0") or 0)
                desc = f"{title}, a {lines:,}-line game log from the original Dark Pawns server"
                if recorded_by:
                    desc += f", recorded by {' and '.join(recorded_by)}"
                when = re.search(r'^date:\n  text: "([^"]+)"', content, re.M)
                if when:
                    text = when.group(1)
                    desc += f", played {'on ' + text if text[0].isdigit() else text[0].lower() + text[1:]}"
                desc += "."
                if on_screen:
                    more = f" and {len(on_screen) - 12} more" if len(on_screen) > 12 else ""
                    desc += f" On screen: {', '.join(on_screen[:12])}{more}."

                entries.append({
                    "t": title,
                    "c": "logs",
                    "s": f"Log · {' and '.join(recorded_by)}" if recorded_by else "Game log",
                    "u": f"/archive/logs/{slug}/",
                    "k": f"log logs archive {' '.join(cast)}".strip(),
                    "d": desc,
                    "b": "",
                    "v": 0
                })
            except Exception as e:
                print(f"Warning parsing log file {md_file}: {e}", file=sys.stderr)

        # One entry per character so a name search lands on the character page.
        for key, row in sorted(characters.items()):
            count = len(row["logs"])
            entries.append({
                "t": row["name"],
                "c": "logs",
                "s": "Character in the logs",
                "u": f"/archive/logs/characters/{key}/",
                "k": f"character log logs archive {row['name']}",
                "d": f"{row['name']} appears in {count} {'log' if count == 1 else 'logs'} from the original Dark Pawns server.",
                "b": searchable_body(" ".join(row["logs"])),
                "v": 0
            })

    return entries


def index_database():
    """Index mobs and items from database.json."""
    db_file = DATA_DIR / "database.json"
    if not db_file.exists():
        print(f"Warning: {db_file} not found. Skipping mobs and items.", file=sys.stderr)
        return []
    
    entries = []
    try:
        with open(db_file, 'r', encoding='utf-8') as f:
            data = json.load(f)
            
        # Index Mobs (dict of vnum -> mob)
        mobs = data.get("mobs", {})
        mob_list = mobs.values() if isinstance(mobs, dict) else mobs
        for mob in mob_list:
            vnum = mob.get("v", 0)
            name = mob.get("s") or mob.get("k") or f"Mob #{vnum}"
            level = mob.get("lvl", 1)
            align_val = mob.get("alg", 0)
            align = "Good" if align_val >= 300 else ("Evil" if align_val <= -300 else "Neutral")
            race_name = mob.get("rcn") or ""
            keywords = mob.get("k", "")
            spawns = mob.get("spw", [])
            spawn_rooms = " ".join(s.get("name", "") for s in spawns[:3] if s.get("name"))
            first_room = spawns[0].get("name", "") if spawns else ""
            long_desc = mob.get("l") or mob.get("d") or f"Level {level} {align} {race_name} NPC in Dark Pawns."
            if first_room:
                long_desc = f"{long_desc} (Spawns: {first_room})"
            
            sub_parts = [f"Lvl {level}"]
            if race_name:
                sub_parts.append(race_name)
            sub_parts.append(align)
            if mob.get("shop"):
                sub_parts.append("Shop")
            
            entries.append({
                "t": name,
                "c": "mobs",
                "s": " · ".join(sub_parts),
                "u": f"/database/#mob-{vnum}",
                "k": f"mob npc {keywords} {race_name} {spawn_rooms} #{vnum}",
                "d": clean_text(long_desc, 150),
                "v": vnum
            })
            
        # Index Items (dict of vnum -> item)
        items = data.get("items", {}) or data.get("objects", {})
        item_list = items.values() if isinstance(items, dict) else items
        for item in item_list:
            vnum = item.get("v", 0)
            name = item.get("s") or item.get("k") or f"Item #{vnum}"
            item_type = str(item.get("type", "ITEM")).upper()
            wear_list = [w for w in item.get("wear", []) if w != "TAKE"]
            wear_str = f" · {' '.join(wear_list[:2])}" if wear_list else ""
            affects = item.get("aff", [])
            aff_str = ", ".join(
                f"{'+' if a.get('modifier', 0) >= 0 else ''}{a.get('modifier', 0)} {a.get('location', '')}"
                for a in affects if a.get("location")
            )
            keywords = item.get("k", "")
            action_desc = item.get("l") or f"VNUM {vnum} {item_type}{wear_str}."
            if aff_str:
                action_desc = f"{action_desc} ({aff_str})"
            
            entries.append({
                "t": name,
                "c": "items",
                "s": f"{item_type}{wear_str}",
                "u": f"/database/#item-{vnum}",
                "k": f"item object equipment {item_type.lower()} {keywords} {aff_str} #{vnum}",
                "d": clean_text(action_desc, 150),
                "v": vnum
            })
            
    except Exception as e:
        print(f"Error indexing database.json: {e}", file=sys.stderr)
        
    return entries

def index_world_map():
    """Index zones from world.json."""
    world_file = MAP_DIR / "world.json"
    if not world_file.exists():
        print(f"Warning: {world_file} not found. Skipping world zones.", file=sys.stderr)
        return []
    
    entries = []
    try:
        with open(world_file, 'r', encoding='utf-8') as f:
            data = json.load(f)
            
        zones = data.get("zones", [])
        for zone in zones:
            zone_id = zone.get("id") or zone.get("zone_number") or zone.get("vnum", 0)
            name = zone.get("name", f"Zone {zone_id}")
            builders = zone.get("builders") or zone.get("author") or ""
            room_count = len(zone.get("rooms", [])) if "rooms" in zone else 0
            
            desc = f"{room_count} room{'' if room_count == 1 else 's'}."
            if builders:
                desc += f" Built by {builders}."
                
            entries.append({
                "t": name,
                "c": "world",
                "s": f"Map Zone #{zone_id}",
                "u": f"/zones/{zone_id}/",
                "k": f"zone map area world room #{zone_id} {builders}",
                "d": desc,
                "v": zone_id
            })
    except Exception as e:
        print(f"Error indexing world.json: {e}", file=sys.stderr)
        
    return entries

def index_rooms():
    """Index rooms from world.json, one entry per name in each zone.

    1,110 rooms are called "On the Ocean". Listed one by one they would bury
    everything else, so rooms that share a name and a zone share an entry,
    and `r` keeps every number so each is still found by its own.
    """
    zones = json.loads((MAP_DIR / "world.json").read_text(encoding="utf-8"))["zones"]
    entries = []
    for zone in zones:
        named = {}
        for room in zone["rooms"]:
            named.setdefault(room["name"], []).append(room)
        for name, rooms in named.items():
            first = rooms[0]
            place = f"{len(rooms)} rooms in" if len(rooms) > 1 else "In"
            desc = f"{place} {zone['name']}. {clean_text(first['desc'], 110)}".strip()
            entry = {
                "t": name,
                "c": "world",
                "s": "Room",
                "u": f"/rooms/{first['id']}/",
                "k": f"room {zone['name']} #{first['id']}",
                "d": desc,
                "v": first["id"],
            }
            if len(rooms) > 1:
                entry["r"] = [room["id"] for room in rooms]
            entries.append(entry)
    return entries

def index_releases():
    """Release notes, newest first; the site builds their pages from these files."""
    files = sorted(
        (PROJECT_ROOT / "docs" / "releases").glob("v*.md"),
        key=lambda path: [int(part) for part in path.stem[1:].split(".")], reverse=True,
    )
    return [{
        "t": f"Dark Pawns {path.stem}",
        "c": "docs",
        "s": "Docs · Releases",
        "u": f"/docs/releases/{path.stem.replace('.', '-')}/",
        "k": "release notes version changelog update",
        "d": f"What changed in Dark Pawns {path.stem}.",
        "b": searchable_body(path.read_text(encoding="utf-8")),
        "v": 0,
    } for path in files]

def index_static_pages():
    """Index primary application and core landing pages."""
    return [
        {
            "t": "Download & Host Dark Pawns",
            "c": "pages",
            "s": "Install",
            "u": "/download/",
            "k": "download install host server macos linux windows arm64 x86-64 setup own world",
            "d": "Install Dark Pawns, download platform archives, and run a world of your own.",
            "v": 0
        },
        {
            "t": "Play in Browser",
            "c": "pages",
            "s": "CRT Terminal",
            "u": "/play/",
            "k": "play terminal xterm telnet client connect web client",
            "d": "Interactive CRT terminal console to connect and play Dark Pawns directly in your browser.",
            "v": 0
        },
        {
            "t": "Interactive World Map",
            "c": "world",
            "s": "Cartography",
            "u": "/map/",
            "k": "map cartography world atlas rooms navigation graph d3",
            "d": "Chart of the whole world, with routes and speedwalks between any two places.",
            "v": 0
        },
        {
            "t": "Mob & Item Codex",
            "c": "pages",
            "s": "Database",
            "u": "/database/",
            "k": "database codex inspector mobs items equipment search monsters",
            "d": "Complete searchable codex of all monsters, NPCs, weapons, armor, and equipment in the game.",
            "v": 0
        },
        {
            "t": "About Dark Pawns",
            "c": "pages",
            "s": "History",
            "u": "/about/",
            "k": "about history story timeline dpreturns lineage engine diku merc circlemud",
            "d": "The sourced history of Dark Pawns, from its 1994 founding to the 2026 Go restoration.",
            "v": 0
        },
        {
            "t": "Credits & Staff",
            "c": "pages",
            "s": "Credits",
            "u": "/credits/",
            "k": "credits staff wizards immortals developers authors builders",
            "d": "Historical staff rosters, immortals, builders, and restoration contributors.",
            "v": 0
        },
        {
            "t": "Contact & Feedback",
            "c": "pages",
            "s": "Contact",
            "u": "/contact/",
            "k": "contact feedback bug report message admin",
            "d": "Send private feedback, bug reports, or restoration inquiries directly to the team.",
            "v": 0
        },
        {
            "t": "Privacy Policy",
            "c": "pages",
            "s": "Policy",
            "u": "/privacy/",
            "k": "privacy policy data cookies analytics security",
            "d": "Dark Pawns privacy policy and data governance practices.",
            "v": 0
        },
        *({"t": t, "c": c, "s": s, "u": u, "k": k, "d": d, "v": 0} for t, c, s, u, k, d in (
            ("Discord", "pages", "Community", "/discord/", "discord chat community help", "Join the Dark Pawns Discord to ask a question or find people to play with."),
            ("DPReturns", "pages", "History", "/about/dpreturns/", "dpreturns darkpawns.net revival slayer vintage 2019", "What the public record tells us about the 2019 Dark Pawns revival."),
            ("Restoration activity", "pages", "Project", "/about/project/", "project activity github contribute development", "The current work on the Go port and how to help."),
            ("Which Dark Pawns?", "pages", "Servers", "/about/#which-dark-pawns", "unbound noblecache darkpawns.net dark knights remorted servers versions", "The four Dark Pawns servers running today and how they differ."),
            ("The World", "world", "Field manual", "/world/", "world classes races skills zones manual", "Classes, races, skills, combat and every zone of the world."),
            ("Zone index", "world", "Zones", "/zones/", "zones areas list levels", "Every zone in the game."),
            ("All mobs", "mobs", "Index", "/mobs/", "mobs monsters npcs list", "Every mob the game loads."),
            ("All items", "items", "Index", "/items/", "items equipment weapons armor list", "Every item the game loads."),
            ("The Archive", "archive", "Index", "/archive/", "archive history websites forums usenet", "What survives of the original community: websites, forums and Usenet posts."),
            ("Game logs", "logs", "Index", "/archive/logs/", "game logs recorded sessions", "Sessions recorded by players of the original game."),
            ("Characters in the logs", "logs", "Index", "/archive/logs/characters/", "characters players names cast", "Everyone named in the game logs, and the logs they appear in."),
            ("Blog", "docs", "Blog", "/blog/", "blog posts news", "Notes on the port, the world and the development of Dark Pawns."),
            ("Commands", "docs", "Docs · Reference", "/docs/reference/commands/", "commands help files spells socials", "Every command, spell and social, in the game's own help text."),
            ("Releases", "docs", "Docs · Releases", "/docs/releases/", "releases versions changelog", "Release notes for every version, newest first."),
            ("Public API", "docs", "Docs · Reference", "/docs/reference/api/public/", "api public http json openapi", "The public HTTP API: what each address returns."),
            ("Admin API", "docs", "Docs · Reference", "/docs/reference/api/admin/", "api admin http json openapi operator", "The admin HTTP API, for people who run a server."),
            ("Observer API", "docs", "Docs · Reference", "/docs/reference/api/observer/", "api observer http json openapi spectator live feed", "The read-only HTTP API that Observer watches a game through."),
        ))
    ]

def main():
    print("Generating Dark Pawns unified search index (Astro)...")
    DATA_DIR.mkdir(parents=True, exist_ok=True)
    
    entries = []
    
    # 1. Static Core Pages
    static_pages = index_static_pages()
    entries.extend(static_pages)
    
    # 2. Markdown Content (Help, Docs, World, Blog, Archive)
    md_entries = index_markdown_content()
    entries.extend(md_entries)
    print(f"  → Indexed {len(md_entries)} Markdown topics across Help, Docs, World, Blog, and Archive")
    
    # 3. Mobs & Items from Database
    db_entries = index_database()
    entries.extend(db_entries)
    print(f"  → Indexed {len(db_entries)} Mobs and Items from database")
    
    # 4. World Map Zones
    zone_entries = index_world_map()
    entries.extend(zone_entries)
    print(f"  → Indexed {len(zone_entries)} World Zones")

    entries.extend(index_releases())

    # 5. Rooms, last: equal matches keep this order, so a mob, an item or a
    # help file wins over a room that only shares a word with it.
    room_entries = index_rooms()
    entries.extend(room_entries)
    print(f"  → Indexed {len(room_entries)} room names")
    
    # Write to output file (minified)
    with open(OUTPUT_FILE, 'w', encoding='utf-8') as f:
        json.dump(entries, f, ensure_ascii=False, separators=(',', ':'))
        
    size_kb = OUTPUT_FILE.stat().st_size / 1024
    print(f"✓ Saved {len(entries)} search entries to {OUTPUT_FILE} ({size_kb:.1f} KB)")

if __name__ == "__main__":
    main()
