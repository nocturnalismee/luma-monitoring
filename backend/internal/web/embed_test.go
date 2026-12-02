package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPlaceholderEmbedded(t *testing.T) {
	f, err := FS()
	if err != nil {
		t.Fatalf("FS: %v", err)
	}
	if _, err := fs.Stat(f, "index.html"); err != nil {
		t.Fatalf("embedded dist/index.html missing: %v", err)
	}
}

func TestServeIndexAtRoot(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}
	if !contains(rec.Body.String(), "LUMA") {
		t.Errorf("body does not look like the placeholder index: %q", rec.Body.String())
	}
}

func TestSPAFallbackForUnknownPath(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/servers/42", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("SPA fallback status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("fallback Cache-Control = %q, want no-cache", got)
	}
}

func TestNonGETRejected(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST / status = %d, want 404", rec.Code)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
