package parser

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseMobFile_SingleBasic(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nkeyword~\nA small test mob~\nA small test mob stands here.\n~\nThis is a detailed description.\n~\n0 0 0 0 0 0 0 0 -100 E\n1 20 0 5 10 20 1 4 2\n100 500\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 1 {
		t.Fatalf("expected 1 mob, got %d", len(mobs))
	}
	m := mobs[0]
	if m.VNum != 100 {
		t.Errorf("expected vnum 100, got %d", m.VNum)
	}
	if m.Keywords != "keyword" {
		t.Errorf("expected keywords 'keyword', got %q", m.Keywords)
	}
	if m.ShortDesc != "a small test mob" {
		t.Errorf("expected short desc 'a small test mob', got %q", m.ShortDesc)
	}
	// fread_string keeps the line break before the standalone '~' as CRLF
	// (src/db.c:2705-2717); the parser stores it as LF.
	if m.LongDesc != "A small test mob stands here.\n" {
		t.Errorf("expected long desc 'A small test mob stands here.\\n', got %q", m.LongDesc)
	}
	if m.DetailedDesc != "This is a detailed description.\n" {
		t.Errorf("expected detailed desc 'This is a detailed description.\\n', got %q", m.DetailedDesc)
	}
	if m.Alignment != -100 {
		t.Errorf("expected alignment -100, got %d", m.Alignment)
	}
	if m.Race != RACE_OTHER {
		t.Errorf("expected default race RACE_OTHER (%d), got %d", RACE_OTHER, m.Race)
	}
	if m.Level != 1 {
		t.Errorf("expected level 1, got %d", m.Level)
	}
	if m.THAC0 != 20 {
		t.Errorf("expected thac0 20, got %d", m.THAC0)
	}
	if m.AC != 0 {
		t.Errorf("expected AC 0, got %d", m.AC)
	}
	if m.HP.Num != 5 || m.HP.Sides != 10 || m.HP.Plus != 20 {
		t.Errorf("expected HP 5d10+20, got %s", m.HP.String())
	}
	if m.Damage.Num != 1 || m.Damage.Sides != 4 || m.Damage.Plus != 2 {
		t.Errorf("expected damage 1d4+2, got %s", m.Damage.String())
	}
	if m.Gold != 100 {
		t.Errorf("expected gold 100, got %d", m.Gold)
	}
	if m.Exp != 500 {
		t.Errorf("expected exp 500, got %d", m.Exp)
	}
	if m.Position != 8 {
		t.Errorf("expected position 8, got %d", m.Position)
	}
	if m.DefaultPos != 3 {
		t.Errorf("expected default pos 3, got %d", m.DefaultPos)
	}
	if m.Sex != 0 {
		t.Errorf("expected sex 0, got %d", m.Sex)
	}
}

func TestParseMobFile_CanonicalDetailedDescriptionDelimiter(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nkeyword~\na small test mob~\nA small test mob stands here.\n~\nA detailed\ndescription survives the long-description delimiter.\n~\n0 0 0 0 0 0 0 0 0 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n$\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 1 {
		t.Fatalf("expected 1 mob, got %d", len(mobs))
	}
	if got, want := mobs[0].DetailedDesc, "A detailed\ndescription survives the long-description delimiter.\n"; got != want {
		t.Fatalf("detailed description = %q, want %q", got, want)
	}
}

func TestParseMobFile_ShortDescArticleLowercasing(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	cases := []struct {
		input    string
		expected string
	}{
		{"A dragon~", "a dragon"},
		{"An ogre~", "an ogre"},
		{"The king~", "the king"},
		{"a goblin~", "a goblin"},
		{"some creature~", "some creature"},
	}

	for _, tc := range cases {
		content := "#100\nkeyword~\n" + tc.input + "\nA mob stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
		if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
			t.Fatalf("write test file: %v", err)
		}
		mobs, err := ParseMobFile(testFile)
		if err != nil {
			t.Fatalf("parse error for %q: %v", tc.input, err)
		}
		if len(mobs) != 1 {
			t.Fatalf("expected 1 mob for %q, got %d", tc.input, len(mobs))
		}
		if mobs[0].ShortDesc != tc.expected {
			t.Errorf("short desc %q: expected %q, got %q", tc.input, tc.expected, mobs[0].ShortDesc)
		}
	}
}

