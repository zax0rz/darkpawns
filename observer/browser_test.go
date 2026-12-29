//go:build desktop || observerui

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/observer/internal/demo"
	"github.com/zax0rz/darkpawns/observer/internal/replay"
)

// This bridge exists only in the test binary. The browser gets a disposable
// library and a deliberately limited subset of Desk. It cannot connect,
// read credentials, touch the clipboard or open a native file dialog.
func TestBrowser(t *testing.T) {
	mode := os.Getenv("OBSERVER_UI")
	if mode == "" {
		t.Skip("build frontend test bundle and set OBSERVER_UI=1")
	}
	desk, err := openDesk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer desk.close()
	if mode != "preview" {
		setHarness(t, harnessLink{Origin: "Sample play", World: "sample", Command: []string{"sh", "-c", `grep -q Perrin && cat testdata/decisions.json || echo '{"id":"","decisions":[]}'`}})
	}
	mux := http.NewServeMux()
	ts := httptest.NewUnstartedServer(mux)
	origin := "http://" + ts.Listener.Addr().String()
	mux.HandleFunc("POST /rpc", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != origin || "http://"+r.Host != origin || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		var msg rpc
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&msg) != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		result, err := msg.invoke(r.Context(), desk)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(result); err != nil && r.Context().Err() == nil {
			t.Error(err)
		}
	})
	mux.Handle("GET /", http.FileServer(http.Dir("frontend/dist-test")))
	ts.Start()
	defer ts.Close()
	if mode == "preview" {
		ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt)
		defer stop()
		fmt.Println(origin)
		<-ctx.Done()
		return
	}
	cmd := exec.CommandContext(t.Context(), "node", "tests/browser.mjs", ts.URL)
	cmd.Dir = "frontend"
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		t.Fatal(err)
	}
}

type rpc struct {
	Method string
	Args   []json.RawMessage
}

func (m rpc) decode(to ...any) error {
	if len(m.Args) != len(to) {
		return errors.New("missing argument")
	}
	for i, dst := range to {
		if err := json.Unmarshal(m.Args[i], dst); err != nil {
			return err
		}
	}
	return nil
}

func (m rpc) invoke(ctx context.Context, d *Desk) (any, error) {
	var key, note string
	var on bool
	var id int64
	switch strings.TrimPrefix(m.Method, "main.Desk.") {
	case "Check":
		// Exercise the error states without a real network or keyring.
		if err := m.decode(&key); err != nil {
			return nil, err
		}
		if key == "https://offline.example.org" {
			return nil, replay.ErrOffline
		}
		return nil, replay.ErrVersion
	case "Connect":
		return nil, replay.ErrPermission
	case "Library":
		return d.Library(ctx)
	case "Asking":
		return d.Asking(), nil
	case "Outings":
		return d.Outings(), nil
	case "Start":
		if err := m.decode(&key, &note); err != nil {
			return nil, err
		}
		return d.Start(ctx, key, note)
	case "Models":
		if err := m.decode(&key); err != nil {
			return nil, err
		}
		return d.Models(ctx, key)
	case "UseModel":
		if err := m.decode(&key); err != nil {
			return nil, err
		}
		return nil, d.UseModel(key)
	case "Stop":
		if err := m.decode(&key); err != nil {
			return nil, err
		}
		return nil, d.Stop(ctx, key)
	case "Answer":
		var step int
		if err := m.decode(&key, &step, &note); err != nil {
			return nil, err
		}
		return nil, d.Answer(ctx, key, step, note)
	case "Look":
		return nil, nil
	case "Seed":
		// Saved runs, which no button makes without a game.
		return demo.Install(ctx, d.archive)
	case "Reconnect":
		return d.Reconnect(ctx)
	case "Demo":
		return d.Demo(ctx)
	case "Decisions":
		var name string
		if err := m.decode(&key, &name, &id); err != nil {
			return nil, err
		}
		return d.Decisions(ctx, key, name, id)
	case "Trace":
		if err := m.decode(&key); err != nil {
			return nil, err
		}
		return d.Trace(ctx, key)
	case "Read":
		var c replay.Cursor
		if err := m.decode(&c); err != nil {
			return nil, err
		}
		return d.Read(ctx, c)
	case "Find":
		var f replay.Filter
		if err := m.decode(&f); err != nil {
			return nil, err
		}
		return d.Find(ctx, f)
	case "Delete":
		if err := m.decode(&key); err != nil {
			return nil, err
		}
		return nil, d.Delete(ctx, key)
	case "Mark":
		if err := m.decode(&key, &id, &note, &on); err != nil {
			return nil, err
		}
		return nil, d.Mark(ctx, key, id, note, on)
	case "Favorite":
		if err := m.decode(&key, &on); err != nil {
			return nil, err
		}
		return nil, d.Favorite(ctx, key, on)
	case "Retention":
		var days int
		if err := m.decode(&days); err != nil {
			return nil, err
		}
		return nil, d.Retention(ctx, days)
	default:
		return nil, errors.New("not part of the synthetic fixture")
	}
}
