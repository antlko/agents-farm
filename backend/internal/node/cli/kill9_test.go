package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/protocol"
)

const killTestImage = "farm-test-runner:dev"

// TestDockerKill9ThenRestartFinishesTheStep is the acceptance test of
// contract C: the real farm-node binary runs a step, is killed with SIGKILL,
// is started again, and the step finishes with a complete log.
func TestDockerKill9ThenRestartFinishesTheStep(t *testing.T) {
	if os.Getenv("FARM_DOCKER_TESTS") != "1" {
		t.Skip("set FARM_DOCKER_TESTS=1 to run Docker tests")
	}
	d := &container.Docker{}
	ctx := context.Background()
	if _, err := d.Info(ctx); err != nil {
		t.Fatalf("Docker tests need a running Docker: %v", err)
	}
	if ok, err := d.ImageExists(ctx, killTestImage); err != nil {
		t.Fatalf("Docker tests need a running Docker: %v", err)
	} else if !ok {
		if err := d.Build(ctx, killTestImage, []byte("FROM alpine:3\nRUN apk add --no-cache git\n"), io.Discard); err != nil {
			t.Skipf("cannot build the test image: %v", err)
		}
	}
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "farm-node")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../cmd/farm-node").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	userHome := filepath.Join(tmp, "home")
	workerHome := filepath.Join(tmp, "worker")
	os.MkdirAll(userHome, 0o755)
	realHome, _ := os.UserHomeDir()
	env := append(os.Environ(), "HOME="+userHome, "FARM_NODE_HOME="+workerHome, "NO_COLOR=1")
	if _, err := os.Stat(filepath.Join(realHome, ".docker")); err == nil {
		env = append(env, "DOCKER_CONFIG="+filepath.Join(realHome, ".docker")) // only so the docker CLI finds its context
	}
	t.Cleanup(func() {
		cs, _ := d.ListContainers(ctx, workerHome)
		for _, c := range cs {
			_ = d.Remove(ctx, c.ID)
		}
		ns, _ := d.ListNetworks(ctx, workerHome)
		for _, n := range ns {
			_ = d.NetworkRemove(ctx, n.Name)
		}
	})

	fake := nodetest.New()
	defer fake.Close()
	root := t.TempDir()
	bare := filepath.Join(root, "origin.git")
	sh := func(dir, name string, args ...string) {
		c := exec.Command(name, args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
	}
	sh(root, "git", "init", "--bare", "-b", "main", bare)
	sh(root, "git", "clone", bare, filepath.Join(root, "seed"))
	os.WriteFile(filepath.Join(root, "seed", "README.md"), []byte("hi\n"), 0o644)
	sh(filepath.Join(root, "seed"), "git", "add", "-A")
	sh(filepath.Join(root, "seed"), "git", "commit", "-m", "init")
	sh(filepath.Join(root, "seed"), "git", "push", "origin", "HEAD:refs/heads/main")

	agent := filepath.Join(tmp, "agent.sh")
	os.WriteFile(agent, []byte("#!/bin/sh\necho before-kill\nsleep 8\necho after-restart\necho data > /workspace/f.txt\n"), 0o755)

	// real binary, real flags: the same ones the e2e test will use
	setup := exec.Command(bin, "setup", "--server", fake.URL, "--token", "reg_good", "--yes", "--no-service",
		"--agents", "demo="+agent, "--allow-local-repos", "--runner-image", killTestImage, "--slots", "1", "--name", "kill9")
	setup.Env = env
	var sout bytes.Buffer
	setup.Stdout, setup.Stderr = &sout, &sout
	if err := setup.Run(); err != nil {
		t.Fatalf("setup: %v\n%s", err, sout.String())
	}
	if !strings.Contains(sout.String(), "Next: farm-node status") {
		t.Errorf("setup output:\n%s", sout.String())
	}

	a := protocol.Assignment{StepID: 77, Attempt: 1, TaskID: 5, TaskTitle: "t", Project: "p", Profile: "demo", Slots: 1,
		Limits: protocol.Limits{CPUs: 1, MemoryMB: 512}, TimeoutS: 300, Step: protocol.AssignmentStep{Key: "code", Type: "agent", Name: "Code"},
		Repo: protocol.AssignmentRepo{URL: "file://" + bare, BaseBranch: "main"}, Prompt: "go", Secrets: []string{}}
	fake.Enqueue(a)

	start := func() *exec.Cmd {
		c := exec.Command(bin, "run")
		c.Env = env
		var b bytes.Buffer
		c.Stdout, c.Stderr = &b, &b
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := start()
	deadline := time.Now().Add(90 * time.Second)
	for !strings.Contains(fake.Log(77, 1), "before-kill") {
		if time.Now().After(deadline) {
			first.Process.Kill()
			t.Fatalf("the step never produced output; log:\n%s", fake.Log(77, 1))
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := first.Process.Kill(); err != nil { // SIGKILL
		t.Fatal(err)
	}
	_ = first.Wait()
	if _, ok := fake.Result(77, 1); ok {
		t.Fatal("a killed worker cannot have sent a result")
	}
	if cs, _ := d.ListContainers(ctx, workerHome); len(cs) != 1 {
		t.Fatalf("the container must survive the kill: %v", cs)
	}

	second := start()
	defer func() { second.Process.Kill(); second.Wait() }()
	res, err := fake.WaitResult(77, 1, 120*time.Second)
	if err != nil {
		t.Fatalf("%v\nlog:\n%s", err, fake.Log(77, 1))
	}
	if res.Outcome != protocol.OutcomePassed || res.Patch == nil || res.Patch.Additions != 1 {
		t.Fatalf("result after restart: %+v (%s)", res, msg2(res))
	}
	log := fake.Log(77, 1)
	for _, want := range []string{"before-kill", "after-restart", "The container exited with code 0"} {
		if strings.Count(log, want) != 1 {
			t.Errorf("%q must appear exactly once in the complete log:\n%s", want, log)
		}
	}
	if res.LogSize != int64(len(log)) {
		t.Errorf("log_size %d vs uploaded %d", res.LogSize, len(log))
	}
	if !strings.Contains(string(fake.Patch(77)), "f.txt") {
		t.Errorf("patch: %s", fake.Patch(77))
	}
}

func msg2(r protocol.ResultRequest) string {
	if r.Message != nil {
		return *r.Message
	}
	return ""
}
