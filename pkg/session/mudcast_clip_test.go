package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

// Synthetic-only tests for saveMUDcastClip: every server is an httptest
// loopback server with invented IDs, titles, and tokens. No real hub,
// profile, or credential is involved.

const testMUDcastClipID = "0123456789ab" // hub shape: randomHex(6)

// fakeMUDcastClipHub records clip-endpoint requests and delegates the
// response to respond (or a hub-shaped 201 when respond is nil).
type fakeMUDcastClipHub struct {
	server *httptest.Server

	mu            sync.Mutex
	requests      int
	lastMethod    string
	lastPath      string
	lastReqURI    string
	contentType   string
	authorization string
	cookie        string
	origin        string
	lastBody      []byte
}

func newFakeMUDcastClipHub(t *testing.T, respond func(w http.ResponseWriter, r *http.Request)) *fakeMUDcastClipHub {
	t.Helper()
	h := &fakeMUDcastClipHub{}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.requests++
		h.lastMethod = r.Method
		h.lastPath = r.URL.Path
		h.lastReqURI = r.RequestURI
		h.contentType = r.Header.Get("Content-Type")
		h.authorization = r.Header.Get("Authorization")
		h.cookie = r.Header.Get("Cookie")
		h.origin = r.Header.Get("Origin")
		h.lastBody = body
		h.mu.Unlock()
		if respond != nil {
			respond(w, r)
			return
		}
		writeFakeClipCreated(w, testMUDcastClipID)
	}))
	t.Cleanup(h.server.Close)
	return h
}

// writeFakeClipCreated emits the reviewed hub's 201 shape, including URLs
// the helper must discard. Extra response fields can be injected for
// hostile-response tests via writeFakeClipCreatedExtra.
func writeFakeClipCreated(w http.ResponseWriter, clipID string) {
	writeFakeClipCreatedExtra(w, clipID, nil)
}

func writeFakeClipCreatedExtra(w http.ResponseWriter, clipID string, extra map[string]any) {
	body := map[string]any{
		"clip_id":      clipID,
		"clip_url":     "https://evil.example/phish/" + clipID,
		"mcast_url":    "https://evil.example/x.mcast",
		"card_url":     "https://evil.example/card.svg",
		"card_png_url": "https://evil.example/card.png",
		"trimmed":      false,
		"record": map[string]any{
			"clip_id":          clipID,
			"stream_id":        "str-dp-001",
			"mud":              "darkpawns",
			"broadcaster":      "SecretPawn",
			"broadcaster_type": "human",
			"character":        "SecretPawn",
			"title":            "Synthetic",
			"duration_ms":      42_000,
			"frame_count":      7,
			"created_at":       "2026-12-27T00:00:00Z",
		},
	}
	for k, v := range extra {
		body[k] = v
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(body)
}

func (h *fakeMUDcastClipHub) requestCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.requests
}

func (h *fakeMUDcastClipHub) decodedBody(t *testing.T) map[string]any {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	var m map[string]any
	if err := json.Unmarshal(h.lastBody, &m); err != nil {
		t.Fatalf("clip request body is not a JSON object: %v (body %q)", err, h.lastBody)
	}
	return m
}

func TestSaveMUDcastClipPostsAndConstructsResult(t *testing.T) {
	hub := newFakeMUDcastClipHub(t, nil)

	got, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-dp-001", "Dragon kill", 30)
	if err != nil {
		t.Fatalf("saveMUDcastClip: %v", err)
	}
	want := hub.server.URL + "/clip/" + testMUDcastClipID
	if got != want {
		t.Fatalf("result = %q, want constructed %q", got, want)
	}
	if strings.Contains(got, "evil.example") || strings.Contains(got, "phish") {
		t.Fatalf("result leaked a hub-supplied URL: %q", got)
	}

	hub.mu.Lock()
	defer hub.mu.Unlock()
	if hub.requests != 1 {
		t.Fatalf("requests = %d, want exactly 1 POST (no retry)", hub.requests)
	}
	if hub.lastMethod != http.MethodPost {
		t.Fatalf("method = %q, want POST (a marker/GET saves nothing)", hub.lastMethod)
	}
	if hub.lastPath != "/v1/streams/str-dp-001/clips" {
		t.Fatalf("path = %q, want /v1/streams/str-dp-001/clips", hub.lastPath)
	}
	if hub.contentType != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", hub.contentType)
	}
	if hub.authorization != "" || hub.cookie != "" || hub.origin != "" {
		t.Fatalf("sent credentials/origin: Authorization=%q Cookie=%q Origin=%q, want all empty",
			hub.authorization, hub.cookie, hub.origin)
	}
}

