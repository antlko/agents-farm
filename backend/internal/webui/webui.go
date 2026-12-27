// Package webui serves the embedded React dashboard (single-page app).
// dist/ holds only .gitkeep until `make build` copies the Vite output there;
// the handler then explains how to build it instead of failing.
package webui

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

// Dist returns the embedded dist directory.
func Dist() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}

const missingPage = `<!doctype html><meta charset="utf-8"><title>Farm</title>
<body style="font:16px system-ui;max-width:40rem;margin:4rem auto;padding:0 1rem">
<h1>The dashboard is not built</h1>
<p>This server was compiled without the web interface.</p>
<p>Run <code>make build</code> and start the server again. For development run <code>make dev</code> and open <code>http://localhost:5173</code>.</p>`

// Handler serves files from fsys with SPA fallback to index.html. /api/ and
// /dl/ never fall back to the SPA: they answer 404.
func Handler(fsys fs.FS) http.Handler {
	index, indexErr := fs.ReadFile(fsys, "index.html")
	etag := ""
	if indexErr == nil {
		sum := sha256.Sum256(index)
		etag = `"` + hex.EncodeToString(sum[:8]) + `"`
	}
	files := http.FileServerFS(fsys)
	serveIndex := func(w http.ResponseWriter, r *http.Request) {
		if indexErr != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(missingPage))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(index)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := path.Clean("/" + r.URL.Path)
		if strings.HasPrefix(p, "/api/") || p == "/api" || strings.HasPrefix(p, "/dl/") || p == "/dl" {
			http.NotFound(w, r)
			return
		}
		if p == "/" || p == "/index.html" {
			serveIndex(w, r)
			return
		}
		name := strings.TrimPrefix(p, "/")
		if st, err := fs.Stat(fsys, name); err == nil && !st.IsDir() && name != ".gitkeep" {
			if strings.HasPrefix(p, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(p, "/assets/") || path.Ext(p) != "" {
			http.NotFound(w, r) // a missing asset is a real 404, not the app
			return
		}
		serveIndex(w, r)
	})
}
