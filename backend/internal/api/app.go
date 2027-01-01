// Package api serves the dashboard API (spec 6.1-6.5), the public routes
// (/healthz, /install.sh, /dl/*) and assembles the whole HTTP handler,
// including the node API and the embedded SPA.
package api

import (
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agent-farm/internal/actions"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/auth"
	"agent-farm/internal/config"
	"agent-farm/internal/crypt"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/events"
	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/github"
	"agent-farm/internal/gitlab"
	"agent-farm/internal/httpx"
	"agent-farm/internal/llmapi"
	"agent-farm/internal/nodeapi"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

//go:embed install.ps1
var installPS1Script string

//go:embed install-llm.sh
var installLLMShScript string

//go:embed install.sh
var installScript string

// App holds everything the handlers need.
type App struct {
	Cfg     config.Config
	St      *store.Store
	F       *flow.Flow
	D       *dispatch.Dispatcher
	Files   *files.Store
	Box     *crypt.Box
	Hub     *events.Hub
	Auth    *auth.Auth
	GH      *github.Client
	GL      *gitlab.Client
	HTTP    *http.Client // repository checks
	Web     http.Handler
	Version string

	login   *auth.Limiter // per client address + email (or setup/password)
	loginIP *auth.Limiter // per client address, any email
	hashing *auth.Gate    // global cap on concurrent password hashes
	node    *nodeapi.API
	llm     *llmapi.API
}

// New wires the app. web is the SPA handler (webui.Handler).
func New(cfg config.Config, st *store.Store, f *flow.Flow, fs *files.Store, box *crypt.Box, hub *events.Hub, web http.Handler, version string) *App {
	a := &App{Cfg: cfg, St: st, F: f, D: dispatch.New(f), Files: fs, Box: box, Hub: hub, Web: web, Version: version,
		Auth:    &auth.Auth{St: st, Now: f.Now, Secure: cfg.Secure()},
		GH:      github.New(cfg.GitHubAPIURL),
		GL:      gitlab.New(),
		HTTP:    &http.Client{Timeout: 10 * time.Second},
		login:   auth.NewLimiter(dto.LoginPerMinute),
		loginIP: auth.NewLimiter(dto.LoginPerMinute * 3),
		hashing: auth.NewGate(4),
	}
	a.node = &nodeapi.API{F: f, D: a.D, St: st, Files: fs, Box: box, Hub: hub, Cfg: cfg, Creds: a.repoCredentials}
	a.llm = &llmapi.API{St: st, Hub: hub, Now: f.Now}
	f.OpenPR = a.openPR
	f.KnownFor = a.prKnown
	// the project functions are the registry in package actions; flow and prompt
	// reach it only through this function value
	f.ActionPrompt = actions.Lookup
	return a
}

type kind int

const (
	kindPublic kind = iota
	kindSession
)

// Route is one dashboard or public route.
type Route struct {
	Pattern string
	Kind    string // "public" or "session"
	h       http.HandlerFunc
}

type sessionHandler func(w http.ResponseWriter, r *http.Request, u store.User, token string)

// Routes lists every non-node route with its auth kind.
func (a *App) Routes() []Route {
	routes := a.coreRoutes()
	// Round 1 route groups, each in its own file so two developers do not
	// edit this one. They return no routes until their contract fills them in.
	routes = append(routes, a.artifactRoutes()...)
	routes = append(routes, a.gitAccountRoutes()...)
	routes = append(routes, a.skillRoutes()...)
	// Round 2 route groups: hook files, empty until contract S2 fills them in.
	routes = append(routes, a.memoryRoutes()...)
	routes = append(routes, a.agentRoutes()...)
	routes = append(routes, a.actionRoutes()...)
	routes = append(routes, a.cacheRoutes()...)
	routes = append(routes, a.storageRoutes()...)
	routes = append(routes, a.modelRoutes()...)
	routes = append(routes, a.promptRoutes()...)
	// Round 3 route groups: hook files, empty until contracts B1 and B2 fill them in.
	routes = append(routes, a.textRoutes()...)
	routes = append(routes, a.farmFileRoutes()...)
	// Round 5: services of projects and workers (services.go)
	routes = append(routes, a.serviceRoutes()...)
	// LLM nodes: dashboard routes and the installer (llm.go)
	routes = append(routes, a.llmRoutes()...)
	// commit author profiles and the pull request text (commitauthors.go)
	routes = append(routes, a.commitAuthorRoutes()...)
	return routes
}

// sessionRoute makes a session-protected route for the hook files
// (artifacts.go, gitaccounts.go, skills.go).
func (a *App) sessionRoute(pattern string, h http.HandlerFunc) Route {
	return Route{pattern, "session", a.session(func(w http.ResponseWriter, r *http.Request, _ store.User, _ string) { h(w, r) })}
}

func (a *App) coreRoutes() []Route {
	pub := func(p string, h http.HandlerFunc) Route { return Route{p, "public", a.public(h)} }
	ses := func(p string, h sessionHandler) Route { return Route{p, "session", a.session(h)} }
	plain := func(h func(http.ResponseWriter, *http.Request)) sessionHandler {
		return func(w http.ResponseWriter, r *http.Request, _ store.User, _ string) { h(w, r) }
	}
	userOf := func(h func(http.ResponseWriter, *http.Request, store.User)) sessionHandler {
		return func(w http.ResponseWriter, r *http.Request, u store.User, _ string) { h(w, r, u) }
	}
	return []Route{
		pub("GET /healthz", a.healthz),
		pub("GET "+"/install.sh", a.installSH),
		pub("GET /install.ps1", a.installPS1),
		pub("GET "+protocol.PathInstallLLMSh, a.installLLMSh),
		pub("GET /dl/{file}", a.download),
		pub("GET /api/session", a.getSession),
		pub("POST /api/setup", a.setup),
		pub("POST /api/login", a.loginH),
		pub("POST /api/logout", a.logout),
		ses("POST /api/account/password", a.changePassword),
		ses("GET /api/events", plain(a.Hub.Handler())),

		ses("GET /api/overview", plain(a.overview)),
		ses("POST /api/alerts/read", plain(a.markAlertsRead)),
		ses("GET /api/tasks", plain(a.listTasks)),
		ses("POST /api/tasks", userOf(a.createTask)),
		ses("POST /api/tasks/preview", plain(a.previewTask)),
		ses("GET /api/tasks/{id}", plain(a.getTask)),
		ses("POST /api/tasks/{id}/approve", plain(a.approve)),
		ses("POST /api/tasks/{id}/retry", plain(a.retry)),
		ses("POST /api/tasks/{id}/cancel", plain(a.taskAction(a.F.Cancel))),
		ses("POST /api/tasks/{id}/try-again", plain(a.tryAgain)),
		ses("POST /api/tasks/{id}/send-back", plain(a.taskText(a.F.SendBack))),
		ses("POST /api/tasks/{id}/answer", plain(a.answer)),
		ses("POST /api/tasks/{id}/worker-lost", plain(a.workerLost)),
		ses("GET /api/tasks/{id}/diff", plain(a.taskDiff)),
		ses("GET /api/tasks/{id}/patch", plain(a.taskPatch)),
		ses("GET /api/tasks/{id}/steps/{step_id}/log", plain(a.stepLog)),
		ses("GET /api/tasks/{id}/steps/{step_id}/log-times", plain(a.logTimes)),

		ses("GET /api/projects", plain(a.listProjects)),
		ses("POST /api/projects", plain(a.createProject)),
		ses("GET /api/projects/{id}", plain(a.getProject)),
		ses("PATCH /api/projects/{id}", plain(a.patchProject)),
		ses("DELETE /api/projects/{id}", plain(a.archiveProject)),
		ses("POST /api/projects/{id}/repositories", plain(a.addRepository)),
		ses("PATCH /api/projects/{id}/repositories/{rid}", plain(a.patchRepository)),
		ses("DELETE /api/projects/{id}/repositories/{rid}", plain(a.deleteRepository)),
		ses("POST /api/repositories/check", plain(a.checkRepository)),
		ses("PUT /api/projects/{id}/secrets/{name}", plain(a.putSecret)),
		ses("DELETE /api/projects/{id}/secrets/{name}", plain(a.deleteSecret)),
		ses("GET /api/projects/{id}/secret-log", plain(a.secretLog)),

		ses("GET /api/pipelines", plain(a.listPipelines)),
		ses("POST /api/pipelines", plain(a.createPipeline)),
		ses("POST /api/pipelines/validate", plain(a.validatePipeline)),
		ses("POST /api/pipelines/edit", plain(a.editPipeline)),
		ses("GET /api/pipelines/{id}", plain(a.getPipeline)),
		ses("PUT /api/pipelines/{id}", plain(a.updatePipeline)),
		ses("DELETE /api/pipelines/{id}", plain(a.deletePipeline)),

		ses("GET /api/workers", plain(a.listWorkers)),
		ses("GET /api/workers/{id}", plain(a.getWorker)),
		ses("PATCH /api/workers/{id}", plain(a.patchWorker)),
		ses("POST /api/workers/{id}/pause", plain(a.pauseWorker(true))),
		ses("POST /api/workers/{id}/resume", plain(a.pauseWorker(false))),
		ses("DELETE /api/workers/{id}", plain(a.removeWorker)),
		ses("POST /api/workers/{id}/local-models", plain(a.addWorkerLocalModel)),
		ses("DELETE /api/workers/{id}/local-models/{profile}", plain(a.removeWorkerLocalModel)),
		ses("DELETE /api/workers/{id}/instructions/{instruction}", plain(a.cancelWorkerInstruction)),
		ses("POST /api/worker-tokens", plain(a.createWorkerToken)),
		ses("GET /api/worker-tokens/{id}", plain(a.getWorkerToken)),
	}
}

// NodePatterns lists the node API routes (they accept only a node key).
func (a *App) NodePatterns() []string { return a.node.Patterns() }

// Handler is the complete HTTP handler of the server.
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, r := range a.Routes() {
		mux.HandleFunc(r.Pattern, r.h)
	}
	a.node.Mount(mux)
	a.llm.Mount(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Err(w, dto.ErrNotFound, "There is no such API call.", nil)
	})
	mux.Handle("/", a.Web)
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; "+
			"font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// originOK enforces Origin == PUBLIC_URL on every non-GET request.
