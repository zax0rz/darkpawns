#!/usr/bin/env python3
"""List the vnums defined only in world files the server never loads.

The site stopped publishing pages for them (website/scripts/world_index.py).
Their old URLs keep working as redirects to the section index, and the list
is kept so an archive page could be built from it later. Writes
website-astro/src/data/unloaded-world.json.
"""

import json
import re
from pathlib import Path

from world_index import REPO, indexed, unloaded

OUTPUT = REPO / "website-astro/src/data/unloaded-world.json"
HEADER = re.compile(r"^#(\d+)\s*$")


def vnums(paths):
    found = set()
    for path in paths:
        for line in path.read_text(encoding="latin-1").splitlines():
            m = HEADER.match(line)
            if m and m.group(1) != "99999":  # end-of-file marker (pkg/parser/mob.go)
                found.add(int(m.group(1)))
    return found


def zone_numbers(paths):
    # A .zon file's first #N line is its zone number; later # lines are not.
    found = set()
    for path in paths:
        for line in path.read_text(encoding="latin-1").splitlines():
            m = HEADER.match(line)
            if m:
                found.add(int(m.group(1)))
                break
    return found


def main():
    out = {
        "source": "lib/world/<kind>/ files not named in that folder's index; website/scripts/unloaded_world.py",
        "files": {k: [p.name for p in unloaded(k)] for k in ("wld", "mob", "obj", "zon", "shp")},
        "rooms": sorted(vnums(unloaded("wld")) - vnums(indexed("wld"))),
        "mobs": sorted(vnums(unloaded("mob")) - vnums(indexed("mob"))),
        "items": sorted(vnums(unloaded("obj")) - vnums(indexed("obj"))),
        "zones": sorted(zone_numbers(unloaded("zon")) - zone_numbers(indexed("zon"))),
    }
    OUTPUT.write_text(json.dumps(out, indent=1) + "\n", encoding="utf-8")
    print(f"unloaded-world.json: {len(out['rooms'])} rooms, {len(out['mobs'])} mobs, "
          f"{len(out['items'])} items, {len(out['zones'])} zones")


if __name__ == "__main__":
    main()