func TestParseMobFile_Defaults(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	// Minimal mob with no race specified (only 3 fields in flags line)
	content := "#100\nkeyword~\nA mob~\nA mob stands here.\n~\n0 0 0 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	m := mobs[0]
	if m.Race != RACE_OTHER {
		t.Errorf("expected default race RACE_OTHER (%d), got %d", RACE_OTHER, m.Race)
	}
	if m.Weight != 200 {
		t.Errorf("expected default weight 200, got %d", m.Weight)
	}
	if m.Height != 198 {
		t.Errorf("expected default height 198, got %d", m.Height)
	}
	if m.Str != 11 {
		t.Errorf("expected default str 11, got %d", m.Str)
	}
	if m.Int != 11 {
		t.Errorf("expected default int 11, got %d", m.Int)
	}
	if m.Wis != 11 {
		t.Errorf("expected default wis 11, got %d", m.Wis)
	}
	if m.Dex != 11 {
		t.Errorf("expected default dex 11, got %d", m.Dex)
	}
	if m.Con != 11 {
		t.Errorf("expected default con 11, got %d", m.Con)
	}
	if m.Cha != 11 {
		t.Errorf("expected default cha 11, got %d", m.Cha)
	}
}

func TestParseMobFile_TwoMobsLineBufferUnread(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob1~\nMob One~\nMob one stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n#200\nmob2~\nMob Two~\nMob two stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 2 {
		t.Fatalf("expected 2 mobs, got %d", len(mobs))
	}
	if mobs[0].VNum != 100 {
		t.Errorf("expected first vnum 100, got %d", mobs[0].VNum)
	}
	if mobs[1].VNum != 200 {
		t.Errorf("expected second vnum 200, got %d", mobs[1].VNum)
	}
	if mobs[0].Keywords != "mob1" {
		t.Errorf("expected first keywords 'mob1', got %q", mobs[0].Keywords)
	}
	if mobs[1].Keywords != "mob2" {
		t.Errorf("expected second keywords 'mob2', got %q", mobs[1].Keywords)
	}
}

func TestParseMobFile_ThreeMobs(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob1~\nMob One~\nOne.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n#200\nmob2~\nMob Two~\nTwo.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n#300\nmob3~\nMob Three~\nThree.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 3 {
		t.Fatalf("expected 3 mobs, got %d", len(mobs))
	}
	if mobs[0].VNum != 100 || mobs[1].VNum != 200 || mobs[2].VNum != 300 {
		t.Errorf("expected vnums [100,200,300], got [%d,%d,%d]", mobs[0].VNum, mobs[1].VNum, mobs[2].VNum)
	}
}

func TestParseMobFile_VNumZero(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#0\nmob0~\nMob Zero~\nZero stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 1 {
		t.Fatalf("expected 1 mob, got %d", len(mobs))
	}
	if mobs[0].VNum != 0 {
		t.Errorf("expected vnum 0, got %d", mobs[0].VNum)
	}
}

func TestParseMobFile_VNum99999Sentinel(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob1~\nMob One~\nOne.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n#99999\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 1 {
		t.Fatalf("expected 1 mob before sentinel, got %d", len(mobs))
	}
	if mobs[0].VNum != 100 {
		t.Errorf("expected vnum 100, got %d", mobs[0].VNum)
	}
}

func TestParseMobFile_HighVNum(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#32767\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 1 {
		t.Fatalf("expected 1 mob, got %d", len(mobs))
	}
	if mobs[0].VNum != 32767 {
		t.Errorf("expected vnum 32767, got %d", mobs[0].VNum)
	}
}

func TestParseMobFile_EmptyFile(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	if err := os.WriteFile(testFile, []byte(""), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 0 {
		t.Errorf("expected 0 mobs from empty file, got %d", len(mobs))
	}
}

func TestParseMobFile_CommentsOnly(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "* This is a comment\n* Another comment\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 0 {
		t.Errorf("expected 0 mobs from comment-only file, got %d", len(mobs))
	}
}

func TestParseMobFile_TruncatedMissingKeywords(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	_, err := ParseMobFile(testFile)
	if err == nil {
		t.Fatal("expected error for truncated file, got nil")
	}
}

