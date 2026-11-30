package portable

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestNativeServiceDefinitionsPreserveArguments(t *testing.T) {
	launcher := `/release with space/$HOME%/darkpawns`
	instance := `/world with <tags> & "quotes"/world`
	for _, platform := range []string{"linux", "darwin", "windows"} {
		data, err := renderService(platform, "darkpawns-test", launcher, instance, "operator")
		if err != nil {
			t.Fatal(err)
		}
		if platform == "linux" {
			text := string(data)
			if !strings.Contains(text, "$$HOME%%") || !strings.Contains(text, `\"quotes\"`) || !strings.Contains(text, "KillMode=mixed") {
				t.Fatal(text)
			}
			continue
		}
		decoder := xml.NewDecoder(bytes.NewReader(data))
		var text []string
		for {
			token, err := decoder.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if chars, ok := token.(xml.CharData); ok {
				text = append(text, string(chars))
			}
		}
		joined := strings.Join(text, "\n")
		if platform == "windows" {
			var task struct {
				Actions struct {
					Exec struct {
						Command   string
						Arguments string
					}
				}
			}
			if err := xml.Unmarshal(data, &task); err != nil {
				t.Fatal(err)
			}
			encoded := strings.TrimPrefix(task.Actions.Exec.Arguments, "-NoProfile -NonInteractive -WindowStyle Hidden -EncodedCommand ")
			data, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			words := make([]uint16, len(data)/2)
			for i := range words {
				words[i] = binary.LittleEndian.Uint16(data[2*i:])
			}
			script := string(utf16.Decode(words))
			if !strings.Contains(script, launcher) || !strings.Contains(script, instance) {
				t.Fatal(script)
			}
			if strings.Contains(task.Actions.Exec.Arguments, "%") || !strings.HasSuffix(task.Actions.Exec.Command, `\powershell.exe`) {
				t.Fatal(task)
			}
		} else if !strings.Contains(joined, launcher) || !strings.Contains(joined, instance) {
			t.Fatal(joined)
		}
	}
}

