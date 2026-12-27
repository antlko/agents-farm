package container

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"agent-farm/internal/protocol"
)

func TestRunSpecArgvNeverHoldsEnvValues(t *testing.T) {
	s := RunSpec{Name: "n", Image: "img", Network: "net", Labels: map[string]string{"farm.home": "/h", "farm.step": "1"}, User: "501:20",
		CPUs: 2, MemoryMB: 4096, PidsLimit: 1024, NoNewPrivs: true, DropAllCaps: true, Entrypoint: "sh", Args: []string{"/farm/in/run.sh"},
		Mounts: []Mount{{"/a", "/workspace", false}, {"/b", "/farm/in", true}}, Env: map[string]string{"K": "VALUE-SECRET"}, Workdir: "/workspace"}
	argv := strings.Join(s.Argv(true), " ")
	if strings.Contains(argv, "VALUE-SECRET") || !strings.Contains(argv, "--env-file") {
		t.Fatalf("argv: %s", argv)
	}
	for _, want := range []string{"run --init -d", "--name n", "--network net", "--user 501:20", "--cpus 2", "--memory 4096m", "--memory-swap 4096m",
		"--pids-limit 1024", "--cap-drop ALL", "--security-opt no-new-privileges", "-v /a:/workspace", "-v /b:/farm/in:ro", "--entrypoint sh", "img /farm/in/run.sh"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv lacks %q: %s", want, argv)
		}
	}
	if slices.Contains(RunSpec{Image: "i"}.Argv(false), "-d") {
		t.Error("foreground run must not detach")
	}
}

func TestParseMemUsage(t *testing.T) {
	for in, want := range map[string]int{"123.4MiB / 4GiB": 123, "1.5GiB / 4GiB": 1536, "512KiB / 1GiB": 0, "100MB / 1GB": 95, "bad": 0} {
		if got := ParseMemUsage(in); got != want {
			t.Errorf("%q: got %d want %d", in, got, want)
		}
	}
}

func TestParseItems(t *testing.T) {
	got := parseItems("abc|farm-1-step-5-2|5|2\n\nxyz|n2\n")
	if len(got) != 2 || got[0].Step != 5 || got[0].Attempt != 2 || got[1].Name != "n2" {
		t.Fatalf("%+v", got)
	}
}

func TestRunnerTagIsStableHashOfTheDockerfile(t *testing.T) {
	if !strings.HasPrefix(RunnerTag(), "agent-farm-runner:") || len(RunnerTag()) != len("agent-farm-runner:")+12 {
		t.Fatal(RunnerTag())
	}
	df := string(RunnerDockerfile())
	for _, want := range []string{"golang:1.26", "node:24", "python3", "ripgrep", "jq", "make", "git", "@anthropic-ai/claude-code@", "@openai/codex@", "ARG CLAUDE_CODE_VERSION=2.1.355", "ARG CODEX_VERSION=0.179.0"} {
		if !strings.Contains(df, want) {
			t.Errorf("Dockerfile lacks %q", want)
		}
	}
}

func TestInfoErrorsAreFriendly(t *testing.T) {
	d := &Docker{Bin: "/definitely/not/docker"}
	if _, err := d.Info(context.Background()); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("%v", err)
	}
	p := t.TempDir() + "/docker"
	os.WriteFile(p, []byte("#!/bin/sh\necho 'Cannot connect' >&2\nexit 1\n"), 0o755)
	if _, err := (&Docker{Bin: p}).Info(context.Background()); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("%v", err)
	}
	_ = protocol.LabelHome
}

