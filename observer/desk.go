//go:build desktop || observerui

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/zalando/go-keyring"
	"github.com/zax0rz/darkpawns/observer/internal/demo"
	"github.com/zax0rz/darkpawns/observer/internal/replay"
	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

const service = "org.darkpawns.observer"

var build = "development"

type (
	Profile struct {
		Origin   string
		Remember bool
	}
	preferences struct {
		Profiles []Profile
		Days     int
		Model    string `json:",omitempty"` // empty means the harness decides
	}
	Library struct {
		Profiles []Profile
		Days     int
		Status   replay.Status
		Archives []replay.Track
		Build    string
		Smoke    bool
	}
)

type Desk struct {
	mu       sync.Mutex
	root     string
	archive  *replay.Store
	link     *replay.Link
	prefs    preferences
	smoke    bool
	asking   []Question
	settled  Question // answered here, though a slow reading may still list it
	outings  []Outing
	starting sync.Mutex
}

func openDesk(root string) (*Desk, error) {
	db, err := replay.Open(filepath.Join(root, "library.sqlite"))
	if err != nil {
		return nil, err
	}
	d := &Desk{root: root, archive: db, prefs: preferences{Days: 30, Profiles: []Profile{}}}
	data, err := os.ReadFile(filepath.Join(root, "preferences.json"))
	if err == nil {
		err = json.Unmarshal(data, &d.prefs)
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, errors.Join(errors.New("cannot read preferences"), db.Close())
	}
	if err = db.Prune(context.Background(), d.prefs.Days); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return d, nil
}

func (d *Desk) save(p preferences) error {
	buf, err := json.Marshal(p)
	if err != nil {
		return err
	}
	path := filepath.Join(d.root, "preferences.json")
	if err = os.WriteFile(path+".new", buf, 0o600); err != nil {
		return err
	}
	if err = os.Rename(path+".new", path); err != nil {
		return err
	}
	d.prefs = p
	return nil
}

func (d *Desk) close() {
	d.Logout()
	if err := d.archive.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "Could not close the recording library")
	}
}

func (d *Desk) Library(ctx context.Context) (Library, error) {
	d.mu.Lock()
	lib := Library{Days: d.prefs.Days, Profiles: d.prefs.Profiles, Build: build, Smoke: d.smoke, Status: replay.Status{State: "Offline", Sessions: []replay.Listing{}}}
	if d.link != nil {
		lib.Status = d.link.Status()
	}
	d.mu.Unlock()
	sort.Slice(lib.Status.Sessions, func(i, j int) bool { return lib.Status.Sessions[i].Track.Name < lib.Status.Sessions[j].Track.Name })
	var err error
	lib.Archives, err = d.archive.List(ctx)
	return lib, err
}

func (d *Desk) Check(ctx context.Context, address string) (wire.Hello, error) {
	remote, err := replay.NewRemote(address, "")
	if err != nil {
		return wire.Hello{}, err
	}
	return remote.Check(ctx)
}

func (d *Desk) Connect(ctx context.Context, address, token string, remember, record bool) error {
	origin, err := replay.Address(address)
	if err != nil {
		return err
	}
	if token == "" {
		token, err = keyring.Get(service, origin)
		if err != nil {
			return errors.New("enter the observer token. No saved credential was available")
		}
	}
	token = strings.TrimSpace(token)
	if len(token) != 64 {
		return errors.New("enter the 64-character token from dp-observer-grant")
	}
	r, err := replay.NewRemote(origin, token)
	if err != nil {
		return err
	}
	if _, err = r.Check(ctx); err != nil {
		return err
	}
	if err = r.SignIn(ctx); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	profiles := []Profile{{Origin: origin, Remember: remember}}
	for _, p := range d.prefs.Profiles {
		if p.Origin != origin {
			profiles = append(profiles, p)
		} else if p.Remember && !remember {
			if err = forget(origin); err != nil {
				return err
			}
		}
	}
	if remember {
		if err = keyring.Set(service, origin, token); err != nil {
			return errors.New("system keyring unavailable. Unlock it or clear Remember token and try again")
		}
	}
	prefs := d.prefs
	prefs.Profiles = profiles
	if err = d.save(prefs); err != nil {
		return err
	}
	if d.link != nil {
		d.link.Close()
	}
	d.link, err = replay.NewLink(ctx, r, d.archive, record)
	return err
}

