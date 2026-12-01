package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScriptsRootGlobDoesNotIncludeSiblingSources(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "pkg?")
	sibling := filepath.Join(parent, "pkg1")
	for _, dir := range []string{filepath.Join(root, "src"), filepath.Join(sibling, "src")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"VERSION", "lockup.png", "lockup@2x.png"} {
		if err := os.WriteFile(filepath.Join(root, file), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "src", "local.lua"), []byte("local"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sibling, "src", "foreign.lua"), []byte("foreign"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, scripts, err := Scripts(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, script := range scripts {
		if script.Source == "foreign" {
			t.Fatal("selected Lua source from a sibling directory")
		}
	}
}
