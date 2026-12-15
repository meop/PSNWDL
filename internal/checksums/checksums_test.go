package checksums

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecordAndMoveKeepSha1sumFormat(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "Old [CUSA00001]", "[TU-1.00]", "a.pkg")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	const sum = "86f7e437faa5a7fce15d1ddcb9eaeaea377667b8"
	if err := Record(root, old, sum); err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(root, "New [CUSA00001]")
	if err := os.Rename(filepath.Dir(filepath.Dir(old)), renamed); err != nil {
		t.Fatal(err)
	}
	if err := Move(root, filepath.Dir(filepath.Dir(old)), renamed); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, Name))
	if want := sum + "  New [CUSA00001]/[TU-1.00]/a.pkg\n"; err != nil || string(data) != want {
		t.Fatalf("SHA1SUMS = %q, %v; want %q", data, err, want)
	}
}