func TestParseMobFile_TruncatedMissingShortDesc(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nkeyword~\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	_, err := ParseMobFile(testFile)
	if err == nil {
		t.Fatal("expected error for truncated file missing short desc, got nil")
	}
}

func TestParseMobFile_EspecBareHandAttack(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\nBareHandAttack: 5\nE\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 1 {
		t.Fatalf("expected 1 mob, got %d", len(mobs))
	}
	if mobs[0].BareHandAttack != 5 {
		t.Errorf("expected bare hand attack 5, got %d", mobs[0].BareHandAttack)
	}
}

func TestParseMobFile_EspecAllStats(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\nStr: 18\nInt: 16\nWis: 14\nDex: 12\nCon: 17\nCha: 10\nStrAdd: 50\nE\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	m := mobs[0]
	if m.Str != 18 {
		t.Errorf("expected str 18, got %d", m.Str)
	}
	if m.Int != 16 {
		t.Errorf("expected int 16, got %d", m.Int)
	}
	if m.Wis != 14 {
		t.Errorf("expected wis 14, got %d", m.Wis)
	}
	if m.Dex != 12 {
		t.Errorf("expected dex 12, got %d", m.Dex)
	}
	if m.Con != 17 {
		t.Errorf("expected con 17, got %d", m.Con)
	}
	if m.Cha != 10 {
		t.Errorf("expected cha 10, got %d", m.Cha)
	}
	if m.StrAdd != 50 {
		t.Errorf("expected stradd 50, got %d", m.StrAdd)
	}
}

func TestParseMobFile_EspecRace(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\nRace: 3\nE\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if mobs[0].Race != 3 {
		t.Errorf("expected race 3, got %d", mobs[0].Race)
	}
	if mobs[0].RaceStr != "3" {
		t.Errorf("expected raceStr '3', got %q", mobs[0].RaceStr)
	}
}

func TestParseMobFile_EspecNoise(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\nNoise: The mob growls.~\nE\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if mobs[0].Noise != "The mob growls." {
		t.Errorf("expected noise 'The mob growls.', got %q", mobs[0].Noise)
	}
}

func TestParseMobFile_EspecNoiseInline(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\nNoise: bark bark\nE\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if mobs[0].Noise != "bark bark" {
		t.Errorf("expected noise 'bark bark', got %q", mobs[0].Noise)
	}
}

func TestParseMobFile_EspecScript(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\nScript: myscript.lua 5\nE\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if mobs[0].ScriptName != "myscript.lua" {
		t.Errorf("expected script 'myscript.lua', got %q", mobs[0].ScriptName)
	}
	if mobs[0].LuaFunctions != 5 {
		t.Errorf("expected lua functions 5, got %d", mobs[0].LuaFunctions)
	}
}

func TestParseMobFile_StatClampingLow(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\nStr: 1\nInt: 2\nWis: -5\nDex: 0\nCon: -10\nCha: -99\nStrAdd: -5\nBareHandAttack: -1\nE\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	m := mobs[0]
	if m.Str != 3 {
		t.Errorf("str clamp low: expected 3, got %d", m.Str)
	}
	if m.Int != 3 {
		t.Errorf("int clamp low: expected 3, got %d", m.Int)
	}
	if m.Wis != 3 {
		t.Errorf("wis clamp low: expected 3, got %d", m.Wis)
	}
	if m.Dex != 3 {
		t.Errorf("dex clamp low: expected 3, got %d", m.Dex)
	}
	if m.Con != 3 {
		t.Errorf("con clamp low: expected 3, got %d", m.Con)
	}
	if m.Cha != 3 {
		t.Errorf("cha clamp low: expected 3, got %d", m.Cha)
	}
	if m.StrAdd != 0 {
		t.Errorf("stradd clamp low: expected 0, got %d", m.StrAdd)
	}
	if m.BareHandAttack != 0 {
		t.Errorf("barehand clamp low: expected 0, got %d", m.BareHandAttack)
	}
}

