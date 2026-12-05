#!/usr/bin/env python3

import importlib.util
import pathlib
import sys
import unittest


SCRIPT = pathlib.Path(__file__).with_name("parse_db.py")
if str(SCRIPT.parent) not in sys.path:
    sys.path.insert(0, str(SCRIPT.parent))
SPEC = importlib.util.spec_from_file_location("parse_db", SCRIPT)
parse_db = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(parse_db)


class GeneratedTextTests(unittest.TestCase):
    def test_control_characters_are_removed(self):
        self.assertEqual(parse_db.clean_generated_text("halo\b\x00\ntext\t"), "halo\ntext\t")

    def test_yaml_string_escapes_quotes_and_newlines(self):
        self.assertEqual(parse_db.yaml_string('a "halo"\nline'), '"a \\"halo\\"\\nline"')


class ShopHoursTests(unittest.TestCase):
    def test_always_open_variants(self):
        self.assertEqual(parse_db.format_shop_hours(0, 28, 0, 0), "Always open")
        self.assertEqual(parse_db.format_shop_hours(0, 28, 28, 0), "Always open")
        self.assertEqual(parse_db.format_shop_hours(0, 23, 0, 0), "Always open")
        self.assertEqual(parse_db.format_shop_hours(0, 12, 13, 23), "Always open")

    def test_single_window_inclusive_close(self):
        # src/shop.c:116-123: close1 is inclusive, so 6..18 trades through hour 18 and stops at 19:00.
        self.assertEqual(parse_db.format_shop_hours(6, 18, 6, 18), "Open 6:00-19:00")
        self.assertEqual(parse_db.format_shop_hours(6, 21, 0, 0), "Open 6:00-22:00")
        self.assertEqual(parse_db.format_shop_hours(8, 20, 0, 0), "Open 8:00-21:00")
        self.assertEqual(parse_db.format_shop_hours(0, 0, 0, 0), "Open 0:00-1:00")

    def test_closing_at_23_and_over_23(self):
        self.assertEqual(parse_db.format_shop_hours(6, 23, 0, 0), "Open 6:00-24:00")
        self.assertEqual(parse_db.format_shop_hours(1, 28, 0, 0), "Open 1:00-24:00")

    def test_second_window(self):
        # Disjoint second windows from real .shp files (150.shp #15019, 65.shp #6504).
        self.assertEqual(parse_db.format_shop_hours(2, 8, 20, 28), "Open 2:00-9:00, 20:00-24:00")
        self.assertEqual(parse_db.format_shop_hours(6, 18, 20, 28), "Open 6:00-19:00, 20:00-24:00")
        # Adjacent windows (120.shp #12012: 7..13 and 14..19) have no closed hour between them.
        self.assertEqual(parse_db.format_shop_hours(7, 13, 14, 19), "Open 7:00-20:00")

    def test_open1_greater_than_close1(self):
        # In src/shop.c:116-123, hours < open1 fail open1 > h, and hours >= open1 satisfy close1 < h
        # so they fall through to window 2.
        self.assertEqual(parse_db.format_shop_hours(18, 6, 0, 0), "Closed")
        self.assertEqual(parse_db.format_shop_hours(18, 6, 15, 22), "Open 18:00-23:00")

    def test_ascii_output(self):
        for args in [
            (0, 28, 0, 0),
            (6, 18, 6, 18),
            (6, 23, 0, 0),
            (2, 8, 20, 28),
            (18, 6, 0, 0),
        ]:
            result = parse_db.format_shop_hours(*args)
            self.assertTrue(result.isascii(), f"non-ASCII output for {args}: {result!r}")


if __name__ == "__main__":
    unittest.main()
