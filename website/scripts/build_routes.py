#!/usr/bin/env python3
"""Build static/map/routes.json: everything the route planner needs to know
about moving through the world, taken from the world files and from the same
Go tables the server enforces.

The planner must never send a player somewhere the server would stop them.
So the movement rules below mirror pkg/game, and the tables they need
(blocking guards, guild doorways, the newbie gate) are read from the Go
source rather than copied here. If those tables change shape, this script
fails instead of guessing.

    python3 website/scripts/build_routes.py

Rules mirrored (pkg/game/act_movement.go unless noted):
  - Sector 7 (water, no swim) needs waterwalk, fly or a boat item.
  - Sector 8 (underwater) drowns you without water breathing
    (pkg/game/room_activity.go).
  - Each step costs (movementLoss[from] + movementLoss[to]) / 2 movement.
  - A death-trap room (flag bit 1) kills on entry.
  - A tunnel room (bit 8) holds one player; indoors (bit 3) refuses mounts.
  - A door's state at boot comes from the zone's D resets: 0 open,
    1 closed, 2 closed and locked. Locked doors need the exit's key.
  - Guard mobs and guild guards block one direction from one room
    (pkg/game/spec_assign.go, class_tables.go).
"""
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
WORLD = ROOT / "lib/world"
GAME = ROOT / "pkg/game"
OUT = ROOT / "website/static/map/routes.json"
DATABASE = ROOT / "website/static/data/database.json"

DIRS = ["n", "e", "s", "w", "u", "d"]
DIR_WORDS = ["north", "east", "south", "west", "up", "down"]

# Room flag bits (pkg/game/act_movement.go).
FLAG_DEATH, FLAG_INDOORS, FLAG_TUNNEL = 1, 3, 8


def go_source(name):
    return (GAME / name).read_text()


def go_int_const(name, filename):
    m = re.search(rf"\b{name}\s*=\s*(\d+)", go_source(filename))
    if not m:
        sys.exit(f"build_routes: {name} not found in pkg/game/{filename}")
    return int(m.group(1))


def movement_loss():
    src = go_source("act_movement.go")
    block = re.search(r"var movementLoss = \[\]int\{(.*?)\n\}", src, re.S)
    if not block:
        sys.exit("build_routes: movementLoss table not found")
    values = [int(v) for v in re.findall(r"^\s*(\d+),", block.group(1), re.M)]
    if len(values) != 16:
        sys.exit(f"build_routes: movementLoss has {len(values)} entries, expected 16")
    return values


def mob_specs():
    src = go_source("spec_assign.go")
    return {int(v): s for v, s in re.findall(r"^\s*(\d+):\s*\"([a-z_]+)\"", src, re.M)}


def guild_doorways():
    src = go_source("class_tables.go")
    block = re.search(r"var GuildInfo = \[\]GuildInfoEntry\{(.*?)\n\}", src, re.S)
    if not block:
        sys.exit("build_routes: GuildInfo table not found")
    rows = re.findall(r"\{(Class\w+),\s*(\d+),\s*(\d+)\}", block.group(1))
    if not rows:
        sys.exit("build_routes: GuildInfo has no rows")
    return [(cls.removeprefix("Class"), int(room), int(d)) for cls, room, d in rows]


def indexed(kind):
    """The files the server loads, in its order: the folder's index file."""
    names = []
    for line in (WORLD / kind / "index").read_text().split():
        if line == "$":
            break
        names.append(WORLD / kind / line)
    return names


def read_tilde(lines, i):
    parts = []
    while i < len(lines):
        line = lines[i]
        i += 1
        if "~" in line:
            parts.append(line.split("~", 1)[0])
            break
        parts.append(line)
    return "\n".join(parts).strip(), i


def flag_bit(words, bit):
    word = bit // 32
    if word >= len(words):
        return False
    try:
        return bool(int(words[word]) & (1 << (bit % 32)))
    except ValueError:
        return False