func TestServiceOwnershipRejectsChangedDefinition(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux file-backed registration unit")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	instance, err := canonicalInstance(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := serviceName(instance)
	path, err := servicePath(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeExclusive(path, []byte("external edit")); err != nil {
		t.Fatal(err)
	}
	record := serviceRecord{Platform: runtime.GOOS, Name: name, Path: path, Launcher: filepath.Join(instance, "launcher"), SHA256: strings.Repeat("0", 64)}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(instance, ".service.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ServiceInstalled(context.Background(), instance); err == nil {
		t.Fatal("modified definition treated as owned")
	}
}

func TestRemoveServiceRetriesAfterDaemonReloadFailure(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux systemd cleanup retry")
	}
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "reload-failed")
	t.Setenv("RELOAD_MARKER", marker)
	script := "#!/bin/sh\nif [ \"$2\" = \"daemon-reload\" ] && [ ! -f \"$RELOAD_MARKER\" ]; then\n : > \"$RELOAD_MARKER\"\n exit 1\nfi\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	bundle := fixture(t)
	instance := filepath.Join(t.TempDir(), "world")
	if err := Init(bundle, instance, 4350); err != nil {
		t.Fatalf("Init: %v", err)
	}
	instance, err := canonicalInstance(instance)
	if err != nil {
		t.Fatal(err)
	}
	name := serviceName(instance)
	path, err := servicePath(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := []byte("owned unit")
	if err := os.WriteFile(path, definition, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(definition)
	record := serviceRecord{Platform: runtime.GOOS, Name: name, Path: path, SHA256: hex.EncodeToString(sum[:]), Launcher: filepath.Join(bundle, "darkpawns")}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	serviceRecordPath := filepath.Join(instance, ".service.json")
	if err := os.WriteFile(serviceRecordPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := RemoveService(context.Background(), instance); err == nil {
		t.Fatal("first RemoveService succeeded despite daemon-reload failure")
	}
	if _, err := os.Stat(serviceRecordPath); err != nil {
		t.Fatalf("failed cleanup removed retry record: %v", err)
	}
	if err := RemoveService(context.Background(), instance); err != nil {
		t.Fatalf("retry RemoveService: %v", err)
	}
	if _, err := os.Stat(serviceRecordPath); !os.IsNotExist(err) {
		t.Fatalf("retry left service record: %v", err)
	}
}

func TestLaunchAgentWaitsForDeregistrationAndBootstrap(t *testing.T) {
	prints, bootstraps := 0, 0
	err := startLaunchAgent(context.Background(), "gui/1/owned", "gui/1", "owned.plist", func(_ context.Context, _ string, args ...string) error {
		switch args[0] {
		case "bootout":
			return nil
		case "print":
			prints++
			if prints == 1 {
				return nil
			}
			return errors.New("not registered")
		case "bootstrap":
			bootstraps++
			if bootstraps == 1 {
				return errors.New("teardown still pending")
			}
			return nil
		}
		t.Fatalf("unexpected native operation: %v", args)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if prints != 3 || bootstraps != 2 {
		t.Fatalf("did not observe the manager transition: prints=%d bootstrap=%d", prints, bootstraps)
	}
}

func TestLaunchAgentReloadFailureRemainsAnError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	err := startLaunchAgent(ctx, "gui/1/owned", "gui/1", "owned.plist", func(_ context.Context, _ string, args ...string) error {
		if args[0] == "bootout" {
			return nil
		}
		return errors.New("manager unavailable")
	})
	if err == nil {
		t.Fatal("failed native manager transition reported success")
	}
}

func TestQueryStartupTaskActionRetriesTransientExecFailureOnce(t *testing.T) {
	defer func(prev func(context.Context, string) ([]byte, error)) { runWindowsTaskQuery = prev }(runWindowsTaskQuery)
	calls := 0
	runWindowsTaskQuery = func(_ context.Context, _ string) ([]byte, error) {
		calls++
		if calls == 1 {
			return nil, errors.New(`query owned startup task: exec: canceling Cmd: TerminateProcess: Access is denied.: {"Command":"C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe","Arguments":"-NoProfile"}`)
		}
		return []byte("\xef\xbb\xbf" + `{"Command":"C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe","Arguments":"-NoProfile -NonInteractive"}`), nil
	}

	action, err := queryStartupTaskActionWithRetry(context.Background(), "darkpawns-test")
	if err != nil {
		t.Fatalf("queryStartupTaskActionWithRetry = %v, want success on retry", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	if !strings.HasSuffix(action.Command, `\powershell.exe`) || action.Arguments != "-NoProfile -NonInteractive" {
		t.Fatalf("unexpected action: %+v", action)
	}
}

func TestQueryStartupTaskActionFailsAfterTwoExecAttemptsWithinSharedBudget(t *testing.T) {
	defer func(budget, first time.Duration, prev func(context.Context, string) ([]byte, error)) {
		windowsTaskQueryBudget, windowsTaskQueryFirstWait, runWindowsTaskQuery = budget, first, prev
	}(windowsTaskQueryBudget, windowsTaskQueryFirstWait, runWindowsTaskQuery)
	windowsTaskQueryBudget = 150 * time.Millisecond
	windowsTaskQueryFirstWait = 100 * time.Millisecond

	calls := 0
	runWindowsTaskQuery = func(ctx context.Context, _ string) ([]byte, error) {
		calls++
		<-ctx.Done()
		return nil, fmt.Errorf("query owned startup task: %w", ctx.Err())
	}

	start := time.Now()
	_, err := queryStartupTaskActionWithRetry(context.Background(), "darkpawns-test")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("queryStartupTaskActionWithRetry succeeded when both attempts timed out")
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	if elapsed >= 250*time.Millisecond {
		t.Fatalf("elapsed = %s, want shared 150ms budget instead of two independent timeouts", elapsed)
	}
	if !strings.Contains(err.Error(), "two attempts") {
		t.Fatalf("error = %v, want two-attempt diagnosis", err)
	}
}

func TestQueryStartupTaskActionDoesNotRetryMalformedJSON(t *testing.T) {
	defer func(prev func(context.Context, string) ([]byte, error)) { runWindowsTaskQuery = prev }(runWindowsTaskQuery)
	calls := 0
	runWindowsTaskQuery = func(_ context.Context, _ string) ([]byte, error) {
		calls++
		return []byte("not-json"), nil
	}

	_, err := queryStartupTaskActionWithRetry(context.Background(), "darkpawns-test")
	if err == nil {
		t.Fatal("queryStartupTaskActionWithRetry succeeded on malformed JSON")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1 (malformed JSON must not retry)", calls)
	}
}

func TestQueryStartupTaskActionHonoursCallerCancellation(t *testing.T) {
	defer func(prev func(context.Context, string) ([]byte, error)) { runWindowsTaskQuery = prev }(runWindowsTaskQuery)
	var seen []error
	runWindowsTaskQuery = func(ctx context.Context, _ string) ([]byte, error) {
		seen = append(seen, ctx.Err())
		return nil, fmt.Errorf("query owned startup task: %w", ctx.Err())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := queryStartupTaskActionWithRetry(ctx, "darkpawns-test"); err == nil {
		t.Fatal("queryStartupTaskActionWithRetry succeeded under a cancelled caller context")
	}
	if len(seen) == 0 {
		t.Fatal("query never ran")
	}
	for i, got := range seen {
		if !errors.Is(got, context.Canceled) {
			t.Fatalf("attempt %d ran with ctx.Err() = %v, want context.Canceled (caller cancellation must reach the query)", i+1, got)
		}
	}
}
