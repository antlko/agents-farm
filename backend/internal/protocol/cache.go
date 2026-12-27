package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
)

// The worker cache (revision 8). A worker keeps one bare git mirror per repository
// URL and the folders of failed steps for a while. It reports their sizes now and
// then in a heartbeat (HeartbeatRequest.Cache) and clears them when the farm asks
// (HeartbeatResponse.CacheClears). A mirror is named after its URL, so a report has
// no URLs: the farm computes the name of each repository of a project with
// MirrorName and matches.

// Limits on a cache report and on the clears in one heartbeat answer. The farm
// treats a longer list as cut at the limit.
const (
	MaxCacheMirrors = 200
	MaxCacheSteps   = 1000
	MaxCacheClears  = 50
	// MaxClearSteps is the most step ids one clear carries.
	MaxClearSteps = MaxCacheSteps
	// CacheReportEveryS is the longest a worker waits between two cache reports.
	CacheReportEveryS = 600
)

var mirrorNameRe = regexp.MustCompile(`^[0-9a-f]{16}\.git$`)

// MirrorName is the name of the folder (under cache/git) that holds the mirror of a
// repository URL: the first 8 bytes of the SHA-256 of the URL, in hex, and ".git".
// The URL is the one in the assignment, byte for byte. It is the single place that
// names a mirror: the worker keeps the mirror under it and the farm looks it up by it.
func MirrorName(url string) string {
	sum := sha256.Sum256([]byte(url))
	return hex.EncodeToString(sum[:8]) + ".git"
}

// ValidMirrorName reports whether s can be a mirror name: nothing else is ever
// removed from cache/git.
func ValidMirrorName(s string) bool { return mirrorNameRe.MatchString(s) }

// CacheMirror is one git mirror on the worker: its name and its size.
type CacheMirror struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

// CacheStep is what the worker still keeps of one step (the folders of its attempts
// that are not running): the step id and the size.
type CacheStep struct {
	StepID int64 `json:"step_id"`
	Bytes  int64 `json:"bytes"`
}

// CacheReport is what the worker keeps. Cleared lists the ids of the clears the worker
// finished and has not yet seen dropped from the farm's answers: the farm stops
// sending a clear when it sees its id here.
type CacheReport struct {
	Mirrors []CacheMirror `json:"mirrors"`
	Steps   []CacheStep   `json:"steps"`
	Cleared []int64       `json:"cleared"`
}

// CacheClear asks the worker to remove the named mirrors and the kept folders of the
// steps. The worker checks every name and id itself. It does what it can at once,
// leaves a mirror that a step is using until that step has fetched it, and tells the
// farm in Cleared of its next report. Applying it twice does no harm.
type CacheClear struct {
	ID      int64    `json:"id"`
	Mirrors []string `json:"mirrors"`
	Steps   []int64  `json:"steps"`
}
