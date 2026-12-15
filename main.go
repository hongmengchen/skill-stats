package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed web/*
var assets embed.FS

func main() {
	updater := &Updater{}
	app := application.New(application.Options{
		Name:       "Skill Stats",
		Services:   []application.Service{application.NewService(&Tracker{}), application.NewService(updater)},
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
