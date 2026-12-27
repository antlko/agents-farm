package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/protocol"
)

// browserDocker answers `info`, says every image exists except the ones whose
// name ends in -browser while the file "nobrowser" exists.
func browserDocker(t *testing.T) (bin, noBrowser string) {
	t.Helper()
	dir := t.TempDir()
	noBrowser = filepath.Join(dir, "nobrowser")
	bin = filepath.Join(dir, "docker")
	body := "#!/bin/sh\ncase \"$1\" in\n info) echo '{\"NCPU\":8,\"MemTotal\":17179869184,\"ServerVersion\":\"27\"}' ;;\n" +
		" image) case \"$*\" in *-browser) if [ -e '" + noBrowser + "' ]; then echo 'Error: No such image' >&2; exit 1; fi ;; esac; exit 0 ;;\n *) exit 0 ;;\nesac\n"
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, noBrowser
}

func hasCap(h protocol.HelloRequest, c string) bool {
	for _, x := range h.Capabilities {
		if x == c {
			return true
		}
	}
	return false
}

func TestBrowserCapabilityNeedsTheSetupAndTheImage(t *testing.T) {
	for name, tc := range map[string]struct {
		browser, imageExists bool
		wantCap, wantProblem bool
	}{
		"set up and built":  {true, true, true, false},
		"set up, not built": {true, false, false, true},
		"not set up":        {false, true, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			bin, noBrowser := browserDocker(t)
			if !tc.imageExists {
				os.WriteFile(noBrowser, nil, 0o644)
			}
			r, _ := newRigWith(t, bin, func(d *Daemon, _ *nodetest.Fake) { d.Cfg.Runner.Browser = tc.browser })
			eventually(t, 10*time.Second, "hello and heartbeat", func() bool { return r.fake.HelloCount() >= 1 && r.fake.HeartbeatCount() >= 1 })
			h, _ := r.fake.LastHello()
			if hasCap(h, protocol.CapBrowser) != tc.wantCap || !hasCap(h, protocol.CapDocker) {
				t.Fatalf("capabilities %v", h.Capabilities)
			}
			hb, _ := r.fake.LastHeartbeat()
			var got *protocol.Problem
			for i, p := range hb.Problems {
				if p.Code == protocol.ProblemBrowserMissing {
					got = &hb.Problems[i]
				}
			}
			if (got != nil) != tc.wantProblem {
				t.Fatalf("problems %+v", hb.Problems)
			}
			if got != nil && (got.Blocking || got.Message != "The browser image is not built. Steps that need a browser go to other workers." || got.Fix != "Run: farm-node setup") {
				t.Errorf("a missing browser blocks nothing: %+v", got)
			}
			if r.d.Cfg.Runner.Browser && r.d.browserImage() != container.BrowserTag(r.d.image()) {
				t.Error("the browser image is built on the worker's runner image")
			}
		})
	}
}
