package parser

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// fuzzParseWorldFile writes data to path and runs one world-file parser over
// it. Every parser in this file must survive arbitrary bytes (never panic),
// never return records alongside an error, and never return more records than
// the file has '#' record headers.
func fuzzParseWorldFile[T any](t *testing.T, path string, data []byte, parse func(string) ([]T, error)) []T {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	records, err := parse(path)
	if err != nil && len(records) != 0 {
		t.Fatalf("%s: error %v came with %d records; want no partial result",
			filepath.Base(path), err, len(records))
	}
	if headers := bytes.Count(data, []byte("#")); len(records) > headers {
		t.Fatalf("%s: %d records from %d '#' headers", filepath.Base(path), len(records), headers)
	}
	return records
}

// FuzzParseMobFile feeds arbitrary bytes to ParseMobFile. Seeds are real slices
// of lib/world/mob files.
func FuzzParseMobFile(f *testing.F) {
	for _, seed := range []string{
		"#1\nPuff~\nPuff~\nPuff the Fractal Dragon is here, contemplating a higher reality.\n~\nIt's Puff!\n~\n16393 0 0 0 0 0 0 0 1000 E\n26 -6 -16 26d5+322 17d4+17\n10 40000\n8 8 2\nRace: 10\nE\n#99999\n$~\n",
		"#2\nAbishai~\nAbishai~\nAbishai, Ayesha's siamese cat, paces around fretfully.\n~\nHe looks like Ayesha's pussy.\n~\n8 0 0 0 0 0 0 0 1000 E\n",
		"#100\nA rabid kobold~\nA rabid kobold~\nA rabid kobold snarls at you.~\n~\n~\n",
		"\n",
		"#notanumber~\n",
		"#-1\nx~\n",
		"",
	} {
		f.Add([]byte(seed))
	}
	path := filepath.Join(f.TempDir(), "fuzz.mob")
	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzParseWorldFile(t, path, data, ParseMobFile)
	})
}

// FuzzParseObjFile feeds arbitrary bytes to ParseObjFile. Seeds are real slices
// of lib/world/obj files.
func FuzzParseObjFile(f *testing.F) {
	for _, seed := range []string{
		"#1\nfountain~\na fountain~\nA delicate marble fountain bubbles merrily in the sun.~\n~\n23 0 0 0 0 0 0 0 0\n1100 1100 2 0\n20000 0 100.00\n",
		"#2\nscroll remove curse~\na scroll~\nA scroll lies here in the dirt.~\n~\n2 64 0 0 0 16385 0 0 0\n26 35 0 0\n1 200 100.00\nE\nscroll~\nThe scroll is covered in magickal runes.~\n#3\narrow cloth~\na cloth arrow~\nA bizarre arrow made of cloth lies here.~\n~\n7 64 0 0 0 1 0 0 0\n0 2 4 11\n1 0 100.00\n",
		"#0\nbug~\na bug~\nThis object is BAD!~\n~\n13 0 0 0 0 0 0 0 0\n0 0 0 0\n1 0 100.00\n#99999\n$~\n",
		"#notanumber\n",
		"\n",
		"",
	} {
		f.Add([]byte(seed))
	}
	path := filepath.Join(f.TempDir(), "fuzz.obj")
	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzParseWorldFile(t, path, data, ParseObjFile)
	})
}

// FuzzParseWldFile feeds arbitrary bytes to ParseWldFile. Seeds are real slices
// of lib/world/wld files, including the room whose extra description a lone
// carriage return line delimits.
func FuzzParseWldFile(f *testing.F) {
	for _, seed := range []string{
		"#0\nThe Void~\n  You don't think that you are not floating in nothing.\n~\n0 12 0 0 0 1\nD4\nvoid~\n~\n0 -1 8004\nS\n#1\nLimbo~\n   You are floating in a formless void.~\n0 131208 0 0 0 1\nS\n#3\nA Totally Empty Room~\n  The walls are completely bare.~\n0 1036 0 0 0 0\nS\n$~\n",
		"#100\nA room~\nDescription.~\n~\n0 0 0 0 0 0\nD0\ndoor~\n~\n~\n~\n0 100 1 1\nE\nsign~\n~\nText of the sign.~\nS\n$~\n",
		"#100\nA room~\n\r\nText of the description.\n~\n0 0 0 0 0 0\nS\n$\n",
		"#notanumber\n",
		"",
	} {
		f.Add([]byte(seed))
	}
	path := filepath.Join(f.TempDir(), "fuzz.wld")
	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzParseWorldFile(t, path, data, ParseWldFile)
	})
}

// FuzzParseShopFile feeds arbitrary bytes to the shop reader. Seeds are real
// slices of lib/world/shp files.
func FuzzParseShopFile(f *testing.F) {
	for _, seed := range []string{
		"CircleMUD v3.0 Shop File~\n#2508~\n1229\n1227\n-1\n1.00\n1.00\n-1\n%s I do not possess such an item.~\n%s You don't seem to have that.~\n%s I do not trade for such items.~\n",
		"$~\n",
		"#1~\n0\n0\n0\n0.0\n1.0\n-1\n~\n~\n~\n~\n~\n~\n~\n0\n0\n-1\n0\n0\n0\n0\n$~\n",
		"#notanumber\n",
		"",
	} {
		f.Add([]byte(seed))
	}
	path := filepath.Join(f.TempDir(), "fuzz.shp")
	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzParseWorldFile(t, path, data, parseShopFile)
	})
}