def parse_rooms():
    rooms = {}
    for f in indexed("wld"):
        lines = f.read_text(errors="replace").splitlines()
        i = 0
        while i < len(lines):
            line = lines[i].strip()
            i += 1
            if line in ("$~", "$", "#$"):
                break
            if not re.fullmatch(r"#\d+", line):
                continue
            vnum = int(line[1:])
            name, i = read_tilde(lines, i)
            _, i = read_tilde(lines, i)
            fields = lines[i].split()
            i += 1
            words = fields[1:5]
            room = {
                "zone": int(fields[0]),
                "name": name,
                "sector": int(fields[5]),
                "death": flag_bit(words, FLAG_DEATH),
                "indoors": flag_bit(words, FLAG_INDOORS),
                "tunnel": flag_bit(words, FLAG_TUNNEL),
                "exits": {},
            }
            while i < len(lines):
                tok = lines[i].strip()
                i += 1
                if tok == "S":
                    break
                if re.fullmatch(r"D[0-5]", tok):
                    d = int(tok[1:])
                    _, i = read_tilde(lines, i)
                    keywords, i = read_tilde(lines, i)
                    nums = lines[i].split()
                    i += 1
                    if len(nums) >= 3:
                        state, key, to = int(nums[0]), int(nums[1]), int(nums[2])
                        room["exits"][d] = {
                            "to": to,
                            "door": state in (1, 2),
                            "pickproof": state == 2,
                            "key": key,
                            "keywords": keywords.split()[0] if keywords.split() else "door",
                            "reset": 0,
                        }
                elif tok == "E":
                    _, i = read_tilde(lines, i)
                    _, i = read_tilde(lines, i)
            rooms[vnum] = room
    return rooms


def parse_zones(rooms):
    zones = {}
    for f in indexed("zon"):
        lines = f.read_text(errors="replace").splitlines()
        i = 0
        while i < len(lines):
            line = lines[i].strip()
            i += 1
            if re.fullmatch(r"#\d+", line):
                vnum = int(line[1:])
                name, i = read_tilde(lines, i)
                zones[vnum] = name
                continue
            parts = line.split()
            # D <if> <room> <dir> <state>: the door's state at boot and on reset.
            if parts[:1] == ["D"] and len(parts) >= 5:
                room, d, state = int(parts[2]), int(parts[3]), int(parts[4])
                ext = rooms.get(room, {}).get("exits", {}).get(d)
                if ext is not None:
                    ext["reset"] = state
    return zones


def zone_levels(name):
    m = re.search(r"\((\d+)(?:-(\d+))?\+?\)", name)
    if not m:
        return None
    lo = int(m.group(1))
    return [lo, int(m.group(2) or lo)]


# ---------------------------------------------------------------------------
# Chart layout. Each room gets a cell on a north-up grid, one room per cell
# per level. Zones are laid out on their own grids first (their builders kept
# them mostly consistent), then placed relative to each other through the
# exits that join them, starting from Market Square. Where the game's geometry
# does not close (a maze, a wrapping ocean), a room or a zone is moved to the
# nearest free cells instead of being drawn on top of another, so the chart
# stays readable and the route still follows real exits.
VEC = {"n": (0, -1, 0), "s": (0, 1, 0), "e": (1, 0, 0), "w": (-1, 0, 0), "u": (0, 0, 1), "d": (0, 0, -1)}
OPP = {"n": "s", "s": "n", "e": "w", "w": "e", "u": "d", "d": "u"}
MARKET_SQUARE = 8046


def ring(radius):
    if radius == 0:
        yield (0, 0)
        return
    for dx in range(-radius, radius + 1):
        for dy in (-radius, radius):
            yield (dx, dy)
    for dy in range(-radius + 1, radius):
        for dx in (-radius, radius):
            yield (dx, dy)


def nearest_free(cell, taken):
    x, y, z = cell
    for radius in range(0, 60):
        for dx, dy in ring(radius):
            c = (x + dx, y + dy, z)
            if c not in taken:
                return c
    raise RuntimeError(f"no free cell near {cell}")


