package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/zax0rz/darkpawns/internal/portable"
)

type updatePromptErrorReader struct{ err error }

func (r updatePromptErrorReader) Read([]byte) (int, error) { return 0, r.err }

func TestNonTerminalUpdateReturnsPromptReadError(t *testing.T) {
	instance := cliInstance(t, 45318)
	current := filepath.Join(t.TempDir(), "current")
	writeUpdatePromptBundle(t, current, "v0.1.8", strings.Repeat("a", 40))
	target := filepath.Join(t.TempDir(), "target")
	writeUpdatePromptBundle(t, target, "v0.1.9", strings.Repeat("b", 40))
	archive, digest := zipUpdatePromptBundle(t, target)
	readErr := errors.New("terminal input failed")

	root := &cobra.Command{SilenceUsage: true, SilenceErrors: true}
	var out bytes.Buffer
	root.SetIn(updatePromptErrorReader{err: readErr})
	root.SetOut(&out)
	addUpdate(root, &instance, func() (string, error) { return current, nil })
	root.SetArgs([]string{"update", "--archive", archive, "--sha256", digest})
	err := root.Execute()
	if !errors.Is(err, readErr) {
		t.Fatalf("update error = %v, want prompt read error %v", err, readErr)
	}
	if strings.Contains(out.String(), "Update cancelled.") {
		t.Fatalf("read error was reported as a decline: %q", out.String())
	}
}

func writeUpdatePromptBundle(t *testing.T, root, version, commit string) {
	t.Helper()
	dataFiles := map[string][]byte{
		"lib/world/wld/index": []byte("index\n"),
		"web/index.html":      []byte("<html></html>\n"),
		"admin-ui/index.html": []byte("<html></html>\n"),
	}
	manifest := portable.Manifest{
		Format:       1,
		UpdateFormat: 1,
		DataFormat:   1,
		Version:      version,
		Commit:       commit,
		Files:        make(map[string]string, len(dataFiles)),
	}
	for name, data := range dataFiles {
		path := filepath.Join(root, "release-assets", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		manifest.Files[name] = hex.EncodeToString(sum[:])
	}
	manifestData, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "release-assets", "manifest.json"), manifestData, 0o600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"darkpawns", "darkpawns-server"} {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(root, name), binary, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func zipUpdatePromptBundle(t *testing.T, root string) (string, string) {
	t.Helper()
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		writer, err := archive.Create(filepath.ToSlash(filepath.Join("release", rel)))
		if err != nil {
			return err
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(writer, file)
		return errors.Join(copyErr, file.Close())
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(t.TempDir(), "release.zip")
	if err := os.WriteFile(archivePath, data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data.Bytes())
	return archivePath, hex.EncodeToString(sum[:])
}
