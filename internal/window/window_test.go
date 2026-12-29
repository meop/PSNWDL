package window

import (
	"path/filepath"
	"testing"
)

func TestFirstSizeIsTheLargestWithin80PercentAndAtLeast720p(t *testing.T) {
	cases := []struct {
		work Rect
		w, h int
	}{
		{Rect{0, 0, 2560, 1400}, 1920, 1080},
		{Rect{0, 0, 2048, 1130}, 1600, 900},
		{Rect{0, 0, 1920, 1040}, 1280, 720},
		{Rect{0, 0, 1280, 680}, 1280, 720},
	}
	for _, c := range cases {
		if w, h := FirstSize(c.work); w != c.w || h != c.h {
			t.Errorf("FirstSize(%v) = %dx%d, want %dx%d", c.work, w, h, c.w, c.h)
		}
	}
}

func TestOntoMovesAPlaceOntoItsScreenShrunkToFitAndLetsGoOneOffIt(t *testing.T) {
	work := Rect{1920, 0, 2560, 1400}
	cases := []struct {
		r    Rect
		want Rect
		ok   bool
	}{
		{Rect{2000, 50, 1280, 720}, Rect{2000, 50, 1280, 720}, true},
		{Rect{3500, -100, 1280, 720}, Rect{3200, 0, 1280, 720}, true},
		{Rect{100, 50, 1280, 720}, Rect{}, false},
		{Rect{1913, 0, 1294, 1407}, Rect{1920, 0, 1294, 1400}, true},
	}
	small := Rect{0, 25, 1280, 695}
	for _, c := range cases {
		if got, ok := Onto(c.r, work, 1280, 720); got != c.want || ok != c.ok {
			t.Errorf("Onto(%v) = %v %v, want %v %v", c.r, got, ok, c.want, c.ok)
		}
	}
	if got, _ := Onto(Rect{0, 0, 1280, 720}, small, 1280, 720); got != (Rect{0, 25, 1280, 720}) {
		t.Errorf("Onto a screen smaller than the least size = %v", got)
	}
}

func TestAPlaceSavedLoadsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "window.toml")
	p := Place{X: -1900, Y: 40, Width: 1600, Height: 900, Screen: `\\.\DISPLAY2`, Maximised: true}
	if err := Save(path, p); err != nil {
		t.Fatal(err)
	}
	if got, ok := Load(path); !ok || got != p {
		t.Errorf("Load = %v %v, want %v", got, ok, p)
	}
	if _, ok := Load(filepath.Join(t.TempDir(), "none.toml")); ok {
		t.Error("Load of no file is ok")
	}
}