def layout(rooms_out):
    links = {r: [] for r in rooms_out}
    for r, room in rooms_out.items():
        for d, t, *_ in room["x"]:
            links[r].append((d, t))
            links[t].append((OPP[d], r))
    by_zone = {}
    for r, room in rooms_out.items():
        by_zone.setdefault(room["z"], set()).add(r)

    pieces = []  # (rooms -> local cell)
    piece_of = {}
    for zone, members in sorted(by_zone.items()):
        left = set(members)
        while left:
            seed = MARKET_SQUARE if MARKET_SQUARE in left else min(left)
            local = {seed: (0, 0, 0)}
            taken = {(0, 0, 0)}
            queue = [seed]
            while queue:
                cur = queue.pop(0)
                x, y, z = local[cur]
                for d, t in sorted(links[cur], key=lambda e: "nesw ud".index(e[0])):
                    if t not in left or t in local:
                        continue
                    dx, dy, dz = VEC[d]
                    cell = nearest_free((x + dx, y + dy, z + dz), taken)
                    local[t] = cell
                    taken.add(cell)
                    queue.append(t)
            left -= set(local)
            for r in local:
                piece_of[r] = len(pieces)
            pieces.append(local)

    # The whole reachable world is walked outward from Market Square along real
    # exits in their real direction, each room taking the cell its exit points
    # at. That keeps the true geography (the desert west, the ocean south).
    # Where the game's geometry does not close, two rooms can share a cell, as
    # they do in any MUD mapper; nothing is moved to hide it. A second pass
    # follows exits backwards to place rooms that only one-way exits leave.
    placed = {}
    taken = set()
    world = {MARKET_SQUARE: (0, 0, 0)}
    for directed in (True, False):
        queue = list(world)
        while queue:
            cur = queue.pop(0)
            x, y, z = world[cur]
            edges = [(d, t) for d, t, *_ in rooms_out[cur]["x"]] if directed else links[cur]
            for d, t in edges:
                if t in world:
                    continue
                dx, dy, dz = VEC[d]
                world[t] = (x + dx, y + dy, z + dz)
                queue.append(t)
    taken.update(world.values())

    def place(p, want):
        cells = [c for r, c in pieces[p].items() if r not in world]
        for radius in range(0, 400):
            for dx, dy in ring(radius):
                off = (want[0] + dx, want[1] + dy, want[2])
                if all((c[0] + off[0], c[1] + off[1], c[2] + off[2]) not in taken for c in cells):
                    placed[p] = off
                    taken.update((c[0] + off[0], c[1] + off[1], c[2] + off[2]) for c in cells)
                    return
        raise RuntimeError(f"could not place piece {p}")

    stranded = [p for p in range(len(pieces)) if not any(r in world for r in pieces[p])]

    # Pieces no exit reaches go on a shelf south of everything else.
    if taken:
        min_x = min(c[0] for c in taken)
        shelf_y = max(c[1] for c in taken) + 6
    else:
        min_x, shelf_y = 0, 0
    x_cursor = min_x
    for p in sorted((p for p in stranded if len(pieces[p]) > 1), key=lambda p: -len(pieces[p])):
        cells = list(pieces[p].values())
        x0 = min(c[0] for c in cells)
        y0 = min(c[1] for c in cells)
        place(p, (x_cursor - x0, shelf_y - y0, 0))
        x_cursor += max(c[0] for c in cells) - x0 + 4

    for r, room in rooms_out.items():
        if r in world:
            room["p"] = list(world[r])
        elif piece_of[r] in placed:
            lx, ly, lz = pieces[piece_of[r]][r]
            ox, oy, oz = placed[piece_of[r]]
            room["p"] = [lx + ox, ly + oy, lz + oz]
        # else: a lone room no exit leads to, left off the chart
    stretched = sum(1 for r, room in rooms_out.items() for d, t, *_ in room["x"]
                    if "p" in room and "p" in rooms_out[t] and [room["p"][k] + VEC[d][k] for k in range(3)] != rooms_out[t]["p"])
    return len(pieces), len(stranded), stretched


