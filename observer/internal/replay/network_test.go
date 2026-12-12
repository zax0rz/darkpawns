package replay

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

func TestAddress(t *testing.T) {
	for _, input := range []string{"http://example.net", "http://localhost", "http://user:pass@127.0.0.1", "https://example.test/observer", "https://example.test/?token=pass", "https://example.test/#secret", "http://[::2]:81", "file:///tmp/world", "telnet://127.0.0.1:4000"} {
		if a, err := Address(input); err == nil {
			t.Fatalf("unsafe origin %s", a)
		}
	}
	for _, input := range []string{"http://127.0.0.1:4000/", "http://[::1]:4000", "https://example.test"} {
		if _, err := Address(input); err != nil {
			t.Fatal(input, err)
		}
	}
}

func TestNoRedirectOrAuthAtDiscovery(t *testing.T) {
	followed := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			followed = true
			return
		}
		if r.URL.Path == "/observer/capabilities" && r.Header.Get("Authorization") != "" {
			t.Error("discovery saw token")
		}
		http.Redirect(w, r, "/other", http.StatusFound)
	}))
	defer server.Close()
	r, err := NewRemote(server.URL, "dummy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Check(t.Context()); !errors.Is(err, ErrVersion) {
		t.Fatal(err)
	}
	if err = r.SignIn(t.Context()); !errors.Is(err, ErrVersion) || followed {
		t.Fatal("redirect", err)
	}
}

func TestStreamCommitsCompleteEventsOnly(t *testing.T) {
	var ids []int64
	batches := 0
	save := func(rows []wire.Event) error {
		batches++
		for _, e := range rows {
			ids = append(ids, e.ID)
		}
		return nil
	}
	payload := ": connected 0\n\nid: 1\ndata: {\"ID\":1}\n\nid: 2\r\ndata: {\"ID\":2}\r\n\r\nid: 3\ndata: {\"ID\":3}\n"
	err := stream(t.Context(), strings.NewReader(payload), save)
	if !errors.Is(err, ErrOffline) || batches != 1 || len(ids) != 2 || ids[1] != 2 {
		t.Fatal(err, ids, batches)
	}
	for _, invalid := range []string{"id: 3\ndata: {\"ID\":4}\n\n", "data: {}\n\n", "id: 0\n\n", "data: " + strings.Repeat("x", 129<<10)} {
		if err = stream(t.Context(), strings.NewReader(invalid), save); !errors.Is(err, ErrVersion) {
			t.Fatal("accepted malformed event", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = stream(ctx, strings.NewReader(payload), save); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
