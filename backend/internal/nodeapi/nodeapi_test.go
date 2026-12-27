package nodeapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/config"
	"agent-farm/internal/crypt"
	"agent-farm/internal/nodeapi"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

type env struct {
	k   *testkit.Kit
	srv *httptest.Server
	w   store.Worker
	key string
}

func setup(t *testing.T) *env {
	k := testkit.New(t)
	api := &nodeapi.API{F: k.F, D: k.D, St: k.St, Files: k.Files, Box: k.Box, Hub: k.Hub,
		Cfg: config.Config{PublicURL: "http://farm.test", Lease: k.Set.Lease, SlotCPUs: 2, SlotMemoryMB: 4096}}
	mux := http.NewServeMux()
	api.Mount(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	w := k.Worker("office", 4, nil)
	return &env{k: k, srv: srv, w: w, key: "fnk_office"}
}

func (e *env) do(method, path string, body []byte, hdr map[string]string) (*http.Response, []byte) {
	e.k.T.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.key)
	req.Header.Set(protocol.HeaderProtocol, "1")
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.k.T.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func (e *env) json(method, path string, v any) (*http.Response, []byte) {
	b, _ := json.Marshal(v)
	return e.do(method, path, b, map[string]string{"Content-Type": "application/json"})
}

func TestAuthSplitOnNodeRoutes(t *testing.T) {
	e := setup(t)
	routes := []struct{ method, path string }{
		{"POST", "/api/node/hello"}, {"POST", "/api/node/heartbeat"}, {"POST", "/api/node/claim"},
		{"POST", "/api/steps/1/started?attempt=1"}, {"POST", "/api/steps/1/secrets?attempt=1"},
		{"GET", "/api/steps/1/patch?attempt=1"}, {"PUT", "/api/steps/1/patch?attempt=1"},
		{"PUT", "/api/steps/1/artifacts/shot.png?attempt=1"},
		{"POST", "/api/steps/1/logs?attempt=1&offset=0"}, {"POST", "/api/steps/1/result?attempt=1"},
	}
	for _, r := range routes {
		// no key, a browser session cookie, a register token and a bogus key are all refused
		for name, hdr := range map[string]map[string]string{
			"no key":      {"Authorization": ""},
			"cookie only": {"Authorization": "", "Cookie": "farm_session=abc"},
			"reg token":   {"Authorization": "Bearer reg_abc"},
			"bad key":     {"Authorization": "Bearer fnk_nope"},
		} {
			resp, body := e.do(r.method, r.path, []byte("{}"), hdr)
			if resp.StatusCode != 401 || !strings.Contains(string(body), `"unauthorized"`) {
				t.Errorf("%s %s (%s): got %d %s", r.method, r.path, name, resp.StatusCode, body)
			}
		}
		// the right key with a wrong protocol version is a 426 with the reinstall hint
		resp, body := e.do(r.method, r.path, []byte("{}"), map[string]string{protocol.HeaderProtocol: "2"})
		if resp.StatusCode != 426 || !strings.Contains(string(body), "install.sh") {
			t.Errorf("%s %s protocol: got %d %s", r.method, r.path, resp.StatusCode, body)
		}
	}
	// the registration endpoint takes no key at all
	resp, _ := e.do("POST", "/api/node/register", []byte(`{"token":"reg_x"}`), map[string]string{"Authorization": ""})
	if resp.StatusCode != 401 {
		t.Errorf("register with unknown token: %d", resp.StatusCode)
	}
	// a revoked key is refused
	e.k.Must(e.k.F.RemoveWorker(e.k.Ctx, e.w.ID))
	if resp, _ := e.json("POST", "/api/node/claim", map[string]any{}); resp.StatusCode != 401 {
		t.Errorf("revoked key: %d", resp.StatusCode)
	}
}

func TestRegister(t *testing.T) {
	e := setup(t)
	mk := func(ttl time.Duration) string {
		tok := crypt.Token("reg_")
		_, err := e.k.St.Q().CreateWorkerToken(e.k.Ctx, crypt.Hash(tok), e.k.Clock.Now(), e.k.Clock.Now().Add(ttl))
		e.k.Must(err)
		return tok
	}
	reg := func(tok, name string) (*http.Response, protocol.RegisterResponse, string) {
		resp, body := e.do("POST", "/api/node/register", mustJSON(protocol.RegisterRequest{Token: tok, Name: name, OS: "linux", Arch: "arm64", NodeVersion: "0.1.0"}),
			map[string]string{"Authorization": ""})
		var rr protocol.RegisterResponse
		_ = json.Unmarshal(body, &rr)
		return resp, rr, string(body)
	}
	tok := mk(time.Hour)
	resp, rr, body := reg(tok, "office") // "office" exists already
	if resp.StatusCode != 201 || rr.Name != "office-2" || !strings.HasPrefix(rr.NodeKey, "fnk_") || rr.WorkerID == 0 {
		t.Fatalf("register: %d %s", resp.StatusCode, body)
	}
	// the key works
	e.key = rr.NodeKey
	if resp, _ := e.json("POST", "/api/node/hello", protocol.HelloRequest{Slots: 2}); resp.StatusCode != 200 {
		t.Fatalf("hello with the new key: %d", resp.StatusCode)
	}
	// reuse
	resp, _, body = reg(tok, "again")
	if resp.StatusCode != 401 || !strings.Contains(body, "token_used") {
		t.Fatalf("reuse: %d %s", resp.StatusCode, body)
	}
	// expiry
	exp := mk(time.Minute)
	e.k.Clock.Advance(2 * time.Minute)
	resp, _, body = reg(exp, "late")
	if resp.StatusCode != 401 || !strings.Contains(body, "token_expired") {
		t.Fatalf("expired: %d %s", resp.StatusCode, body)
	}
	resp, _, body = reg("reg_unknown", "x")
	if resp.StatusCode != 401 {
		t.Fatalf("unknown: %d %s", resp.StatusCode, body)
	}
	// the key is stored hashed
	var n int
	e.k.Must(e.k.Pool.QueryRow(e.k.Ctx, `SELECT count(*) FROM workers WHERE key_hash = $1`, crypt.Hash(rr.NodeKey)).Scan(&n))
	if n != 1 {
		t.Fatal("key hash not stored")
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func TestHelloHeartbeatClaim(t *testing.T) {
	e := setup(t)
	resp, body := e.json("POST", "/api/node/hello", protocol.HelloRequest{OS: "linux", Arch: "arm64", NodeVersion: "0.1.0", Cores: 8, RAMTotalMB: 16000, Slots: 2, Revision: protocol.Revision,
		Capabilities: []string{"docker"}, Profiles: []protocol.Profile{{Name: "claude", Harness: "claude", Auth: "api_key", Status: "ready", MaxConcurrent: 2}}})
	var h protocol.HelloResponse
	_ = json.Unmarshal(body, &h)
	if resp.StatusCode != 200 || h.WorkerID != e.w.ID || h.SlotCPUs != 2 || h.SlotMemoryMB != 4096 || h.HeartbeatS != 10 || h.ClaimIntervalS != 3 || h.LeaseS != 60 {
		t.Fatalf("hello: %d %s", resp.StatusCode, body)
	}
	resp, body = e.json("POST", "/api/node/heartbeat", protocol.HeartbeatRequest{State: "ready", RAMFreeMB: 9000, DiskFreeMB: 60000,
		Problems: []protocol.Problem{{Code: "low_disk", Message: "Low disk", Fix: "farm-node clean", Blocking: false}}})
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"stop":[]`) || !strings.Contains(string(body), `"paused":false`) {
		t.Fatalf("heartbeat: %d %s", resp.StatusCode, body)
	}
	resp, body = e.json("POST", "/api/node/claim", map[string]any{})
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"idle_reason":"no_work"`) || !strings.Contains(string(body), `"assignment":null`) {
		t.Fatalf("claim: %d %s", resp.StatusCode, body)
	}
	w, _ := e.k.St.Q().WorkerByID(e.k.Ctx, e.w.ID)
	if ps := store.ParseProblems(w.Problems); len(ps) != 1 || ps[0].Code != "low_disk" || ps[0].Since.IsZero() {
		t.Fatalf("problems %+v", ps)
	}
	if resp, _ := e.do("POST", "/api/node/hello", []byte("not json"), nil); resp.StatusCode != 400 {
		t.Fatalf("bad json: %d", resp.StatusCode)
	}
}

// claimed gives a claimed code step for the env's worker.
func claimed(e *env) protocol.Assignment {
	p, r := e.k.Project("shop", nil)
	e.k.Task(p, r, e.k.FullSpec(), nil)
	return e.k.MustClaim(e.w)
}

func stepPath(a protocol.Assignment, suffix string, extra string) string {
	return fmt.Sprintf("/api/steps/%d%s?attempt=%d%s", a.StepID, suffix, a.Attempt, extra)
}

func TestLogOffsets(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	post := func(off int, data string) (int, string) {
		resp, body := e.do("POST", stepPath(a, "/logs", fmt.Sprintf("&offset=%d", off)), []byte(data), nil)
		return resp.StatusCode, string(body)
	}
	if c, b := post(0, "hello "); c != 200 || !strings.Contains(b, `"next_offset":6`) {
		t.Fatalf("first: %d %s", c, b)
	}
	if c, b := post(6, "world\n"); c != 200 || !strings.Contains(b, `"next_offset":12`) {
		t.Fatalf("second: %d %s", c, b)
	}
	// a repeated chunk (lost response) and a gap are both mismatches that say where to continue
	for _, off := range []int{6, 40} {
		c, b := post(off, "dup")
		if c != 409 || !strings.Contains(b, `"offset_mismatch"`) || !strings.Contains(b, `"next_offset":12`) {
			t.Fatalf("offset %d: %d %s", off, c, b)
		}
	}
	data, _, _ := e.k.Files.ReadFrom(fmt.Sprintf("tasks/%d/%d-1.log", a.TaskID, a.StepID), 0, 100)
	if string(data) != "hello world\n" {
		t.Fatalf("file %q", data)
	}
	run, _ := e.k.St.Q().RunByStepAttempt(e.k.Ctx, a.StepID, 1)
	if run.LogSize != 12 {
		t.Fatalf("log_size %d", run.LogSize)
	}
	// 256 KB cap
	if c, _ := post(12, strings.Repeat("x", 256<<10+1)); c != 413 {
		t.Fatalf("oversize chunk: %d", c)
	}
	// stale attempt
	resp, _ := e.do("POST", fmt.Sprintf("/api/steps/%d/logs?attempt=2&offset=0", a.StepID), []byte("x"), nil)
	if resp.StatusCode != 409 {
		t.Fatalf("stale: %d", resp.StatusCode)
	}
	// a hint is published
	ch, cancel := e.k.Hub.Subscribe()
	defer cancel()
	post(12, "more")
	select {
	case ev := <-ch:
		if ev.Name != "log" || !strings.Contains(ev.Data, `"size":16`) {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no log hint")
	}
}

func TestLogTruncatedOver50MB(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	chunk := strings.Repeat("y", 256<<10)
	off := 0
	for i := 0; i < 205; i++ {
		resp, body := e.do("POST", stepPath(a, "/logs", fmt.Sprintf("&offset=%d", off)), []byte(chunk), nil)
		if resp.StatusCode != 200 {
			t.Fatalf("chunk %d: %d %s", i, resp.StatusCode, body)
		}
		off += len(chunk)
	}
	run, _ := e.k.St.Q().RunByStepAttempt(e.k.Ctx, a.StepID, 1)
	if !run.LogTruncated || run.LogSize != int64(off) {
		t.Fatalf("truncated=%v log_size=%d want %d", run.LogTruncated, run.LogSize, off)
	}
	if size := e.k.Files.Size(fmt.Sprintf("tasks/%d/%d-1.log", a.TaskID, a.StepID)); size > protocol.MaxLogTotal+200 || size < protocol.MaxLogTotal {
		t.Fatalf("file size %d", size)
	}
}

func TestSecretsRunningOnlyAndAudited(t *testing.T) {
	e := setup(t)
	p, r := e.k.Project("shop", nil)
	e.k.Must(e.k.St.Q().UpsertSecret(e.k.Ctx, p.ID, "STRIPE_KEY", e.k.Box.Seal("sk_test_123", crypt.SecretAAD(p.ID, "STRIPE_KEY")), e.k.Clock.Now()))
	tokEnc := e.k.Box.Seal("ghp_repo_token", crypt.RepoAAD(p.ID, r.URL))
	r.TokenEnc = tokEnc
	e.k.Must(e.k.St.Q().UpdateRepository(e.k.Ctx, r))
	spec := e.k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude, secrets: [STRIPE_KEY]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	task := e.k.Task(p, r, spec, nil)

	// not claimed yet: refused
	st := e.k.Step(task.ID, "code")
	if resp, _ := e.do("POST", fmt.Sprintf("/api/steps/%d/secrets?attempt=1", st.ID), nil, nil); resp.StatusCode != 409 {
		t.Fatalf("queued step: %d", resp.StatusCode)
	}
	if n := logRows(e); n != 0 {
		t.Fatalf("refused call was audited: %d", n)
	}
	a := e.k.MustClaim(e.w)
	resp, body := e.do("POST", stepPath(a, "/secrets", ""), nil, nil)
	var sr protocol.SecretsResponse
	_ = json.Unmarshal(body, &sr)
	if resp.StatusCode != 200 || sr.Secrets["STRIPE_KEY"] != "sk_test_123" || sr.Git == nil || sr.Git.Password != "ghp_repo_token" || sr.Git.Username != "git" {
		t.Fatalf("secrets: %d %s", resp.StatusCode, body)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("cache-control %q", resp.Header.Get("Cache-Control"))
	}
	if n := logRows(e); n != 1 {
		t.Fatalf("audit rows: %d", n)
	}
	rows, _ := e.k.St.Q().ListSecretLog(e.k.Ctx, p.ID, 10)
	if len(rows) != 1 || rows[0].SecretName != "STRIPE_KEY" || *rows[0].StepKey != "code" || rows[0].Attempt != 1 || *rows[0].WorkerName != "office" || *rows[0].TaskID != task.ID {
		t.Fatalf("log row %+v", rows)
	}
	// a second call is audited again
	e.do("POST", stepPath(a, "/secrets", ""), nil, nil)
	if n := logRows(e); n != 2 {
		t.Fatalf("second call: %d", n)
	}
	// finished step: refused and not audited
	e.k.Pass(e.w, a)
	if resp, _ := e.do("POST", stepPath(a, "/secrets", ""), nil, nil); resp.StatusCode != 409 {
		t.Fatalf("finished step: %d", resp.StatusCode)
	}
	if n := logRows(e); n != 2 {
		t.Fatalf("refused call audited: %d", n)
	}
	// the database holds no plaintext
	var plain int
	e.k.Must(e.k.Pool.QueryRow(e.k.Ctx, `SELECT count(*) FROM secrets WHERE position('sk_test_123'::bytea in value_enc) > 0`).Scan(&plain))
	if plain != 0 {
		t.Fatal("secret stored in plaintext")
	}
}

func logRows(e *env) int {
	var n int
	e.k.Must(e.k.Pool.QueryRow(e.k.Ctx, `SELECT count(*) FROM secret_log`).Scan(&n))
	return n
}

func TestPatchRoundTripAndLimit(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	// 20 MB limit
	if resp, _ := e.do("PUT", stepPath(a, "/patch", ""), bytes.Repeat([]byte("a"), protocol.MaxPatchBytes+1), nil); resp.StatusCode != 413 {
		t.Fatalf("oversize patch: %d", resp.StatusCode)
	}
	resp, body := e.do("PUT", stepPath(a, "/patch", ""), []byte(testkit.SamplePatch), nil)
	var pr protocol.PatchResponse
	_ = json.Unmarshal(body, &pr)
	if resp.StatusCode != 200 || len(pr.SHA256) != 64 {
		t.Fatalf("put: %d %s", resp.StatusCode, body)
	}
	e.k.Must(e.k.Result(e.w, a, protocol.ResultRequest{Outcome: "passed", Patch: &protocol.PatchInfo{SHA256: pr.SHA256, Additions: 2}}))
	// the next step (check) reads the cumulative patch
	c := e.k.MustClaim(e.w)
	resp, body = e.do("GET", stepPath(c, "/patch", ""), nil, nil)
	if resp.StatusCode != 200 || string(body) != testkit.SamplePatch {
		t.Fatalf("get: %d %q", resp.StatusCode, body)
	}
	// which has none of its own (round 3)
	resp, body = e.do("PUT", stepPath(c, "/patch", ""), []byte(testkit.SamplePatch), nil)
	if resp.StatusCode != 400 || !strings.Contains(string(body), "This step may not change files, so it has no patch.") {
		t.Fatalf("the patch of a check: %d %s", resp.StatusCode, body)
	}
}

func TestStartedAndResultOverHTTP(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	resp, _ := e.json("POST", stepPath(a, "/started", ""), protocol.StartedRequest{BaseSHA: "deadbeef"})
	if resp.StatusCode != 204 {
		t.Fatalf("started: %d", resp.StatusCode)
	}
	if task := e.k.Reload(a.TaskID); task.BaseSHA == nil || *task.BaseSHA != "deadbeef" {
		t.Fatal("base_sha")
	}
	if resp, _ = e.do("POST", "/api/steps/abc/result?attempt=1", []byte("{}"), nil); resp.StatusCode != 404 {
		t.Fatalf("bad id: %d", resp.StatusCode)
	}
	if resp, _ = e.do("POST", fmt.Sprintf("/api/steps/%d/result", a.StepID), []byte("{}"), nil); resp.StatusCode != 400 {
		t.Fatalf("missing attempt: %d", resp.StatusCode)
	}
	resp, body := e.json("POST", stepPath(a, "/result", ""), protocol.ResultRequest{Outcome: "bogus"})
	if resp.StatusCode != 400 {
		t.Fatalf("bad outcome: %d %s", resp.StatusCode, body)
	}
	resp, body = e.json("POST", stepPath(a, "/result", ""), protocol.ResultRequest{Outcome: "error", ReasonCode: ptr("setup_failed")})
	if resp.StatusCode != 200 || strings.TrimSpace(string(body)) != "{}" {
		t.Fatalf("result: %d %s", resp.StatusCode, body)
	}
	resp, _ = e.json("POST", stepPath(a, "/result", ""), protocol.ResultRequest{Outcome: "error", ReasonCode: ptr("setup_failed")})
	if resp.StatusCode != 200 {
		t.Fatalf("repeat must be 200, got %d", resp.StatusCode)
	}
	resp, body = e.json("POST", stepPath(a, "/result", ""), protocol.ResultRequest{Outcome: "passed"})
	if resp.StatusCode != 409 || !strings.Contains(string(body), "stale_attempt") {
		t.Fatalf("conflicting repeat: %d %s", resp.StatusCode, body)
	}
}

// An agent that changed nothing sends an empty patch, and a step that failed
// before "started" (clone or setup failure) still reports a result.
func TestEmptyPatchAndResultWithoutStarted(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	resp, body := e.do("PUT", stepPath(a, "/patch", ""), nil, nil)
	var pr protocol.PatchResponse
	_ = json.Unmarshal(body, &pr)
	const emptySHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if resp.StatusCode != 200 || pr.SHA256 != emptySHA {
		t.Fatalf("empty patch: %d %s", resp.StatusCode, body)
	}
	// never sent "started"
	resp, body = e.json("POST", stepPath(a, "/result", ""), protocol.ResultRequest{Outcome: "error", ReasonCode: ptr("clone_failed"), Message: ptr("could not clone")})
	if resp.StatusCode != 200 || strings.TrimSpace(string(body)) != "{}" {
		t.Fatalf("result without started: %d %s", resp.StatusCode, body)
	}
	if task := e.k.Reload(a.TaskID); task.Status != "failed" {
		t.Fatalf("task status %q, want failed", task.Status)
	}
}

func ptr(s string) *string { return &s }

// Two uploads for one attempt do not overwrite each other: the file is named by
// its content, so what was approved cannot change under the same name.
func TestPatchUploadsAreNamedByContent(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	put := func(body string) (string, string) {
		resp, b := e.do("PUT", stepPath(a, "/patch", ""), []byte(body), nil)
		var pr protocol.PatchResponse
		_ = json.Unmarshal(b, &pr)
		if resp.StatusCode != 200 {
			t.Fatalf("put: %d %s", resp.StatusCode, b)
		}
		run, err := e.k.St.Q().RunByStepAttempt(e.k.Ctx, a.StepID, a.Attempt)
		e.k.Must(err)
		return pr.SHA256, *run.PatchPath
	}
	sum1, path1 := put(testkit.SamplePatch)
	sum2, path2 := put("diff --git a/x b/x\n+other\n")
	if sum1 == sum2 || path1 == path2 || !strings.Contains(path1, sum1) || !strings.Contains(path2, sum2) {
		t.Fatalf("%s %s / %s %s", sum1, path1, sum2, path2)
	}
	if b, err := e.k.Files.ReadVerified(path1, sum1); err != nil || string(b) != testkit.SamplePatch {
		t.Fatalf("the first patch changed: %q %v", b, err)
	}
	// the step ends; a patch that arrives afterwards is refused and records nothing
	e.k.Must(e.k.Result(e.w, a, protocol.ResultRequest{Outcome: "passed", Patch: &protocol.PatchInfo{SHA256: sum2}}))
	if resp, _ := e.do("PUT", stepPath(a, "/patch", ""), []byte("late\n"), nil); resp.StatusCode != 409 {
		t.Fatalf("a late patch: %d", resp.StatusCode)
	}
}

// A patch that the server cannot verify any more is not handed to the worker as if it were empty.
func TestGetPatchRefusesAMissingFile(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	_, b := e.do("PUT", stepPath(a, "/patch", ""), []byte(testkit.SamplePatch), nil)
	var pr protocol.PatchResponse
	_ = json.Unmarshal(b, &pr)
	e.k.Must(e.k.Result(e.w, a, protocol.ResultRequest{Outcome: "passed", Patch: &protocol.PatchInfo{SHA256: pr.SHA256, Additions: 2}}))
	c := e.k.MustClaim(e.w)
	task := e.k.Reload(c.TaskID)
	e.k.Must(e.k.Files.Remove(*task.PatchPath))
	resp, body := e.do("GET", stepPath(c, "/patch", ""), nil, nil)
	if resp.StatusCode != 409 || !strings.Contains(string(body), "missing") {
		t.Fatalf("a missing patch read as empty: %d %s", resp.StatusCode, body)
	}
}