def main():
    loss = movement_loss()
    specs = mob_specs()
    guilds = guild_doorways()
    newbie_level = go_int_const("newbieLevel", "spec_procs4.go")
    rooms = parse_rooms()
    zones = parse_zones(rooms)
    db = json.loads(DATABASE.read_text())

    blocks = []
    for cls, room, d in guilds:
        if room in rooms:
            blocks.append({"room": room, "dir": DIRS[d], "kind": "guild", "except": cls,
                           "note": f"Guild guard: only {cls.lower()}s pass {DIR_WORDS[d]}."})
    guard_dirs = {"no_move_east": 1, "no_move_west": 3, "no_move_north": 0,
                  "no_move_south": 2, "no_move_down": 5}
    aggressive = {}
    shops = {}
    for mob in db["mobs"].values():
        spec = specs.get(mob["v"])
        for spawn in mob.get("spw", []):
            if spec in guard_dirs:
                d = guard_dirs[spec]
                blocks.append({"room": spawn["room"], "dir": DIRS[d], "kind": "guard", "mob": mob["s"],
                               "note": f"{mob['s'][0].upper() + mob['s'][1:]} blocks the way {DIR_WORDS[d]}."})
            if mob.get("shop"):
                shops.setdefault(spawn["room"], []).append(mob["s"])
            if spec == "guild_guard":
                continue
            if any(a.startswith("AGGR") for a in mob["act"]):
                aggressive.setdefault(spawn["room"], []).append([mob["v"], mob["lvl"], mob["s"]])
    if 16300 in rooms:
        blocks.append({"room": 16300, "dir": "s", "kind": "newbie", "below": newbie_level,
                       "note": f"Only characters below level {newbie_level} may enter."})

    out_rooms = {}
    for vnum, r in rooms.items():
        exits = []
        for d, e in sorted(r["exits"].items()):
            if e["to"] not in rooms:
                continue
            ex = [DIRS[d], e["to"]]
            if e["door"]:
                ex.append({"kw": e["keywords"], "state": e["reset"], "key": e["key"], "pickproof": e["pickproof"]})
            exits.append(ex)
        flags = [f for f in ("death", "indoors", "tunnel") if r[f]]
        out_rooms[vnum] = {"z": r["zone"], "n": r["name"], "s": r["sector"], "x": exits}
        if flags:
            out_rooms[vnum]["f"] = flags
        if vnum in aggressive:
            out_rooms[vnum]["a"] = sorted(aggressive[vnum], key=lambda m: -m[1])
        if vnum in shops:
            out_rooms[vnum]["k"] = shops[vnum]

    pieces, stranded, stretched = layout(out_rooms)
    out = {
        "rules": {
            "movementLoss": loss,
            "boatSectors": [7],
            "breatheSectors": [8],
            "newbieLevel": newbie_level,
            "source": "pkg/game/act_movement.go, room_activity.go, spec_assign.go, class_tables.go",
        },
        "zones": {z: {"name": n, "levels": zone_levels(n)} for z, n in zones.items()},
        "rooms": out_rooms,
        "blocks": blocks,
    }
    OUT.parent.mkdir(parents=True, exist_ok=True)
    OUT.write_text(json.dumps(out, separators=(",", ":")))
    doors = sum(1 for r in out_rooms.values() for e in r["x"] if len(e) > 2)
    closed = sum(1 for r in out_rooms.values() for e in r["x"] if len(e) > 2 and e[2]["state"] > 0)
    print(f"routes.json: {len(out_rooms)} rooms, {doors} door exits ({closed} closed or locked at boot), "
          f"{sum(1 for r in out_rooms.values() if 'death' in r.get('f', []))} death traps, "
          f"{len(blocks)} blocked exits, {len(aggressive)} rooms with aggressive mobs, "
          f"{OUT.stat().st_size // 1024} KB; chart: {pieces} pieces, {stranded} unreachable, "
          f"{stretched} of {sum(len(r['x']) for r in out_rooms.values())} exits not one cell long", file=sys.stderr)


if __name__ == "__main__":
    main()
