package pkg

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

// ps3NpdrmKey is the fixed AES key for retail PS3 NPDRM PKGs.
var ps3NpdrmKey = []byte{
	0x2e, 0x7b, 0x71, 0xd7, 0xc9, 0xc9, 0xa1, 0x4e,
	0xa3, 0x22, 0x1f, 0x18, 0x88, 0x28, 0xb8, 0xf8,
}

// debugKeystreamBlock returns the keystream for one 16-byte block of a debug
// PKG's encrypted stream.
//
// Layout of the 64-byte SHA-1 input buffer:
//
//	[0:8]  = qa_digest[0:8]   (qa_0)
//	[8:16] = qa_digest[0:8]   (qa_0 repeated)
//	[16:24]= qa_digest[8:16]  (qa_1)
//	[24:32]= qa_digest[8:16]  (qa_1 repeated)
//	[32:56]= 0x00 bytes
//	[56:64]= block_index as big-endian uint64
func debugKeystreamBlock(qaDigest [16]byte, blockIndex uint64) [16]byte {
	var buf [64]byte
	qa0 := qaDigest[0:8]
	qa1 := qaDigest[8:16]
	copy(buf[0:8], qa0)
	copy(buf[8:16], qa0)
	copy(buf[16:24], qa1)
	copy(buf[24:32], qa1)
	binary.BigEndian.PutUint64(buf[56:64], blockIndex)

	sum := sha1.Sum(buf[:])
	var out [16]byte
	copy(out[:], sum[:16])
	return out
}

// decryptRegion decrypts size bytes of PKG data at streamPos, relative to
// hdr.dataOffset.
func decryptRegion(f *os.File, hdr *header, streamPos uint64, size uint32) ([]byte, error) {
	if size == 0 {
		return []byte{}, nil
	}

	blockStart := streamPos &^ 0xF
	prefixLen := streamPos - blockStart
	numBytes := uint64(prefixLen) + uint64(size)
	numBlocks := (numBytes + 15) / 16

	readOff := hdr.dataOffset + blockStart
	readLen := numBlocks * 16

	if _, err := f.Seek(int64(readOff), io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek to encrypted region: %w", err)
	}
	enc := make([]byte, readLen)
	if _, err := io.ReadFull(f, enc); err != nil {
		return nil, fmt.Errorf("read encrypted region: %w", err)
	}

	plain := make([]byte, len(enc))

	if hdr.releaseType == pkgReleaseTypeDebug {
		blockIndex := blockStart / 16
		for i := uint64(0); i < numBlocks; i++ {
			ks := debugKeystreamBlock(hdr.qaDigest, blockIndex+i)
			off := i * 16
			for j := 0; j < 16; j++ {
				plain[off+uint64(j)] = enc[off+uint64(j)] ^ ks[j]
			}
		}
	} else {
		// Retail PKG: AES-128-CTR.
		block, err := aes.NewCipher(ps3NpdrmKey)
		if err != nil {
			return nil, fmt.Errorf("create AES cipher: %w", err)
		}

		ctrBytes := ivPlusOffset(hdr.iv, blockStart/16)

		stream := cipher.NewCTR(block, ctrBytes[:])
		stream.XORKeyStream(plain, enc)
	}

	return plain[prefixLen : prefixLen+uint64(size)], nil
}

// ivPlusOffset adds offset to iv as a 128-bit big-endian integer, mod 2^128.
func ivPlusOffset(iv [16]byte, offset uint64) [16]byte {
	hi := binary.BigEndian.Uint64(iv[0:8])
	lo := binary.BigEndian.Uint64(iv[8:16])

	newLo := lo + offset
	carry := uint64(0)
	if newLo < lo {
		carry = 1
	}
	newHi := hi + carry

	var result [16]byte
	binary.BigEndian.PutUint64(result[0:8], newHi)
	binary.BigEndian.PutUint64(result[8:16], newLo)
	return result
}
