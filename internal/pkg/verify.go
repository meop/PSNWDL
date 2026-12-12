package pkg

import (
	"crypto/sha1" // #nosec G505 — SHA-1 is mandated by the PS3 PKG format spec
	"fmt"
	"io"
	"os"
)

// packageDigestSize is the size of the trailer; its first 20 bytes are the
// SHA-1 digest of the body.
const packageDigestSize = 32

// Verify confirms the PKG's body SHA-1 matches its trailing digest. A zero
// digest, as homebrew PKGs have, passes.
func Verify(pkgPath string) error {
	f, err := os.Open(pkgPath)
	if err != nil {
		return fmt.Errorf("open for verify: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	if info.Size() < packageDigestSize {
		return fmt.Errorf("file too small (%d bytes) to contain a PackageDigest", info.Size())
	}

	bodySize := info.Size() - packageDigestSize

	h := sha1.New() // #nosec G401
	if _, err := io.CopyN(h, f, bodySize); err != nil {
		return fmt.Errorf("hash body: %w", err)
	}

	var stored [20]byte
	if _, err := io.ReadFull(f, stored[:]); err != nil {
		return fmt.Errorf("read stored digest: %w", err)
	}

	if isZero(stored[:]) {
		return nil
	}

	computed := h.Sum(nil)
	for i, b := range computed {
		if b != stored[i] {
			return fmt.Errorf("SHA-1 mismatch: stored %x, computed %x", stored[:], computed)
		}
	}
	return nil
}

func isZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}