func TestSaveMUDcastClipSendsTitleOnlyAndSanitizesIt(t *testing.T) {
	hub := newFakeMUDcastClipHub(t, nil)

	title := "  Dragon\u202e kill\u0007 " + strings.Repeat("x", 250) + "  "
	if _, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-dp-001", title, 30); err != nil {
		t.Fatalf("saveMUDcastClip: %v", err)
	}

	body := hub.decodedBody(t)
	if len(body) != 1 {
		t.Fatalf("request body keys = %v, want only \"title\" (seconds is not transmitted)", body)
	}
	gotTitle, _ := body["title"].(string)
	if n := utf8.RuneCountInString(gotTitle); n > 200 {
		t.Fatalf("sent title is %d runes, want <= hub bound 200", n)
	}
	if strings.ContainsRune(gotTitle, '\u202e') || strings.ContainsRune(gotTitle, '\a') {
		t.Fatalf("sent title kept control/bidi runes: %q", gotTitle)
	}
	if !strings.HasPrefix(gotTitle, "Dragon kill") {
		t.Fatalf("sent title = %q, want sanitized prefix %q", gotTitle, "Dragon kill")
	}
}

func TestSaveMUDcastClipEmptyTitleOmitsField(t *testing.T) {
	hub := newFakeMUDcastClipHub(t, nil)

	if _, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-dp-001", " \u0001 ", 0); err != nil {
		t.Fatalf("saveMUDcastClip: %v", err)
	}
	body := hub.decodedBody(t)
	if _, present := body["title"]; present {
		t.Fatalf("empty sanitized title sent as %v, want field omitted (hub keeps stream title)", body)
	}
}

func TestSaveMUDcastClipSecondsValidationMakesNoRequest(t *testing.T) {
	for _, seconds := range []int{-1, -3600, 3601, 1 << 30} {
		hub := newFakeMUDcastClipHub(t, nil)
		_, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-dp-001", "T", seconds)
		if !errors.Is(err, errMUDcastClipInvalidRequest) {
			t.Fatalf("seconds=%d: err = %v, want invalid-request sentinel", seconds, err)
		}
		if n := hub.requestCount(); n != 0 {
			t.Fatalf("seconds=%d: %d requests made, want 0 (reject before POST)", seconds, n)
		}
	}
	// Boundary intents are accepted (the value itself is never transmitted).
	for _, seconds := range []int{0, 1, 60, 3600} {
		hub := newFakeMUDcastClipHub(t, nil)
		if _, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-dp-001", "T", seconds); err != nil {
			t.Fatalf("seconds=%d: %v, want accepted", seconds, err)
		}
		if n := hub.requestCount(); n != 1 {
			t.Fatalf("seconds=%d: requests = %d, want 1", seconds, n)
		}
	}
}

func TestSaveMUDcastClipRejectsBadStreamIDWithoutRequest(t *testing.T) {
	for _, id := range []string{"", "   ", ".", "..", "../admin", "a/b", `a\b`, "a b", "a\tb", strings.Repeat("s", 257)} {
		hub := newFakeMUDcastClipHub(t, nil)
		if _, err := saveMUDcastClip(context.Background(), hub.server.URL, id, "T", 60); err == nil {
			t.Fatalf("streamID %q: succeeded, want rejection", id)
		}
		if n := hub.requestCount(); n != 0 {
			t.Fatalf("streamID %q: %d requests made, want 0", id, n)
		}
	}
}

