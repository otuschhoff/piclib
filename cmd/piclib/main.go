package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"piclib"
	"piclib/internal/bootstrap"
)

func main() {
	options, err := bootstrap.Parse(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		slog.Error("invalid startup options", "error", err)
		os.Exit(2)
	}
	if options.Version {
		fmt.Printf("piclib %s\n", bootstrap.Version)
		return
	}
	assets, err := piclib.Frontend()
	if err != nil {
		slog.Error("load embedded frontend", "error", err)
		os.Exit(1)
	}
	var ready atomic.Bool
	app := application.New(application.Options{
		Name:        "Piclib",
		Description: "Personal photo library - Phase 00 bootstrap",
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		PostShutdown: func() {
			if options.SmokeTest && !ready.Load() {
				slog.Error("GUI smoke test exited without frontend readiness")
				os.Exit(1)
			}
		},
	})
	if options.SmokeTest {
		app.Event.On("piclib:bootstrap-ready", func(event *application.CustomEvent) {
			if event.Sender == "" || event.Data != "Piclib" {
				slog.Error("invalid frontend readiness event", "sender", event.Sender)
				app.Quit()
				return
			}
			if ready.CompareAndSwap(false, true) {
				fmt.Println("PICLIB_GUI_READY")
				app.Quit()
			}
		})
		timer := time.AfterFunc(20*time.Second, func() {
			slog.Error("GUI smoke test timed out waiting for the rendered frontend")
			app.Quit()
		})
		defer timer.Stop()
	}
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:   "piclib",
		Title:  "Piclib",
		Width:  1100,
		Height: 760,
		URL:    "/?host=wails",
	})
	if err := app.Run(); err != nil {
		slog.Error("run desktop application", "error", err)
		os.Exit(1)
	}
}
