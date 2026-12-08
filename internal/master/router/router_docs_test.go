package router

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/config"
)

func TestSetupRouterDocsStatic(t *testing.T) {
	tmp := t.TempDir()
	for _, dir := range []string{
		tmp,
		filepath.Join(tmp, "console"),
		filepath.Join(tmp, "docs", "user"),
		filepath.Join(tmp, "docs", "assets"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, "index.html"), []byte("root"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "console", "index.html"), []byte("console"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "docs", "index.html"), []byte("docs-home"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "docs", "user", "index.html"), []byte("docs-user"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "docs", "assets", "style.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	eng := SetupRouter(&config.Config{HTMLPath: tmp})

	req := httptest.NewRequest(http.MethodGet, "/docs", nil)
	rec := httptest.NewRecorder()
	eng.ServeHTTP(rec, req)
	if rec.Code != http.StatusMovedPermanently && rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("GET /docs status = %d, want redirect", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/docs/", nil)
	rec = httptest.NewRecorder()
	eng.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "docs-home" {
		t.Fatalf("GET /docs/ = (%d, %q)", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/docs/user/index.html", nil)
	rec = httptest.NewRecorder()
	eng.ServeHTTP(rec, req)
	if rec.Code != http.StatusMovedPermanently && rec.Code != http.StatusOK {
		t.Fatalf("GET /docs/user/index.html = %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/docs/user/", nil)
	rec = httptest.NewRecorder()
	eng.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "docs-user" {
		t.Fatalf("GET /docs/user/ = (%d, %q)", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/docs/assets/style.css", nil)
	rec = httptest.NewRecorder()
	eng.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "body{}" {
		t.Fatalf("GET /docs/assets/style.css = (%d, %q)", rec.Code, rec.Body.String())
	}
}