func forget(origin string) error {
	err := keyring.Delete(service, origin)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return errors.New("unlock your system keyring to remove the credential")
	}
	return nil
}

func (d *Desk) Forget(origin string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	keep := []Profile{}
	for _, p := range d.prefs.Profiles {
		if p.Origin == origin {
			if p.Remember {
				if err := forget(origin); err != nil {
					return err
				}
			}
		} else {
			keep = append(keep, p)
		}
	}
	prefs := d.prefs
	prefs.Profiles = keep
	return d.save(prefs)
}

func (d *Desk) Logout() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.link != nil {
		d.link.Close()
		d.link = nil
	}
}

func (d *Desk) Recording(ctx context.Context, enabled bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.link == nil {
		return errors.New("sign in to change recording")
	}
	var err error
	d.link, err = d.link.WithRecording(ctx, enabled)
	return err
}
func (d *Desk) Demo(ctx context.Context) (string, error) { return demo.Install(ctx, d.archive) }
func (d *Desk) Retention(ctx context.Context, days int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.archive.Prune(ctx, days); err != nil {
		return err
	}
	prefs := d.prefs
	prefs.Days = days
	return d.save(prefs)
}

func (d *Desk) Delete(ctx context.Context, key string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.link != nil {
		sessions := d.link.Status().Sessions
		for i := range sessions {
			if sessions[i].Track.Key == key {
				return errors.New("sign out before deleting an active recording")
			}
		}
	}
	return d.archive.Remove(ctx, key)
}

func (d *Desk) store(key string) (*replay.Store, string, error) {
	k, temporary := strings.CutPrefix(key, "live:")
	if !temporary {
		return d.archive, k, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.link == nil {
		return nil, "", replay.ErrPermission
	}
	db, err := d.link.Temporary(k)
	return db, k, err
}

func (d *Desk) Read(ctx context.Context, c replay.Cursor) (replay.View, error) {
	s, k, err := d.store(c.Key)
	if err != nil {
		return replay.View{}, err
	}
	temp := k != c.Key
	c.Key = k
	v, err := s.View(ctx, c)
	if temp {
		v.Track.Key = "live:" + k
		for i := range v.Peers {
			v.Peers[i].Key = "live:" + v.Peers[i].Key
		}
	}
	return v, err
}

func (d *Desk) Trace(ctx context.Context, key string) ([]replay.Point, error) {
	s, k, err := d.store(key)
	if err != nil {
		return nil, err
	}
	return s.Trace(ctx, k)
}

func (d *Desk) Find(ctx context.Context, f replay.Filter) ([]replay.Hit, error) {
	s, k, err := d.store(f.Key)
	if err != nil {
		return nil, err
	}
	temp := k != f.Key
	f.Key = k
	hits, err := s.Search(ctx, f)
	if temp {
		for i := range hits {
			hits[i].Key = "live:" + hits[i].Key
		}
	}
	return hits, err
}

func (d *Desk) Mark(ctx context.Context, key string, id int64, note string, remove bool) error {
	s, k, err := d.store(key)
	if err != nil {
		return err
	}
	return s.Bookmark(ctx, k, id, note, remove)
}

func (d *Desk) Favorite(ctx context.Context, key string, on bool) error {
	s, k, err := d.store(key)
	if err != nil {
		return err
	}
	if err = s.SetFavorite(ctx, k, on); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.link != nil {
		d.link.SetFavorite(k, on)
	}
	return nil
}
