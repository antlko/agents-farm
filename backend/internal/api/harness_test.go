package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"agent-farm/internal/api"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/config"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/testkit"
	"agent-farm/internal/webui"
)

const setupCode = "setup-code-123"

type env struct {
	t    *testing.T
	k    *testkit.Kit
	app  *api.App
	srv  *httptest.Server
	web  *http.Client // the browser: keeps the session cookie
	gh   *fakeGitHub
	dl   string // NODE_BINARIES_DIR
	pass string
}

type fakeGitHub struct {
	srv   *httptest.Server
	calls []string
	auth  []string
}

func newEnv(t *testing.T) *env { return newEnvWith(t, nil) }

// newEnvWith lets a test adjust the config first.
func newEnvWith(t *testing.T, tweak func(*config.Config)) *env {
	t.Helper()
	k := testkit.New(t)
	e := &env{t: t, k: k, dl: t.TempDir(), pass: "a-long-enough-password"}
	gh := &fakeGitHub{}
	gh.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gh.calls = append(gh.calls, r.Method+" "+r.URL.Path+" "+string(body))
		gh.auth = append(gh.auth, r.Header.Get("Authorization"))
		if r.Method == "POST" && r.URL.Path == "/repos/acme/payments/pulls" {
			w.WriteHeader(201)
			fmt.Fprint(w, `{"html_url":"https://github.com/acme/payments/pull/84"}`)
			return
		}
		w.WriteHeader(404)
	}))
	t.Cleanup(gh.srv.Close)
	e.gh = gh
	var handler http.Handler
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(e.srv.Close)
	cfg := config.Config{PublicURL: e.srv.URL, AdminSetupToken: config.Secret(setupCode), Lease: k.Set.Lease, Undo: k.Set.Undo,
		SlotCPUs: 2, SlotMemoryMB: 4096, NodeBinariesDir: e.dl, GitHubAPIURL: gh.srv.URL, CommitName: "Agent Farm", CommitEmail: "agent-farm@localhost"}
	if tweak != nil {
		tweak(&cfg)
	}
	e.app = api.New(cfg, k.St, k.F, k.Files, k.Box, k.Hub, webui.Handler(fstest.MapFS{"index.html": {Data: []byte("<html>spa</html>")}}), "test")
	handler = e.app.Handler()
	seeds, order := map[string]string{}, []string{}
	for _, sd := range pipeline.Seeds() {
		seeds[sd.Name] = sd.YAML
		order = append(order, sd.Name)
	}
	_, err := k.St.SeedPipelines(k.Ctx, seeds, order, k.Clock.Now())
	k.Must(err)
	jar, _ := cookiejar.New(nil)
	e.web = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return e
}

type resp struct {
	*http.Response
	Body []byte
}

func (r resp) JSON(v any) {
	if err := json.Unmarshal(r.Body, v); err != nil {
		panic(fmt.Sprintf("bad json %q: %v", r.Body, err))
	}
}

func (e *env) req(c *http.Client, method, path string, body any, hdr map[string]string) resp {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	case string:
		rd = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	rq, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if method != "GET" && method != "HEAD" {
		rq.Header.Set("Origin", e.srv.URL)
	}
	for k, v := range hdr {
		if v == "" {
			rq.Header.Del(k)
		} else {
			rq.Header.Set(k, v)
		}
	}
	res, err := c.Do(rq)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res, b}
}

// browser calls as the signed-in (cookie) client.
func (e *env) browser(method, path string, body any) resp {
	return e.req(e.web, method, path, body, nil)
}

func (e *env) mustStatus(r resp, want int) resp {
	e.t.Helper()
	if r.StatusCode != want {
		e.t.Fatalf("want %d, got %d: %s", want, r.StatusCode, r.Body)
	}
	return r
}

// signUp creates the admin and leaves the browser signed in.
func (e *env) signUp() {
	e.t.Helper()
	e.mustStatus(e.browser("POST", "/api/setup", dto.SetupRequest{SetupCode: setupCode, Email: "Admin@Example.com", Name: "Ada", Password: e.pass}), 201)
}

// ---- a worker speaking the protocol over HTTP ----

