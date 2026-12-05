"""The site describes the world the server loads, and nothing else.

Compares the vnums in the generated site data (world.json, map-index.json,
routes.json, database.json) and the site's own parsers against what
pkg/parser loads, as printed by cmd/dp-world-vnums. Fails when a world file
the server never loads leaks onto the site, when a loaded one is missing, or
when the site keeps the wrong copy of a vnum defined twice.

Run from the repository root: python3 -m unittest website/scripts/test_world_index.py
(``make check-world-vnums``). Regenerate the data first with
``make parse-world-json`` if the world files changed.
"""

import json
import os
import subprocess
import sys
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
sys.path.insert(0, str(HERE))

import parse_db  # noqa: E402
import parse_world  # noqa: E402
from world_index import indexed, unloaded  # noqa: E402

STATIC = REPO / "website" / "static"


def go_world():
    env = dict(os.environ, GOEXPERIMENT="nojsonv2")
    out = subprocess.run(
        ["go", "run", "./cmd/dp-world-vnums", "-world", "lib/world"],
        cwd=REPO, env=env, check=True, capture_output=True, text=True,
    ).stdout
    data = json.loads(out)
    data["room_names"] = {int(k): v for k, v in data["room_names"].items()}
    return data


def load(path):
    return json.loads((STATIC / path).read_text(encoding="utf-8"))


class LoadedWorld(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.go = go_world()

    def same(self, site, kind, label):
        go = set(self.go[kind])
        site = {int(v) for v in site}
        self.assertEqual(
            (sorted(site - go)[:20], sorted(go - site)[:20]), ([], []),
            f"{label}: (on the site but not loaded, loaded but not on the site)",
        )

    def test_world_json_rooms(self):
        rooms = {r["id"]: r for z in load("map/world.json")["zones"] for r in z["rooms"]}
        self.same(rooms, "rooms", "world.json rooms")
        # The site trims names; the comparison is about which copy of a
        # twice-defined room survives, so compare them trimmed.
        wrong = sorted(v for v, r in rooms.items() if r["name"].strip() != self.go["room_names"][v].strip())
        self.assertEqual(wrong[:20], [], "world.json keeps a copy of these rooms the server replaces")

    def test_map_index_rooms(self):
        self.same(load("map/map-index.json")["room_zones"], "rooms", "map-index.json rooms")

    def test_routes_rooms(self):
        self.same(load("map/routes.json")["rooms"], "rooms", "routes.json rooms")

    def test_world_graph_rooms(self):
        path = STATIC / "map" / "world-graph.json"
        if not path.exists():  # generated and gitignored; built by make parse-world-json
            self.skipTest("world-graph.json not generated")
        self.same((r["id"] for r in load("map/world-graph.json")["rooms"]), "rooms", "world-graph.json rooms")

    def test_database_mobs_and_items(self):
        db = load("data/database.json")
        self.same(db["mobs"], "mobs", "database.json mobs")
        self.same(db["items"], "objects", "database.json items")

    def test_parsers(self):
        self.same(parse_world.parse_rooms(), "rooms", "parse_world rooms")
        self.same(parse_world.parse_zones(), "zones", "parse_world zones")
        self.same(parse_db.parse_rooms(), "rooms", "parse_db rooms")
        mobs, objs = parse_db.parse_mobs(), parse_db.parse_objects()
        self.same(mobs, "mobs", "parse_db mobs")
        self.same(objs, "objects", "parse_db objects")
        self.same(parse_db.parse_shops_and_relate(mobs, objs), "shops", "parse_db shops")

    def test_unloaded_files_exist(self):
        # The check above must be able to fail: the world folders hold files
        # the server never loads (R5h). If this goes empty, the indexes
        # changed and the comparison proves less than it claims.
        self.assertTrue(unloaded("wld"), "no unloaded .wld files left to exclude")
        self.assertEqual(len(indexed("wld")), len(set(indexed("wld"))))


if __name__ == "__main__":
    unittest.main()
