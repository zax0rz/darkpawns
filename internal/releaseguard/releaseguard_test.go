package releaseguard

// Guards the protected publish job's code-execution boundary: no npm, pnpm
// or yarn may appear in any publish-job step, because package-manager
// install scripts are arbitrary third-party code and the job holds the
// release signing key and the package token. The admin UI is prebuilt by a
// secret-less job and DP_PREBUILT_UI collapses the goreleaser npm hooks to
// no-ops; these tests fail the build if any of that regresses.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repoFile(t *testing.T, elements ...string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(append([]string{root}, elements...)...)
	data, err := os.ReadFile(path) // #nosec G304 -- fixed repository paths
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestPublishJobRunsNoPackageManager(t *testing.T) {
	workflow := repoFile(t, ".github", "workflows", "release.yml")
	start := strings.Index(workflow, "\n  publish:")
	if start < 0 {
		t.Fatal("publish job not found in release.yml")
	}
	rest := workflow[start+1:]
	next := regexp.MustCompile(`\n  [a-z-]+:`).FindStringIndex(rest[1:])
	if next != nil {
		rest = rest[:next[0]+1]
	}
	// Comments explain the rule; only executable text is scanned.
	executable := regexp.MustCompile(`(?m)^\s*#.*$|(?m)\s#\s[^'"]*$`).ReplaceAllString(rest, "")
	banned := regexp.MustCompile(`\b(npm|pnpm|yarn)\b`)
	if found := banned.FindString(executable); found != "" {
		t.Fatalf("publish job references %q: package-manager install scripts are third-party code and must never run where the signing key or package token is present", found)
	}
	if !strings.Contains(rest, "DP_PREBUILT_UI") {
		t.Fatal("publish job must set DP_PREBUILT_UI so the goreleaser npm before-hooks collapse to no-ops")
	}
	if strings.Contains(rest, "setup-node") {
		t.Fatal("publish job must not set up Node: nothing there may run npm")
	}
	// Package channels must go out only after the GitHub release is live,
	// so no formula or manifest ever points at a URL that 404s.
	releaseLive := strings.Index(rest, "gh release edit")
	channels := strings.Index(rest, "publish-package-channels.sh")
	if releaseLive < 0 || channels < 0 || channels < releaseLive {
		t.Fatal("the package channels must be published after gh release edit publishes the release")
	}
}

func TestGoreleaserNpmHooksAreConditional(t *testing.T) {
	config := repoFile(t, ".goreleaser.yaml")
	for line := range strings.SplitSeq(config, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.Contains(trimmed, "npm") {
			if !strings.Contains(trimmed, `{{ if index .Env "DP_PREBUILT_UI" }}`) {
				t.Fatalf("npm hook outside the DP_PREBUILT_UI conditional: %s", trimmed)
			}
			if strings.Contains(trimmed, "npm --prefix admin-ui ci") && !strings.Contains(trimmed, "--ignore-scripts") {
				t.Fatalf("npm ci without --ignore-scripts: %s", trimmed)
			}
		}
	}
}

// v0.1.7's first publish died with "goreleaser: command not found": the
// install step had been removed with the third-party action. The publish job
// must install the pinned binary, checksum-verified, before it runs it.
func TestPublishJobInstallsPinnedGoReleaserFirst(t *testing.T) {
	workflow := repoFile(t, ".github", "workflows", "release.yml")
	start := strings.Index(workflow, "\n  publish:")
	if start < 0 {
		t.Fatal("publish job not found in release.yml")
	}
	rest := workflow[start:]
	install := strings.Index(rest, "goreleaser_Linux_x86_64.tar.gz")
	verify := strings.Index(rest, "sha256sum -c")
	run := strings.Index(rest, "goreleaser release")
	if install < 0 || verify < 0 || run < 0 || install > run || verify > run {
		t.Fatal("publish job must download and checksum-verify the pinned GoReleaser before running goreleaser release")
	}
	if strings.Contains(rest, "goreleaser-action") {
		t.Fatal("publish job must not run the third-party goreleaser action")
	}
}

// v0.1.7's winget submission failed validation because the manifests sat in
// manifests/d/DarkPawns/ instead of the package/version folder winget-pkgs
// requires.
func TestWingetManifestsUsePackageVersionFolder(t *testing.T) {
	config := repoFile(t, ".goreleaser.yaml")
	if !strings.Contains(config, `path: "manifests/d/DarkPawns/DarkPawns/{{ .Version }}"`) {
		t.Fatal("winget manifests must go to manifests/d/DarkPawns/DarkPawns/<version>/")
	}
}

