package pkg

import (
	"crypto/sha1" // #nosec G505
	"encoding/binary"
	"os"
	"testing"
)

// buildVerifyPKG writes body and a trailer holding its SHA-1, or a zero
// digest when zeroDigest is true.
func buildVerifyPKG(t *testing.T, body []byte, zeroDigest bool) string {
	t.Helper()

	f, err := os.CreateTemp(t.TempDir(), "verify-*.pkg")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	if _, err := f.Write(body); err != nil {
		t.Fatal(err)
	}

	trailer := make([]byte, packageDigestSize)
	if !zeroDigest {
		sum := sha1.Sum(body) // #nosec G401
		copy(trailer[:20], sum[:])
	}
	if _, err := f.Write(trailer); err != nil {
		t.Fatal(err)
	}

	return f.Name()
}

func TestVerify_ValidDigest(t *testing.T) {
	body := []byte("hello world PKG body data that is long enough to matter")
	path := buildVerifyPKG(t, body, false)

	if err := Verify(path); err != nil {
		t.Errorf("Verify returned unexpected error: %v", err)
	}
}

func TestVerify_HomebrewZeroDigest(t *testing.T) {
	body := make([]byte, 256)
	binary.BigEndian.PutUint32(body, 0xDEADBEEF)
	path := buildVerifyPKG(t, body, true)

	if err := Verify(path); err != nil {
		t.Errorf("Verify returned error for homebrew (zero digest): %v", err)
	}
}

func TestVerify_CorruptedBody(t *testing.T) {
	body := []byte("original PKG body content")
	path := buildVerifyPKG(t, body, false)

	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte{0xFF}); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	err = Verify(path)
	if err == nil {
		t.Fatal("expected mismatch error for corrupted body, got nil")
	}
}

func TestVerify_TooSmall(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "tiny-*.pkg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("short")); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	err = Verify(f.Name())
	if err == nil {
		t.Fatal("expected error for too-small file, got nil")
	}
}
