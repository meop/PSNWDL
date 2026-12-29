// Package window keeps the main window's place between runs and picks its first size.
package window

import (
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

// Rect is a window's or a screen's bounds in DIPs.
type Rect struct {
	X, Y, Width, Height int
}

// Place is where the window was last while neither maximised, minimised nor full screen, the name of its screen, and
// whether it was maximised.
type Place struct {
	X         int    `toml:"x"`
	Y         int    `toml:"y"`
	Width     int    `toml:"width"`
	Height    int    `toml:"height"`
	Screen    string `toml:"screen"`
	Maximised bool   `toml:"maximised"`
}

func (p Place) Bounds() Rect { return Rect{p.X, p.Y, p.Width, p.Height} }

var sizes = [...][2]int{{1920, 1080}, {1600, 900}, {1280, 720}}

// FirstSize is the largest 16:9 size within 80% of the work area, and at least 720p.
func FirstSize(work Rect) (int, int) {
	for _, s := range sizes {
		if float64(s[0]) <= float64(work.Width)*0.8 && float64(s[1]) <= float64(work.Height)*0.8 {
			return s[0], s[1]
		}
	}
	last := sizes[len(sizes)-1]
	return last[0], last[1]
}

// Onto moves r onto work, shrunk to fit it but no smaller than least, and is false when r is off work. A least larger
// than work keeps r's top left on work.
func Onto(r, work Rect, leastWidth, leastHeight int) (Rect, bool) {
	off := r.X >= work.X+work.Width || r.X+r.Width <= work.X || r.Y >= work.Y+work.Height || r.Y+r.Height <= work.Y
	if off || r.Width <= 0 || r.Height <= 0 {
		return Rect{}, false
	}
	r.Width = max(min(r.Width, work.Width), leastWidth)
	r.Height = max(min(r.Height, work.Height), leastHeight)
	r.X = max(min(r.X, work.X+work.Width-r.Width), work.X)
	r.Y = max(min(r.Y, work.Y+work.Height-r.Height), work.Y)
	return r, true
}

// Load reads the kept place, false when there is none or it cannot be read.
func Load(path string) (Place, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Place{}, false
	}
	var p Place
	if toml.Unmarshal(data, &p) != nil || p.Width <= 0 || p.Height <= 0 {
		return Place{}, false
	}
	return p, true
}

func Save(path string, p Place) error {
	data, err := toml.Marshal(p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