type nodeClient struct {
	e    *env
	key  string
	id   int64
	name string
	http *http.Client
}

func (e *env) newWorker(name string) *nodeClient {
	e.t.Helper()
	var tok dto.WorkerTokenCreated
	e.mustStatus(e.browser("POST", "/api/worker-tokens", nil), 201).JSON(&tok)
	n := &nodeClient{e: e, http: &http.Client{}}
	var reg protocol.RegisterResponse
	e.mustStatus(n.raw("POST", protocol.PathRegister, protocol.RegisterRequest{Token: tok.Token, Name: name, OS: "linux", Arch: "arm64", NodeVersion: "0.1.0"}, map[string]string{"Authorization": ""}), 201).JSON(&reg)
	n.key, n.id, n.name = reg.NodeKey, reg.WorkerID, reg.Name
	var h protocol.HelloResponse
	e.mustStatus(n.call("POST", protocol.PathHello, protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 8, RAMTotalMB: 16000, Slots: 4, Revision: protocol.Revision,
		Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "api_key", Status: "ready", MaxConcurrent: 4}}}), 200).JSON(&h)
	return n
}

func (n *nodeClient) raw(method, path string, body any, hdr map[string]string) resp {
	n.e.t.Helper()
	h := map[string]string{protocol.HeaderProtocol: "1", "Authorization": "Bearer " + n.key}
	for k, v := range hdr {
		h[k] = v
	}
	var b any = body
	return n.e.req(n.http, method, path, b, h)
}

func (n *nodeClient) call(method, path string, body any) resp {
	n.e.t.Helper()
	// node calls are not browser calls: no Origin header
	return n.raw(method, path, body, map[string]string{"Origin": ""})
}

func (n *nodeClient) beat(steps ...protocol.RunningStep) protocol.HeartbeatResponse {
	var hb protocol.HeartbeatResponse
	n.e.mustStatus(n.call("POST", protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready", RAMFreeMB: 9000, DiskFreeMB: 50000, Steps: steps, Problems: []protocol.Problem{}}), 200).JSON(&hb)
	return hb
}

func (n *nodeClient) claim() protocol.ClaimResponse {
	var c protocol.ClaimResponse
	n.e.mustStatus(n.call("POST", protocol.PathClaim, map[string]any{}), 200).JSON(&c)
	return c
}

func stepURL(a protocol.Assignment, suffix, extra string) string {
	return fmt.Sprintf("/api/steps/%d%s?attempt=%d%s", a.StepID, suffix, a.Attempt, extra)
}

func (n *nodeClient) started(a protocol.Assignment, sha string) {
	n.e.mustStatus(n.call("POST", stepURL(a, "/started", ""), protocol.StartedRequest{BaseSHA: sha}), 204)
}

// logs uploads text at the offset and returns the next offset.
func (n *nodeClient) logs(a protocol.Assignment, offset int64, text string) int64 {
	var lr protocol.LogsResponse
	n.e.mustStatus(n.raw("POST", stepURL(a, "/logs", fmt.Sprintf("&offset=%d", offset)), []byte(text), map[string]string{"Origin": ""}), 200).JSON(&lr)
	return lr.NextOffset
}

func (n *nodeClient) patch(a protocol.Assignment, patch string) protocol.PatchInfo {
	var pr protocol.PatchResponse
	n.e.mustStatus(n.raw("PUT", stepURL(a, "/patch", ""), []byte(patch), map[string]string{"Origin": ""}), 200).JSON(&pr)
	return protocol.PatchInfo{SHA256: pr.SHA256, Additions: strings.Count(patch, "\n+"), Deletions: 0}
}

func (n *nodeClient) result(a protocol.Assignment, req protocol.ResultRequest) resp {
	return n.call("POST", stepURL(a, "/result", ""), req)
}

func ptr[T any](v T) *T { return &v }

var _ = time.Second

func itoa(n int64) string { return fmt.Sprintf("%d", n) }

func newBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (n *nodeClient) claimOrFail() protocol.Assignment {
	n.e.t.Helper()
	c := n.claim()
	if c.Assignment == nil {
		n.e.t.Fatal("no assignment")
	}
	return *c.Assignment
}

type pipelineStep = pipeline.Step
