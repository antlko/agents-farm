package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, file, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The installer writes the lines and uninstall removes them: one spelling.
func TestInstallerLinesMatchInstallScript(t *testing.T) {
	script := get(t, "../../api/install.sh")
	for _, want := range []string{"PATH_LINE='" + installerPathLine + "'", "FISH_LINE='" + installerFishLine + "'"} {
		if !strings.Contains(script, want) {
			t.Errorf("install.sh lacks %s", want)
		}
	}
}

func TestUninstallRemovesPathLine(t *testing.T) {
	h := newTH(t)
	bin := filepath.Join(h.home, ".local", "bin", "farm-node")
	put(t, bin, "x", 0o755)
	h.env.Exe = func() (string, error) { return bin, nil }

	mine := "alias a=b\nexport PATH=\"$HOME/.local/bin:$PATH\"\n" // the user's own, no marker
	zshrc := filepath.Join(h.home, ".zshrc")
	put(t, zshrc, mine+installerPathLine+"\nx=1", 0o600)
	dotfile := filepath.Join(h.home, "dotfiles", "profile")
	put(t, dotfile, installerPathLine+"\n", 0o644)
	profile := filepath.Join(h.home, ".profile")
	if err := os.Symlink(dotfile, profile); err != nil {
		t.Fatal(err)
	}
	fish := filepath.Join(h.home, ".config", "fish", "conf.d", "farm-node.fish")
	put(t, fish, installerFishLine+"\n", 0o644)

	if code := h.run("uninstall", "--yes"); code != ExitOK {
		t.Fatalf("exit %d: %s%s", code, h.out, h.errb)
	}
	if got := get(t, zshrc); got != mine+"x=1" {
		t.Errorf(".zshrc = %q", got)
	}
	if st, _ := os.Stat(zshrc); st.Mode().Perm() != 0o600 {
		t.Errorf(".zshrc mode = %v", st.Mode())
	}
	if st, _ := os.Lstat(profile); st.Mode()&os.ModeSymlink == 0 || get(t, dotfile) != "" {
		t.Errorf("symlinked .profile: mode %v, content %q", st.Mode(), get(t, dotfile))
	}
	if _, err := os.Stat(fish); err == nil {
		t.Error("the fish file is still there")
	}
	if !strings.Contains(h.out.String(), "Removed the PATH line from "+zshrc) {
		t.Errorf("output:\n%s", h.out)
	}
	if left, _ := filepath.Glob(filepath.Join(h.home, ".farm-node-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestUninstallKeepsPathLineForOtherPrograms(t *testing.T) {
	h := newTH(t)
	bin := filepath.Join(h.home, ".local", "bin", "farm-node")
	put(t, bin, "x", 0o755)
	put(t, filepath.Join(filepath.Dir(bin), "other-tool"), "x", 0o755)
	h.env.Exe = func() (string, error) { return bin, nil }
	zshrc := filepath.Join(h.home, ".zshrc")
	put(t, zshrc, installerPathLine+"\n", 0o644)

	if code := h.run("uninstall", "--yes"); code != ExitOK {
		t.Fatalf("exit %d: %s%s", code, h.out, h.errb)
	}
	if got := get(t, zshrc); got != installerPathLine+"\n" {
		t.Errorf(".zshrc = %q", got)
	}
	if _, err := os.Stat(bin); err == nil {
		t.Error("the program is still there")
	}
	if !strings.Contains(h.out.String(), "Kept the PATH line in "+zshrc) {
		t.Errorf("output:\n%s", h.out)
	}
}

func TestUninstallAskedAndDeclinedTouchesNothing(t *testing.T) {
	h := newTH(t)
	zshrc := filepath.Join(h.home, ".zshrc")
	put(t, zshrc, installerPathLine+"\n", 0o644)
	h.ask("n")
	if code := h.run("uninstall"); code != ExitOK {
		t.Fatalf("exit %d: %s%s", code, h.out, h.errb)
	}
	if got := get(t, zshrc); got != installerPathLine+"\n" {
		t.Errorf(".zshrc = %q", got)
	}
}
