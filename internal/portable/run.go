package portable

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gofrs/flock"
)

// Run holds the instance lock for the entire child lifetime, including shutdown.
// It forwards console interruption, then waits for the game's normal saves.
func Run(ctx context.Context, bundle, instance string, in io.Reader, out, errOut io.Writer) (result error) {
	return run(ctx, bundle, instance, in, out, errOut, nil, "")
}

// RunWithReady calls ready only after the child's local health endpoint responds.
// Startup failure or timeout stops and reaps the child before releasing its lock.
func RunWithReady(ctx context.Context, bundle, instance string, in io.Reader, out, errOut io.Writer, ready func(string) error) error {
	return run(ctx, bundle, instance, in, out, errOut, ready, "")
}

func run(ctx context.Context, bundle, instance string, in io.Reader, out, errOut io.Writer, ready func(string) error, updateID string) (result error) {
	instance, err := canonicalInstance(instance)
	if err != nil {
		return err
	}
	bundle, err = ActiveBundle(bundle, instance)
	if err != nil {
		return err
	}
	bundle, err = filepath.Abs(bundle)
	if err != nil {
		return err
	}
	cfg, err := Load(instance)
	if err != nil {
		return err
	}
	// Strict publisher authentication (L1-006/007/021): a bundle selected by
	// the active pointer executes only if its per-file manifest is
	// publisher-signed and every listed file — the server binary included —
	// matches. The executables were written moments earlier by install or an
	// update extraction, and on Windows a real-time scanner can hold one open
	// for a moment; only a transient OPEN error is retried — a checksum or
	// signature mismatch is a real verification failure and never is.
	if err := publisherVerifyForLaunch(bundle, "darkpawns", "darkpawns-server"); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(instance, ".run.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return errors.New("this instance is already running")
	}
	defer func() { result = errors.Join(result, lock.Close()) }()
	if err := updateRunAllowed(instance, bundle, updateID); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	markReady, closeControl, scopedControl, err := serveControl(ctx, instance, bundle, cfg.HTTPPort, stop)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, closeControl(result)) }()

	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	lib := filepath.Join(instance, "lib")
	cmd := exec.CommandContext(context.WithoutCancel(ctx), filepath.Join(bundle, "darkpawns-server"+suffix), "-world", filepath.Join(lib, "world"), "-scripts", filepath.Join(lib, "world", "scripts"), "-db", filepath.Join(lib, "data", "darkpawns.db"), "-web", filepath.Join(bundle, "release-assets", "web"), "-http-bind", "127.0.0.1", "-port", strconv.Itoa(cfg.HTTPPort), "-telnet-bind", cfg.TelnetBind, "-telnet-tls-bind", cfg.TelnetTLSBind, "-whod-bind", cfg.WhodBind, "-telnet-port", strconv.Itoa(cfg.TelnetPort), "-telnet-tls-port", strconv.Itoa(cfg.TelnetTLSPort), "-whod-port", strconv.Itoa(cfg.WhodPort))
	if cfg.GreetingOverlay {
		cmd.Args = append(cmd.Args, "-greeting-overlay")
	}
	if err := preflightHosting(ctx, cfg); err != nil {
		return err
	}
	if err := publishMudlet(bundle, cfg); err != nil {
		return err
	}
	cmd.Dir = lib
	cmd.Env = instanceEnv(os.Environ(), bundle, instance, cfg)
	// The settings file and the scoped launcher capability are the console's
	// two bridges: settings.json is the game-owned config this run reads, and
	// the scoped token reaches only update/restart transactions — never a
	// bare stop, never the launcher's file/process operations.
	data := filepath.Join(instance, "lib", "data")
	cmd.Env = append(cmd.Env, "DP_SETTINGS_PATH="+filepath.Join(data, "settings.json"))
	if scopedControl.Token != "" {
		cmd.Env = append(cmd.Env, "DP_CONTROL_ADDR="+scopedControl.Address, "DP_CONTROL_TOKEN="+scopedControl.Token)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errOut
	prepareProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start bundled server: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	monitorCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var readiness <-chan error
	url := "http://127.0.0.1:" + strconv.Itoa(cfg.HTTPPort)
	if ready == nil {
		ready = func(string) error { return nil }
	}
	{
		ch := make(chan error, 1)
		readiness = ch
		go func() { ch <- waitForHTTP(monitorCtx, url+"/health", 30*time.Second) }()
	}
	var startupErr error
	var becameReady bool
	for {
		select {
		case err := <-done:
			if ready != nil {
				return errors.Join(errors.New("server exited before becoming ready"), err)
			}
			return err
		case err := <-readiness:
			readiness = nil
			// An early process exit takes precedence over an unrelated HTTP response.
			select {
			case exitErr := <-done:
				return errors.Join(errors.New("server exited before becoming ready"), exitErr)
			default:
			}
			if err == nil {
				markReady()
				becameReady = true
				err = ready(url)
			}
			ready = nil
			if err != nil {
				startupErr = err
			} else {
				continue
			}
		case <-ctx.Done():
		}
		signalErr := interruptProcess(cmd.Process)
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		select {
		case err := <-done:
			return errors.Join(startupErr, signalErr, stopOutcome(becameReady, signalErr, err))
		case <-timer.C:
			killErr := cmd.Process.Kill()
			waitErr := <-done
			return errors.Join(startupErr, errors.New("server did not stop within 30 seconds"), signalErr, killErr, waitErr)
		}
	}
}

