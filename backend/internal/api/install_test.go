package api_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// runInstaller pipes the served install.sh into `sh -s -- args` like the
// documented `curl ... | sh -s -- --token ...`, with an isolated HOME.
func runInstaller(t *testing.T, e *env, home string, args ...string) (string, error) {
	t.Helper()
	return runInstallerEnv(t, e, home, nil, args...)
}

func runInstallerEnv(t *testing.T, e *env, home string, extra []string, args ...string) (string, error) {
	t.Helper()
	script := installScriptOf(e)
	cmd := exec.Command("sh", append([]string{"-s", "--"}, args...)...)
	cmd.Stdin = strings.NewReader(script)
	cmd.Env = []string{"HOME=" + home, "TMPDIR=" + filepath.Join(home, "tmp"), "PATH=/usr/bin:/bin:/usr/sbin:/sbin:/usr/local/bin:/opt/homebrew/bin"}
	cmd.Env = append(cmd.Env, extra...) // a later PATH wins
	os.MkdirAll(filepath.Join(home, "tmp"), 0o755)
	out, err := cmd.CombinedOutput()
	if left, _ := os.ReadDir(filepath.Join(home, "tmp")); len(left) != 0 {
		t.Errorf("the installer left temporary files behind: %v", left)
	}
	return string(out), err
}

var cachedScript string

func installScriptOf(e *env) string {
	if cachedScript == "" {
		cachedScript = string(e.req(e.web, "GET", "/install.sh", nil, nil).Body)
	}
	return cachedScript
}

func TestInstallScriptEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	e := newEnv(t)
	cachedScript = ""
	installScriptOf(e)
	name := "farm-node-" + runtime.GOOS + "-" + runtime.GOARCH
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin") || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("unsupported platform for the installer")
	}
	// a fake farm-node that records its arguments and answers `service` calls
	fake := "#!/bin/sh\necho \"$@\" >> \"$HOME/calls.txt\"\ncase \"$1 $2\" in 'service status') exit ${STATUS_RC:-1};; esac\n"
	sum := sha256.Sum256([]byte(fake))
	os.WriteFile(filepath.Join(e.dl, name), []byte(fake), 0o644)
	os.WriteFile(filepath.Join(e.dl, "SHA256SUMS"), []byte(hex.EncodeToString(sum[:])+"  "+name+"\n0000  other-file\n"), 0o644)

	// with a token: installs, then execs `farm-node setup --server <url> <flags...>`
	home := t.TempDir()
	out, err := runInstaller(t, e, home, "--token", "reg_abc", "--name", "pve-vm")
	if err != nil {
		t.Fatalf("installer failed: %v\n%s", err, out)
	}
	bin := filepath.Join(home, ".local", "bin", "farm-node")
	if st, err := os.Stat(bin); err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("binary not installed or not executable: %v", err)
	}
	calls, _ := os.ReadFile(filepath.Join(home, "calls.txt"))
	if want := "setup --server " + e.srv.URL + " --token reg_abc --name pve-vm\n"; string(calls) != want {
		t.Fatalf("farm-node was called with %q, want %q\n%s", calls, want, out)
	}
	if !strings.Contains(out, "Downloading "+name) || !strings.Contains(out, "is not on your PATH") {
		t.Fatalf("output:\n%s", out)
	}

	// without a token: only updates; no service installed (status exits 3) -> says how to connect
	home2 := t.TempDir()
	out, err = runInstaller(t, e, home2)
	if err != nil {
		t.Fatalf("update failed: %v\n%s", err, out)
	}
	calls, _ = os.ReadFile(filepath.Join(home2, "calls.txt"))
	if string(calls) != "service status\n" || !strings.Contains(out, "No worker service is installed") || !strings.Contains(out, "Connect worker") {
		t.Fatalf("update without service: calls=%q\n%s", calls, out)
	}
	// with an installed service (status exits 0 running, 3 stopped): stop, then start
	for _, rc := range []string{"0", "3"} {
		os.WriteFile(filepath.Join(e.dl, name), []byte(strings.Replace(fake, "${STATUS_RC:-1}", rc, 1)), 0o644)
		fake2, _ := os.ReadFile(filepath.Join(e.dl, name))
		s2 := sha256.Sum256(fake2)
		os.WriteFile(filepath.Join(e.dl, "SHA256SUMS"), []byte(hex.EncodeToString(s2[:])+"  "+name+"\n"), 0o644)
		home3 := t.TempDir()
		out, err = runInstaller(t, e, home3)
		calls, _ = os.ReadFile(filepath.Join(home3, "calls.txt"))
		if err != nil || string(calls) != "service status\nservice stop\nservice start\n" || !strings.Contains(out, "service was restarted") {
			t.Fatalf("update with service (status %s): %v calls=%q\n%s", rc, err, calls, out)
		}
	}

	// a download that does not match SHA256SUMS installs nothing
	os.WriteFile(filepath.Join(e.dl, "SHA256SUMS"), []byte(strings.Repeat("0", 64)+"  "+name+"\n"), 0o644)
	home4 := t.TempDir()
	out, err = runInstaller(t, e, home4, "--token", "reg_abc")
	if err == nil || !strings.Contains(out, "does not match its checksum") {
		t.Fatalf("checksum mismatch must fail: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home4, ".local", "bin", "farm-node")); err == nil {
		t.Fatal("a file with a wrong checksum was installed")
	}
	// the checksum list without our file
	os.WriteFile(filepath.Join(e.dl, "SHA256SUMS"), []byte("00  something-else\n"), 0o644)
	if out, err = runInstaller(t, e, t.TempDir()); err == nil || !strings.Contains(out, "no entry for "+name) {
		t.Fatalf("missing entry: %v\n%s", err, out)
	}
	// the server is unreachable
	e.srv.Close()
	if out, err = runInstaller(t, e, t.TempDir()); err == nil {
		t.Fatalf("expected failure when the farm is down:\n%s", out)
	}
}

