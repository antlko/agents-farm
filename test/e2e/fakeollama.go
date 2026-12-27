// Command fakeollama is a stand-in for a local model server other than Strata, for
// scenario 29 of scripts/e2e.sh. On 127.0.0.1:<port> it is either
//
//	fakeollama PORT          Ollama (also GET /v1/models): GET /api/tags, GET /api/ps, POST /api/generate
//	                         ({"model":NAME,"keep_alive":-1 loads (after a pause), 0 unloads}) and POST /api/create
//	                         ({"model":NEW,"from":NAME,"parameters":{"num_ctx":N},"stream":false}: a copy that is a model
//	                         of its own, with that context)
//	                         POST /api/show ({"model":NAME}: the reasoning levels of a model: "hf.co/org/m:Q4" lists low,
//	                         medium and high, "llama3.1:8b" has no thinking key at all)
//	fakeollama PORT openai   a plain OpenAI-compatible server: GET /v1/models only
//
// Ollama also lists a cloud model (remote_host), which must not be offered. Standard
// library only. Run: go run fakeollama.go PORT [openai]
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

var (
	mu        sync.Mutex
	installed = []string{"llama3.1:8b", "hf.co/org/m:Q4"}
	loaded    []string
	numCtx    = map[string]int{} // the num_ctx of a model made by /api/create
)

func write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func main() {
	if len(os.Args) < 2 || len(os.Args) > 3 {
		fmt.Fprintln(os.Stderr, "usage: fakeollama PORT [openai]")
		os.Exit(2)
	}
	mux := http.NewServeMux()
	// both kinds serve the OpenAI-compatible list (Ollama does too): the node's sharing check reads it
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		data := []map[string]any{}
		for _, id := range installed {
			data = append(data, map[string]any{"id": id, "object": "model", "owned_by": "e2e"})
		}
		write(w, 200, map[string]any{"object": "list", "data": data})
	})
	if !(len(os.Args) == 3 && os.Args[2] == "openai") {
		mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
			ms := []map[string]any{}
			for _, n := range installed {
				ms = append(ms, map[string]any{"name": n, "model": n, "size": 4920000000})
			}
			ms = append(ms, map[string]any{"name": "gpt-oss:cloud", "model": "gpt-oss:cloud", "remote_model": "gpt-oss:120b", "remote_host": "https://ollama.com:443", "size": 384})
			write(w, 200, map[string]any{"models": ms})
		})
		mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Model string `json:"model"`
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model == "" {
				write(w, 400, map[string]any{"error": "bad request"})
				return
			}
			doc := map[string]any{"capabilities": []string{"completion"}}
			if req.Model == "hf.co/org/m:Q4" {
				doc["capabilities"] = []string{"completion", "thinking"}
				doc["thinking"] = map[string]any{"values": []any{"low", "medium", "high"}, "default": "medium"}
			}
			write(w, 200, doc)
		})
		mux.HandleFunc("GET /api/ps", func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			ms := []map[string]any{}
			for _, n := range loaded {
				ctx := 4096
				if c := numCtx[n]; c > 0 {
					ctx = c
				}
				ms = append(ms, map[string]any{"name": n, "model": n, "size": 6000000000, "size_vram": 5000000000, "context_length": ctx})
			}
			write(w, 200, map[string]any{"models": ms})
		})
		mux.HandleFunc("POST /api/create", func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Model      string         `json:"model"`
				From       string         `json:"from"`
				Parameters map[string]int `json:"parameters"`
				Stream     bool           `json:"stream"`
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model == "" || req.From == "" || req.Stream {
				write(w, 400, map[string]any{"error": "bad request"})
				return
			}
			mu.Lock()
			defer mu.Unlock()
			ok := false
			for _, n := range installed {
				ok = ok || n == req.From
			}
			if !ok {
				write(w, 404, map[string]any{"error": "model '" + req.From + "' not found"})
				return
			}
			have := false
			for _, n := range installed {
				have = have || n == req.Model
			}
			if !have {
				installed = append(installed, req.Model)
			}
			numCtx[req.Model] = req.Parameters["num_ctx"]
			write(w, 200, map[string]any{"status": "success"})
		})
		mux.HandleFunc("POST /api/generate", func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Model     string `json:"model"`
				KeepAlive int    `json:"keep_alive"`
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model == "" {
				write(w, 400, map[string]any{"error": "bad request"})
				return
			}
			if req.KeepAlive == 0 { // unload
				mu.Lock()
				var keep []string
				for _, n := range loaded {
					if n != req.Model {
						keep = append(keep, n)
					}
				}
				loaded = keep
				mu.Unlock()
				write(w, 200, map[string]any{"model": req.Model, "done": true, "done_reason": "unload"})
				return
			}
			ok := false
			for _, n := range installed {
				ok = ok || n == req.Model
			}
			if !ok {
				write(w, 404, map[string]any{"error": "model '" + req.Model + "' not found"})
				return
			}
			time.Sleep(1500 * time.Millisecond) // a real preload blocks until the model is in memory
			mu.Lock()
			already := false
			for _, n := range loaded {
				already = already || n == req.Model
			}
			if !already {
				loaded = append(loaded, req.Model)
			}
			mu.Unlock()
			write(w, 200, map[string]any{"model": req.Model, "done": true, "done_reason": "load"})
		})
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:"+os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	http.Serve(ln, mux)
}
