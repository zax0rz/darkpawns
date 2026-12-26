package replay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

var (
	ErrPermission = errors.New("access denied or expired. Check the grant, then sign in again")
	ErrVersion    = errors.New("observer v1 unavailable. Use the HTTP game address with observation enabled, not the telnet port")
	ErrOffline    = errors.New("server unreachable. Check the address, network and TLS certificate")
	validID       = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)
)

func Address(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || u.Path != "" && u.Path != "/" {
		return "", errors.New("enter only the server origin, such as https://game.example.org")
	}
	loopback := u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !loopback {
		return "", errors.New("use HTTPS, or HTTP on 127.0.0.1 or [::1] for a local game")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

type Remote struct {
	origin, token string
	client        *http.Client
}

func NewRemote(address, token string) (*Remote, error) {
	addr, err := Address(address)
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 6 * time.Second
	tr.Proxy = nil
	// Up to 64 live perspectives. Leave headroom for token checks and
	// paginated history while all SSE requests are open.
	tr.MaxConnsPerHost = 68
	tr.MaxIdleConnsPerHost = 6
	return &Remote{origin: addr, token: strings.TrimSpace(token), client: &http.Client{Transport: tr, Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (r *Remote) request(ctx context.Context, path string, last int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.origin+"/observer/"+path, nil)
	if err != nil {
		return nil, ErrVersion
	}
	if path != "capabilities" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	if last > 0 {
		req.Header.Set("Last-Event-ID", strconv.FormatInt(last, 10))
	}
	res, err := r.client.Do(req)
	if err != nil {
		return nil, ErrOffline
	}
	if res.StatusCode == 200 {
		return res, nil
	}
	res.Body.Close()
	switch res.StatusCode {
	case 401, 403:
		return nil, ErrPermission
	case 429, 500, 502, 503, 504:
		return nil, ErrOffline
	}
	return nil, ErrVersion
}

func (r *Remote) read(ctx context.Context, path string, target any) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	res, err := r.request(ctx, path, 0)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if !strings.Contains(res.Header.Get("Content-Type"), "json") || json.NewDecoder(io.LimitReader(res.Body, 6<<20)).Decode(target) != nil {
		return ErrVersion
	}
	return nil
}

func (r *Remote) Check(ctx context.Context) (wire.Hello, error) {
	var h wire.Hello
	if err := r.read(ctx, "capabilities", &h); err != nil {
		return h, err
	}
	if h.Version != wire.Version || !validID.MatchString(h.Run) {
		return h, ErrVersion
	}
	return h, nil
}

func (r *Remote) roster(ctx context.Context) (wire.Roster, error) {
	var list wire.Roster
	if err := r.read(ctx, "roster", &list); err != nil {
		return list, err
	}
	if list.Hello.Version != wire.Version || !validID.MatchString(list.Hello.Run) || len(list.Sessions) > 64 {
		return list, ErrVersion
	}
	for _, v := range list.Sessions {
		if !validID.MatchString(v.ID) || !validID.MatchString(v.Name) || v.Last < 1 {
			return list, ErrVersion
		}
	}
	return list, nil
}

type Link struct {
	mu              sync.Mutex
	ctx             context.Context
	cancel          context.CancelFunc
	remote          *Remote
	memory, archive *Store
	record          bool
	jobs            map[string]*job
	state           string
	run             string
	wg              sync.WaitGroup
}
type job struct {
	session wire.Session
	track   Track
	persist bool
	cancel  context.CancelFunc
	status  string
	done    chan struct{}
}
type Listing struct {
	Track     Track
	Status    string
	Recording bool
}
type Status struct {
	State, Origin, Run string
	Recording          bool
	Sessions           []Listing
}

func NewLink(parent context.Context, r *Remote, archive *Store, record bool) (*Link, error) {
	tmp, err := openContext(parent, ":memory:")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &Link{ctx: ctx, cancel: cancel, remote: r, record: record, memory: tmp, archive: archive, jobs: map[string]*job{}, state: "Connecting"}
	l.wg.Go(l.runRoster)
	return l, nil
}

func (l *Link) WithRecording(ctx context.Context, on bool) (*Link, error) {
	// Joining starts a new permission check. No temporary events are copied
	// into the archive when switching modes.
	l.Close()
	return NewLink(ctx, l.remote, l.archive, on)
}

func (l *Link) SetFavorite(key string, on bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, j := range l.jobs {
		if j.track.Key == key {
			j.track.Favorite = on
		}
	}
}

func (l *Link) Close() {
	l.cancel()
	l.wg.Wait()
	l.remote.client.CloseIdleConnections()
	_ = l.memory.Close() // In-memory only, all writers joined above.
}

func (l *Link) Status() Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := Status{State: l.state, Origin: l.remote.origin, Run: l.run, Recording: l.record, Sessions: []Listing{}}
	for _, j := range l.jobs {
		t := j.track
		if !j.persist {
			t.Key = "live:" + t.Key
		}
		status := j.status
		if j.session.Linkless && !j.session.Ended {
			status = "Link lost"
		}
		if l.state != "Connected" {
			status = "Interrupted · retrying"
		}
		out.Sessions = append(out.Sessions, Listing{Track: t, Recording: j.persist, Status: status})
	}
	return out
}

func (l *Link) Temporary(key string) (*Store, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, j := range l.jobs {
		if !j.persist && j.track.Key == key && j.status != "Permission changed" {
			return l.memory, nil
		}
	}
	return nil, ErrPermission
}

func wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (l *Link) runRoster() {
	delay := time.Second
	for l.ctx.Err() == nil {
		h, err := l.remote.Check(l.ctx)
		var roster wire.Roster
		if err == nil {
			roster, err = l.remote.roster(l.ctx)
			if err == nil && h.Run != roster.Hello.Run {
				err = ErrOffline
			}
		}
		if err != nil {
			if errors.Is(err, ErrPermission) || errors.Is(err, ErrVersion) {
				l.apply(wire.Roster{}, err.Error())
				return
			}
			// A temporary outage keeps the cursor. Stop offering a disconnected
			// temporary library after the backoff reaches thirty seconds.
			if delay >= 30*time.Second {
				l.apply(wire.Roster{}, err.Error())
			} else {
				l.mu.Lock()
				l.state = err.Error()
				l.mu.Unlock()
			}
			if !wait(l.ctx, delay) {
				return
			}
			delay = min(delay*2, 30*time.Second)
			continue
		}
		l.apply(roster, "Connected")
		delay = time.Second
		if !wait(l.ctx, 2*time.Second) {
			return
		}
	}
}

func (l *Link) apply(list wire.Roster, status string) {
	l.mu.Lock()
	l.state = status
	l.run = list.Hello.Run
	active := map[string]wire.Session{}
	for _, s := range list.Sessions {
		active[s.ID] = s
	}
	var stopped []*job
	for id, j := range l.jobs {
		s, ok := active[id]
		if !ok || s.Rights != j.session.Rights || j.track.Run != l.run || s.Name != j.track.Name || s.Ended != j.session.Ended || s.Linkless != j.session.Linkless || j.status == "Permission changed" {
			j.cancel()
			delete(l.jobs, id)
			stopped = append(stopped, j)
		}
	}
	l.mu.Unlock()
	for _, j := range stopped {
		<-j.done
		if !j.persist {
			// Preserve rewind and notes across an ordinary lifecycle
			// transition, but purge them on a grant or identity change.
			s, ok := active[j.session.ID]
			if !ok || s.Rights != j.session.Rights || s.Name != j.track.Name || j.track.Run != list.Hello.Run || j.status == "Permission changed" || s.Ended && !s.Rights.History {
				_ = l.memory.Remove(l.ctx, j.track.Key)
			}
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// Bound simultaneous network followers. Active sessions get first choice.
	for _, ended := range []bool{false, true} {
		for _, s := range list.Sessions {
			if s.Ended != ended || l.jobs[s.ID] != nil {
				continue
			}
			ctx, cancel := context.WithCancel(l.ctx)
			t := Track{Origin: l.remote.origin, Run: l.run, ID: s.ID, Name: s.Name, Build: list.Hello.Build, Format: "Observer v1", Ended: s.Ended}
			t.Key = t.Identity()
			j := &job{session: s, track: t, cancel: cancel, persist: l.record && s.Rights.History && s.Rights.Export && (s.Ended || s.Rights.Live), status: "Joining", done: make(chan struct{})}
			l.jobs[s.ID] = j
			l.wg.Go(func() { defer close(j.done); l.follow(ctx, j) })
		}
	}
}

func (l *Link) follow(ctx context.Context, j *job) {
	store := l.memory
	if j.persist {
		store = l.archive
	}
	l.mu.Lock()
	t := j.track
	l.mu.Unlock()
	if old, err := store.Get(ctx, t.Key); err == nil {
		t = old
		t.Ended = j.session.Ended
	}
	set := func(status string) {
		l.mu.Lock()
		if j.track.Last != 0 {
			t.Favorite = j.track.Favorite
		}
		j.status = status
		j.track = t
		l.mu.Unlock()
	}
	if !j.session.Ended && !j.session.Rights.Live && j.session.Rights.History {
		set("History after logout")
		return
	}
	if j.session.Ended && !j.session.Rights.History || !j.session.Rights.Live && !j.session.Rights.History {
		set("History denied")
		return
	}
	appendRows := func(events []wire.Event) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		next, err := store.Append(ctx, t, events)
		if err != nil {
			return err
		}
		t = next
		set("Following")
		return nil
	}
	delay := time.Second
	for ctx.Err() == nil {
		err := l.sync(ctx, j, &t, appendRows)
		if ctx.Err() != nil {
			return
		}
		switch {
		case errors.Is(err, ErrPermission):
			if !j.persist {
				_ = store.Remove(ctx, t.Key)
				t.Last, t.First, t.HP, t.MaxHP = 0, 0, 0, 0
			}
			set("Permission changed")
			return
		case errors.Is(err, ErrVersion):
			set("Incompatible feed")
			return
		case err != nil:
			if errors.Is(err, ErrOffline) {
				if t.Last > 0 && delay == time.Second {
					if err := store.interrupt(ctx, t.Key, t.Last); err != nil && ctx.Err() == nil {
						set("Library unavailable")
						return
					}
				}
				set("Interrupted · retrying")
			} else {
				set("Library unavailable")
			}
			if !wait(ctx, delay) {
				return
			}
			delay = min(delay*2, 20*time.Second)
		case j.session.Ended:
			set("Ended")
			return
		default:
			delay = time.Second
			if !wait(ctx, 150*time.Millisecond) {
				return
			}
		}
	}
}

func (l *Link) sync(ctx context.Context, j *job, t *Track, save func([]wire.Event) error) error {
	id := url.QueryEscape(j.session.ID)
	if j.session.Rights.History {
		path := "history"
		if j.persist {
			path = "export"
		}
		for {
			var page wire.Page
			before := t.Last
			err := l.remote.read(ctx, fmt.Sprintf("%s?id=%s&after=%d", path, id, t.Last), &page)
			if err != nil {
				return err
			}
			if page.Session.ID != j.session.ID || page.Session.Name != j.session.Name || len(page.Events) > 64 {
				return ErrVersion
			}
			if j.persist && !page.Session.Rights.Export {
				return ErrPermission
			}
			if err = save(page.Events); err != nil {
				return err
			}
			if t.Last >= page.Session.Last {
				break
			}
			if t.Last == before {
				return ErrVersion
			}
		}
	} else {
		var page wire.Page
		if err := l.remote.read(ctx, "snapshot?id="+id, &page); err != nil {
			return err
		}
		if page.Session.ID != j.session.ID || page.Session.Name != j.session.Name || len(page.Events) > 1 {
			return ErrVersion
		}
		if err := save(page.Events); err != nil {
			return err
		}
	}
	if j.session.Ended || !j.session.Rights.Live {
		return nil
	}
	path := "live?id=" + id
	if j.persist {
		path += "&record=1"
	}
	res, err := l.remote.request(ctx, path, t.Last)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		return ErrVersion
	}
	return stream(ctx, res.Body, save)
}

// The reader never outlives this request. Commit only complete SSE frames.
// Read-ahead is drained as one bounded transaction without waiting for a
// subsequent frame. A committed ID is the only resume cursor.
func stream(ctx context.Context, body io.Reader, save func([]wire.Event) error) error {
	r := bufio.NewReaderSize(body, 128<<10)
	batch := make([]wire.Event, 0, 64)
	var current wire.Event
	var id int64
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := save(batch); err != nil {
			return err
		}
		batch = batch[:0]
		return nil
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line, err := r.ReadSlice('\n')
		if err != nil {
			if e := flush(); e != nil {
				return e
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				return ErrVersion
			}
			if !errors.Is(err, io.EOF) || len(line) > 0 || id != 0 || current.ID != 0 {
				return ErrOffline
			}
			return nil
		}
		line = bytes.TrimRight(line, "\r\n")
		switch {
		case len(line) == 0:
			if id != 0 || current.ID != 0 {
				if id <= 0 || current.ID != id {
					return ErrVersion
				}
				batch = append(batch, current)
				current = wire.Event{}
				id = 0
			}
		case line[0] == ':':
		case bytes.HasPrefix(line, []byte("id: ")):
			if id != 0 {
				return ErrVersion
			}
			id, err = strconv.ParseInt(string(line[4:]), 10, 64)
			if err != nil || id <= 0 {
				return ErrVersion
			}
		case bytes.HasPrefix(line, []byte("data: ")):
			if current.ID != 0 || json.Unmarshal(line[6:], &current) != nil || current.ID <= 0 {
				return ErrVersion
			}
		default:
			return ErrVersion
		}
		if r.Buffered() == 0 || len(batch) >= 64 {
			if err = flush(); err != nil {
				return err
			}
		}
	}
}

func (r *Remote) SignIn(ctx context.Context) error {
	_, err := r.roster(ctx)
	return err
}
