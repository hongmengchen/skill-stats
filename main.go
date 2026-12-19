//go:build !plugin

package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:generate go run scripts/sync-theme.go

//go:embed web/*
var assets embed.FS

//go:embed web/icon.png
var appIcon []byte

func main() {
	updater := &Updater{}
	app := application.New(application.Options{
		Name:       "Skill Stats",
		Icon:       appIcon,
		Services:   []application.Service{application.NewService(newTracker()), application.NewService(updater)},
		OnShutdown: updater.shutdown,
		Assets:     application.AssetOptions{Handler: application.BundledAssetFileServer(assets)},
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Skill Stats", URL: "/", Width: 1150, Height: 780, MinWidth: 850, MinHeight: 580,
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