// stopOutcome classifies the child's exit that followed the launcher's own
// graceful-stop interrupt. A child that has not reached readiness has not
// installed its signal handler yet: the bundled server installs one only after
// its boot, exactly as C does (boot_db() at src/comm.c:269 precedes
// signal_setup() at src/comm.c:277), so the launcher's interrupt kills it with
// the default action and wait(2) reports "signal: interrupt". That is the stop
// the operator asked for, and the instance is down, so it is not a shutdown
// failure (PR #2197). Once the child has answered readiness the same death
// means it died without running its shutdown path — losing saves — so it stays
// an error, and so does a death the launcher never asked for.
func stopOutcome(becameReady bool, signalErr, waitErr error) error {
	if becameReady || signalErr != nil || !interruptedByRequest(waitErr) {
		return waitErr
	}
	return nil
}

func waitForHTTP(ctx context.Context, url string, timeout time.Duration) error {
	return pollHTTP(ctx, url, timeout, func(status int, _ string) bool { return status == http.StatusOK })
}

// pollHTTP requests url until done accepts an answer or timeout passes.
func pollHTTP(ctx context.Context, url string, timeout time.Duration, done func(status int, body string) bool) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		response, err := client.Do(req)
		if err == nil {
			// The status line is the answer; the body only explains it, so a
			// body that fails to read still counts.
			body, _ := io.ReadAll(io.LimitReader(response.Body, 512))
			response.Body.Close()
			if done(response.StatusCode, strings.TrimSpace(string(body))) {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("local web client did not become ready: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func instanceEnv(inherited []string, bundle, instance string, cfg Config) []string {
	env := make([]string, 0, len(inherited))
	for _, entry := range inherited {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		// A portable instance must not inherit another installation's database,
		// secrets, notification destinations, test controls, or TLS configuration.
		if strings.HasPrefix(key, "DP_") || strings.HasPrefix(key, "ADMIN_") || strings.HasPrefix(key, "DARKPAWNS_") || strings.HasPrefix(key, "TLS_") || strings.HasPrefix(key, "TELNET_TLS_") {
			continue
		}
		switch key {
		case "JWT_SECRET", "ENVIRONMENT", "DATABASE_URL", "USE_TLS", "DISCORD_WEBHOOK_URL":
			continue
		}
		env = append(env, entry)
	}
	for key, value := range cfg.ServerEnv {
		env = append(env, key+"="+value)
	}
	data := filepath.Join(instance, "lib", "data")
	return append(env, "JWT_SECRET="+cfg.JWTSecret, "ENVIRONMENT=production", "ADMIN_STORE_PATH="+filepath.Join(data, "admin.json"), "ADMIN_UI_DIR="+filepath.Join(bundle, "release-assets", "admin-ui"), "DP_NOTIFICATION_CONFIG_PATH="+filepath.Join(data, "notifications.json"), "DP_NOTIFICATION_KEY_PATH="+filepath.Join(data, "notifications.json.key"))
}

// publisherVerifyForLaunch runs PublisherVerifyExecutables for a launch that
// is about to execute just-written files, retrying exactly once when the
// first attempt failed to OPEN one of them (fs.ErrPermission, or Windows
// ERROR_SHARING_VIOLATION while a real-time scanner still holds the file).
// The CI windows runner flaked exactly here: the candidate update launcher
// died before spawning its server, the rollback correctly retained the old
// lib as failed-lib with no candidate marker in it, and the update smoke
// raised FileNotFoundError on the marker it assumed must exist. Checksum and
// signature failures are verification verdicts, not races, and surface
// unchanged.
func publisherVerifyForLaunch(bundle string, names ...string) error {
	err := PublisherVerifyExecutables(bundle, names...)
	if err == nil || !transientOpenError(err) {
		return err
	}
	first := err
	slog.Warn("publisher verification could not open a release file; retrying once",
		"bundle", bundle,
		"error", first.Error())
	time.Sleep(time.Second)
	if err = PublisherVerifyExecutables(bundle, names...); err == nil {
		slog.Warn("publisher verification succeeded on the retry; the first attempt failed",
			"bundle", bundle,
			"first_error", first.Error())
		return nil
	}
	return fmt.Errorf("publisher verification failed after retry (first: %w; second: %w)", first, err)
}

// transientOpenError reports whether err is a failure to open a file that a
// momentarily busy filesystem can produce: a permission/sharing denial. A
// missing file is a real verdict, not a race.
func transientOpenError(err error) bool {
	if errors.Is(err, fs.ErrPermission) {
		return true
	}
	if runtime.GOOS == "windows" {
		var errno syscall.Errno
		if errors.As(err, &errno) && errno == 32 { // ERROR_SHARING_VIOLATION
			return true
		}
	}
	return false
}