func TestParseMobFile_StatClampingHigh(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\nStr: 30\nInt: 99\nWis: 100\nDex: 250\nCon: 500\nCha: 999\nStrAdd: 150\nBareHandAttack: 200\nE\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	m := mobs[0]
	if m.Str != 25 {
		t.Errorf("str clamp high: expected 25, got %d", m.Str)
	}
	if m.Int != 25 {
		t.Errorf("int clamp high: expected 25, got %d", m.Int)
	}
	if m.Wis != 25 {
		t.Errorf("wis clamp high: expected 25, got %d", m.Wis)
	}
	if m.Dex != 25 {
		t.Errorf("dex clamp high: expected 25, got %d", m.Dex)
	}
	if m.Con != 25 {
		t.Errorf("con clamp high: expected 25, got %d", m.Con)
	}
	if m.Cha != 25 {
		t.Errorf("cha clamp high: expected 25, got %d", m.Cha)
	}
	if m.StrAdd != 100 {
		t.Errorf("stradd clamp high: expected 100, got %d", m.StrAdd)
	}
	if m.BareHandAttack != 99 {
		t.Errorf("barehand clamp high: expected 99, got %d", m.BareHandAttack)
	}
}

func TestParseMobFile_SimpleFlag(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 S\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 1 {
		t.Fatalf("expected 1 mob, got %d", len(mobs))
	}
}

func TestParseMobFile_MultiLineDesc(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\nLine two of desc.\nLine three.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if expected := "A mob stands here.\n"; mobs[0].LongDesc != expected {
		t.Errorf("expected long desc %q, got %q", expected, mobs[0].LongDesc)
	}
	expected := "Line two of desc.\nLine three.\n"
	if mobs[0].DetailedDesc != expected {
		t.Errorf("expected detailed desc %q, got %q", expected, mobs[0].DetailedDesc)
	}
}

// fread_string reads a long description until the line that carries the '~',
// so one may run to several lines: shipped mobs 19708 and 19712 have two
// (lib/world/mob/197.mob). The parser used to keep the first line only and
// fold the rest into the detailed description.
func TestParseMobFile_MultiLineLongDesc(t *testing.T) {
	cases := []struct {
		name         string
		long         string
		wantLong     string
		wantDetailed string
	}{
		{
			name:         "two lines before a standalone tilde",
			long:         "On a small pedestal sits an old book with arcane symbols written in gold\nleaf upon the binding.\n~\n",
			wantLong:     "On a small pedestal sits an old book with arcane symbols written in gold\nleaf upon the binding.\n",
			wantDetailed: "The book is quite old.\n",
		},
		{
			name:         "the last line carries the tilde",
			long:         "A mob stands here.~\n",
			wantLong:     "A mob stands here.",
			wantDetailed: "The book is quite old.\n",
		},
		{
			name:         "empty",
			long:         "~\n",
			wantLong:     "",
			wantDetailed: "The book is quite old.\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testFile := filepath.Join(t.TempDir(), "test.mob")
			content := "#19708\nbook old~\na book~\n" + tc.long + "The book is quite old.\n~\n0 0 0 0 0 0 0 0 0 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 8 0\n"
			if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
				t.Fatalf("write test file: %v", err)
			}
			mobs, err := ParseMobFile(testFile)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			if len(mobs) != 1 {
				t.Fatalf("expected 1 mob, got %d", len(mobs))
			}
			if mobs[0].LongDesc != tc.wantLong {
				t.Errorf("long desc = %q, want %q", mobs[0].LongDesc, tc.wantLong)
			}
			if mobs[0].DetailedDesc != tc.wantDetailed {
				t.Errorf("detailed desc = %q, want %q", mobs[0].DetailedDesc, tc.wantDetailed)
			}
		})
	}
}

func TestParseMobFile_ACMultipliedByTen(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	content := "#100\nmob~\nA mob~\nA mob stands here.\n~\n0 0 0 7 E\n1 20 -5 1 1 0 1 1 0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if mobs[0].AC != -50 {
		t.Errorf("expected AC -50 (10 * -5), got %d", mobs[0].AC)
	}
}

func TestParseAllMobFiles(t *testing.T) {
	tmpDir := t.TempDir()
	content1 := "#100\nmob1~\nMob one~\nMob one stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	content2 := "#200\nmob2~\nMob two~\nMob two stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	_ = os.WriteFile(filepath.Join(tmpDir, "a.mob"), []byte(content1), 0o644)
	_ = os.WriteFile(filepath.Join(tmpDir, "b.mob"), []byte(content2), 0o644)

	mobs, err := ParseAllMobFiles(tmpDir)
	if err != nil {
		t.Fatalf("parse all mob files: %v", err)
	}
	if len(mobs) != 2 {
		t.Errorf("expected 2 mobs total, got %d", len(mobs))
	}
}

