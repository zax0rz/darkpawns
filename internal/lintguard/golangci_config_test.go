package lintguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCIConfigEnablesBodycloseAndRowserrcheck(t *testing.T) {
	configPath := os.Getenv("DP_GOLANGCI_CONFIG")
	if configPath == "" {
		configPath = filepath.Join(repoRoot(t), ".golangci.yml")
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read golangci config %s: %v", configPath, err)
	}
	config := string(data)

	enableStart := strings.Index(config, "  enable:\n")
	if enableStart < 0 {
		t.Fatal("golangci config has no linter enable list")
	}
	settingsStart := strings.Index(config[enableStart:], "  settings:\n")
	if settingsStart < 0 {
		t.Fatal("golangci config has no settings section after the enable list")
	}
	enabled := config[enableStart : enableStart+settingsStart]
	for _, linter := range []string{"bodyclose", "rowserrcheck"} {
		if !hasYAMLListItem(enabled, linter) {
			t.Errorf("golangci enable list is missing %q", linter)
		}
	}

	const bodycloseTestExclusion = "      - path: _test\\.go\n        linters:\n          - bodyclose\n"
	if !strings.Contains(config, bodycloseTestExclusion) {
		t.Error("bodyclose must be excluded from _test.go files")
	}
}

func hasYAMLListItem(section, item string) bool {
	for line := range strings.SplitSeq(section, "\n") {
		if strings.TrimSpace(line) == "- "+item {
			return true
		}
	}
	return false
}
