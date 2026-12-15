package layout

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"PSNWDL/internal/pkg/pkgtest"
)

func TestSharedGameTitleWalk(t *testing.T) {
	data, err := os.ReadFile("../../docs/sony-game-title-walk.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Case     string                       `json:"case"`
		Platform string                       `json:"platform"`
		TitleID  string                       `json:"title_id"`
		Updates  string                       `json:"updates"`
		Dumps    map[string]map[string]string `json:"dumps"`
		Title    *string                      `json:"title"`
	}
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, vector := range vectors {
		t.Run(vector.Case, func(t *testing.T) {
			root := t.TempDir()
			for relative, fields := range vector.Dumps {
				path := filepath.Join(root, filepath.FromSlash(relative))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, pkgtest.SFOFields(fields), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			updates := filepath.Join(root, filepath.FromSlash(vector.Updates))
			if err := os.MkdirAll(updates, 0o755); err != nil {
				t.Fatal(err)
			}
			want := ""
			if vector.Title != nil {
				want = *vector.Title
			}
			if got := GameTitle(updates, vector.Platform, vector.TitleID); got != want {
				t.Fatalf("GameTitle = %q, want %q", got, want)
			}
		})
	}
}
