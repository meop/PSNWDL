package main

import (
	"embed"
	"log"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"PSNWDL/internal/activity"
	"PSNWDL/internal/config"
	"PSNWDL/internal/downloads"
	"PSNWDL/internal/jobs"
)

//go:embed all:frontend/dist
var assets embed.FS

func init() {
	application.RegisterEvent[activity.Entry]("activity:log")
	application.RegisterEvent[config.Config]("config:updated")
	application.RegisterEvent[[]downloads.Title]("downloads:updated")
	application.RegisterEvent[string]("downloads:error")
	application.RegisterEvent[string](EventRPCS3Changed)
	application.RegisterEvent[jobs.Job](jobs.EventJobAdded)
	application.RegisterEvent[jobs.Job](jobs.EventJobProgress)
	application.RegisterEvent[jobs.Job](jobs.EventJobState)
}

// the least size the layout is made for
const leastWidth, leastHeight = 1280, 720

func main() {
	var place *windowPlace
	wailsApp := application.New(application.Options{
		Name:        "PSNWDL",
		Description: "PlayStation Network update and firmware download manager",
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		// quitting closes no window, so the close that keeps its place never comes
		OnShutdown: func() {
			if place != nil {
				place.keep()
			}
		},
	})
	service := NewApp(wailsApp)
	wailsApp.RegisterService(application.NewService(service))

	win := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            " ",
		Width:            leastWidth,
		Height:           leastHeight,
		MinWidth:         leastWidth,
		MinHeight:        leastHeight,
		BackgroundColour: application.NewRGB(15, 20, 25),
		URL:              "/",
		// shown once it is placed, so it never jumps
		Hidden: true,
	})
	place = newWindowPlace(win, leastWidth, leastHeight)
	// once the native window exists, which ApplicationStarted does not wait for
	var placed sync.Once
	show := func() {
		placed.Do(func() {
			place.restore(wailsApp.Screen)
			win.Show()
		})
	}
	win.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) { show() })
	// a page that never says it is ready still gets its window, so the app is never left running unseen
	wailsApp.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		time.AfterFunc(5*time.Second, show)
	})

	if err := wailsApp.Run(); err != nil {
		log.Fatal(err)
	}
}
