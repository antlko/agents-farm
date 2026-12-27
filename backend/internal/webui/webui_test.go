package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(h http.Handler, method, path string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestServesAppAndAssets(t *testing.T) {
	h := Handler(fstest.MapFS{
		"index.html":      {Data: []byte("<html>app</html>")},
		"assets/a-123.js": {Data: []byte("console.log(1)")},
		"favicon.svg":     {Data: []byte("<svg/>")},
	})
	r := get(h, "GET", "/", nil)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "app") || r.Header().Get("Cache-Control") != "no-cache" || r.Header().Get("ETag") == "" {
		t.Fatalf("index: %d %v", r.Code, r.Header())
	}
	if r2 := get(h, "GET", "/", map[string]string{"If-None-Match": r.Header().Get("ETag")}); r2.Code != 304 {
		t.Fatalf("etag: %d", r2.Code)
	}
	if r := get(h, "GET", "/tasks/127", nil); r.Code != 200 || !strings.Contains(r.Body.String(), "app") {
		t.Fatalf("spa route: %d", r.Code)
	}
	if r := get(h, "GET", "/assets/a-123.js", nil); r.Code != 200 || !strings.Contains(r.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %v", r.Code, r.Header())
	}
	if r := get(h, "GET", "/assets/missing.js", nil); r.Code != 404 {
		t.Fatalf("missing asset must be 404, got %d", r.Code)
	}
	if r := get(h, "GET", "/favicon.svg", nil); r.Code != 200 {
		t.Fatalf("favicon: %d", r.Code)
	}
	for _, p := range []string{"/api/nope", "/dl/x"} {
		if r := get(h, "GET", p, nil); r.Code != 404 {
			t.Fatalf("%s must not fall back to the app: %d", p, r.Code)
		}
	}
	if r := get(h, "POST", "/", nil); r.Code != 405 {
		t.Fatalf("POST: %d", r.Code)
	}
}

func TestMissingBuildIsExplained(t *testing.T) {
	h := Handler(fstest.MapFS{".gitkeep": {}})
	r := get(h, "GET", "/", nil)
	if r.Code != 503 || !strings.Contains(r.Body.String(), "make build") {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	if r := get(h, "GET", "/.gitkeep", nil); r.Code == 200 {
		t.Fatal(".gitkeep must not be served")
	}
}

func TestEmbeddedDistCompiles(t *testing.T) {
	// whatever is embedded (only .gitkeep in a fresh clone), Handler must work
	if r := get(Handler(Dist()), "GET", "/", nil); r.Code != 200 && r.Code != 503 {
		t.Fatalf("%d", r.Code)
	}
}
