// Command fakegit is the git host of the demo farm (scripts/demo.sh). It plays a small
// self-hosted GitLab at a neutral name (git.acme.internal): real git over HTTP for the
// bare repositories under ROOT (git http-backend, push allowed), and the few GitLab API
// routes the farm uses: the token's user, one project, the project list and merge requests.
//
// The farm's server (in Docker) reaches it by the name through an extra host; the workers
// reach it through the HTTP proxy variables, because this program also answers
// proxy-style requests (the full address in the request line). Standard library only.
//
//	go run fakegit.go ROOT PORT NAME
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/cgi"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type mr struct {
	IID     int    `json:"iid"`
	Source  string `json:"source_branch"`
	Target  string `json:"target_branch"`
	Title   string `json:"title"`
	Desc    string `json:"description"`
	State   string `json:"state"`
	WebURL  string `json:"web_url"`
	project string
}

var (
	mu  sync.Mutex
	mrs []*mr
)

func write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: fakegit ROOT PORT NAME")
		os.Exit(2)
	}
	root, port, name := os.Args[1], os.Args[2], os.Args[3]
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "git not found:", err)
		os.Exit(1)
	}
	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	base := "http://" + name
	if port != "80" {
		base += ":" + port
	}
	proj := func(p string) map[string]any {
		return map[string]any{"path_with_namespace": p, "web_url": base + "/" + p, "default_branch": "main", "visibility": "private",
			"archived": false, "namespace": map[string]any{"full_path": filepath.Dir(p)},
			"permissions": map[string]any{"project_access": map[string]any{"access_level": 40}}}
	}
	repos := func() []string {
		var list []string
		filepath.Walk(root, func(p string, i os.FileInfo, err error) error {
			if err == nil && i.IsDir() && strings.HasSuffix(p, ".git") {
				rel, _ := filepath.Rel(root, p)
				list = append(list, strings.TrimSuffix(rel, ".git"))
				return filepath.SkipDir
			}
			return nil
		})
		sort.Strings(list)
		return list
	}
	git := &cgi.Handler{Path: backend, Root: "", Dir: root, Env: []string{
		"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.receivepack", "GIT_CONFIG_VALUE_0=true", "REMOTE_USER=demo-bot"}}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.EscapedPath()
		switch {
		case p == "/api/v4/user":
			write(w, 200, map[string]any{"username": "demo-bot", "name": "Demo Bot"})
		case p == "/api/v4/projects" && r.Method == "GET":
			list := []map[string]any{}
			for _, x := range repos() {
				list = append(list, proj(x))
			}
			write(w, 200, list)
		case strings.HasPrefix(p, "/api/v4/projects/"):
			rest := strings.TrimPrefix(p, "/api/v4/projects/")
			pp, sub, _ := strings.Cut(rest, "/")
			path, _ := url.PathUnescape(pp)
			if _, err := os.Stat(filepath.Join(root, path+".git")); err != nil {
				write(w, 404, map[string]any{"message": "404 Project Not Found"})
				return
			}
			switch {
			case sub == "" && r.Method == "GET":
				write(w, 200, proj(path))
			case sub == "merge_requests" && r.Method == "POST":
				var in struct{ Source, Target, Title, Description string }
				var raw map[string]string
				json.NewDecoder(r.Body).Decode(&raw)
				in.Source, in.Target, in.Title, in.Description = raw["source_branch"], raw["target_branch"], raw["title"], raw["description"]
				mu.Lock()
				defer mu.Unlock()
				for _, m := range mrs {
					if m.project == path && m.Source == in.Source && m.State == "opened" {
						write(w, 409, map[string]any{"message": []string{"Another open merge request already exists for this source branch"}})
						return
					}
				}
				n := 1
				for _, m := range mrs {
					if m.project == path {
						n++
					}
				}
				m := &mr{IID: n, Source: in.Source, Target: in.Target, Title: in.Title, Desc: in.Description, State: "opened", project: path,
					WebURL: fmt.Sprintf("%s/%s/-/merge_requests/%d", base, path, n)}
				mrs = append(mrs, m)
				write(w, 201, m)
			case sub == "merge_requests" && r.Method == "GET":
				mu.Lock()
				defer mu.Unlock()
				list := []*mr{}
				for _, m := range mrs {
					if m.project == path && m.Source == r.URL.Query().Get("source_branch") {
						list = append(list, m)
					}
				}
				write(w, 200, list)
			default:
				write(w, 404, map[string]any{"message": "404 Not found"})
			}
		case strings.Contains(p, "/-/merge_requests/"):
			mu.Lock()
			defer mu.Unlock()
			for _, m := range mrs {
				if m.WebURL == base+p || strings.HasSuffix(m.WebURL, p) {
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					fmt.Fprintf(w, "<h1>%s</h1><p>%s into %s</p><pre>%s</pre>", m.Title, m.Source, m.Target, m.Desc)
					return
				}
			}
			http.NotFound(w, r)
		case strings.Contains(p, ".git/") || strings.HasSuffix(p, ".git"):
			git.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
	ln, err := net.Listen("tcp4", "127.0.0.1:"+port)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	http.Serve(ln, h)
}
