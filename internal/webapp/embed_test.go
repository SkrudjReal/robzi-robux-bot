package webapp

import (
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

var allowedStatic = map[string]bool{"index.html": true}

func TestEmbeddedStaticAllowedSet(t *testing.T) {
	names, err := fs.Glob(staticFS, "static/*")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no embedded static files")
	}
	for _, name := range names {
		base := filepath.Base(name)
		if !allowedStatic[base] {
			t.Logf("embedded %s: NOT-ALLOWED", base)
			t.Fatalf("file %s embedded but not in allowed set", base)
		}
		t.Logf("embedded %s: allowed", base)
	}
	entries, err := os.ReadDir("static")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if !allowedStatic[entry.Name()] {
			t.Logf("static-dir %s: NOT-ALLOWED", entry.Name())
			t.Fatalf("unexpected file %s next to embedded static", entry.Name())
		}
	}
	embedded, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join("static", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if string(embedded) != string(source) {
		t.Logf("embedded index.html: MISMATCH")
		t.Fatal("embedded html differs from source")
	}
	t.Logf("embedded index.html: identical")
}

func TestMiniAppServesExpectedHTML(t *testing.T) {
	srv, err := NewServer(Dependencies{
		Addr:   "127.0.0.1:0",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join("static", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/webapp/", nil)
	srv.httpServer.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /webapp/ returned %d", rec.Code)
	}
	if rec.Body.String() != string(source) {
		t.Fatalf("GET /webapp/ body differs from source html")
	}
	t.Logf("miniapp /webapp/: expected-html")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/webapp", nil)
	srv.httpServer.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/webapp/" {
		t.Fatalf("GET /webapp returned %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	t.Logf("miniapp /webapp: redirect-to-slash")
}