// winget-pkgs policy 1.5.1 held up the first submissions: the default-locale
// manifest needs a PrivacyUrl whose page covers the program itself.
func TestWingetManifestLinksAPrivacyPolicyForTheProgram(t *testing.T) {
	_, winget, found := strings.Cut(repoFile(t, ".goreleaser.yaml"), "\nwinget:\n")
	if !found {
		t.Fatal("no winget section in .goreleaser.yaml")
	}
	for _, want := range []string{"\n    privacy_url: https://darkpawns.org/privacy/\n", "\n    tags:\n"} {
		if !strings.Contains(winget, want) {
			t.Errorf("winget section no longer contains %q", want)
		}
	}
	if !strings.Contains(repoFile(t, "website-astro", "src", "pages", "privacy.astro"), `id="software"`) {
		t.Error("the privacy page no longer has a section about the program")
	}
}

// v1.0.1 was published but never announced, and one channel was lost, because a
// single GitHub 502 failed the last step of the publish job.
func TestChannelFailureNeitherStopsAtOnceNorSilencesTheRelease(t *testing.T) {
	workflow := repoFile(t, ".github", "workflows", "release.yml")
	for _, want := range []string{
		"for attempt in 1 2 3 4; do\n            if ./scripts/publish-package-channels.sh; then",
		"released: ${{ steps.release.outputs.released }}",
		"if: ${{ !cancelled() && needs.publish.outputs.released == 'true' }}",
	} {
		if !strings.Contains(workflow, want) {
			t.Errorf("release.yml no longer contains %q", want)
		}
	}
	live := strings.Index(workflow, "gh release edit")
	if marked := strings.Index(workflow, `echo "released=true"`); live < 0 || marked < live {
		t.Error("the release must be marked released only after gh release edit publishes it")
	}
}

// v1.0.2 was released while four Windows tests failed: PowerShell reports only
// the last command of a multi-line step, so the job stayed green.
func TestMultiLineWindowsStepsFailOnAnyCommand(t *testing.T) {
	_, native, found := strings.Cut(repoFile(t, ".github", "workflows", "portable.yml"), "\n  native:\n")
	if !found {
		t.Fatal("no native job in portable.yml")
	}
	native, _, _ = strings.Cut(native, "\n  portable-ok:\n")
	steps := strings.Split(native, "\n      - ")[1:]
	checked := 0
	for _, step := range steps {
		if !strings.Contains(step, "run: |") {
			continue
		}
		checked++
		if !strings.Contains(step, "\n        shell: bash\n") && !strings.Contains(step, "\n        shell: python\n") {
			name, _, _ := strings.Cut(step, "\n")
			t.Errorf("step %q runs several commands without shell: bash, so Windows would hide a failure", name)
		}
	}
	if checked < 5 {
		t.Fatalf("found only %d multi-line steps; this check no longer reads the job", checked)
	}
}

// The image used to be pushed first, so a release that then failed would have
// left ":latest" naming a version nobody released.
func TestContainerImageIsPushedOnlyAfterTheReleaseIsLive(t *testing.T) {
	_, publish, found := strings.Cut(repoFile(t, ".github", "workflows", "release.yml"), "\n  publish:\n")
	if !found {
		t.Fatal("publish job not found in release.yml")
	}
	order := []string{
		"python3 scripts/check_package_token.py",
		"goreleaser release --clean",
		"docker buildx build",
		"gh release edit",
		`echo "released=true"`,
		"docker login",
		"--push",
	}
	last := -1
	for _, want := range order {
		at := strings.Index(publish, want)
		if at <= last {
			t.Fatalf("%q must come after the steps before it in %v", want, order)
		}
		last = at
	}
	// Each needs its own condition, or one failing would skip the other.
	for _, name := range []string{"Push the container image", "Publish the package channels"} {
		_, step, _ := strings.Cut(publish, "- name: "+name+"\n")
		step, _, _ = strings.Cut(step, "\n      - name: ")
		if !strings.Contains(step, "if: ${{ !cancelled() && steps.release.outputs.released == 'true' }}") {
			t.Errorf("step %q must run when the release is live, even if the other channel failed", name)
		}
	}
}

// workflow_run matches workflows by display name, so a rename would silently
// turn the retry off. Its token can write, so it must never run a pull
// request's code.
func TestRunnerRetryWatchesTheRealWorkflows(t *testing.T) {
	retry := repoFile(t, ".github", "workflows", "retry-unacquired-runner.yml")
	for _, file := range []string{"portable.yml", "release.yml"} {
		first, _, _ := strings.Cut(repoFile(t, ".github", "workflows", file), "\n")
		name := strings.TrimPrefix(first, "name: ")
		if !regexp.MustCompile(`(?m)^    workflows: \[.*\b` + regexp.QuoteMeta(name) + `\b.*\]$`).MatchString(retry) {
			t.Errorf("the retry workflow does not watch %q (%s)", name, file)
		}
	}
	if !strings.Contains(retry, "ref: ${{ github.event.repository.default_branch }}") {
		t.Error("the retry workflow must check out the default branch, not the triggering commit")
	}
}