func TestParseAllMobFilesHonorsIndexSelectionAndOrder(t *testing.T) {
	tmpDir := t.TempDir()
	mobFile := func(vnum int, keyword string) string {
		return fmt.Sprintf("#%d\n%s~\n%s~\n%s stands here.\n~\n0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n", vnum, keyword, keyword, keyword)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "a.mob"), []byte(mobFile(100, "first")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "b.mob"), []byte(mobFile(200, "second")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "unused.mob"), []byte(mobFile(300, "unused")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "index"), []byte("b.mob\na.mob\n$\nunused.mob\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mobs, err := ParseAllMobFiles(tmpDir)
	if err != nil {
		t.Fatalf("parse indexed mob files: %v", err)
	}
	if len(mobs) != 2 {
		t.Fatalf("indexed mob count = %d, want 2", len(mobs))
	}
	if got := []int{mobs[0].VNum, mobs[1].VNum}; !slices.Equal(got, []int{200, 100}) {
		t.Fatalf("indexed mob order = %v, want [200 100]", got)
	}
}

func TestParseMobFile_ActionFlagsBitmask(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	// db.c parse_mobile reads EIGHT flag words (act 1-4, AFFECTED 5-8) then
	// alignment and the type letter. Action flags: bit 0 (SPEC) + bit 1
	// (SENTINEL) + bit 5 (AGGRESSIVE) = 1 + 2 + 32 = 35. Affect flags: bit 0
	// (BLIND) + bit 26 (FLY) = 1 + 67108864 = 67108865 in the first affected
	// word. Race comes from the Race: line, like the real world files.
	content := "#100\nkeyword~\nA test mob~\nA test mob stands here.\n~\n35 0 0 0 67108865 0 0 0 -500 E\n1 20 0 5 10 20 1 4 2\n100 500\n8 3 0\nRace: 1\nE\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 1 {
		t.Fatalf("expected 1 mob, got %d", len(mobs))
	}

	m := mobs[0]

	// Action flags: SPEC, SENTINEL, AGGRESSIVE
	if len(m.ActionFlags) != 3 {
		t.Fatalf("expected 3 action flags, got %d: %v", len(m.ActionFlags), m.ActionFlags)
	}
	expectedActions := []string{"SPEC", "SENTINEL", "AGGRESSIVE"}
	for i, want := range expectedActions {
		if m.ActionFlags[i] != want {
			t.Errorf("action flag[%d]: expected %q, got %q", i, want, m.ActionFlags[i])
		}
	}

	// Affect flags: BLIND, FLY
	if len(m.AffectFlags) != 2 {
		t.Fatalf("expected 2 affect flags, got %d: %v", len(m.AffectFlags), m.AffectFlags)
	}
	expectedAffects := []string{"BLIND", "FLY"}
	for i, want := range expectedAffects {
		if m.AffectFlags[i] != want {
			t.Errorf("affect flag[%d]: expected %q, got %q", i, want, m.AffectFlags[i])
		}
	}

	if m.Alignment != -500 {
		t.Errorf("expected alignment -500, got %d", m.Alignment)
	}
	if m.Race != 1 {
		t.Errorf("expected race 1, got %d", m.Race)
	}
}

func TestParseMobFile_ZeroFlags(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	// Both action and affect flags are 0 — should produce empty slices
	content := "#100\nkeyword~\nA test mob~\nA test mob stands here.\n~\n0 0 0 0 0 0 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	m := mobs[0]

	if len(m.ActionFlags) != 0 {
		t.Errorf("expected 0 action flags, got %d: %v", len(m.ActionFlags), m.ActionFlags)
	}
	if len(m.AffectFlags) != 0 {
		t.Errorf("expected 0 affect flags, got %d: %v", len(m.AffectFlags), m.AffectFlags)
	}
}

func TestParseMobFile_HighBitmask(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	// Action flags bitmask: bit 25 (EXTRACT, last entry) = 33554432 (word 1).
	// Affect flags bitmask: bit 38 (ROBBED) lives in the SECOND affected word
	// (bits 32-63): 1 << (38-32) = 64.
	content := "#100\nkeyword~\nA test mob~\nA test mob stands here.\n~\n33554432 0 0 0 0 64 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	m := mobs[0]

	if len(m.ActionFlags) != 1 || m.ActionFlags[0] != "EXTRACT" {
		t.Errorf("expected [EXTRACT], got %v", m.ActionFlags)
	}
	if len(m.AffectFlags) != 1 || m.AffectFlags[0] != "ROBBED" {
		t.Errorf("expected [ROBBED], got %v", m.AffectFlags)
	}
}

