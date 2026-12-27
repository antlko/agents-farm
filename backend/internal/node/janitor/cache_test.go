package janitor

import (
	"os"
	"path/filepath"
	"testing"

	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/state"
	"agent-farm/internal/protocol"
)

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func mirror(t *testing.T, p string, url string, size int) string {
	t.Helper()
	dir := filepath.Join(p, protocol.MirrorName(url))
	mk(t, filepath.Join(dir, "objects", "pack"), size, 0)
	return dir
}

func TestScanCacheListsMirrorsAndKeptStepFoldersOnly(t *testing.T) {
	d, p := setup(t)
	a := mirror(t, p.CacheGitDir(), "https://example.com/a.git", 3000)
	mirror(t, p.CacheGitDir(), "https://example.com/b.git", 1000)
	mk(t, filepath.Join(p.CacheGitDir(), "not-a-mirror", "f"), 500, 0)
	mk(t, filepath.Join(p.WorkDir(), "step-7-1", "repo", "f"), 2000, 0)
	mk(t, filepath.Join(p.WorkDir(), "step-7-2", "repo", "f"), 1000, 0) // two attempts of one step add up
	mk(t, filepath.Join(p.WorkDir(), "step-8-1", "repo", "f"), 4000, 0) // runs: not cache
	mk(t, filepath.Join(p.WorkDir(), "other", "f"), 4000, 0)
	d.State.PutStep(state.Step{StepID: 8, Attempt: 1, Status: state.StatusRunning})

	rep := ScanCache(d)
	if len(rep.Mirrors) != 2 || rep.Mirrors[0].Name != filepath.Base(a) || rep.Mirrors[0].Bytes < 3000 || rep.Mirrors[1].Bytes < 1000 {
		t.Fatalf("mirrors: %+v", rep.Mirrors)
	}
	if len(rep.Steps) != 1 || rep.Steps[0].StepID != 7 || rep.Steps[0].Bytes < 3000 {
		t.Fatalf("steps: %+v", rep.Steps)
	}
	if rep.Cleared == nil || rep.Mirrors == nil || rep.Steps == nil {
		t.Fatal("lists are never nil")
	}
}

