package janitor

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"agent-farm/internal/node/gitx"
	"agent-farm/internal/node/sysinfo"
	"agent-farm/internal/protocol"
)

// The cache of this worker as the farm sees it (protocol revision 8): the git mirrors
// under cache/git and the folders of finished steps under work/ that are still kept.
// ScanCache measures them for a report; ClearCache removes what the farm asks for.

var stepDirRe = regexp.MustCompile(`^step-([0-9]{1,18})-([0-9]{1,9})$`)

// ScanCache measures the mirrors and the kept step folders: folders of steps that do not
// run any more (an attempt that runs is not cache). It walks the disk, so it is not
// called in the heartbeat. The lists are cut at the protocol limits, largest first.
func ScanCache(d Deps) protocol.CacheReport {
	rep := protocol.CacheReport{Mirrors: []protocol.CacheMirror{}, Steps: []protocol.CacheStep{}, Cleared: []int64{}}
	entries, _ := os.ReadDir(d.Paths.CacheGitDir())
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, gitx.TrashSuffix) && protocol.ValidMirrorName(strings.TrimSuffix(name, gitx.TrashSuffix)) && e.Type().IsDir() {
			_ = os.RemoveAll(filepath.Join(d.Paths.CacheGitDir(), name)) // what an interrupted removal left
			continue
		}
		if !e.Type().IsDir() || !protocol.ValidMirrorName(name) {
			continue
		}
		rep.Mirrors = append(rep.Mirrors, protocol.CacheMirror{Name: name, Bytes: sysinfo.DirBytes(filepath.Join(d.Paths.CacheGitDir(), name))})
	}
	active := activeDirs(d)
	sum := map[int64]int64{}
	works, _ := os.ReadDir(d.Paths.WorkDir())
	for _, e := range works {
		id, ok := stepDirID(e.Name())
		if !ok || !e.Type().IsDir() || active[e.Name()] {
			continue
		}
		sum[id] += sysinfo.DirBytes(filepath.Join(d.Paths.WorkDir(), e.Name()))
	}
	for id, n := range sum {
		rep.Steps = append(rep.Steps, protocol.CacheStep{StepID: id, Bytes: n})
	}
	sort.Slice(rep.Mirrors, func(i, j int) bool {
		return rep.Mirrors[i].Bytes > rep.Mirrors[j].Bytes || (rep.Mirrors[i].Bytes == rep.Mirrors[j].Bytes && rep.Mirrors[i].Name < rep.Mirrors[j].Name)
	})
	sort.Slice(rep.Steps, func(i, j int) bool {
		return rep.Steps[i].Bytes > rep.Steps[j].Bytes || (rep.Steps[i].Bytes == rep.Steps[j].Bytes && rep.Steps[i].StepID < rep.Steps[j].StepID)
	})
	if len(rep.Mirrors) > protocol.MaxCacheMirrors {
		rep.Mirrors = rep.Mirrors[:protocol.MaxCacheMirrors]
	}
	if len(rep.Steps) > protocol.MaxCacheSteps {
		rep.Steps = rep.Steps[:protocol.MaxCacheSteps]
	}
	return rep
}

// stepDirID reads the step id from a folder name step-<id>-<attempt>.
func stepDirID(name string) (int64, bool) {
	m := stepDirRe.FindStringSubmatch(name)
	if m == nil {
		return 0, false
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	return id, err == nil && id > 0
}

// activeDirs names the step folders of steps that run or are being cleaned up.
func activeDirs(d Deps) map[string]bool {
	out := map[string]bool{}
	running, err := d.State.Active()
	if err != nil {
		return nil // unknown: ClearCache then removes nothing
	}
	for _, r := range running {
		out[filepath.Base(d.Paths.StepDir(r.StepID, r.Attempt))] = true
	}
	return out
}

// ClearCache does one request of the farm. The farm's values are not trusted: a mirror
// name must be a mirror name and a step folder is found by listing work/ and matching its
// name against the ids, so nothing outside cache/git and work/ is touched, and a link is
// never followed. A mirror a step holds is left (busy: the request is not finished and
// is tried again); a step that runs is skipped. Errors on a single folder do not stop
// the rest. done is true when nothing is left to retry.
func ClearCache(d Deps, git *gitx.Git, c protocol.CacheClear) (done bool, freed int64) {
	done = true
	seen := map[string]bool{}
	for i, name := range c.Mirrors {
		if i >= protocol.MaxCacheMirrors {
			break
		}
		if seen[name] || !protocol.ValidMirrorName(name) {
			continue
		}
		seen[name] = true
		dir := filepath.Join(d.Paths.CacheGitDir(), name)
		before := sysinfo.DirBytes(dir)
		removed, busy, _ := git.RemoveMirror(d.Paths.CacheGitDir(), name)
		switch {
		case busy:
			done = false
		case removed:
			freed += before
		}
	}
	want := map[int64]bool{}
	for i, id := range c.Steps {
		if i >= protocol.MaxClearSteps {
			break
		}
		if id > 0 {
			want[id] = true
		}
	}
	if len(want) > 0 {
		// the folders first, then the running steps: a step is recorded before its folder
		// is made, so a folder in this list that runs is in the list read after it
		works, _ := os.ReadDir(d.Paths.WorkDir())
		if active := activeDirs(d); active == nil {
			done = false // what runs is not known: try again
		} else {
			for _, e := range works {
				id, ok := stepDirID(e.Name())
				if !ok || !want[id] || !e.Type().IsDir() || active[e.Name()] { // a link has no IsDir
					continue
				}
				p := filepath.Join(d.Paths.WorkDir(), e.Name())
				n := sysinfo.DirBytes(p)
				if forceRemove(p) == nil {
					freed += n
				}
			}
			pruneRows(d)
		}
	}
	return done, freed
}
