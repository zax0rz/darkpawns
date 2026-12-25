//go:build desktop

package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/zax0rz/darkpawns/observer/internal/importer"
)

//go:embed all:frontend/dist
var assets embed.FS
var verified atomic.Bool

func (d *Desk) Import(ctx context.Context) (importer.Report, error) {
	paths, err := application.Get().Dialog.OpenFile().SetTitle("Import recording").AddFilter("JSON Lines", "*.jsonl;*.ndjson").PromptForMultipleSelection()
	if err != nil || len(paths) == 0 {
		return importer.Report{}, err
	}
	return d.importFiles(ctx, paths)
}

func (d *Desk) importFiles(ctx context.Context, paths []string) (importer.Report, error) {
	return importer.Files(ctx, d.archive, paths)
}

func (d *Desk) Export(ctx context.Context, key string, first, last int64) (bool, error) {
	path, err := application.Get().Dialog.SaveFile().SetFilename("interval.jsonl").SetMessage("Save redacted interval").PromptForSingleSelection()
	if err != nil || path == "" {
		return false, err
	}
	f, err := os.OpenFile(filepath.Clean(path), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false, errors.New("choose a new file in a writable folder")
	}
	err = d.archive.Export(ctx, key, first, last, build, f)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(path)
		return false, err
	}
	return true, nil
}

func (d *Desk) CopyMoment(key string, id int64) error {
	if !application.Get().Clipboard.SetText(fmt.Sprintf("observer:%s#%d", key, id)) {
		return errors.New("clipboard unavailable")
	}
	return nil
}

func (d *Desk) SmokeOK() {
	if d.smoke {
		verified.Store(true)
		fmt.Println("Observer native smoke passed")
		application.Get().Quit()
	}
}

func main() { os.Exit(run()) }
func run() int {
	base, err := os.UserConfigDir()
	if err != nil {
		panic("no user configuration directory")
	}
	dir := filepath.Join(base, "DarkPawnsObserver")
	smoke := len(os.Args) == 2 && os.Args[1] == "--smoke"
	if smoke {
		dir, err = os.MkdirTemp("", "observer-smoke-")
		if err != nil {
			panic("no temporary storage")
		}
		defer func() {
			if err := os.RemoveAll(dir); err != nil {
				fmt.Fprintln(os.Stderr, "Cannot remove smoke directory")
			}
		}()
	}
	desk, err := openDesk(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Cannot open Observer library:", err)
		return 1
	}
	desk.smoke = smoke
	var window *application.WebviewWindow
	size := lastFrame(dir)
	icon, _ := assets.ReadFile("frontend/dist/pawn.png")
	app := application.New(application.Options{
		Name: "Dark Pawns Observer", Description: "Read-only Dark Pawns spectator",
		Icon: icon, Linux: application.LinuxOptions{ProgramName: "org.darkpawns.Observer"},
		Services: []application.Service{application.NewService(desk)},
		Assets:   application.AssetOptions{Handler: application.BundledAssetFileServer(assets)},
		Logger:   slog.New(slog.DiscardHandler), OnShutdown: func() {
			size.save(dir)
			desk.close()
		},
		SingleInstance: alone(dir, smoke, func() {
			if window != nil {
				front(window)
			}
		}),
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	menus(app)
	options := application.WebviewWindowOptions{Title: "Dark Pawns Observer", Width: size.Width, Height: size.Height, MinWidth: 760, MinHeight: 540, URL: "/", UseApplicationMenu: true, EnableFileDrop: true, BackgroundColour: shade(size.Dark)}
	if size.Maximised {
		options.StartState = application.WindowStateMaximised
	}
	window = app.Window.NewWithOptions(options)
	size.follow(window)
	desk.dress = size.dress(window)
	desk.dropped(app.Context(), window)
	if !smoke {
		watching, stop := context.WithCancel(context.Background())
		defer stop()
		go desk.watch(watching, 2*time.Second, popup(watching, window))
	}
	if smoke {
		time.AfterFunc(25*time.Second, func() {
			if !verified.Load() {
				fmt.Fprintln(os.Stderr, "Native smoke timed out")
				os.Exit(2)
			}
		})
	}
	if err = app.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "Cannot start Observer:", err)
		return 1
	}
	if smoke && !verified.Load() {
		return 2
	}
	return 0
}
