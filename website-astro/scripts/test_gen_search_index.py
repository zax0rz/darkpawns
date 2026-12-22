#!/usr/bin/env python3
"""
Unit tests for Astro Unified Search Index Generator
"""

import unittest
import json
import re
from pathlib import Path
import subprocess

SCRIPTS_DIR = Path(__file__).resolve().parent
ASTRO_ROOT = SCRIPTS_DIR.parent
PROJECT_ROOT = ASTRO_ROOT.parent
INDEX_FILE = PROJECT_ROOT / "website" / "static" / "data" / "search-index.json"

class TestSearchIndexGenerator(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        # Run generator
        res = subprocess.run(
            ["python3", str(SCRIPTS_DIR / "gen_search_index.py")],
            cwd=str(ASTRO_ROOT),
            capture_output=True,
            text=True
        )
        assert res.returncode == 0, f"Generator failed:\n{res.stderr}"

    def test_index_file_exists_and_valid_json(self):
        self.assertTrue(INDEX_FILE.exists(), f"Index file {INDEX_FILE} does not exist")
        with open(INDEX_FILE, 'r', encoding='utf-8') as f:
            data = json.load(f)
        self.assertIsInstance(data, list)
        self.assertGreater(len(data), 3000, "Index should contain at least 3,000 entries")

    def test_schema_keys(self):
        with open(INDEX_FILE, 'r', encoding='utf-8') as f:
            data = json.load(f)
        required_keys = {"t", "c", "s", "u", "k", "d", "v"}
        for item in data[:200]:
            self.assertTrue(required_keys.issubset(item.keys()), f"Missing keys in item: {item}")
            self.assertTrue(item["u"].startswith("/"), f"URL must be absolute path: {item['u']}")

    def test_docs_hubs_use_canonical_routes(self):
        data = json.loads(INDEX_FILE.read_text(encoding="utf-8"))
        docs = {item["u"] for item in data if item["c"] == "docs"}
        self.assertIn("/docs/", docs)
        self.assertIn("/docs/host/", docs)
        self.assertIn("/docs/play/first-hour/", docs)
        self.assertFalse(any("/index/" in url for url in docs))

    def test_categories_represented(self):
        with open(INDEX_FILE, 'r', encoding='utf-8') as f:
            data = json.load(f)
        categories = {item["c"] for item in data}
        self.assertIn("help", categories)
        self.assertIn("mobs", categories)
        self.assertIn("items", categories)
        self.assertIn("world", categories)
        self.assertIn("docs", categories)
        self.assertIn("pages", categories)

    def test_help_results_use_taxonomy_anchors(self):
        taxonomy = json.loads(subprocess.run(
            ["node", str(SCRIPTS_DIR / "command-taxonomy.mjs")],
            cwd=ASTRO_ROOT, check=True, capture_output=True, text=True,
        ).stdout)
        expected = {
            (topic["category"], topic["slug"]):
                f"/docs/reference/commands/{group['slug']}/#{topic['anchor']}"
            for group in taxonomy["groups"]
            for topic in group["topics"]
        }
        data = json.loads(INDEX_FILE.read_text(encoding="utf-8"))
        help_entries = [entry for entry in data if entry["c"] == "help"]
        self.assertEqual(len(help_entries), len(expected))
        self.assertEqual(
            {entry["u"] for entry in help_entries}, set(expected.values()),
        )
        self.assertTrue(all("#help-" in entry["u"] for entry in help_entries))

    def test_every_room_is_findable(self):
        world = json.loads((INDEX_FILE.parent.parent / "map" / "world.json").read_text(encoding="utf-8"))
        expected = {room["id"] for zone in world["zones"] for room in zone["rooms"]}
        data = json.loads(INDEX_FILE.read_text(encoding="utf-8"))
        rooms = [entry for entry in data if entry["u"].startswith("/rooms/")]
        found = [vnum for entry in rooms for vnum in entry.get("r", [entry["v"]])]
        self.assertEqual(sorted(found), sorted(expected))

    def test_suggested_searches_find_something(self):
        # "midgaard", stock CircleMUD's city, was suggested here for months. It
        # isn't in this world, and the search came back empty.
        modal = (ASTRO_ROOT / "src" / "components" / "SearchModal.astro").read_text(encoding="utf-8")
        queries = re.findall(r'data-query="([^"]+)"', modal)
        self.assertTrue(queries)
        titles = [entry["t"].lower() for entry in json.loads(INDEX_FILE.read_text(encoding="utf-8"))]
        for query in queries:
            self.assertTrue(any(query in title for title in titles), f"nothing is titled {query!r}")

if __name__ == "__main__":
    unittest.main()
