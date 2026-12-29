package observer

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

type (
	accessKey       struct{}
	response[T any] struct{ Body T }
	query           struct {
		ID    string `query:"id" required:"true" maxLength:"64"`
		After int64  `query:"after" minimum:"0"`
	}
)

// OpenAPI builds the optional feed's actual contract without starting a game
// or reading any grants. The HTTP server mounts these paths at /observer.
func OpenAPI() *huma.OpenAPI {
	_, spec := (&Hub{}).routes()
	return spec
}

func (h *Hub) routes() (*http.ServeMux, *huma.OpenAPI) {
	m := http.NewServeMux()
	cfg := huma.DefaultConfig("Dark Pawns Observer", "1")
	cfg.Servers = []*huma.Server{{URL: "/observer"}}
	cfg.Info.Description = "Observer v1 is off by default. Use the game HTTP origin with /observer as the base path. Send an observer bearer token for all operations except discovery. Each session is one character's perspective."
	cfg.DocsPath = ""
	cfg.SchemasPath = ""
	cfg.Transformers = nil
	api := humago.New(m, cfg)
	huma.Get(api, "/capabilities", func(context.Context, *struct{}) (*response[wire.Hello], error) {
		return &response[wire.Hello]{h.hello}, nil
	})
	huma.Get(api, "/roster", func(ctx context.Context, _ *struct{}) (*response[wire.Roster], error) {
		h.mu.RLock()
		g := h.grant(ctx)
		if !g.Rights.Roster {
			h.mu.RUnlock()
			return nil, huma.Error403Forbidden("Roster access required")
		}
		r := wire.Roster{Hello: h.hello, Sessions: []wire.Session{}}
		for _, t := range h.tracks {
			if g.allows(t.Name, t.player) {
				v := t.Session
				v.Rights = g.Rights
				r.Sessions = append(r.Sessions, v)
			}
		}
		h.mu.RUnlock()
		sort.Slice(r.Sessions, func(i, j int) bool { return r.Sessions[i].Updated > r.Sessions[j].Updated })
		return &response[wire.Roster]{r}, nil
	})
	for _, action := range []string{"history", "snapshot", "export"} {
		huma.Get(api, "/"+action, func(ctx context.Context, q *query) (*response[wire.Page], error) {
			p, ok := h.page(ctx, q.ID, q.After, action)
			if !ok {
				return nil, huma.Error403Forbidden("Session unavailable or permission denied")
			}
			return &response[wire.Page]{p}, nil
		})
	}
	api.OpenAPI().Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"observerGrant": {Type: "http", Scheme: "bearer"},
	}
	security := []map[string][]string{{"observerGrant": {}}}
	summaries := map[string]string{
		"/capabilities": "Check the Observer protocol and server run",
		"/roster":       "List the sessions this token may watch",
		"/snapshot":     "Read the latest visible character sheet",
		"/history":      "Read up to 64 events after a saved cursor",
		"/export":       "Read events permitted for offline recording",
	}
	for path, item := range api.OpenAPI().Paths {
		if item.Get != nil {
			item.Get.Summary = summaries[path]
		}
		if path != "/capabilities" && item.Get != nil {
			item.Get.Security = security
		}
	}
	api.OpenAPI().AddOperation(&huma.Operation{
		Method: http.MethodGet, Path: "/live", OperationID: "observer-live", Summary: "Read one authorized perspective as server-sent events",
		Security: security,
		Parameters: []*huma.Param{
			{Name: "id", In: "query", Required: true, Schema: &huma.Schema{Type: "string"}},
			{Name: "record", In: "query", Description: "Set to 1 to require continued history and export permission", Schema: &huma.Schema{Type: "string"}},
			{Name: "Last-Event-ID", In: "header", Description: "Resume only with history permission", Schema: &huma.Schema{Type: "integer"}},
		},
		Responses: map[string]*huma.Response{
			"200": {Description: "Observer v1 events, one JSON object per data field", Content: map[string]*huma.MediaType{"text/event-stream": {Schema: &huma.Schema{Type: "string"}}}},
			"403": {Description: "Session unavailable or permission denied"},
		},
	})
	m.HandleFunc("GET /live", h.stream)
	return m, api.OpenAPI()
}

func (h *Hub) Handler() http.Handler {
	m, _ := h.routes()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if r.TLS == nil && !net.ParseIP(host).IsLoopback() {
			http.Error(w, "TLS required", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "Read only", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path != "/capabilities" && r.URL.Path != "/openapi.json" {
			secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			key := Digest(secret)
			g := h.access.Load().tokens[key]
			if !ok || len(secret) != 64 || !time.Now().Before(g.Expires) {
				http.Error(w, "Observer grant required", http.StatusUnauthorized)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), accessKey{}, key))
		}
		m.ServeHTTP(w, r)
	})
}