func TestInstallScriptAddsPath(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin") || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("unsupported platform for the installer")
	}
	e := newEnv(t)
	cachedScript = ""
	installScriptOf(e)
	name := "farm-node-" + runtime.GOOS + "-" + runtime.GOARCH
	fake := []byte("#!/bin/sh\nif [ \"$1\" = setup ]; then echo SETUP-RAN; exit ${SETUP_RC:-0}; fi\nexit 1\n")
	sum := sha256.Sum256(fake)
	os.WriteFile(filepath.Join(e.dl, name), fake, 0o644)
	os.WriteFile(filepath.Join(e.dl, "SHA256SUMS"), []byte(hex.EncodeToString(sum[:])+"  "+name+"\n"), 0o644)

	const line = `export PATH="$HOME/.local/bin:$PATH" # added by the farm-node installer`
	const fishLine = `set -gx PATH "$HOME/.local/bin" $PATH # added by the farm-node installer`
	all := []string{".zshrc", ".bashrc", ".bash_profile", ".bash_login", ".profile", ".config/fish/conf.d/farm-node.fish"}
	cases := []struct {
		name, shell, line string
		before            map[string]string
		want              []string // files that must hold the line; no other may
	}{
		{"zsh", "/bin/zsh", line, nil, []string{".zshrc"}},
		{"zsh, no final newline", "/bin/zsh", line, map[string]string{".zshrc": "alias a=b"}, []string{".zshrc"}},
		{"bash", "/bin/bash", line, nil, []string{".bashrc", ".profile"}},
		{"bash with .bash_profile", "/bin/bash", line, map[string]string{".bash_profile": "x=1\n"}, []string{".bashrc", ".bash_profile"}},
		{"fish", "/usr/bin/fish", fishLine, nil, []string{".config/fish/conf.d/farm-node.fish"}},
		{"unknown shell", "", line, nil, []string{".profile"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			for f, body := range c.before {
				os.WriteFile(filepath.Join(home, f), []byte(body), 0o644)
			}
			var out string
			for range 2 { // running the installer again adds nothing
				var err error
				out, err = runInstallerEnv(t, e, home, []string{"SHELL=" + c.shell}, "--token", "reg_abc")
				if err != nil {
					t.Fatalf("installer failed: %v\n%s", err, out)
				}
			}
			// the hint for the current terminal comes last, after setup's output
			if i, j := strings.Index(out, "SETUP-RAN"), strings.Index(out, "first run:"); i < 0 || j < i {
				t.Errorf("no PATH hint after setup:\n%s", out)
			}
			for _, f := range all {
				b, err := os.ReadFile(filepath.Join(home, f))
				wanted := slices.Contains(c.want, f)
				if n := strings.Count(string(b), c.line+"\n"); wanted && n != 1 {
					t.Errorf("%s holds the line %d times: %q", f, n, b)
				}
				if _, had := c.before[f]; !wanted && !had && err == nil {
					t.Errorf("%s must not be created", f)
				}
				if before := c.before[f]; !strings.HasPrefix(string(b), before) {
					t.Errorf("%s lost its content: %q", f, b)
				}
				if before := c.before[f]; wanted && before != "" && !strings.HasSuffix(before, "\n") && !strings.HasPrefix(string(b), before+"\n") {
					t.Errorf("%s: the line was glued to the last one: %q", f, b)
				}
			}
		})
	}

	t.Run("a new shell finds farm-node", func(t *testing.T) {
		home := t.TempDir()
		if out, err := runInstallerEnv(t, e, home, []string{"SHELL=/bin/sh"}, "--token", "reg_abc"); err != nil {
			t.Fatalf("installer failed: %v\n%s", err, out)
		}
		cmd := exec.Command("sh", "-c", `. "$HOME/.profile" && command -v farm-node`)
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		if want := filepath.Join(home, ".local", "bin", "farm-node"); err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatalf("command -v farm-node: %v %q, want %q", err, out, want)
		}
	})
	t.Run("already on PATH", func(t *testing.T) {
		home := t.TempDir()
		path := "PATH=" + filepath.Join(home, ".local", "bin") + ":/usr/bin:/bin:/usr/sbin:/sbin"
		out, err := runInstallerEnv(t, e, home, []string{"SHELL=/bin/zsh", path}, "--token", "reg_abc")
		if _, serr := os.Stat(filepath.Join(home, ".zshrc")); err != nil || serr == nil || strings.Contains(out, "your PATH") {
			t.Fatalf("PATH must be left alone: %v\n%s", err, out)
		}
	})
	t.Run("unwritable startup file does not stop the install", func(t *testing.T) {
		home := t.TempDir()
		os.Mkdir(filepath.Join(home, ".zshrc"), 0o755) // a folder cannot be appended to, even by root
		out, err := runInstallerEnv(t, e, home, []string{"SHELL=/bin/zsh"}, "--token", "reg_abc")
		if err != nil || !strings.Contains(out, "Add this line") || !strings.Contains(out, "SETUP-RAN") {
			t.Fatalf("%v\n%s", err, out)
		}
	})
	t.Run("setup's exit code survives", func(t *testing.T) {
		out, err := runInstallerEnv(t, e, t.TempDir(), []string{"SETUP_RC=7"}, "--token", "reg_abc")
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 7 || !strings.Contains(out, "first run:") {
			t.Fatalf("%v\n%s", err, out)
		}
	})
}

