// Package web serves the embedded frontend build (FRONTEND.md 9, T-004).
// The repo keeps a placeholder dist/index.html so go build succeeds before
// the real frontend is built; Docker copies the Vite output over it.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
	"sync"
)

//go:embed all:dist
var distFS embed.FS

var (
	subOnce sync.Once
	subFS   fs.FS
	subErr  error
)

// FS returns the embedded dist tree rooted at the dist/ directory.
func FS() (fs.FS, error) {
	subOnce.Do(func() {
		subFS, subErr = fs.Sub(distFS, "dist")
	})
	return subFS, subErr
}

// Handler serves static files from the embedded dist with an SPA fallback:
// GET/HEAD requests that match no file return index.html (200) so client-side
// routes work. Cache-Control: no-cache for index.html, immutable for
// /assets/* (FRONTEND.md 9). Paths under /api, /v2, /agent and /healthz are
// never handled here — callers must route those first.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		f, err := FS()
		if err != nil {
			http.Error(w, "frontend assets unavailable", http.StatusInternalServerError)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if file, err := f.Open(p); err == nil {
			if st, statErr := file.Stat(); statErr == nil && !st.IsDir() {
				file.Close()
				cacheFor(w, p)
				http.ServeFileFS(w, r, f, p)
				return
			}
			file.Close()
		}
		// SPA fallback: serve index.html for unmatched non-file paths.
		cacheFor(w, "index.html")
		http.ServeFileFS(w, r, f, "index.html")
	})
}

// cacheFor sets caching headers: hashed assets are immutable, everything
// else (notably index.html) is revalidated on every request.
func cacheFor(w http.ResponseWriter, p string) {
	if strings.HasPrefix(p, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
}
