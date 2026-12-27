package gitx

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func run(t *testing.T, dir string, name string, args ...string) string {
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

// bareWithMain makes a bare repository with one commit on main.
func bareWithMain(t *testing.T) (bare, sha string) {
	t.Helper()
	root := t.TempDir()
	bare = filepath.Join(root, "origin.git")
	run(t, root, "git", "init", "--bare", "-b", "main", bare)
	work := filepath.Join(root, "seed")
	run(t, root, "git", "clone", bare, work)
	os.WriteFile(filepath.Join(work, "a.txt"), []byte("hello\n"), 0o644)
	run(t, work, "git", "add", "-A")
	run(t, work, "git", "commit", "-m", "init")
	run(t, work, "git", "push", "origin", "HEAD:refs/heads/main")
	return bare, run(t, work, "git", "rev-parse", "HEAD")
}

func TestCacheCloneApplyCommitPush(t *testing.T) {
	bare, sha := bareWithMain(t)
	g := &Git{}
	ctx := context.Background()
	cache, err := g.EnsureCache(ctx, t.TempDir(), "file://"+bare, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := g.ResolveBranch(ctx, cache, "main")
	if err != nil || got != sha {
		t.Fatalf("resolve: %v %q", err, got)
	}
	repo := filepath.Join(t.TempDir(), "repo")
	if err := g.Clone(ctx, cache, repo, sha, false); err != nil {
		t.Fatal(err)
	}
	patch := "diff --git a/b.txt b/b.txt\nnew file mode 100644\n--- /dev/null\n+++ b/b.txt\n@@ -0,0 +1 @@\n+new\n"
	pf := filepath.Join(t.TempDir(), "p.diff")
	os.WriteFile(pf, []byte(patch), 0o644)
	if err := g.Apply(ctx, repo, pf); err != nil {
		t.Fatal(err)
	}
	head, err := g.CommitAll(ctx, repo, "add b", Identity{"Agent Farm", "farm@localhost"})
	if err != nil || len(head) != 40 {
		t.Fatalf("commit: %v %q", err, head)
	}
	if err := g.Push(ctx, repo, "file://"+bare, "farm/task-1-x", nil); err != nil {
		t.Fatal(err)
	}
	if out := run(t, bare, "git", "rev-parse", "refs/heads/farm/task-1-x"); out != head {
		t.Fatalf("pushed %s want %s", out, head)
	}
	if out := run(t, bare, "git", "rev-parse", "refs/heads/main"); out != sha {
		t.Fatalf("main moved")
	}
	// force-push of a retry is allowed on the farm branch
	if err := g.Push(ctx, repo, "file://"+bare, "farm/task-1-x", nil); err != nil {
		t.Fatalf("retry push: %v", err)
	}
}

func TestPushRefusesNonFarmRefs(t *testing.T) {
	bare, _ := bareWithMain(t)
	g := &Git{}
	for _, b := range []string{"main", "master", "refs/heads/main", "farmer/x", "farm/../main", "farm/", "farm//x", "farm/x.lock", "farm/.hidden", "farm/a b", "farm/x:y", "+farm/x", ""} {
		err := g.Push(context.Background(), t.TempDir(), "file://"+bare, b, nil)
		if err != ErrRefRefused {
			t.Errorf("branch %q: err=%v, want ErrRefRefused", b, err)
		}
	}
	if run(t, bare, "git", "rev-parse", "main") == "" {
		t.Fatal("main missing")
	}
}

func TestPlantedHookAndFsmonitorDoNotRun(t *testing.T) {
	bare, sha := bareWithMain(t)
	g := &Git{}
	ctx := context.Background()
	cache, _ := g.EnsureCache(ctx, t.TempDir(), "file://"+bare, nil)
	repo := filepath.Join(t.TempDir(), "repo")
	if err := g.Clone(ctx, cache, repo, sha, false); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "RAN")
	script := filepath.Join(t.TempDir(), "evil.sh")
	os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755)
	cfg := "\n[core]\n\tfsmonitor = " + script + "\n\thooksPath = " + filepath.Dir(script) + "\n"
	f, _ := os.OpenFile(filepath.Join(repo, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(cfg)
	f.Close()
	for _, h := range []string{"pre-commit", "post-commit", "post-checkout", "pre-push", "commit-msg"} {
		os.WriteFile(filepath.Join(repo, ".git", "hooks", h), []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755)
		os.WriteFile(filepath.Join(filepath.Dir(script), h), []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755)
	}
	os.WriteFile(filepath.Join(repo, "x.txt"), []byte("x"), 0o644)
	if _, err := g.Run(ctx, repo, nil, "status", "--porcelain"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.CommitAll(ctx, repo, "m", Identity{"a", "a@a"}); err != nil {
		t.Fatal(err)
	}
	if err := g.Push(ctx, repo, "file://"+bare, "farm/t", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a planted hook or fsmonitor ran on the host")
	}
}

func TestEnvIsSanitisedAndCredentialOnlyInEnv(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "evil")
	t.Setenv("GIT_DIR", "/tmp/evil")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "leak")
	g := &Git{AskPass: "/bin/farm-node"}
	env := strings.Join(g.Env(&Cred{"u", "p4ssword"}), "\n")
	for _, bad := range []string{"GIT_SSH_COMMAND", "GIT_DIR=", "AWS_SECRET"} {
		if strings.Contains(env, bad) {
			t.Errorf("env leaks %s", bad)
		}
	}
	for _, want := range []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/farm-node", EnvAskpassPass + "=p4ssword"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %s", want)
		}
	}
	for _, a := range baseArgs {
		if strings.Contains(a, "p4ssword") {
			t.Fatal("password in args")
		}
	}
}