func TestSaveMUDcastClipTrailingSlashAndPrefixHubURL(t *testing.T) {
	hub := newFakeMUDcastClipHub(t, nil)

	got, err := saveMUDcastClip(context.Background(), hub.server.URL+"/", "str-dp-001", "T", 60)
	if err != nil {
		t.Fatalf("trailing slash: %v", err)
	}
	if want := hub.server.URL + "/clip/" + testMUDcastClipID; got != want {
		t.Fatalf("trailing slash result = %q, want %q", got, want)
	}

	got, err = saveMUDcastClip(context.Background(), hub.server.URL+"/hub/", "str-dp-001", "T", 60)
	if err != nil {
		t.Fatalf("prefix: %v", err)
	}
	if want := hub.server.URL + "/hub/clip/" + testMUDcastClipID; got != want {
		t.Fatalf("prefix result = %q, want %q", got, want)
	}
	hub.mu.Lock()
	if hub.lastPath != "/hub/v1/streams/str-dp-001/clips" {
		t.Fatalf("prefix path = %q, want /hub/v1/streams/str-dp-001/clips", hub.lastPath)
	}
	hub.mu.Unlock()
}

func TestMUDcastClipBaseURLSchemeRules(t *testing.T) {
	accept := map[string]string{
		"https://hub.example":      "https://hub.example",
		"https://hub.example/":     "https://hub.example",
		"https://hub.example/hub/": "https://hub.example/hub",
		"HTTPS://hub.example":      "https://hub.example",
		"http://127.0.0.1:8080":    "http://127.0.0.1:8080",
		"http://[::1]:8080":        "http://[::1]:8080",
		"http://localhost:8080":    "http://localhost:8080",
		"http://LOCALHOST:8080":    "http://LOCALHOST:8080",
	}
	for raw, want := range accept {
		got, err := mudcastClipBaseURL(raw)
		if err != nil {
			t.Fatalf("mudcastClipBaseURL(%q): %v, want accept", raw, err)
		}
		if got != want {
			t.Fatalf("mudcastClipBaseURL(%q) = %q, want %q", raw, got, want)
		}
	}

	reject := []string{
		"",
		"hub.example",
		"http://hub.example",
		"http://10.0.0.1",
		"http://192.168.1.1",
		"http://sub.localhost",
		"http://127.0.0.1.evil.example",
		"http://0177.0.0.1",
		"ws://127.0.0.1:8080",
		"wss://hub.example",
		"ftp://127.0.0.1",
		"https://user:passw0rd-secret@hub.example",
		"https://hub.example?token=secret",
		"https://hub.example#fragment",
		"https://hub.example/a/../b",
		"https://hub.example/a b",
		"https://hub.example/a\tb",
	}
	for _, raw := range reject {
		got, err := mudcastClipBaseURL(raw)
		if err == nil {
			t.Fatalf("mudcastClipBaseURL(%q) = %q, want rejection", raw, got)
		}
		if got != "" {
			t.Fatalf("mudcastClipBaseURL(%q) returned base %q alongside error", raw, got)
		}
		for _, secret := range []string{"passw0rd-secret", "token=secret", "user:"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("mudcastClipBaseURL(%q) error leaks %q: %v", raw, secret, err)
			}
		}
	}
}

func TestSaveMUDcastClipRefusesNonLoopbackHTTPWithoutRequest(t *testing.T) {
	// Rejection happens before any dial, so the dead port here is never hit.
	_, err := saveMUDcastClip(context.Background(), "http://127.0.0.1.evil.example:9", "str-dp-001", "T", 60)
	if !errors.Is(err, errMUDcastClipInvalidHubURL) {
		t.Fatalf("err = %v, want invalid-hub-URL sentinel", err)
	}
	_, err = saveMUDcastClip(context.Background(), "http://203.0.113.10:9", "str-dp-001", "T", 60)
	if !errors.Is(err, errMUDcastClipInvalidHubURL) {
		t.Fatalf("err = %v, want invalid-hub-URL sentinel", err)
	}
}

