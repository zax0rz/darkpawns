//go:build desktop

package main

import (
	"os"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type popupWindow struct {
	application.Window
	focused bool
	raised  chan string
}

func (w *popupWindow) IsFocused() bool          { return w.focused }
func (w *popupWindow) UnMinimise()              {}
func (w *popupWindow) Show() application.Window { return w }
func (w *popupWindow) Focus()                   { w.raised <- "focus" }

type popupDaemon struct{ shown chan string }

func (d popupDaemon) GetCapabilities() ([]string, *dbus.Error) {
	return []string{"actions", "body"}, nil
}

func (d popupDaemon) Notify(_ string, _ uint32, _, title, body string, _ []string, _ map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	d.shown <- title + ". " + body
	return 7, nil
}

// It stands in for the desktop's notification service, so it needs a bus of its
// own: OBSERVER_POPUP=1 dbus-run-session -- go test -tags desktop,gtk3 -run '^TestPopup$' .
func TestPopup(t *testing.T) {
	if os.Getenv("OBSERVER_POPUP") == "" {
		t.Skip("set OBSERVER_POPUP=1 on a private session bus")
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	const name, path = "org.freedesktop.Notifications", "/org/freedesktop/Notifications"
	d := popupDaemon{make(chan string, 4)}
	if err = conn.Export(d, path, name); err != nil {
		t.Fatal(err)
	}
	if r, err := conn.RequestName(name, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal("this bus already has a notification service", r, err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	application.New(application.Options{Name: "Observer test"})
	w := &popupWindow{focused: true, raised: make(chan string, 1)}
	tell := popup(t.Context(), w)
	q := Question{ID: "m1", Step: 9, Name: "Wren", Text: "Stuck. The game said: \"secret words\""}
	tell(q)
	w.focused = false
	tell(q)
	select {
	case got := <-d.shown:
		if got != "Wren is stuck. Open Observer to answer." {
			t.Fatal(got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no notification")
	}
	if len(d.shown) != 0 {
		t.Fatal("notified while the window had focus")
	}
	time.Sleep(200 * time.Millisecond) // the service files the id after Notify returns
	if err = conn.Emit(path, name+".ActionInvoked", uint32(7), "default"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.raised:
	case <-time.After(5 * time.Second):
		t.Fatal("a click did not raise the window")
	}
}