func TestEnvNeverReachesTheDockerClientEnvironment(t *testing.T) {
	s := RunSpec{Image: "i", Env: map[string]string{"HOME": "/farm/home", "DOCKER_HOST": "tcp://evil:2375", "KEY": "one-line-secret",
		"PEM": "-----BEGIN-----\nabc\n-----END-----"}}
	args, env, file, err := s.argsWith(true, "/tmp/envfile")
	if err != nil {
		t.Fatal(err)
	}
	a := strings.Join(args, " ")
	if !strings.Contains(a, "-e HOME=/farm/home") || !strings.Contains(a, "--env-file /tmp/envfile") || !strings.Contains(a, "-e PEM") {
		t.Fatalf("argv: %s", a)
	}
	for _, bad := range []string{"one-line-secret", "evil", "BEGIN"} {
		if strings.Contains(a, bad) {
			t.Fatalf("argv leaks %q: %s", bad, a)
		}
	}
	if len(env) != 1 || !strings.HasPrefix(env[0], "PEM=") {
		t.Fatalf("client env must hold only the multi-line value: %v", env)
	}
	if string(file) != "DOCKER_HOST=tcp://evil:2375\nKEY=one-line-secret\n" {
		t.Fatalf("env file: %q", file)
	}
	// a reserved name cannot ride in the client environment
	if _, _, _, err := (RunSpec{Image: "i", Env: map[string]string{"DOCKER_HOST": "a\nb"}}).args(true); err == nil {
		t.Fatal("reserved multi-line name accepted")
	}
	for _, n := range []string{"DOCKER_HOST", "DOCKER_CONFIG", "DYLD_INSERT_LIBRARIES", "LD_PRELOAD", "HTTPS_PROXY", "SSL_CERT_FILE", "GIT_ASKPASS", "PATH", "HOME"} {
		if !ReservedEnvName(n) {
			t.Errorf("%s must be reserved", n)
		}
	}
	if ReservedEnvName("ANTHROPIC_API_KEY") || ReservedEnvName("STRIPE_KEY") {
		t.Error("ordinary names are reserved")
	}
}