// install-llm.sh, the Linux and macOS installer of the model machine program: the
// address is filled in, the download is checked against SHA256SUMS, and with a
// token it runs `farm-llm setup` and then `farm-llm run`.
func TestInstallLLMScriptEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin") || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("unsupported platform for the installer")
	}
	e := newEnv(t)
	script := string(e.req(e.web, "GET", "/install-llm.sh", nil, nil).Body)
	if strings.Contains(script, "__PUBLIC_URL__") || !strings.Contains(script, "'"+e.srv.URL+"'") {
		t.Fatal("the address is not filled in")
	}
	if out, err := exec.Command("sh", "-n", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("sh -n: %v\n%s", err, out)
	}
	name := "farm-llm-" + runtime.GOOS + "-" + runtime.GOARCH
	fake := "#!/bin/sh\necho \"$@\" >> \"$HOME/calls.txt\"\n"
	sum := sha256.Sum256([]byte(fake))
	os.WriteFile(filepath.Join(e.dl, name), []byte(fake), 0o644)
	os.WriteFile(filepath.Join(e.dl, "SHA256SUMS"), []byte(hex.EncodeToString(sum[:])+"  "+name+"\n"), 0o644)
	run := func(home string, args ...string) (string, error) {
		cmd := exec.Command("sh", append([]string{"-s", "--"}, args...)...)
		cmd.Stdin = strings.NewReader(script)
		cmd.Env = []string{"HOME=" + home, "TMPDIR=" + filepath.Join(home, "tmp"), "PATH=/usr/bin:/bin:/usr/sbin:/sbin:/usr/local/bin:/opt/homebrew/bin"}
		os.MkdirAll(filepath.Join(home, "tmp"), 0o755)
		out, err := cmd.CombinedOutput()
		if left, _ := os.ReadDir(filepath.Join(home, "tmp")); len(left) != 0 {
			t.Errorf("temporary files left behind: %v", left)
		}
		return string(out), err
	}
	home := t.TempDir()
	out, err := run(home, "--token", "lreg_abc", "--model-port", "1234")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	calls, _ := os.ReadFile(filepath.Join(home, "calls.txt"))
	if want := "setup --server " + e.srv.URL + " --no-start --token lreg_abc --model-port 1234\nrun\n"; string(calls) != want {
		t.Fatalf("farm-llm was called with %q, want %q\n%s", calls, want, out)
	}
	if st, err := os.Stat(filepath.Join(home, ".local", "bin", "farm-llm")); err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("not installed: %v", err)
	}
	// --home goes on to run, so that it reads what setup wrote
	homeH := t.TempDir()
	if out, err = run(homeH, "--token", "lreg_abc", "--home", "/data/llm"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	calls, _ = os.ReadFile(filepath.Join(homeH, "calls.txt"))
	if want := "setup --server " + e.srv.URL + " --no-start --token lreg_abc --home /data/llm\nrun --home /data/llm\n"; string(calls) != want {
		t.Fatalf("with --home: %q, want %q", calls, want)
	}
	// no HOME: the message, not "unbound variable"
	cmd := exec.Command("sh", "-s", "--")
	cmd.Stdin = strings.NewReader(script)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if b, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(b), "HOME is not set.") || strings.Contains(string(b), "unbound") {
		t.Fatalf("no HOME: %v\n%s", err, b)
	}
	// no token: only the update
	home2 := t.TempDir()
	if out, err = run(home2); err != nil || !strings.Contains(out, "Updated farm-llm") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home2, "calls.txt")); err == nil {
		t.Error("an update must not run the program")
	}
	// a wrong checksum installs nothing and runs nothing
	os.WriteFile(filepath.Join(e.dl, "SHA256SUMS"), []byte(strings.Repeat("0", 64)+"  "+name+"\n"), 0o644)
	home3 := t.TempDir()
	if out, err = run(home3, "--token", "lreg_abc"); err == nil || !strings.Contains(out, "does not match its checksum") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home3, ".local", "bin", "farm-llm")); err == nil {
		t.Fatal("installed with a wrong checksum")
	}
}
