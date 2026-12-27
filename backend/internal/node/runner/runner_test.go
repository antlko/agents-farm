package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/container"
	"agent-farm/internal/protocol"
)

func TestReadOutFileRefusesSymlinksAndHugeFiles(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(t.TempDir(), "host-secret")
	os.WriteFile(secret, []byte("TOP SECRET"), 0o600)
	os.Symlink(secret, filepath.Join(dir, "question.md"))
	if b, err := ReadOutFile(dir, "question.md", 1024); err == nil || b != nil {
		t.Fatalf("symlink must be refused, got %q %v", b, err)
	}
	os.WriteFile(filepath.Join(dir, "big.md"), make([]byte, 2048), 0o600)
	if _, err := ReadOutFile(dir, "big.md", 1024); err == nil {
		t.Fatal("oversize file must be refused")
	}
	os.Mkdir(filepath.Join(dir, "review.json"), 0o700)
	if _, err := ReadOutFile(dir, "review.json", 1024); err == nil {
		t.Fatal("a directory must be refused")
	}
	if b, err := ReadOutFile(dir, "missing", 1024); b != nil || err != nil {
		t.Fatalf("missing file is (nil,nil), got %v %v", b, err)
	}
	os.WriteFile(filepath.Join(dir, "ok.md"), []byte("hi"), 0o600)
	if b, err := ReadOutFile(dir, "ok.md", 1024); err != nil || string(b) != "hi" {
		t.Fatalf("regular file: %q %v", b, err)
	}
}

func TestParseNumstat(t *testing.T) {
	a, d := ParseNumstat("3\t1\tfile.go\n-\t-\timg.png\n10\t0\tb.txt\n")
	if a != 13 || d != 1 {
		t.Fatalf("got +%d -%d", a, d)
	}
}

func TestDiffScriptUsesPristineAndNoHostPaths(t *testing.T) {
	s := diffScript(strings.Repeat("a", 40))
	for _, want := range []string{"--git-dir=/pristine", "--work-tree=/workspace", "core.hooksPath=/dev/null", "core.fsmonitor=false", "GIT_INDEX_FILE=/tmp/farm.index", "--binary --full-index"} {
		if !strings.Contains(s, want) {
			t.Errorf("diff script lacks %q", want)
		}
	}
}

func TestSinkReplayIsIdenticalAndMasked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	s, err := newSink(path, false)
	if err != nil {
		t.Fatal(err)
	}
	s.SetSecrets([]string{"hunter2hunter2"})
	s.Line("[farm] prelude")
	pre, _ := s.Snapshot()
	write := func() {
		s.Line("key is hunter2hunter2 ok")
		s.Line("second")
	}
	write()
	s.Flush()
	first, _ := os.ReadFile(path)
	if strings.Contains(string(first), "hunter2") {
		t.Fatalf("secret leaked: %q", first)
	}
	if err := s.Reset(pre); err != nil {
		t.Fatal(err)
	}
	write()
	s.Flush()
	second, _ := os.ReadFile(path)
	if string(first) != string(second) {
		t.Fatalf("replay differs:\n%q\n%q", first, second)
	}
	if s.Size() != int64(len(second)) {
		t.Fatalf("size %d vs %d", s.Size(), len(second))
	}
}

func TestSinkCapsAtServerLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	s, _ := newSink(path, false)
	s.cw.limit = 100
	for i := 0; i < 20; i++ {
		s.Line(strings.Repeat("x", 30))
	}
	fi, _ := os.Stat(path)
	if fi.Size() > 100+int64(len(s.cw.notice)) {
		t.Fatalf("log grew to %d", fi.Size())
	}
}

func TestSecretFetchOnlyForNamedSecretsAndReservedNamesDropped(t *testing.T) {
	if !secretName.MatchString("STRIPE_TEST_KEY") || secretName.MatchString("lower") || !container.ReservedEnvName("PATH") {
		t.Fatal("secret name rules")
	}
	_ = protocol.Assignment{}
}