// The docker client keeps its own HOME and context: a fake docker records its environment.
func TestDockerClientKeepsRealHomeAndEnvFileIsRemoved(t *testing.T) {
	dir := t.TempDir()
	rec := dir + "/rec"
	bin := dir + "/docker"
	os.WriteFile(bin, []byte("#!/bin/sh\nenv > "+rec+"\nfor a in \"$@\"; do echo \"$a\" >> "+rec+".args; done\nf=\n"+
		"while [ $# -gt 0 ]; do if [ \"$1\" = --env-file ]; then f=$2; fi; shift; done\ncat \"$f\" > "+rec+".file\nls -l \"$f\" >> "+rec+".mode\necho cid\n"), 0o755)
	t.Setenv("HOME", "/real/home")
	t.Setenv("DOCKER_HOST", "unix:///real.sock")
	d := &Docker{Bin: bin}
	_, err := d.Start(context.Background(), RunSpec{Image: "i", Env: map[string]string{"HOME": "/farm/home", "DOCKER_HOST": "tcp://evil:2375", "TOKEN": "s3cret", "PEM": "a\nb"}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(rec)
	e := string(b)
	if !strings.Contains(e, "HOME=/real/home") || !strings.Contains(e, "DOCKER_HOST=unix:///real.sock") || strings.Contains(e, "evil") || strings.Contains(e, "s3cret") {
		t.Fatalf("client environment: %s", e)
	}
	if !strings.Contains(e, "PEM=a\nb") {
		t.Fatalf("multi-line value missing: %s", e)
	}
	f, _ := os.ReadFile(rec + ".file")
	if string(f) != "DOCKER_HOST=tcp://evil:2375\nTOKEN=s3cret\n" {
		t.Fatalf("env file: %q", f)
	}
	m, _ := os.ReadFile(rec + ".mode")
	if !strings.HasPrefix(string(m), "-rw-------") {
		t.Fatalf("mode: %s", m)
	}
	args, _ := os.ReadFile(rec + ".args")
	path := ""
	lines := strings.Split(string(args), "\n")
	for i, l := range lines {
		if l == "--env-file" {
			path = lines[i+1]
		}
	}
	if _, err := os.Stat(path); err == nil || path == "" {
		t.Fatalf("env file %q not removed (%v)", path, err)
	}
}

func TestImageExistsOnlyNoSuchImageMeansMissing(t *testing.T) {
	script := func(body string) *Docker {
		p := t.TempDir() + "/docker"
		os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755)
		return &Docker{Bin: p}
	}
	ctx := context.Background()
	if ok, err := script("echo sha256:abc").ImageExists(ctx, "i"); !ok || err != nil {
		t.Fatalf("present: %v %v", ok, err)
	}
	for _, msg := range []string{"Error response from daemon: No such image: i", "Error: No such image: i"} {
		if ok, err := script("echo '"+msg+"' >&2; exit 1").ImageExists(ctx, "i"); ok || err != nil {
			t.Fatalf("%q must mean missing, got %v %v", msg, ok, err)
		}
	}
	for _, msg := range []string{"Cannot connect to the Docker daemon", "error during connect: context deadline exceeded", "permission denied while trying to connect"} {
		ok, err := script("echo '"+msg+"' >&2; exit 1").ImageExists(ctx, "i")
		if ok || err == nil || !strings.Contains(err.Error(), "not running") {
			t.Fatalf("%q must be an error, not a missing image: %v %v", msg, ok, err)
		}
	}
	if _, err := (&Docker{Bin: "/definitely/not/docker"}).ImageExists(ctx, "i"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("%v", err)
	}
}

func TestEnvReadsTheContainersEnvironment(t *testing.T) {
	answer := func(s string) *Docker {
		p := filepath.Join(t.TempDir(), "docker")
		if err := os.WriteFile(p, []byte("#!/bin/sh\ncat <<'END'\n"+s+"\nEND\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return &Docker{Bin: p}
	}
	env, err := answer(`["A=1=2","KEY=one\ntwo","EMPTY="]`).Env(context.Background(), "c")
	if err != nil || len(env) != 3 || env["A"] != "1=2" || env["KEY"] != "one\ntwo" {
		t.Fatalf("%v %v", env, err)
	}
	if env, err := answer("null").Env(context.Background(), "c"); err != nil || len(env) != 0 {
		t.Fatalf("%v %v", env, err)
	}
	if _, err := answer(`{"A":"VALUE"}`).Env(context.Background(), "c"); !errors.Is(err, ErrUnreadable) || strings.Contains(err.Error(), "VALUE") {
		t.Fatalf("%v", err)
	}
}

func TestBrowserTagAndDockerfile(t *testing.T) {
	a, b := BrowserTag("agent-farm-runner:c320e81bc7f3"), BrowserTag("my-image:1")
	if a == b || a != BrowserTag("agent-farm-runner:c320e81bc7f3") {
		t.Fatalf("the tag follows the base image and is stable: %s %s", a, b)
	}
	if !regexp.MustCompile(`^agent-farm-runner:[0-9a-f]{12}-browser$`).MatchString(a) {
		t.Errorf("tag %q", a)
	}
	if strings.HasSuffix(RunnerTag(), "-browser") || !regexp.MustCompile(`^agent-farm-runner:[0-9a-f]{12}$`).MatchString(RunnerTag()) {
		t.Errorf("the base tag does not change: %q", RunnerTag())
	}
	df := string(BrowserDockerfile("my-image:1"))
	if strings.Contains(df, "{{") || !strings.Contains(df, "\nFROM my-image:1\n") {
		t.Errorf("the base image is the worker's:\n%s", df)
	}
	for _, want := range []string{
		"@playwright/cli@0.1.27", "install --with-deps chromium", "PLAYWRIGHT_BROWSERS_PATH=/ms-playwright", "PLAYWRIGHT_MCP_BROWSER=chromium",
		"PLAYWRIGHT_MCP_SANDBOX=false", "PLAYWRIGHT_MCP_OUTPUT_DIR=/farm/out/browser", "/opt/farm/browser/SKILL.md", "chmod -R a+rX /ms-playwright /opt/farm",
	} {
		if !strings.Contains(df, want) {
			t.Errorf("the browser image recipe lacks %q", want)
		}
	}
	if strings.Contains(df, "--only-shell") && !strings.Contains(df, "does not work") {
		t.Error("the CLI needs the full Chromium")
	}
	if !strings.Contains(string(BrowserTemplate()), "{{BASE}}") {
		t.Error("the template keeps its placeholder")
	}
}

func TestOpenCodeTagAndDockerfile(t *testing.T) {
	a, b := OpenCodeTag("agent-farm-runner:abc"), OpenCodeTag("my-image:1")
	if a == b || a != OpenCodeTag("agent-farm-runner:abc") || !strings.HasSuffix(a, "-opencode") {
		t.Errorf("tags: %s %s", a, b)
	}
	if a == BrowserTag("agent-farm-runner:abc") {
		t.Error("the opencode and browser tags must differ")
	}
	if df := string(OpenCodeDockerfile("my-image:1")); !strings.Contains(df, "FROM my-image:1\n") || strings.Contains(df, "{{BASE}}") {
		t.Errorf("dockerfile: %s", df)
	}
}

func TestAddHostsGoIntoArgv(t *testing.T) {
	argv := strings.Join(RunSpec{Image: "x", AddHosts: []string{"host.docker.internal:host-gateway"}}.Argv(false), " ")
	if !strings.Contains(argv, "--add-host host.docker.internal:host-gateway") {
		t.Errorf("%s", argv)
	}
}

func TestContainerLogIsCapped(t *testing.T) {
	argv := strings.Join(RunSpec{Image: "x"}.Argv(true), " ")
	for _, want := range []string{"--log-driver json-file", "--log-opt max-size=50m", "--log-opt max-file=2"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv lacks %q: %s", want, argv)
		}
	}
}

func TestServiceFlagsAreOnTheArgv(t *testing.T) {
	spec := RunSpec{Name: "n", Image: "postgres:17", Network: "net", NetworkAliases: []string{"db"}, Labels: map[string]string{protocol.LabelService: "db"},
		CPUs: 1, MemoryMB: 512, PidsLimit: 512, NoNewPrivs: true, DropAllCaps: true, CapAdd: []string{"CHOWN", "SETUID"},
		Tmpfs: []string{"/data:size=512m"}, Env: map[string]string{"POSTGRES_PASSWORD": "sekret"},
		Health: &protocol.ServiceHealth{Test: []string{"CMD", "pg_isready", "-h", "127.0.0.1"}, IntervalS: 2, TimeoutS: 3, Retries: 30, StartPeriodS: 5}}
	argv := strings.Join(spec.Argv(true), " ")
	for _, want := range []string{"--network net", "--network-alias db", "--label farm.service=db", "--cap-drop ALL", "--cap-add CHOWN", "--cap-add SETUID",
		"--security-opt no-new-privileges", "--pids-limit 512", "--memory 512m --memory-swap 512m", "--tmpfs /data:size=512m",
		"--health-cmd pg_isready -h 127.0.0.1 --health-interval 2s --health-timeout 3s --health-start-period 5s --health-retries 30", " postgres:17"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv lacks %q:\n%s", want, argv)
		}
	}
	for _, never := range []string{"sekret", " -v ", "--publish", " -p ", "--restart", "--privileged", "host-gateway"} {
		if strings.Contains(argv, never) {
			t.Errorf("argv has %q:\n%s", never, argv)
		}
	}
}

func TestHealthArgs(t *testing.T) {
	cases := []struct {
		h    *protocol.ServiceHealth
		want string
	}{
		{nil, ""},
		{&protocol.ServiceHealth{}, ""}, // the image's own check
		{&protocol.ServiceHealth{IntervalS: 4}, "--health-interval 4s"},
		{&protocol.ServiceHealth{Disable: true}, "--no-healthcheck"},
		{&protocol.ServiceHealth{Test: []string{"NONE"}}, "--no-healthcheck"},
		{&protocol.ServiceHealth{Test: []string{"CMD-SHELL", "pg_isready -U postgres || exit 1"}}, "--health-cmd pg_isready -U postgres || exit 1"},
		{&protocol.ServiceHealth{Test: []string{"CMD", "redis-cli", "ping"}}, "--health-cmd redis-cli ping"},
		{&protocol.ServiceHealth{Test: []string{"CMD", "sh", "-c", "echo it's ok"}}, `--health-cmd sh -c 'echo it'\''s ok'`},
	}
	for _, c := range cases {
		if got := strings.Join(healthArgs(c.h), " "); got != c.want {
			t.Errorf("%+v: got %q want %q", c.h, got, c.want)
		}
	}
	if a := healthArgs(&protocol.ServiceHealth{Test: []string{"CMD", "a b", ""}}); a[1] != "'a b' ''" {
		t.Errorf("words are quoted: %q", a)
	}
}

func TestParseItemsReadsTheServiceLabel(t *testing.T) {
	items := parseItems("a1|name-a|7|2|db\nb2|name-b|7|2|\nc3|net-c\n")
	if len(items) != 3 || items[0].Service != "db" || items[0].Step != 7 || items[0].Attempt != 2 || items[1].Service != "" || items[2].Name != "net-c" {
		t.Fatalf("%+v", items)
	}
}

func TestAServiceSecretCopyMayHaveSeveralLines(t *testing.T) {
	argv := strings.Join(RunSpec{Image: "x", Env: map[string]string{"FARM_SECRET_PEM": "a-line\nb-line"}}.Argv(false), " ")
	if !strings.Contains(argv, "-e FARM_SECRET_PEM") || strings.Contains(argv, "a-line") {
		t.Fatalf("argv %q", argv)
	}
}
