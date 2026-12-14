package releasecheck

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type catalogEntry struct {
	ID          int64  `json:"id"`
	Alt         string `json:"a"`
	Pack        string `json:"p"`
	PackTitle   string `json:"t"`
	Description string `json:"d"`
}

func decodeCatalog(t *testing.T, gz []byte) []catalogEntry {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatalf("catalog gzip: %v", err)
	}
	defer zr.Close()
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("catalog read: %v", err)
	}
	var entries []catalogEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("catalog json: %v", err)
	}
	return entries
}

func TestEmojiCatalogStaysOutOfMainBinary(t *testing.T) {
	root := repoRoot(t)
	gz, err := os.ReadFile(filepath.Join(root, "internal", "rich", "emoji_catalog.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(filepath.Join(root, "internal", "webapp", "static", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	avatar, err := os.ReadFile(filepath.Join(root, "internal", "bot", "assets", "avatar.png"))
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	mainBin := filepath.Join(out, "bot")
	pickerBin := filepath.Join(out, "emoji-pick")
	goBuild(t, root, mainBin, "./cmd/bot")
	goBuild(t, root, pickerBin, "./cmd/emoji-pick")
	mainData, err := os.ReadFile(mainBin)
	if err != nil {
		t.Fatal(err)
	}
	pickerData, err := os.ReadFile(pickerBin)
	if err != nil {
		t.Fatal(err)
	}
	if Contains(mainData, gz) {
		t.Logf("catalog-in-main: LEAKED")
		t.Fatal("emoji catalog embedded into main binary")
	}
	t.Logf("catalog-in-main: absent")
	if !Contains(pickerData, gz) {
		t.Logf("catalog-in-picker: MISSING")
		t.Fatal("emoji catalog missing from emoji-pick binary")
	}
	t.Logf("catalog-in-picker: present")
	sourceEntries := decodeCatalog(t, gz)
	if len(sourceEntries) == 0 {
		t.Fatal("source catalog is empty")
	}
	ids := make(map[int64]bool, len(sourceEntries))
	for _, e := range sourceEntries {
		if e.Description == "" {
			t.Fatalf("catalog entry %d has empty description", e.ID)
		}
		if e.ID == 0 {
			t.Fatal("catalog entry with zero id")
		}
		if ids[e.ID] {
			t.Fatalf("duplicate catalog id %d", e.ID)
		}
		ids[e.ID] = true
	}
	offset := bytes.Index(pickerData, gz)
	zr, err := gzip.NewReader(bytes.NewReader(pickerData[offset : offset+len(gz)]))
	if err != nil {
		t.Fatalf("embedded catalog gzip: %v", err)
	}
	embeddedRaw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("embedded catalog read: %v", err)
	}
	zr.Close()
	zr2, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	sourceRaw, err := io.ReadAll(zr2)
	if err != nil {
		t.Fatal(err)
	}
	zr2.Close()
	if !bytes.Equal(embeddedRaw, sourceRaw) {
		t.Logf("catalog-content-match: MISMATCH")
		t.Fatal("embedded catalog JSON differs from source")
	}
	t.Logf("catalog-content-match: identical")
	if !Contains(mainData, html) {
		t.Logf("miniapp-html-in-main: MISSING")
		t.Fatal("mini app html missing from main binary")
	}
	t.Logf("miniapp-html-in-main: present")
	if !Contains(mainData, avatar) {
		t.Logf("avatar-in-main: MISSING")
		t.Fatal("avatar missing from main binary")
	}
	t.Logf("avatar-in-main: present")
}
