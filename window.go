package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"PSNWDL/internal/config"
	"PSNWDL/internal/window"
)

// windowPlace follows the main window's place in memory as it moves and writes it once, when the window closes or the
// app quits, so a crash or a forced quit leaves the one before.
type windowPlace struct {
	win                     *application.WebviewWindow
	leastWidth, leastHeight int
	// listeners run beside each other, so a look taken earlier can arrive later
	looks  atomic.Uint64
	mu     sync.Mutex
	latest uint64
	place  window.Place
	kept   bool
}

func newWindowPlace(win *application.WebviewWindow, leastWidth, leastHeight int) *windowPlace {
	k := &windowPlace{win: win, leastWidth: leastWidth, leastHeight: leastHeight}
	win.OnWindowEvent(events.Common.WindowDidMove, func(*application.WindowEvent) { k.seen() })
	win.OnWindowEvent(events.Common.WindowDidResize, func(*application.WindowEvent) { k.seen() })
	// a hook runs before the window is destroyed, where a listener runs beside it and finds it gone
	win.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) { k.keep() })
	return k
}

func placePath() (string, error) {
	home, err := config.Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "window.toml"), nil
}

// seen takes the window's place now; maximised or full screen, its own place stays the one it had before.
func (k *windowPlace) seen() {
	look := k.looks.Add(1)
	// a destroyed window has no bounds, and says it is not maximised
	b := k.win.Bounds()
	if b.Width <= 0 || b.Height <= 0 || k.win.IsMinimised() || k.win.IsFullscreen() {
		return
	}
	maximised := k.win.IsMaximised()
	name := ""
	if s, err := k.win.GetScreen(); err == nil && s != nil {
		name = s.Name
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if look < k.latest {
		return
	}
	k.latest = look
	k.place.Maximised = maximised
	if !maximised {
		k.place.X, k.place.Y, k.place.Width, k.place.Height, k.place.Screen = b.X, b.Y, b.Width, b.Height, name
	}
}

func (k *windowPlace) keep() {
	k.mu.Lock()
	kept := k.kept
	k.mu.Unlock()
	if kept {
		return
	}
	k.seen()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.kept || k.place.Width <= 0 {
		return
	}
	k.kept = true
	path, err := placePath()
	if err == nil {
		err = window.Save(path, k.place)
	}
	if err != nil {
		log.Printf("the window's place is not kept: %v", err)
	}
}

// positionUnknown is a Wayland window, whose position no app can read or set.
func positionUnknown() bool {
	return runtime.GOOS == "linux" && os.Getenv("GDK_BACKEND") != "x11" &&
		(os.Getenv("XDG_SESSION_TYPE") == "wayland" || os.Getenv("WAYLAND_DISPLAY") != "")
}

// restore puts the window where it was last, on the same screen, or at its first size centered on the primary screen
// when that screen is gone or the place is off it. Only the size comes back where the position is unknown.
func (k *windowPlace) restore(screens *application.ScreenManager) {
	if path, err := placePath(); err == nil {
		if p, ok := window.Load(path); ok && k.restoreTo(p, screens) {
			if p.Maximised {
				k.win.Maximise()
				// Maximise lifts the least size, and only UnMaximise puts it back
				k.win.EnableSizeConstraints()
			}
			return
		}
	}
	screen := screens.GetPrimary()
	if screen != nil {
		w := screen.WorkArea
		k.win.SetSize(window.FirstSize(window.Rect{X: w.X, Y: w.Y, Width: w.Width, Height: w.Height}))
		k.win.SetScreen(screen)
	}
	k.seen()
}

func (k *windowPlace) restoreTo(p window.Place, screens *application.ScreenManager) bool {
	for _, s := range screens.GetAll() {
		if s.Name != p.Screen {
			continue
		}
		w := window.Rect{X: s.WorkArea.X, Y: s.WorkArea.Y, Width: s.WorkArea.Width, Height: s.WorkArea.Height}
		if positionUnknown() {
			k.win.SetSize(min(p.Width, w.Width), min(p.Height, w.Height))
			k.win.SetScreen(s)
			k.seen()
			return true
		}
		// monitors of one model share a name, so another of that name may be the one
		r, ok := window.Onto(p.Bounds(), w, k.leastWidth, k.leastHeight)
		if !ok {
			continue
		}
		// the size first: macOS keeps a window's bottom edge as it resizes, which would move a top already set
		k.win.SetSize(r.Width, r.Height)
		k.win.SetPosition(r.X, r.Y)
		look := k.looks.Add(1)
		k.mu.Lock()
		k.latest = max(k.latest, look)
		k.place = p
		k.place.X, k.place.Y, k.place.Width, k.place.Height = r.X, r.Y, r.Width, r.Height
		k.mu.Unlock()
		return true
	}
	return false
}
