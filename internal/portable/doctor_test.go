package portable

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// doctorAgainst runs Doctor on a running instance whose web server gives one
// fixed answer to /health.
func doctorAgainst(t *testing.T, status int, body string) map[string]Check {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(address.Port())
	if err != nil {
		t.Fatal(err)
	}
	instance, err := canonicalInstance(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeInstanceConfig(t, instance, port)
	mark, closeControl, _, err := serveControl(context.Background(), instance, "release", port, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeControl(nil) })
	mark()
	checks := map[string]Check{}
	for _, check := range Doctor(context.Background(), t.TempDir(), instance) {
		checks[check.Name] = check
	}
	return checks
}

func TestDoctorReportsStalledGameLoop(t *testing.T) {
	checks := doctorAgainst(t, http.StatusServiceUnavailable, "game loop stalled: no pulse completed in the last 30 seconds\n")
	loop, ok := checks["Game loop"]
	if !ok || loop.OK || !strings.Contains(loop.Detail, "game loop stalled") || !strings.Contains(loop.Detail, "restart") {
		t.Fatalf("Game loop = %+v (present %t), want a failed check naming the stall and the recovery", loop, ok)
	}
	// The web server did answer; blaming it would send the operator to the
	// wrong place.
	if web := checks["Web client"]; !web.OK {
		t.Fatalf("Web client = %+v, want OK", web)
	}
}

func TestDoctorAcceptsProgressingGameLoop(t *testing.T) {
	checks := doctorAgainst(t, http.StatusOK, "OK\n")
	for _, name := range []string{"Web client", "Game loop"} {
		if check, ok := checks[name]; !ok || !check.OK {
			t.Fatalf("%s = %+v (present %t), want OK", name, check, ok)
		}
	}
}

func TestDoctorDoesNotJudgeTheLoopWhenHealthIsUnreachable(t *testing.T) {
	checks := doctorAgainst(t, http.StatusNotFound, "")
	if web := checks["Web client"]; web.OK {
		t.Fatalf("Web client = %+v, want a failure", web)
	}
	if loop, ok := checks["Game loop"]; ok {
		t.Fatalf("Game loop = %+v, want no verdict", loop)
	}
}
