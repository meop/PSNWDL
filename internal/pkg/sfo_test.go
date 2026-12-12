package pkg

import (
	"encoding/binary"
	"testing"
)

// buildSFO constructs a minimal PARAM.SFO holding kvs as UTF-8 strings.
func buildSFO(t *testing.T, kvs map[string]string) []byte {
	t.Helper()

	keys := []string{"APP_VER", "TITLE", "TITLE_ID"}
	entries := make([]struct{ k, v string }, 0, 3)
	for _, k := range keys {
		if v, ok := kvs[k]; ok {
			entries = append(entries, struct{ k, v string }{k, v})
		}
	}

	keyTableOff := 0
	for _, e := range entries {
		keyTableOff += len(e.k) + 1
	}

	// Layout:
	//   [0x00] magic[4]
	//   [0x04] version[4]  (ignored)
	//   [0x08] key_table_start[4]
	//   [0x0C] data_table_start[4]
	//   [0x10] entry_count[4]
	//   [0x14] entries[entry_count * 0x10]
	//   key table
	//   data table

	headerSize := 0x14
	entryAreaSize := len(entries) * 0x10
	keyTableStart := headerSize + entryAreaSize
	keyTableSize := 0
	for _, e := range entries {
		keyTableSize += len(e.k) + 1
	}
	dataTableStart := keyTableStart + keyTableSize

	type valInfo struct {
		off  int
		size int
	}
	valInfos := make([]valInfo, len(entries))
	off := 0
	for i, e := range entries {
		valInfos[i] = valInfo{off: off, size: len(e.v) + 1}
		off += len(e.v) + 1
	}
	dataTableSize := off

	totalSize := dataTableStart + dataTableSize
	buf := make([]byte, totalSize)

	copy(buf[0:4], sfoMagic)
	// version, ignored
	binary.LittleEndian.PutUint32(buf[4:8], 0x01010000)
	binary.LittleEndian.PutUint32(buf[0x08:0x0C], uint32(keyTableStart))
	binary.LittleEndian.PutUint32(buf[0x0C:0x10], uint32(dataTableStart))
	binary.LittleEndian.PutUint32(buf[0x10:0x14], uint32(len(entries)))

	keyPos := 0
	for i, e := range entries {
		entryOff := 0x14 + i*0x10
		// key_off
		binary.LittleEndian.PutUint16(buf[entryOff:], uint16(keyPos))
		// fmt: UTF-8 string
		binary.LittleEndian.PutUint16(buf[entryOff+2:], 0x0204)
		// size
		binary.LittleEndian.PutUint32(buf[entryOff+4:], uint32(valInfos[i].size))
		// max_size
		binary.LittleEndian.PutUint32(buf[entryOff+8:], uint32(valInfos[i].size))
		// data_off
		binary.LittleEndian.PutUint32(buf[entryOff+12:], uint32(valInfos[i].off))

		copy(buf[keyTableStart+keyPos:], e.k)
		buf[keyTableStart+keyPos+len(e.k)] = 0
		keyPos += len(e.k) + 1

		copy(buf[dataTableStart+valInfos[i].off:], e.v)
	}

	return buf
}

func TestParseSFO_BasicFields(t *testing.T) {
	raw := buildSFO(t, map[string]string{
		"TITLE_ID": "BCUS98114",
		"APP_VER":  "01.05",
		"TITLE":    "Gran Turismo 5",
	})

	info, err := parseSFO(raw)
	if err != nil {
		t.Fatalf("parseSFO error: %v", err)
	}
	if info.TitleID != "BCUS98114" {
		t.Errorf("TitleID: got %q, want BCUS98114", info.TitleID)
	}
	if info.AppVer != "01.05" {
		t.Errorf("AppVer: got %q, want 01.05", info.AppVer)
	}
	if info.Title != "Gran Turismo 5" {
		t.Errorf("Title: got %q, want Gran Turismo 5", info.Title)
	}
}

func TestParseSFO_MissingTitleID(t *testing.T) {
	raw := buildSFO(t, map[string]string{
		"APP_VER": "01.00",
		"TITLE":   "No ID",
	})

	_, err := parseSFO(raw)
	if err == nil {
		t.Fatal("expected error for missing TITLE_ID, got nil")
	}
}

func TestParseSFO_BadMagic(t *testing.T) {
	raw := buildSFO(t, map[string]string{"TITLE_ID": "BCUS98114"})
	raw[0] = 0xFF

	_, err := parseSFO(raw)
	if err == nil {
		t.Fatal("expected error for bad magic, got nil")
	}
}

func TestParseSFO_TooShort(t *testing.T) {
	_, err := parseSFO([]byte{0x00, 'P', 'S', 'F'})
	if err == nil {
		t.Fatal("expected error for too-short data, got nil")
	}
}

func TestParseSFO_TitleIDOnly(t *testing.T) {
	raw := buildSFO(t, map[string]string{"TITLE_ID": "NPEB00301"})
	info, err := parseSFO(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.TitleID != "NPEB00301" {
		t.Errorf("TitleID: got %q, want NPEB00301", info.TitleID)
	}
	if info.AppVer != "" {
		t.Errorf("AppVer: expected empty, got %q", info.AppVer)
	}
}
