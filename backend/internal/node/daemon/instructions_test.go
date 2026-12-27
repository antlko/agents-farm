package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/protocol"
)

// fakeDocker is a shell script that stands in for docker: `info` answers, an image
// inspect says "no such image" until a build ran, and every call is logged.
func fakeDocker(t *testing.T) (bin, calls string) {
	t.Helper()
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls")
	bin = filepath.Join(dir, "docker")
	script := `#!/bin/sh
echo "$@" >> ` + calls + `
case "$1" in
  info) echo '{"NCPU":4,"MemTotal":8589934592}' ;;
  image) if [ -f ` + dir + `/built ]; then echo sha256:abc; else echo "Error: No such image" >&2; exit 1; fi ;;
  build) cat > /dev/null; touch ` + dir + `/built ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, calls
}

func addInstruction(id int64, name, model string) protocol.Instruction {
	return protocol.Instruction{ID: id, Kind: protocol.InstructionAddLocal, Name: name, Endpoint: "http://100.64.0.5:1234", Model: model, Context: 32768}
}

func TestInstructionAddsALocalProfileBuildsOpenCodeAndReports(t *testing.T) {
	bin, calls := fakeDocker(t)
	r := newRig(t, bin, nodetest.Key)
	r.d.cfgMu.Lock()
	r.d.Cfg.Profiles["claude"] = config.Profile{Harness: "claude"}
	r.d.cfgMu.Unlock()
	if err := config.Save(r.d.Paths, r.d.config()); err != nil {
		t.Fatal(err)
	}
	r.fake.SetInstructions(addInstruction(5, "local-qwen3", "qwen3-30b"))
	eventually(t, 15*time.Second, "result", func() bool { _, ok := r.fake.InstructionResult(5); return ok })
	if res, _ := r.fake.InstructionResult(5); res.State != protocol.InstructionDone {
		t.Fatalf("result: %+v", res)
	}
	got, err := config.Load(r.d.Paths)
	if err != nil {
		t.Fatal(err)
	}
	p := got.Profiles["local-qwen3"]
	if p.Harness != "opencode" || p.Endpoint != "http://100.64.0.5:1234" || p.Model != "qwen3-30b" || p.Context != 32768 {
		t.Fatalf("profile: %+v", p)
	}
	b, _ := os.ReadFile(calls)
	if !strings.Contains(string(b), "build ") {
		t.Errorf("the OpenCode image was not built: %s", b)
	}
	if _, ok := r.d.config().Profiles["local-qwen3"]; !ok {
		t.Error("the running config does not have the profile")
	}
	// the next hello carries the new profile
	eventually(t, 15*time.Second, "hello with the profile", func() bool {
		h, ok := r.fake.LastHello()
		if !ok {
			return false
		}
		for _, p := range h.Profiles {
			if p.Name == "local-qwen3" && p.Local {
				return true
			}
		}
		return false
	})
}

func TestInstructionRemoveOnlyRemovesLocalOpenCodeProfiles(t *testing.T) {
	bin, _ := fakeDocker(t)
	r := newRig(t, bin, nodetest.Key)
	// a cloud profile and a hand-made local one in the file
	cfg := config.Default()
	cfg.Name, cfg.Server = "rig", "http://127.0.0.1:1"
	cfg.Profiles["demo"] = config.Profile{Harness: "script", Path: "/abs/agent.sh"}
	cfg.Profiles["local-gone"] = config.Profile{Harness: "opencode", Endpoint: "http://100.64.0.5:1234", Model: "m"}
	cfg.Profiles["local-hand"] = config.Profile{Harness: "claude", Endpoint: "http://100.64.0.5:1234", Model: "m"}
	if err := config.Save(r.d.Paths, cfg); err != nil {
		t.Fatal(err)
	}
	r.fake.SetInstructions(
		protocol.Instruction{ID: 1, Kind: protocol.InstructionRemoveLocal, Name: "local-gone"},
		protocol.Instruction{ID: 2, Kind: protocol.InstructionRemoveLocal, Name: "local-hand"},
		protocol.Instruction{ID: 3, Kind: protocol.InstructionRemoveLocal, Name: "claude"},
		protocol.Instruction{ID: 4, Kind: protocol.InstructionRemoveLocal, Name: "local-never"},
	)
	eventually(t, 15*time.Second, "four results", func() bool {
		for id := int64(1); id <= 4; id++ {
			if _, ok := r.fake.InstructionResult(id); !ok {
				return false
			}
		}
		return true
	})
	want := map[int64]string{1: protocol.InstructionDone, 2: protocol.InstructionFailed, 3: protocol.InstructionFailed, 4: protocol.InstructionDone}
	for id, st := range want {
		if res, _ := r.fake.InstructionResult(id); res.State != st {
			t.Errorf("instruction %d: %+v, want %s", id, res, st)
		}
	}
	got, _ := config.Load(r.d.Paths)
	if _, ok := got.Profiles["local-gone"]; ok {
		t.Error("local-gone should be gone")
	}
	if _, ok := got.Profiles["local-hand"]; !ok {
		t.Error("a local profile with another harness is not the farm's to remove")
	}
	if _, ok := got.Profiles["demo"]; !ok {
		t.Error("other profiles stay")
	}
}

func TestInstructionRefusesWhatIsNotALocalOpenCodeProfile(t *testing.T) {
	cases := []protocol.Instruction{
		{ID: 1, Kind: "delete_everything", Name: "local-x"},
		{ID: 2, Kind: protocol.InstructionAddLocal, Name: "claude", Endpoint: "http://h:1", Model: "m"},
		{ID: 3, Kind: protocol.InstructionAddLocal, Name: "local-x", Endpoint: "http://u:p@h:1", Model: "m"},
		{ID: 4, Kind: protocol.InstructionAddLocal, Name: "local-x", Endpoint: "ftp://h:1", Model: "m"},
		{ID: 5, Kind: protocol.InstructionAddLocal, Name: "local-x", Endpoint: "http://h:1", Model: "m; rm -rf /"},
		{ID: 6, Kind: protocol.InstructionAddLocal, Name: "local-x", Endpoint: "http://h:1", Model: "m", Context: -5},
		{ID: 7, Kind: protocol.InstructionAddLocal, Name: "local-../x", Endpoint: "http://h:1", Model: "m"},
		{ID: 8, Kind: protocol.InstructionRemoveLocal, Name: "demo"},
	}
	for _, c := range cases {
		if _, err := validateInstruction(c); err == nil && c.ID != 8 {
			t.Errorf("instruction %d was accepted: %+v", c.ID, c)
		}
	}
	// remove of a name that is not local-: refused before the file is read
	if _, err := validateInstruction(cases[7]); err == nil {
		t.Error("a remove of demo must be refused")
	}
}

func TestInstructionAddRefusesAProfileOfAnotherKindAndKeepsIt(t *testing.T) {
	bin, _ := fakeDocker(t)
	r := newRig(t, bin, nodetest.Key)
	cfg := config.Default()
	cfg.Name, cfg.Server = "rig", "http://127.0.0.1:1"
	cfg.Profiles["local-x"] = config.Profile{Harness: "claude", Endpoint: "http://100.64.0.5:1234", Model: "m"}
	if err := config.Save(r.d.Paths, cfg); err != nil {
		t.Fatal(err)
	}
	r.fake.SetInstructions(addInstruction(9, "local-x", "other"))
	eventually(t, 15*time.Second, "result", func() bool { _, ok := r.fake.InstructionResult(9); return ok })
	if res, _ := r.fake.InstructionResult(9); res.State != protocol.InstructionFailed || res.Message == "" {
		t.Fatalf("result: %+v", res)
	}
	got, _ := config.Load(r.d.Paths)
	if got.Profiles["local-x"].Model != "m" || got.Profiles["local-x"].Harness != "claude" {
		t.Errorf("the profile changed: %+v", got.Profiles["local-x"])
	}
}

func TestInstructionDeletesTheKeyOfAProfileWhenItsAddressChangesOrItIsRemoved(t *testing.T) {
	bin, _ := fakeDocker(t)
	r := newRig(t, bin, nodetest.Key)
	cfg := config.Default()
	cfg.Name, cfg.Server = "rig", "http://127.0.0.1:1"
	cfg.Profiles["demo"] = config.Profile{Harness: "script", Path: "/abs/agent.sh"}
	cfg.Profiles["local-m"] = config.Profile{Harness: "opencode", Endpoint: "http://100.64.0.5:1234", Model: "m"}
	if err := config.Save(r.d.Paths, cfg); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveCredential(r.d.Paths, "local-m", config.Credential{Kind: config.KindAPIKey, Value: "secret-key"}); err != nil {
		t.Fatal(err)
	}
	has := func() bool { _, ok, _ := config.LoadCredential(r.d.Paths, "local-m"); return ok }
	// the same address, another context: the key stays
	same := addInstruction(1, "local-m", "m")
	same.Context = 4096
	r.fake.SetInstructions(same)
	eventually(t, 15*time.Second, "result 1", func() bool { _, ok := r.fake.InstructionResult(1); return ok })
	if !has() {
		t.Fatal("the key must stay while the address is the same")
	}
	// another address: the key must not follow
	moved := addInstruction(2, "local-m", "m")
	moved.Endpoint = "http://100.64.0.99:1234"
	r.fake.SetInstructions(same, moved)
	eventually(t, 15*time.Second, "result 2", func() bool { _, ok := r.fake.InstructionResult(2); return ok })
	if has() {
		t.Fatal("the key stored for the old address was kept for the new one")
	}
	// a key given for the new address is deleted with the profile
	_ = config.SaveCredential(r.d.Paths, "local-m", config.Credential{Kind: config.KindAPIKey, Value: "k2"})
	r.fake.SetInstructions(same, moved, protocol.Instruction{ID: 3, Kind: protocol.InstructionRemoveLocal, Name: "local-m"})
	eventually(t, 15*time.Second, "result 3", func() bool { _, ok := r.fake.InstructionResult(3); return ok })
	if has() {
		t.Fatal("a removed profile keeps its key")
	}
}

// The OpenCode image takes minutes to build: what changes config.yaml meanwhile must survive.
func TestInstructionKeepsWhatChangedTheConfigDuringTheImageBuild(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "docker")
	script := `#!/bin/sh
case "$1" in
  info) echo '{"NCPU":4,"MemTotal":8589934592}' ;;
  image) if [ -f ` + dir + `/built ]; then echo sha256:abc; else echo "Error: No such image" >&2; exit 1; fi ;;
  build) cat > /dev/null; touch ` + dir + `/building; while [ ! -f ` + dir + `/go ]; do sleep 0.1; done; touch ` + dir + `/built ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, bin, nodetest.Key)
	if err := config.Save(r.d.Paths, r.d.config()); err != nil {
		t.Fatal(err)
	}
	r.fake.SetInstructions(addInstruction(5, "local-qwen3", "qwen3-30b"))
	eventually(t, 15*time.Second, "the build to start", func() bool { _, err := os.Stat(filepath.Join(dir, "building")); return err == nil })
	// meanwhile something else (setup, another instruction) changes the file
	if err := config.Update(r.d.Paths, func(c *config.Config) error {
		c.Profiles["added-meanwhile"] = config.Profile{Harness: "script", Path: "/abs/other.sh"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, 15*time.Second, "the result", func() bool { _, ok := r.fake.InstructionResult(5); return ok })
	got, err := config.Load(r.d.Paths)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Profiles["added-meanwhile"]; !ok {
		t.Fatal("the change made during the build was undone")
	}
	if got.Profiles["local-qwen3"].Model != "qwen3-30b" {
		t.Fatalf("%+v", got.Profiles)
	}
}

func TestCleanMessageNeverSplitsACharacterOrKeepsANul(t *testing.T) {
	long := strings.Repeat("é", 600) + "\x00end"
	got := cleanMessage(long)
	if len([]rune(got)) != 500 || strings.ContainsRune(got, 0) || !utf8.ValidString(got) {
		t.Fatalf("%d runes, valid=%v", len([]rune(got)), utf8.ValidString(got))
	}
	if cleanMessage("a\x00b\xffc") != "ab?c" {
		t.Fatalf("%q", cleanMessage("a\x00b\xffc"))
	}
}

// A key left in credentials/ by a profile that was removed by hand must not be attached to a new
// profile of the same name at another address.
func TestInstructionDeletesAStaleKeyWhenTheProfileIsNew(t *testing.T) {
	bin, _ := fakeDocker(t)
	r := newRig(t, bin, nodetest.Key)
	if err := config.Save(r.d.Paths, r.d.config()); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveCredential(r.d.Paths, "local-qwen3", config.Credential{Kind: config.KindAPIKey, Value: "left-over"}); err != nil {
		t.Fatal(err)
	}
	r.fake.SetInstructions(addInstruction(1, "local-qwen3", "qwen3-30b"))
	eventually(t, 15*time.Second, "result", func() bool { _, ok := r.fake.InstructionResult(1); return ok })
	if res, _ := r.fake.InstructionResult(1); res.State != protocol.InstructionDone {
		t.Fatalf("%+v", res)
	}
	if _, ok, _ := config.LoadCredential(r.d.Paths, "local-qwen3"); ok {
		t.Fatal("the old key was kept for a new profile")
	}
}

func TestInstructionClearLimitForgetsTheLimitOfOneProfileOnly(t *testing.T) {
	bin, _ := fakeDocker(t)
	r := newRig(t, bin, nodetest.Key)
	until := time.Now().Add(72 * time.Hour).Unix()
	_ = r.st.SetLimitUntil("demo", until)
	_ = r.st.SetLimitUntil("other", until)
	r.fake.SetInstructions(
		protocol.Instruction{ID: 1, Kind: protocol.InstructionClearLimit, Name: "Bad Name!"},
		protocol.Instruction{ID: 2, Kind: protocol.InstructionClearLimit, Name: "demo"},
	)
	eventually(t, 15*time.Second, "both results", func() bool {
		_, a := r.fake.InstructionResult(1)
		_, b := r.fake.InstructionResult(2)
		return a && b
	})
	if res, _ := r.fake.InstructionResult(1); res.State != protocol.InstructionFailed {
		t.Errorf("a name that is not a profile name is refused: %+v", res)
	}
	if res, _ := r.fake.InstructionResult(2); res.State != protocol.InstructionDone {
		t.Errorf("%+v", res)
	}
	if r.st.LimitUntil("demo") != 0 {
		t.Error("the limit of demo is still held")
	}
	if r.st.LimitUntil("other") != until {
		t.Error("the limit of another profile was touched")
	}
}