func TestScanCacheCutsTheListsAtTheLimit(t *testing.T) {
	d, p := setup(t)
	for i := 0; i < protocol.MaxCacheSteps+5; i++ {
		if err := os.MkdirAll(p.StepDir(int64(i+1), 1), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if rep := ScanCache(d); len(rep.Steps) != protocol.MaxCacheSteps {
		t.Fatalf("steps: %d", len(rep.Steps))
	}
}

func TestClearCacheRemovesTheNamedMirrorsAndStepFoldersAndNothingElse(t *testing.T) {
	d, p := setup(t)
	git := &gitx.Git{}
	a := mirror(t, p.CacheGitDir(), "https://example.com/a.git", 100)
	b := mirror(t, p.CacheGitDir(), "https://example.com/b.git", 100)
	mk(t, filepath.Join(p.StepDir(7, 1), "repo", "f"), 100, 0)
	mk(t, filepath.Join(p.StepDir(7, 2), "repo", "f"), 100, 0)
	mk(t, filepath.Join(p.StepDir(9, 1), "repo", "f"), 100, 0)
	mk(t, p.StepLog(7, 1), 10, 0)
	// a finished step whose folder goes: its row stays while its log exists
	d.State.PutStep(state.Step{StepID: 7, Attempt: 1, Status: state.StatusDone, Dir: p.StepDir(7, 1), LogPath: p.StepLog(7, 1)})

	done, freed := ClearCache(d, git, protocol.CacheClear{ID: 1, Mirrors: []string{filepath.Base(a)}, Steps: []int64{7}})
	if !done || freed < 300 {
		t.Fatalf("done=%v freed=%d", done, freed)
	}
	if exists(a) || exists(p.StepDir(7, 1)) || exists(p.StepDir(7, 2)) {
		t.Error("what was named is still there")
	}
	if !exists(b) || !exists(p.StepDir(9, 1)) || !exists(p.StepLog(7, 1)) {
		t.Error("something that was not named is gone")
	}
	// the same request again does no harm
	if done, _ := ClearCache(d, git, protocol.CacheClear{ID: 1, Mirrors: []string{filepath.Base(a)}, Steps: []int64{7}}); !done {
		t.Error("a second time is done too")
	}
}

func TestClearCacheNeverLeavesCacheGitOrWork(t *testing.T) {
	d, p := setup(t)
	git := &gitx.Git{}
	secret := filepath.Join(p.Home, "node.key")
	os.WriteFile(secret, []byte("k"), 0o600)
	victim := filepath.Join(t.TempDir(), "victim")
	mk(t, filepath.Join(victim, "f"), 10, 0)
	name := protocol.MirrorName("u")
	// a mirror name that is a link to a folder elsewhere, and a step folder that is one
	if err := os.Symlink(victim, filepath.Join(p.CacheGitDir(), name)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, p.StepDir(5, 1)); err != nil {
		t.Fatal(err)
	}
	bad := []string{"../../node.key", "..", ".", "", "/etc", "../work", "0123456789abcdef.git/../../node.key", "0123456789ABCDEF.git", name + "/", "step-5-1"}
	done, _ := ClearCache(d, git, protocol.CacheClear{ID: 2, Mirrors: append(bad, name), Steps: []int64{5, -1, 0}})
	if !done {
		t.Error("nothing was busy")
	}
	if !exists(secret) || !exists(filepath.Join(victim, "f")) {
		t.Fatal("something outside cache/git and work was touched")
	}
	if !exists(filepath.Join(p.CacheGitDir(), name)) || !exists(p.StepDir(5, 1)) {
		t.Error("a link is left alone, not followed and not removed")
	}
}

func TestClearCacheLeavesARunningStepAndABusyMirror(t *testing.T) {
	d, p := setup(t)
	git := &gitx.Git{}
	url := "https://example.com/a.git"
	m := mirror(t, p.CacheGitDir(), url, 100)
	mk(t, filepath.Join(p.StepDir(7, 1), "repo", "f"), 100, 0) // attempt 1 failed
	mk(t, filepath.Join(p.StepDir(7, 2), "repo", "f"), 100, 0) // attempt 2 runs
	d.State.PutStep(state.Step{StepID: 7, Attempt: 2, Status: state.StatusRunning})
	release := git.Hold(p.CacheGitDir(), url)

	c := protocol.CacheClear{ID: 3, Mirrors: []string{filepath.Base(m)}, Steps: []int64{7}}
	done, _ := ClearCache(d, git, c)
	if done {
		t.Fatal("a busy mirror is not finished")
	}
	if !exists(m) || !exists(p.StepDir(7, 2)) {
		t.Fatal("a mirror in use or a running step was removed")
	}
	if exists(p.StepDir(7, 1)) {
		t.Error("the kept folder of the failed attempt goes")
	}
	release()
	release() // twice is fine
	if done, _ := ClearCache(d, git, c); !done || exists(m) {
		t.Errorf("after the step let go: done=%v exists=%v", done, exists(m))
	}
	if !exists(p.StepDir(7, 2)) {
		t.Error("the running step is still not touched")
	}
}

func TestClearCacheKeepsTheStateConsistent(t *testing.T) {
	d, p := setup(t)
	mk(t, filepath.Join(p.StepDir(7, 1), "repo", "f"), 100, 0)
	d.State.PutStep(state.Step{StepID: 7, Attempt: 1, Status: state.StatusDone, Dir: p.StepDir(7, 1), LogPath: p.StepLog(7, 1)}) // log is gone too
	ClearCache(d, &gitx.Git{}, protocol.CacheClear{ID: 1, Steps: []int64{7}})
	if rows, _ := d.State.Finished(); len(rows) != 0 {
		t.Errorf("a row of a step with no folder and no log stays: %+v", rows)
	}
}

func TestScanCacheRemovesWhatAnInterruptedRemovalLeft(t *testing.T) {
	d, p := setup(t)
	left := filepath.Join(p.CacheGitDir(), protocol.MirrorName("u")+gitx.TrashSuffix)
	mk(t, filepath.Join(left, "f"), 10, 0)
	ScanCache(d)
	if exists(left) {
		t.Error("the leftover is removed")
	}
}
