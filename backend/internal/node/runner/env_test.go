package runner

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/client"
	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

// testImage needs sh and git. The default is a 22 MB alpine + git image that
// needDocker builds once (it needs network the first time).
func testImage() string {
	if v := os.Getenv("FARM_TEST_IMAGE"); v != "" {
		return v
	}
	return "farm-test-runner:dev"
}

func needDocker(t *testing.T) {
	t.Helper()
	if os.Getenv("FARM_DOCKER_TESTS") != "1" {
		t.Skip("set FARM_DOCKER_TESTS=1 to run Docker tests")
	}
	d := &container.Docker{}
	if _, err := d.Info(context.Background()); err != nil {
		t.Fatalf("Docker tests need a running Docker: %v", err)
	}
	if ok, err := d.ImageExists(context.Background(), testImage()); err != nil {
		t.Fatalf("Docker tests need a running Docker: %v", err)
	} else if !ok {
		if os.Getenv("FARM_TEST_IMAGE") != "" {
			t.Skipf("image %s is not present locally", testImage())
		}
		if err := d.Build(context.Background(), testImage(), []byte("FROM alpine:3\nRUN apk add --no-cache git\n"), io.Discard); err != nil {
			t.Skipf("cannot build the test image (needs network): %v", err)
		}
	}
}

type env struct {
	t     *testing.T
	paths config.Paths
	st    *state.DB
	fake  *nodetest.Fake
	cfg   config.Config
	r     *Runner
	bare  string
	url   string
	sha   string
	dir   string
	ctx   context.Context
}

func run(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newEnv(t *testing.T) *env {
	t.Helper()
	// Docker Desktop shares /Users and /private; t.TempDir lives under /var/folders.
	home := t.TempDir()
	e := &env{t: t, dir: t.TempDir()}
	e.paths = config.Paths{Home: filepath.Join(home, ".farm-node")}
	if err := e.paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	var err error
	if e.st, err = state.Open(e.paths.StateDB()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.st.Close() })
	e.fake = nodetest.New()
	t.Cleanup(e.fake.Close)

	root := t.TempDir()
	e.bare = filepath.Join(root, "origin.git")
	run(t, root, "git", "init", "--bare", "-b", "main", e.bare)
	work := filepath.Join(root, "seed")
	run(t, root, "git", "clone", e.bare, work)
	os.WriteFile(filepath.Join(work, "README.md"), []byte("hello\n"), 0o644)
	run(t, work, "git", "add", "-A")
	run(t, work, "git", "commit", "-m", "init")
	run(t, work, "git", "push", "origin", "HEAD:refs/heads/main")
	e.sha = run(t, work, "git", "rev-parse", "HEAD")
	e.url = "file://" + e.bare

	e.cfg = config.Default()
	e.cfg.AllowLocalRepos = true
	e.cfg.Profiles["demo"] = config.Profile{Harness: "script", Path: ""}
	var cancel context.CancelFunc
	e.ctx, cancel = context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e.rebuild()
	return e
}

func (e *env) rebuild() {
	c := client.New(e.fake.URL, nodetest.Key, "test")
	e.r = New(Deps{
		Paths: e.paths, Config: func() config.Config { return e.cfg }, Client: c, Docker: &container.Docker{},
		Git: &gitx.Git{AskPass: "/bin/false"}, State: e.st, Image: testImage,
		UID: os.Getuid(), GID: os.Getgid(),
	})
}

// script writes an executable agent script and points the demo profile at it.
func (e *env) script(name, body string) {
	p := filepath.Join(e.dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		e.t.Fatal(err)
	}
	e.cfg.Profiles["demo"] = config.Profile{Harness: "script", Path: p}
}

func (e *env) assign(id int64, typ string) protocol.Assignment {
	a := protocol.Assignment{
		StepID: id, Attempt: 1, TaskID: 127, TaskTitle: "t", Project: "p", Profile: "demo", Slots: 1,
		Limits: protocol.Limits{CPUs: 1, MemoryMB: 512}, TimeoutS: 120,
		Step: protocol.AssignmentStep{Key: typ, Type: typ, Name: typ},
		Repo: protocol.AssignmentRepo{URL: e.url, BaseBranch: "main"}, Prompt: "do the thing", Secrets: []string{},
	}
	if typ == "check" {
		a.Profile = ""
		a.Prompt = "" // a script check has no prompt; a check with one runs an agent (spec 7.1)
	}
	return a
}

// runStep starts a step and waits for its result.
func (e *env) runStep(a protocol.Assignment) protocol.ResultRequest {
	e.t.Helper()
	e.fake.Enqueue(a) // registers the attempt as current
	e.fake.Queue = nil
	e.fake.CurrentAttempt[a.StepID] = a.Attempt
	s := e.r.Start(e.ctx, a)
	res, err := e.fake.WaitResult(a.StepID, a.Attempt, 120*time.Second)
	if err != nil {
		e.t.Fatalf("%v\nlog:\n%s", err, e.fake.Log(a.StepID, a.Attempt))
	}
	select {
	case <-s.Done():
	case <-time.After(30 * time.Second):
		e.t.Fatal("step goroutine did not end")
	}
	// the slot is free now; the container and folder are removed in the background
	if !e.r.Wait(60 * time.Second) {
		e.t.Fatal("cleanup did not finish")
	}
	return res
}

func msg(r protocol.ResultRequest) string {
	if r.Message == nil {
		return ""
	}
	return *r.Message
}

func stateRow(id int64) state.Step {
	return state.Step{StepID: id, Attempt: 1, TaskID: 127, StepKey: "code", StepName: "Code", StepType: "agent", Profile: "demo", Slots: 1, StartedUnix: time.Now().Unix(), Phase: protocol.PhasePrepare}
}
