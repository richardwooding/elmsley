//go:build player

// Command elmsley-player is the desktop app an exported stack runs in: a
// native window (Wails) onto the stack, served in-process on 127.0.0.1 by
// internal/player. Build it with -tags player,production; Elmsley's editor
// joins a stack to it ("Export as app"). See docs/native-apps.md.
package main

import (
	_ "embed"
	"errors"
	"fmt"
	"html"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/richardwooding/elmsley/internal/player"
)

// icon is the window and taskbar icon on Windows and Linux; macOS takes the
// app bundle's.
//
//go:embed icon.png
var icon []byte

func main() {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		log.Fatal(err)
	}
	config, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	app, startErr := player.Start(exe, filepath.Join(config, "Elmsley Apps"))

	title := "Elmsley"
	if app != nil {
		title = app.Name
	}
	wails := application.New(application.Options{
		Name: title,
		Icon: icon,
		Mac:  application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		OnShutdown: func() {
			if app != nil {
				app.Close()
			}
		},
	})
	opts := application.WebviewWindowOptions{
		Title:     title,
		Width:     1180,
		Height:    820,
		MinWidth:  420,
		MinHeight: 480,
	}
	if startErr != nil {
		opts.HTML = problemPage(startErr)
	} else {
		opts.URL = app.URL
	}
	w := wails.Window.NewWithOptions(opts)
	w.Center()
	if err := wails.Run(); err != nil {
		log.Fatal(err)
	}
}

// problemPage explains why there is no stack to show.
func problemPage(err error) string {
	msg := "Something went wrong starting this app: " + err.Error()
	if errors.Is(err, player.ErrNoStack) {
		msg = "This player has no stack. Export one from Elmsley's editor (Edit, then Export as app)."
	}
	return fmt.Sprintf(`<!doctype html><meta charset="utf-8"><title>Elmsley</title>
<body style="font: 15px/1.5 -apple-system, system-ui, sans-serif; margin: 48px; color: #222">
<h1 style="font-size: 20px">Elmsley</h1><p style="white-space: pre-wrap">%s</p></body>`, html.EscapeString(msg))
}