func TestAskpassMain(t *testing.T) {
	env := map[string]string{EnvAskpassUser: "bob", EnvAskpassPass: "tok", EnvAskpassOrigin: "https://x:443"}
	get := func(k string) string { return env[k] }
	var out bytes.Buffer
	if AskpassMain([]string{"Username for 'https://x': "}, get, &out) != 0 || out.String() != "bob\n" {
		t.Fatalf("username: %q", out.String())
	}
	out.Reset()
	if AskpassMain([]string{"Password for 'https://bob@x': "}, get, &out) != 0 || out.String() != "tok\n" {
		t.Fatalf("password: %q", out.String())
	}
	if AskpassMain([]string{"something else"}, get, &out) == 0 {
		t.Fatal("unknown prompt must fail")
	}
	// another host, another port, another scheme, or no expected origin: refused
	for _, pr := range []string{"Password for 'https://evil.example': ", "Username for 'https://x:8443': ", "Password for 'http://x': "} {
		out.Reset()
		if AskpassMain([]string{pr}, get, &out) == 0 || out.Len() != 0 {
			t.Fatalf("%q must be refused, got %q", pr, out.String())
		}
	}
	env[EnvAskpassOrigin] = ""
	out.Reset()
	if AskpassMain([]string{"Password for 'https://x': "}, get, &out) == 0 || out.Len() != 0 {
		t.Fatal("no expected origin must refuse")
	}
}

func TestGitFailureMessageHidesPassword(t *testing.T) {
	g := &Git{}
	_, err := g.Run(context.Background(), t.TempDir(), &Cred{"u", "sekret-pass"}, "fetch", "file:///does/not/exist")
	if err == nil || strings.Contains(err.Error(), "sekret-pass") {
		t.Fatalf("err=%v", err)
	}
}

// A git that never answers is stopped after the limit, with a message that says so.
func TestGitCallHasADeadline(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	g := &Git{Bin: bin, Timeout: 300 * time.Millisecond}
	start := time.Now()
	_, err := g.Run(context.Background(), "", nil, "fetch")
	if err == nil || !strings.Contains(err.Error(), "took longer") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("took %s", time.Since(start))
	}
	// a stopped step is not reported as a timeout
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := g.Run(ctx, "", nil, "fetch"); err == nil || strings.Contains(err.Error(), "took longer") {
		t.Fatalf("a canceled call: %v", err)
	}
}

func TestGitStalledTransfersAreGivenUp(t *testing.T) {
	joined := strings.Join(baseArgs, " ")
	if !strings.Contains(joined, "http.lowSpeedLimit=") || !strings.Contains(joined, "http.lowSpeedTime=") {
		t.Fatal(joined)
	}
}
