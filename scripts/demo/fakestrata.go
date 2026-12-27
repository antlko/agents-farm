// Command fakestrata is a stand-in for the Strata desktop host of the demo farm
// (scripts/demo.sh): a PC with a 24 GB graphics card and 64 GB of memory and a few
// believable models installed. A copy of test/e2e/fakestrata.go with other data. It serves only the routes farm-llm uses, on 127.0.0.1:<port>:
//
//	GET  /api/native, GET /api/monitor
//	POST /api/native/operations      {"kind":"load","args":{"model":ID,"context":N,"multiple":bool}}
//	                                 (a context above 262144 is refused; above 131072 it is loaded lower and
//	                                 reported as context, with askedContext as asked)
//	POST /api/native/instances/ID/unload
//	GET  /v1/models                  401 (a sharing listener that wants a key)
//
// The model "busy" is refused with 409 and a text. Standard library only. Run:
// go run fakestrata.go PORT
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type model struct {
	id, name string
	ready    bool
	disk     float64
}

var (
	mu        sync.Mutex
	installed = []model{
		{"qwen3-coder-30b-a3b", "Qwen3 Coder 30B A3B", true, 17.3},
		{"devstral-small-24b", "Devstral Small 24B", true, 14.3},
		{"gpt-oss-20b", "GPT-OSS 20B", true, 12.1},
		{"gemma-3-27b", "Gemma 3 27B", true, 16.2},
	}
	loaded []string           // model ids; the instance id is "i-<model>"
	asked  = map[string]int{} // the context each loaded model was asked to load with
	jobs   []map[string]any
	jobSeq int
)

// startJob adds a load job the way the real host does: state running at once,
// finished a moment later.
func startJob(model string, multiple bool, ctx int) map[string]any {
	jobSeq++
	job := map[string]any{"id": fmt.Sprintf("job-%d", jobSeq), "kind": "load", "state": "running", "model": model}
	jobs = append(jobs, job)
	id := job["id"]
	go func() {
		time.Sleep(1500 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		for _, j := range jobs {
			if j["id"] != id {
				continue
			}
			j["state"] = "done"
		}
		asked[model] = ctx
		if multiple {
			loaded = append(loaded, model)
		} else {
			loaded = []string{model}
		}
	}()
	return map[string]any{"id": id, "kind": "load", "state": "running", "model": model}
}

// vramUsed: the weights of what is loaded, plus the cache and the desktop's own share.
func vramUsed() float64 {
	v := 1.6
	for _, id := range loaded {
		for _, m := range installed {
			if m.id == id {
				v += m.disk * 1.1
			}
		}
	}
	return float64(int(v*10)) / 10
}

func name(id string) string {
	for _, m := range installed {
		if m.id == id {
			return m.name
		}
	}
	return id
}

func write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: fakestrata PORT")
		os.Exit(2)
	}
	loaded = []string{"qwen3-coder-30b-a3b"}
	asked["qwen3-coder-30b-a3b"] = 65536
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/native", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		inst := []map[string]any{}
		for _, id := range loaded {
			ctx := 32768
			in := map[string]any{"id": "i-" + id, "apiModelId": id + "-api", "model": id, "label": name(id), "status": "ready"}
			if a := asked[id]; a > 0 {
				ctx = min(a, 131072) // the host may load less than asked
				in["askedContext"] = a
			}
			in["context"] = ctx
			inst = append(inst, in)
		}
		ms := []map[string]any{}
		for _, m := range installed {
			ms = append(ms, map[string]any{"model": m.id, "model_name": m.name, "ready": m.ready, "diskGb": m.disk})
		}
		write(w, 200, map[string]any{"available": true, "instances": inst, "installed": map[string]any{"models": ms}, "jobs": append([]map[string]any{}, jobs...)})
	})
	mux.HandleFunc("GET /api/monitor", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		write(w, 200, map[string]any{"hardware": map[string]any{
			"vramUsedGb": vramUsed(), "vramTotalGb": 24, "ramUsedGb": 21.4 + 0.5*float64(len(loaded)), "ramTotalGb": 64}})
	})
	mux.HandleFunc("POST /api/native/operations", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Kind string `json:"kind"`
			Args struct {
				Model    string `json:"model"`
				Context  int    `json:"context"`
				Multiple bool   `json:"multiple"`
			} `json:"args"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Kind != "load" {
			write(w, 400, map[string]any{"error": "unknown operation"})
			return
		}
		mu.Lock()
		defer mu.Unlock()
		ok := false
		for _, m := range installed {
			ok = ok || (m.id == req.Args.Model && m.ready)
		}
		if !ok {
			write(w, 400, map[string]any{"error": "that model is not installed"})
			return
		}
		if req.Args.Context > 262144 {
			write(w, 400, map[string]any{"error": "context must be at most 262144"})
			return
		}
		for _, id := range loaded {
			if id == req.Args.Model { // "already ready": the context is not looked at
				write(w, 202, map[string]any{"id": "job-noop", "state": "done"})
				return
			}
		}
		write(w, 202, startJob(req.Args.Model, req.Args.Multiple, req.Args.Context))
	})
	mux.HandleFunc("POST /api/native/instances/{id}/unload", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.PathValue("id"), "i-")
		mu.Lock()
		defer mu.Unlock()
		for i, l := range loaded {
			if l == id {
				loaded = append(loaded[:i], loaded[i+1:]...)
				delete(asked, id)
				write(w, 202, map[string]any{"ok": true})
				return
			}
		}
		write(w, 404, map[string]any{"error": "no such instance"})
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) { write(w, 401, map[string]any{"error": "key needed"}) })
	ln, err := net.Listen("tcp4", "127.0.0.1:"+os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	http.Serve(ln, mux)
}
