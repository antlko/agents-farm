package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/container"
	"agent-farm/internal/protocol"
)

// needBrowser is the separate switch of the browser tests (FARM_BROWSER_TESTS=1,
// make test-browser): the image is about 1.1 GB and takes a few minutes to build
// the first time. It builds the browser layer on top of the worker's bundled
// runner image (or FARM_TEST_BROWSER_BASE), under a test tag of its own, never
// under agent-farm-runner. It returns that tag.
func needBrowser(t *testing.T) string {
	t.Helper()
	if os.Getenv("FARM_BROWSER_TESTS") != "1" {
		t.Skip("set FARM_BROWSER_TESTS=1 to run the browser tests (make test-browser)")
	}
	d := &container.Docker{}
	ctx := context.Background()
	if _, err := d.Info(ctx); err != nil {
		t.Fatalf("browser tests need a running Docker: %v", err)
	}
	base := os.Getenv("FARM_TEST_BROWSER_BASE")
	if base == "" {
		base = container.RunnerTag()
	}
	if ok, err := d.ImageExists(ctx, base); err != nil {
		t.Fatal(err)
	} else if !ok {
		t.Skipf("the base image %s is not on this machine (run farm-node setup, or set FARM_TEST_BROWSER_BASE)", base)
	}
	tag := "farm-browser-test:" + strings.TrimPrefix(container.BrowserTag(base), "agent-farm-runner:")
	if ok, err := d.ImageExists(ctx, tag); err != nil {
		t.Fatal(err)
	} else if !ok {
		logPath := filepath.Join(t.TempDir(), "browser-build.log")
		f, err := os.Create(logPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		t.Logf("building %s on %s (a few minutes); log: %s", tag, base, logPath)
		if err := d.Build(ctx, tag, container.BrowserDockerfile(base), f); err != nil {
			b, _ := os.ReadFile(logPath)
			t.Fatalf("the browser image does not build: %v\n%s", err, lastLines(string(b), 15))
		}
	}
	return tag
}

// The image builds, and under the real limits of a step (the worker's user, no
// capabilities, no-new-privileges, 2 CPUs, 4 GB, pids 1024, the default 64 MB
// /dev/shm) Chromium opens a page served in the same container, clicks, reads
// the new text and writes a PNG that the worker accepts (spec 7.3, 11).
func TestBrowserImageOpensALocalPageAndTakesAScreenshot(t *testing.T) {
	tag := needBrowser(t)
	e := dockerEnv(t)
	e.r.BrowserImage = func() string { return tag }
	e.script("look.sh", `mkdir -p /tmp/site /farm/out/artifacts
cat > /tmp/site/index.html <<'HTML'
<!doctype html><title>t</title><button id="b" onclick="document.getElementById('t').textContent='Clicked ok'">Go</button><p id="t">start</p>
HTML
cd /tmp/site
python3 -m http.server 8123 --bind 127.0.0.1 > /tmp/srv.log 2>&1 &
sleep 1
cd /tmp
playwright-cli open http://127.0.0.1:8123/
playwright-cli click "#b"
echo "page-text=$(playwright-cli eval "document.getElementById('t').textContent")"
playwright-cli screenshot --filename=/farm/out/artifacts/page.png
playwright-cli close
echo "user=$(id -u) caps=$(grep CapEff /proc/self/status | tr -d '\t ')"
ls /opt/farm/browser/SKILL.md
`)
	a := e.assign(1, "agent")
	a.Needs = []string{protocol.NeedBrowser}
	a.Limits = protocol.Limits{CPUs: 2, MemoryMB: 4096}
	a.TimeoutS = 300
	res := e.runStep(a)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed {
		t.Fatalf("%+v (%s)\n%s", res, msg(res), log)
	}
	if !strings.Contains(log, "Clicked ok") || !strings.Contains(log, "/opt/farm/browser/SKILL.md") {
		t.Errorf("the click did not change the page:\n%s", log)
	}
	if !strings.Contains(log, "caps=CapEff:0000000000000000") || strings.Contains(log, "user=0\n") {
		t.Errorf("the browser must run as a normal user without capabilities:\n%s", log)
	}
	if names := e.fake.ArtifactNames(1, 1); len(names) != 1 || names[0] != "page.png" {
		t.Errorf("the worker accepts the screenshot: %v\n%s", names, log)
	}
	e.noLeftovers()
}