func (a *App) originOK(w http.ResponseWriter, r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if r.Header.Get("Origin") == a.Cfg.PublicURL {
		return true
	}
	httpx.Err(w, dto.ErrBadOrigin, "This request did not come from the dashboard at "+a.Cfg.PublicURL+". Open the dashboard at that address.", nil)
	return false
}

func (a *App) public(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.originOK(w, r) {
			return
		}
		h(w, r)
	}
}

// session wraps a handler: Origin check, then a valid session cookie. A node
// key is never accepted here.
func (a *App) session(h sessionHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.originOK(w, r) {
			return
		}
		u, tok, ok := a.Auth.FromRequest(r)
		if !ok {
			httpx.Err(w, dto.ErrUnauthorized, "Sign in to continue.", nil)
			return
		}
		h(w, r, u, tok)
	}
}

func (a *App) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := a.St.Pool().Ping(ctx); err != nil {
		http.Error(w, "database unreachable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

// installLLMSh is the Linux and macOS installer of the model machine program.
func (a *App) installLLMSh(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(strings.ReplaceAll(installLLMShScript, "__PUBLIC_URL__", a.Cfg.PublicURL)))
}

func (a *App) installSH(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(strings.ReplaceAll(installScript, "__PUBLIC_URL__", a.Cfg.PublicURL)))
}

// installPS1 is the Windows installer: it prepares WSL2 and then runs install.sh there.
func (a *App) installPS1(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(strings.ReplaceAll(installPS1Script, "__PUBLIC_URL__", a.Cfg.PublicURL)))
}

var dlName = regexp.MustCompile(`^(farm-node-(linux|darwin)-(amd64|arm64)|farm-llm-windows-amd64\.exe|farm-llm-(linux|darwin)-(amd64|arm64)|SHA256SUMS)$`)

func (a *App) download(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if !dlName.MatchString(name) {
		httpx.Err(w, dto.ErrNotFound, "There is no such download.", nil)
		return
	}
	p := filepath.Join(a.Cfg.NodeBinariesDir, name)
	f, err := os.Open(p)
	if err != nil {
		httpx.Err(w, dto.ErrNotFound, fmt.Sprintf("%s is not available on this server. Rebuild the server image (make node-dist).", name), nil)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		httpx.Err(w, dto.ErrNotFound, "There is no such download.", nil)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, name, st.ModTime(), f)
}
