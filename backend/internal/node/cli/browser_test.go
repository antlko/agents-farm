package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/protocol"
)

// browserDockerBin is a docker stand-in that records its commands, builds the
// browser image on `build` (it keeps the Dockerfile it was given), and says every
// other image exists.
func browserDockerBin(t *testing.T, fail bool) (bin, calls, dockerfile string) {
	t.Helper()
	dir := t.TempDir()
	calls, dockerfile = filepath.Join(dir, "calls"), filepath.Join(dir, "Dockerfile")
	built := filepath.Join(dir, "built")
	build := "touch '" + built + "'; cat > '" + dockerfile + "'; echo 'step 1/3'; exit 0"
	if fail {
		build = "cat > '" + dockerfile + "'; echo 'E: could not download chromium' >&2; exit 1"
	}
	body := "#!/bin/sh\necho \"$@\" >> '" + calls + "'\ncase \"$1\" in\n" +
		" info) echo '{\"NCPU\":8,\"MemTotal\":8589934592,\"ServerVersion\":\"27.0.0-fake\"}' ;;\n" +
		" image) case \"$*\" in *-browser) [ -e '" + built + "' ] || { echo 'Error: No such image' >&2; exit 1; } ;; esac; exit 0 ;;\n" +
		" build) " + build + " ;;\n *) exit 0 ;;\nesac\n"
	bin = filepath.Join(dir, "docker")
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, calls, dockerfile
}

func buildCount(t *testing.T, calls string) int {
	b, _ := os.ReadFile(calls)
	n := 0
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "build ") {
			n++
		}
	}
	return n
}

func setupWith(h *th, fake *nodetest.Fake, extra ...string) int {
	args := []string{"setup", "--server", fake.URL, "--token", "reg_good", "--yes", "--no-service", "--agents", "demo=" + h.script(),
		"--allow-local-repos", "--runner-image", "my-small-image:1", "--slots", "1"}
	return h.run(append(args, extra...)...)
}