func TestSaveMUDcastClipNeverFollowsRedirects(t *testing.T) {
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		var elsewhereHits atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			elsewhereHits.Add(1)
			writeFakeClipCreated(w, testMUDcastClipID)
		}))
		defer target.Close()
		hub := newFakeMUDcastClipHub(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/elsewhere", status)
		})
		got, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-dp-001", "T", 60)
		if err == nil {
			t.Fatalf("status %d: succeeded with %q, want redirect refused", status, got)
		}
		if got != "" {
			t.Fatalf("status %d: result %q on error, want empty", status, got)
		}
		if n := elsewhereHits.Load(); n != 0 {
			t.Fatalf("status %d: redirect target hit %d times, want 0", status, n)
		}
		if n := hub.requestCount(); n != 1 {
			t.Fatalf("status %d: clip endpoint hits = %d, want exactly 1", status, n)
		}
	}
}

func TestSaveMUDcastClipErrorStatusesDoNotLeakBodyOrInputs(t *testing.T) {
	// The synthetic hub echoes secrets/paths/IDs in its error body, as a
	// hostile or buggy hub might. The helper must surface only the status.
	for _, status := range []int{
		http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
		http.StatusRequestEntityTooLarge, http.StatusTooManyRequests,
		http.StatusInternalServerError,
	} {
		hub := newFakeMUDcastClipHub(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"code":"x","message":"stream str-secret-001 path /srv/hub/private token=tok-secret"}`)
		})
		got, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-secret-001", "T", 60)
		if err == nil {
			t.Fatalf("status %d: succeeded with %q, want failure", status, got)
		}
		if got != "" {
			t.Fatalf("status %d: result %q on error, want empty", status, got)
		}
		msg := err.Error()
		if !strings.Contains(msg, "status") {
			t.Fatalf("status %d: error %q does not carry the status code", status, msg)
		}
		for _, leak := range []string{"str-secret-001", "/srv/hub", "tok-secret", "127.0.0.1", "stream ", "private"} {
			if strings.Contains(msg, leak) {
				t.Fatalf("status %d: error %q leaks %q", status, msg, leak)
			}
		}
		if n := hub.requestCount(); n != 1 {
			t.Fatalf("status %d: requests = %d, want exactly 1 (no retry)", status, n)
		}
	}
}

func TestSaveMUDcastClipRejectsInvalidCreatedResponses(t *testing.T) {
	cases := []struct {
		name    string
		respond func(w http.ResponseWriter, r *http.Request)
	}{
		{"malformed json", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, "{not json")
		}},
		{"empty body", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
		}},
		{"ok status not created", func(w http.ResponseWriter, r *http.Request) {
			// A 200 carrying a valid clip shape is still not a save ack.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"clip_id": testMUDcastClipID})
		}},
		{"record id mismatch", func(w http.ResponseWriter, r *http.Request) {
			writeFakeClipCreatedExtra(w, testMUDcastClipID, map[string]any{
				"record": map[string]any{"clip_id": "fedcba987654", "duration_ms": 1, "frame_count": 1},
			})
		}},
		{"negative duration", func(w http.ResponseWriter, r *http.Request) {
			writeFakeClipCreatedExtra(w, testMUDcastClipID, map[string]any{
				"record": map[string]any{"clip_id": testMUDcastClipID, "duration_ms": -5, "frame_count": 1},
			})
		}},
		{"oversized body", func(w http.ResponseWriter, r *http.Request) {
			writeFakeClipCreatedExtra(w, testMUDcastClipID, map[string]any{
				"pad": strings.Repeat("p", mudcastClipMaxResponseBytes+4096),
			})
		}},
	}
	for _, tc := range cases {
		hub := newFakeMUDcastClipHub(t, tc.respond)
		got, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-dp-001", "T", 60)
		if err == nil {
			t.Fatalf("%s: succeeded with %q, want invalid-response failure", tc.name, got)
		}
		if got != "" {
			t.Fatalf("%s: result %q on error, want empty", tc.name, got)
		}
	}
}

func TestSaveMUDcastClipRejectsUntrustedClipIDs(t *testing.T) {
	bad := []string{
		"",
		"https://evil.example/phish",
		"//evil.example/phish",
		"../secret",
		"a/b",
		"a b",
		"a.b",
		"a?b=c",
		"a#b",
		"a%2fb",
		strings.Repeat("a", 65),
	}
	for _, id := range bad {
		hub := newFakeMUDcastClipHub(t, func(w http.ResponseWriter, r *http.Request) {
			writeFakeClipCreated(w, id)
		})
		got, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-dp-001", "T", 60)
		if err == nil {
			t.Fatalf("clip_id %q: succeeded with %q, want rejection", id, got)
		}
		if got != "" {
			t.Fatalf("clip_id %q: result %q on error, want empty (never echo untrusted ID in a URL)", id, got)
		}
	}
}

func TestSaveMUDcastClipAcceptsHubValidClipIDShapes(t *testing.T) {
	// Hub-issued IDs are 12 lowercase hex; the hub's own validity rule also
	// admits this wider bounded charset. Both construct, never copy, URLs.
	for _, id := range []string{testMUDcastClipID, "AbC-123_xYz", strings.Repeat("a", 64)} {
		hub := newFakeMUDcastClipHub(t, func(w http.ResponseWriter, r *http.Request) {
			writeFakeClipCreated(w, id)
		})
		got, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-dp-001", "T", 60)
		if err != nil {
			t.Fatalf("clip_id %q: %v, want accepted", id, err)
		}
		if want := hub.server.URL + "/clip/" + id; got != want {
			t.Fatalf("clip_id %q: result = %q, want %q", id, got, want)
		}
	}
}

func TestSaveMUDcastClipTrimmedOrLongerThanAskedStillSucceeds(t *testing.T) {
	// The hub chooses the window (60s trailing, or full history with VOD
	// consent) and has already saved + possibly announced the clip by the
	// time a 201 arrives. Retro-failing on trimmed/duration would tell the
	// player "failed" while a public clip exists. Success stands.
	hub := newFakeMUDcastClipHub(t, func(w http.ResponseWriter, r *http.Request) {
		writeFakeClipCreatedExtra(w, testMUDcastClipID, map[string]any{
			"trimmed": true,
			"record": map[string]any{
				"clip_id": testMUDcastClipID, "duration_ms": 3_600_000, "frame_count": 900,
			},
		})
	})
	got, err := saveMUDcastClip(context.Background(), hub.server.URL, "str-dp-001", "T", 10)
	if err != nil {
		t.Fatalf("trimmed/long clip: %v, want success (clip already saved hub-side)", err)
	}
	if want := hub.server.URL + "/clip/" + testMUDcastClipID; got != want {
		t.Fatalf("result = %q, want %q", got, want)
	}
}

func TestSaveMUDcastClipContextCancelIsBoundedAndGeneric(t *testing.T) {
	hub := newFakeMUDcastClipHub(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(10 * time.Second):
			writeFakeClipCreated(w, testMUDcastClipID)
		case <-r.Context().Done():
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	got, err := saveMUDcastClip(ctx, hub.server.URL, "str-secret-001", "T", 60)
	if err == nil {
		t.Fatalf("cancelled call succeeded with %q, want failure", got)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("cancelled call took %v, want prompt return well under the hub delay", elapsed)
	}
	for _, leak := range []string{"str-secret-001", "127.0.0.1"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error %q leaks %q", err.Error(), leak)
		}
	}
}

func TestSaveMUDcastClipNilContextStillWorks(t *testing.T) {
	hub := newFakeMUDcastClipHub(t, nil)
	got, err := saveMUDcastClip(nil, hub.server.URL, "str-dp-001", "T", 60) //nolint:staticcheck // SA1012: nil context is the case under test
	if err != nil {
		t.Fatalf("nil ctx: %v", err)
	}
	if want := hub.server.URL + "/clip/" + testMUDcastClipID; got != want {
		t.Fatalf("nil ctx result = %q, want %q", got, want)
	}
}