func TestParseMobFile_BitBeyondArrayLength(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	// Bit 30 (beyond action array which has 26 entries; affect array has 35) — should be silently skipped, not panic
	// 1 << 30 = 1073741824
	content := "#100\nkeyword~\nA test mob~\nA test mob stands here.\n~\n1073741824 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	m := mobs[0]

	if len(m.ActionFlags) != 0 {
		t.Errorf("expected 0 action flags (bit beyond array), got %d: %v", len(m.ActionFlags), m.ActionFlags)
	}
}

func TestParseMobFile_AllActionFlags(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	// All 19 action bits set: 2^19 - 1 = 524287
	content := "#100\nkeyword~\nA test mob~\nA test mob stands here.\n~\n524287 0 0 7 E\n1 20 0 1d1+0 1d1+0\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	m := mobs[0]

	if len(m.ActionFlags) != 19 {
		t.Fatalf("expected 19 action flags, got %d", len(m.ActionFlags))
	}
	// Spot check a few
	expected := []string{
		"SPEC", "SENTINEL", "SCAVENGER", "ISNPC", "AWARE", "AGGRESSIVE",
		"STAY_ZONE", "WIMPY", "AGGR_EVIL", "AGGR_GOOD", "AGGR_NEUTRAL",
		"MEMORY", "HELPER", "NOCHARM", "NOSUMMON", "NOSLEEP", "NOBASH",
		"NOBLIND", "HUNTER",
	}
	for i, want := range expected {
		if m.ActionFlags[i] != want {
			t.Errorf("action flag[%d]: expected %q, got %q", i, want, m.ActionFlags[i])
		}
	}
}

func TestMobActionBitNamesMatchCStructs(t *testing.T) {
	// src/structs.h MOB_* bit positions must match exactly.
	expected := []string{
		"SPEC", "SENTINEL", "SCAVENGER", "ISNPC", "AWARE", "AGGRESSIVE",
		"STAY_ZONE", "WIMPY", "AGGR_EVIL", "AGGR_GOOD", "AGGR_NEUTRAL",
		"MEMORY", "HELPER", "NOCHARM", "NOSUMMON", "NOSLEEP", "NOBASH",
		"NOBLIND", "HUNTER", "AGGR24", "RANDZON", "MOUNTABLE", "RARE",
		"LOOTS", "OKGIVE", "EXTRACT",
	}
	if len(actionBitNames) != len(expected) {
		t.Fatalf("actionBitNames has %d entries, expected %d", len(actionBitNames), len(expected))
	}
	for bit, want := range expected {
		if actionBitNames[bit] != want {
			t.Errorf("bit %d: got %q, want %q", bit, actionBitNames[bit], want)
		}
	}
}

func TestParseDiceExpr(t *testing.T) {
	cases := []struct {
		expr                         string
		wantNum, wantSides, wantPlus int
	}{
		{"38d5+5078", 38, 5, 5078},
		{"25d4+25", 25, 4, 25},
		{"1d1+0", 1, 1, 0},
		{"1d1", 1, 1, 0},
		{"10d10+100", 10, 10, 100},
		{"0d0+5", 0, 0, 5},
		{"10d10-5", 10, 10, -5},
		{"1d1-0", 1, 1, 0},
	}
	for _, tc := range cases {
		num, sides, plus, err := parseDiceExpr(tc.expr)
		if err != nil {
			t.Fatalf("parseDiceExpr(%q) unexpected error: %v", tc.expr, err)
		}
		if num != tc.wantNum || sides != tc.wantSides || plus != tc.wantPlus {
			t.Errorf("parseDiceExpr(%q) = (%d, %d, %d), want (%d, %d, %d)",
				tc.expr, num, sides, plus, tc.wantNum, tc.wantSides, tc.wantPlus)
		}
	}
}

