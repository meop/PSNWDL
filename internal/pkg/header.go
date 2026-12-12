package pkg

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

// PKG_MAGIC is the four-byte magic that begins every valid PS3 PKG.
const PKG_MAGIC = "\x7fPKG"

const (
	pkgTypePS3           = 0x0001
	pkgReleaseTypeDebug  = 0x0000
	pkgReleaseTypeRetail = 0x8000
)

const hdrSize = 128

// header holds the parsed fields of a PS3 PKG header.
type header struct {
	itemCount   uint32
	dataOffset  uint64
	contentID   string
	iv          [16]byte // riv: AES-CTR initial value for retail PKGs
	qaDigest    [16]byte // digest: keystream source for debug PKGs
	releaseType uint16   // revision: 0x0000 = debug, 0x8000 = retail
}

// ReadHeader parses the PKG header at the start of f. It fails for anything
// but a PS3 PKG.
func ReadHeader(f *os.File) (*header, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek to header: %w", err)
	}

	raw := make([]byte, hdrSize)
	if _, err := io.ReadFull(f, raw); err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}

	if string(raw[0:4]) != PKG_MAGIC {
		return nil, fmt.Errorf("not a valid PKG file (magic=%q)", raw[0:4])
	}

	// Layout: magic[4] revision[2] pkg_type[2] meta_offset[4] meta_count[4]
	//         header_size[4] item_count[4] total_size[8] data_offset[8]
	//         data_size[8] content_id[48] digest[16] riv[16]
	revision := binary.BigEndian.Uint16(raw[4:6])
	pkgType := binary.BigEndian.Uint16(raw[6:8])
	itemCount := binary.BigEndian.Uint32(raw[20:24])
	dataOffset := binary.BigEndian.Uint64(raw[32:40])
	contentIDRaw := raw[48:96]

	var digest [16]byte
	copy(digest[:], raw[96:112])
	var riv [16]byte
	copy(riv[:], raw[112:128])

	if pkgType != pkgTypePS3 {
		return nil, fmt.Errorf("not a PS3 PKG (type=%#06x): only PS3 NPDRM PKGs are supported", pkgType)
	}

	end := len(contentIDRaw)
	for end > 0 && contentIDRaw[end-1] == 0 {
		end--
	}
	contentID := string(contentIDRaw[:end])

	return &header{
		itemCount:   itemCount,
		dataOffset:  dataOffset,
		contentID:   contentID,
		iv:          riv,
		qaDigest:    digest,
		releaseType: revision,
	}, nil
}