func TestSetupBrowserBuildsTheImageOnlyWhenAskedAndOnlyOnce(t *testing.T) {
	h := newTH(t)
	bin, calls, dockerfile := browserDockerBin(t, false)
	h.env.Docker = &container.Docker{Bin: bin}
	fake := nodetest.New()
	defer fake.Close()

	// 1. without the flag nothing is built, nothing is said about the browser
	if code := setupWith(h, fake); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
	}
	if buildCount(t, calls) != 0 || strings.Contains(h.out.String(), "This adds Chromium") {
		t.Fatalf("nothing is downloaded until the user asks for it:\n%s", h.out)
	}
	if hl := fake.Hellos[len(fake.Hellos)-1]; contains(hl.Capabilities, protocol.CapBrowser) {
		t.Errorf("no browser: %v", hl.Capabilities)
	}

	// 2. --browser: says what it adds, builds on the worker's own image, reports the capability
	if code := h.run("setup", "--yes", "--no-service", "--browser"); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
	}
	out := h.out.String()
	tag := container.BrowserTag("my-small-image:1")
	if !strings.Contains(out, "This adds Chromium, about 1.1 GB.") || !strings.Contains(out, "building "+tag) || !strings.Contains(out, "built "+tag) {
		t.Errorf("output:\n%s", out)
	}
	if buildCount(t, calls) != 1 {
		t.Errorf("one build, got %d", buildCount(t, calls))
	}
	if df, _ := os.ReadFile(dockerfile); !strings.Contains(string(df), "\nFROM my-small-image:1\n") || strings.Contains(string(df), "{{") {
		t.Errorf("Dockerfile:\n%s", df)
	}
	if b, _ := os.ReadFile(filepath.Join(h.worker, "config.yaml")); !strings.Contains(string(b), "browser: true") {
		t.Errorf("config:\n%s", b)
	}
	if hl := fake.Hellos[len(fake.Hellos)-1]; !contains(hl.Capabilities, protocol.CapBrowser) {
		t.Errorf("the worker says it has a browser: %v", hl.Capabilities)
	}

	// 3. again: the setting is remembered, the image exists, no second build
	if code := h.run("setup", "--yes", "--no-service"); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
	}
	if buildCount(t, calls) != 1 || !strings.Contains(h.out.String(), "browser image "+tag+" is ready") {
		t.Errorf("builds %d\n%s", buildCount(t, calls), h.out)
	}
	if code := h.run("doctor"); code != 0 || !strings.Contains(h.out.String(), "Browser") || !strings.Contains(h.out.String(), tag) {
		t.Errorf("doctor shows one line for the browser (exit %d):\n%s", code, h.out)
	}

	// 4. --no-browser: off again; the image stays until clean
	if code := h.run("setup", "--yes", "--no-service", "--no-browser"); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
	}
	if !strings.Contains(h.out.String(), "browser is off") || buildCount(t, calls) != 1 {
		t.Errorf("%s", h.out)
	}
	if b, _ := os.ReadFile(filepath.Join(h.worker, "config.yaml")); strings.Contains(string(b), "browser") {
		t.Errorf("config:\n%s", b)
	}
	if hl := fake.Hellos[len(fake.Hellos)-1]; contains(hl.Capabilities, protocol.CapBrowser) {
		t.Errorf("no browser capability any more: %v", hl.Capabilities)
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestSetupBrowserFlagsConflictAndAFailedBuildExplains(t *testing.T) {
	h := newTH(t)
	fake := nodetest.New()
	defer fake.Close()
	if code := setupWith(h, fake, "--browser", "--no-browser"); code != ExitUsage || !strings.Contains(h.errb.String(), "cannot be used together") {
		t.Fatalf("%d\n%s", code, h.errb)
	}
	if len(fake.Registered) != 0 {
		t.Error("a typo never costs a one-time token")
	}

	bin, _, _ := browserDockerBin(t, true)
	h.env.Docker = &container.Docker{Bin: bin}
	code := setupWith(h, fake, "--browser")
	e := h.errb.String()
	if code != ExitError || !strings.Contains(e, "Building the browser image failed.") || !strings.Contains(e, "could not download chromium") ||
		!strings.Contains(e, "farm-node setup --no-browser") || !strings.Contains(e, "Debian or Ubuntu") {
		t.Fatalf("%d\n%s", code, e)
	}
	// the choice is saved: the next setup tries again
	if b, _ := os.ReadFile(filepath.Join(h.worker, "config.yaml")); !strings.Contains(string(b), "browser: true") {
		t.Errorf("config:\n%s", b)
	}
}

func TestSetupHelpMentionsTheBrowserFlags(t *testing.T) {
	h := newTH(t)
	if code := h.run("setup", "--help"); code != 0 {
		t.Fatal(code)
	}
	help := strings.Join(strings.Fields(h.out.String()), " ")
	if !strings.Contains(help, "--browser") || !strings.Contains(help, "--no-browser") || !strings.Contains(help, "about 1.1 GB") {
		t.Errorf("%s", help)
	}
}

func TestFirstSetupAsksForTheBrowser(t *testing.T) {
	const question = "Add a browser, so agents can open pages and take screenshots? About 1.1 GB"
	for _, tc := range []struct {
		name, answer, def string
		args              []string
		asked, on         bool
	}{
		{"enter means yes", "", "(Y/n)", nil, true, true},
		{"no", "n", "(Y/n)", nil, true, false},
		{"own image: enter means no", "", "(y/N)", []string{"--runner-image", "my-small-image:1"}, true, false},
		{"--browser asks nothing", "", "", []string{"--browser"}, false, true},
		{"--no-browser asks nothing", "", "", []string{"--no-browser"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTH(t)
			bin, calls, _ := browserDockerBin(t, false)
			h.env.Docker = &container.Docker{Bin: bin}
			fake := nodetest.New()
			defer fake.Close()
			answers := []string{"claude"}
			if tc.asked {
				answers = append(answers, tc.answer)
			}
			h.ask(append(answers, "n")...) // the last one: sign in claude now?
			if code := h.run(append([]string{"setup", "--server", fake.URL, "--token", "reg_good", "--no-service"}, tc.args...)...); code != 0 {
				t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
			}
			if got := strings.Contains(h.tty.out.String(), question+" "+tc.def); got != tc.asked {
				t.Errorf("asked %v:\n%s", got, h.tty.out.String())
			}
			if on := loadCfg(t, h).Runner.Browser; on != tc.on || (buildCount(t, calls) == 1) != tc.on {
				t.Errorf("browser %v, builds %d", on, buildCount(t, calls))
			}
			// a later setup keeps the answer and does not ask
			h.ask("n")
			if code := h.run("setup", "--no-service"); code != 0 {
				t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
			}
			if strings.Contains(h.tty.out.String(), question) || loadCfg(t, h).Runner.Browser != tc.on {
				t.Errorf("the answer must stay:\n%s", h.tty.out.String())
			}
		})
	}
}

// Without questions the first setup turns the browser on too, unless --no-browser is given or
// the user has an image of their own; a later setup never changes the choice by itself.
func TestFirstSetupWithoutQuestionsTurnsTheBrowserOn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra []string
		on    bool
	}{
		{"plain", nil, true},
		{"--no-browser", []string{"--no-browser"}, false},
		{"own image", []string{"--runner-image", "my-small-image:1"}, false},
		{"own image and --browser", []string{"--runner-image", "my-small-image:1", "--browser"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTH(t)
			bin, calls, _ := browserDockerBin(t, false)
			h.env.Docker = &container.Docker{Bin: bin}
			fake := nodetest.New()
			defer fake.Close()
			args := append([]string{"setup", "--server", fake.URL, "--token", "reg_good", "--yes", "--no-service", "--agents", "demo=" + h.script(),
				"--allow-local-repos", "--slots", "1"}, tc.extra...)
			if code := h.run(args...); code != 0 {
				t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
			}
			if on := loadCfg(t, h).Runner.Browser; on != tc.on {
				t.Fatalf("browser %v, want %v", on, tc.on)
			}
			b, _ := os.ReadFile(calls)
			if built := strings.Contains(string(b), "-browser"); built != tc.on {
				t.Errorf("browser image built: %v\n%s", built, b)
			}
			// a later setup keeps it either way
			if code := h.run("setup", "--yes", "--no-service"); code != 0 {
				t.Fatalf("exit %d\n%s\n%s", code, h.out, h.errb)
			}
			if loadCfg(t, h).Runner.Browser != tc.on {
				t.Error("a later setup changed the choice")
			}
		})
	}
}