func TestParseDiceExpr_Invalid(t *testing.T) {
	cases := []string{"", "38", "38+5", "abcd5+1", "38dabc"}
	for _, expr := range cases {
		if _, _, _, err := parseDiceExpr(expr); err == nil {
			t.Errorf("parseDiceExpr(%q) expected error, got nil", expr)
		}
	}
}

func TestParseMobFile_DiceNotationStats(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	// Real .mob format: level thac0 ac hpdice damagedice (5 space-separated fields)
	content := "#100\nmob~\nA test mob~\nA test mob stands here.\n~\n0 0 0 7 E\n38 -18 -28 38d5+5078 25d4+25\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	m := mobs[0]
	if m.Level != 38 {
		t.Errorf("expected level 38, got %d", m.Level)
	}
	if m.HP.Num != 38 || m.HP.Sides != 5 || m.HP.Plus != 5078 {
		t.Errorf("expected HP 38d5+5078, got %s", m.HP.String())
	}
	if m.Damage.Num != 25 || m.Damage.Sides != 4 || m.Damage.Plus != 25 {
		t.Errorf("expected damage 25d4+25, got %s", m.Damage.String())
	}
}

func TestParseMobFile_DiceNotationBackwardCompat9Field(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	// Old 9-field space-separated format must still parse correctly.
	content := "#100\nmob~\nA test mob~\nA test mob stands here.\n~\n0 0 0 7 E\n1 20 0 5 10 20 1 4 2\n0 0\n8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	m := mobs[0]
	if m.HP.Num != 5 || m.HP.Sides != 10 || m.HP.Plus != 20 {
		t.Errorf("expected HP 5d10+20, got %s", m.HP.String())
	}
	if m.Damage.Num != 1 || m.Damage.Sides != 4 || m.Damage.Plus != 2 {
		t.Errorf("expected damage 1d4+2, got %s", m.Damage.String())
	}
}

func TestMobActionBitNamesStayZone(t *testing.T) {
	// MOB_STAY_ZONE is bit 6 in src/structs.h.
	if actionBitNames[6] != "STAY_ZONE" {
		t.Errorf("actionBitNames[6] = %q, want STAY_ZONE", actionBitNames[6])
	}
}

func TestParseMobFile_TrailingSpaceTerminators(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.mob")

	// C's fread_string (db.c) terminates on '~' anywhere in the line and
	// get_line+sscanf tolerate trailing whitespace, so area files with
	// "~ " / "E " style lines must not swallow the following record.
	content := "#100\n" +
		"first~ \n" +
		"A first mob~\n" +
		"The first mob stands here.~ \n" +
		"First detail line~ \n" +
		"0 0 0 0 0 0 0 0 -100 E \n" +
		"1 20 0 5 10 20 1 4 2\n" +
		"100 500\n" +
		"8 3 0\n" +
		"#200\n" +
		"second~\n" +
		"A second mob~\n" +
		"The second mob stands here.\n" +
		"~\n" +
		"Second detail.\n" +
		"~\n" +
		"0 0 0 0 0 0 0 0 -50 E\n" +
		"1 20 0 5 10 20 1 4 2\n" +
		"100 500\n" +
		"8 3 0\n"
	if err := os.WriteFile(testFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	mobs, err := ParseMobFile(testFile)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(mobs) != 2 {
		t.Fatalf("expected 2 mobs, got %d", len(mobs))
	}

	first := mobs[0]
	if first.VNum != 100 {
		t.Errorf("expected vnum 100, got %d", first.VNum)
	}
	if first.Keywords != "first" {
		t.Errorf("expected keywords 'first', got %q", first.Keywords)
	}
	if first.LongDesc != "The first mob stands here." {
		t.Errorf("expected long desc without trailing junk, got %q", first.LongDesc)
	}
	if first.DetailedDesc != "First detail line" {
		t.Errorf("expected detailed desc 'First detail line', got %q", first.DetailedDesc)
	}
	if first.Alignment != -100 {
		t.Errorf("expected alignment -100, got %d", first.Alignment)
	}

	second := mobs[1]
	if second.VNum != 200 {
		t.Errorf("expected vnum 200, got %d (record absorbed by mob 1?)", second.VNum)
	}
	if second.Keywords != "second" {
		t.Errorf("expected keywords 'second', got %q", second.Keywords)
	}
	if second.Alignment != -50 {
		t.Errorf("expected alignment -50, got %d", second.Alignment)
	}
}
