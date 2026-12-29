//go:build desktop

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// command tells the page what was picked from a native menu. The page does the
// work, so a menu and a button cannot drift apart.
func command(name string) func(*application.Context) {
	return func(c *application.Context) {
		application.Get().Event.Emit("command", map[string]string{"name": name, "key": c.ContextMenuData()})
	}
}

func menus(app *application.App) {
	bar := app.Menu.New()
	mac := runtime.GOOS == "darwin"
	if mac {
		bar.AddRole(application.AppMenu)
	}
	file := bar.AddSubmenu("File")
	file.Add("Import recording…").SetAccelerator("CmdOrCtrl+o").OnClick(command("import"))
	file.AddSeparator()
	file.Add("Settings").SetAccelerator("CmdOrCtrl+,").OnClick(command("settings"))
	if !mac {
		file.AddSeparator()
		file.AddRole(application.Quit)
	}
	bar.AddRole(application.EditMenu)
	view := bar.AddSubmenu("View")
	view.Add("Runs").SetAccelerator("CmdOrCtrl+1").OnClick(command("runs"))
	view.Add("Details").SetAccelerator("CmdOrCtrl+2").OnClick(command("details"))
	view.Add("Playback").SetAccelerator("CmdOrCtrl+3").OnClick(command("playback"))
	view.Add("All runs").SetAccelerator("CmdOrCtrl+l").OnClick(command("library"))
	view.AddSeparator()
	view.Add("Larger text").SetAccelerator("CmdOrCtrl+=").OnClick(command("larger"))
	view.Add("Smaller text").SetAccelerator("CmdOrCtrl+-").OnClick(command("smaller"))
	view.Add("Normal text").SetAccelerator("CmdOrCtrl+0").OnClick(command("normal"))
	view.AddSeparator()
	view.AddRole(application.ToggleFullscreen)
	if mac {
		bar.AddRole(application.WindowMenu)
	}
	app.Menu.Set(bar)

	run := app.ContextMenu.New()
	run.Add("Open").OnClick(command("open"))
	run.Add("Favorite").OnClick(command("favorite"))
	run.AddSeparator()
	run.Add("Delete…").OnClick(command("delete"))
	app.ContextMenu.Add("run", run)
}

// frame is the window's size and shade between visits. Its place is left to the desktop,
// because Wayland does not tell a window where it is.
type frame struct {
	mu            sync.Mutex
	Width, Height int
	Maximised     bool
	Dark          bool // so the next window opens in the right shade
}

func lastFrame(dir string) *frame {
	var f frame
	data, err := os.ReadFile(filepath.Join(filepath.Clean(dir), "window.json"))
	if err != nil || json.Unmarshal(data, &f) != nil || f.Width < 760 || f.Height < 540 {
		return &frame{Width: 1360, Height: 860}
	}
	return &f
}

func (f *frame) follow(window *application.WebviewWindow) {
	window.OnWindowEvent(events.Common.WindowDidResize, func(*application.WindowEvent) {
		maximised, full := window.IsMaximised(), window.IsFullscreen()
		width, height := window.Size()
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.Maximised = maximised; !maximised && !full {
			f.Width, f.Height = width, height
		}
	})
}

func (f *frame) dress(window *application.WebviewWindow) func(bool) {
	return func(dark bool) {
		f.mu.Lock()
		f.Dark = dark
		f.mu.Unlock()
		window.SetBackgroundColour(shade(dark))
		paintMenus(dark)
	}
}

// shade is the page's own background.
func shade(dark bool) application.RGBA {
	if dark {
		return application.NewRGB(0x1c, 0x1a, 0x19)
	}
	return application.NewRGB(0xf4, 0xf1, 0xeb)
}

func (f *frame) save(dir string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if data, err := json.Marshal(f); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "window.json"), data, 0o600)
	}
}

func front(window application.Window) {
	window.UnMinimise()
	window.Show()
	window.Focus()
}

// alone keeps a second window off the same library: opening Observer again
// brings the first one forward. Another library, or another harness, is
// another Observer.
func alone(dir string, smoke bool, again func()) *application.SingleInstanceOptions {
	if smoke {
		return nil
	}
	id := sha256.Sum256([]byte(dir + "\x00" + os.Getenv("OBSERVER_HARNESS")))
	return &application.SingleInstanceOptions{
		UniqueID:               "org.darkpawns.Observer.l" + hex.EncodeToString(id[:8]),
		OnSecondInstanceLaunch: func(application.SecondInstanceData) { again() },
	}
}

// dropped imports recordings let go over the window.
func (d *Desk) dropped(ctx context.Context, window *application.WebviewWindow) {
	window.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		paths := e.Context().DroppedFiles()
		go func() {
			res, err := d.importFiles(ctx, paths)
			out := map[string]any{"report": res}
			if err != nil {
				out["error"] = err.Error()
			}
			application.Get().Event.Emit("imported", out)
		}()
	})
}