func (h *Hub) grant(ctx context.Context) Grant {
	key, _ := ctx.Value(accessKey{}).(string)
	return h.access.Load().tokens[key]
}

// A slow client can take longer than the lifetime of its permission to
// receive one page. Never keep a page's grant across blocking writes.
func (h *Hub) canStream(ctx context.Context, id string, history, record bool) bool {
	if ctx.Err() != nil {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	g := h.grant(ctx)
	if !g.Rights.Live || history && !g.Rights.History || record && !g.Rights.Export {
		return false
	}
	t := h.tracks[id]
	return t != nil && g.allows(t.Name, t.player)
}

func (h *Hub) page(ctx context.Context, id string, after int64, action string) (wire.Page, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	g := h.grant(ctx)
	t := h.tracks[id]
	if t == nil || !g.allows(t.Name, t.player) {
		return wire.Page{}, false
	}
	r := g.Rights
	p := wire.Page{Session: t.Session, Events: []wire.Event{}}
	p.Session.Rights = r
	switch action {
	case "join":
		if !r.Live || !r.History && t.Ended {
			return wire.Page{}, false
		}
		// Capture the tail and the live-only state at one instant. A
		// prompt or loss can land after GET /snapshot but before this GET.
		// History viewers receive the actual rows from their cursor.
		if r.History || t.snapshot.ID <= after {
			return p, true
		}
		fallthrough
	case "snapshot":
		if !r.Live || t.Ended {
			return wire.Page{}, false
		}
		if t.snapshot.State != nil {
			e := t.snapshot
			e.Text = ""
			e.Kind = "snapshot"
			p.Events = append(p.Events, e)
		} else if t.snapshot.Kind == "link-dead" || t.snapshot.Kind == "gap" {
			// A live-only viewer may have missed the state invalidation.
			// Preserve its actual cursor even if unrelated output followed.
			p.Events = append(p.Events, t.snapshot)
		}
		return p, true
	case "live":
		if !r.Live {
			return wire.Page{}, false
		}
	case "export":
		if !r.Export || !r.History || !r.Live && !t.Ended {
			return wire.Page{}, false
		}
	case "history":
		// Without live access, polling even a single page of an active
		// session would bypass the live restriction.
		if !r.History || !r.Live && !t.Ended {
			return wire.Page{}, false
		}
	default:
		return wire.Page{}, false
	}
	if after < t.Last {
		start := max(int64(0), after-t.First+1)
		for i := start; i < min(start+pageSize, int64(len(t.rows))); i++ {
			p.Events = append(p.Events, t.rows[i].event)
		}
	}
	return p, true
}

// Streams finish inside the game's HTTP write deadline. A history grant
// permits resumption. Live-only connections always start at the current tail.
func (h *Hub) stream(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	ctx := r.Context()
	p, ok := h.page(ctx, id, after, "join")
	if !ok {
		http.Error(w, "Live access denied", http.StatusForbidden)
		return
	}
	record := r.URL.Query().Get("record") == "1"
	if record && (!p.Session.Rights.Export || !p.Session.Rights.History) {
		http.Error(w, "Recording denied", http.StatusForbidden)
		return
	}
	resume := p.Session.Rights.History
	if !resume || after < 0 {
		after = p.Session.Last
	}
	w.Header().Set("Content-Type", "text/event-stream")
	controller := http.NewResponseController(w)
	if _, err := fmt.Fprintf(w, ": connected %d\n\n", after); err != nil || controller.Flush() != nil {
		return
	}
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	until := time.NewTimer(18 * time.Second)
	defer until.Stop()
	for first := true; ; first = false {
		if !first {
			p, ok = h.page(ctx, id, after, "live")
			if !ok || resume && !p.Session.Rights.History || record && !p.Session.Rights.Export {
				return
			}
		}
		for i := range p.Events {
			e := &p.Events[i]
			if !h.canStream(ctx, id, resume, record) {
				return
			}
			data, err := json.Marshal(e)
			if err != nil {
				return
			}
			if _, err = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.ID, data); err != nil {
				return
			}
			// A join snapshot may precede the tail. Never replay intervening
			// terminal rows to a viewer who only holds live permission.
			after = max(after, e.ID)
		}
		if len(p.Events) > 0 && controller.Flush() != nil {
			return
		}
		if first || p.Session.Last > after {
			continue
		}
		if p.Session.Ended {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-until.C:
			return
		case <-tick.C:
		}
	}
}
