// Package state is state.db: the link between the CLI and the running
// worker (spec 7.1). It holds running steps, the pause flag, stop requests
// and the last status snapshot. The daemon polls it every second, so there is
// no local port.
package state

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"agent-farm/internal/node/limits"

	_ "modernc.org/sqlite" // pure-Go driver "sqlite"
)

// Step statuses.
const (
	StatusRunning = "running"
	// StatusCleanup: the result is accepted and the slot is free; the container,
	// network and folder are being removed in the background. A restart finishes
	// the removal; the janitor leaves such a step alone.
	StatusCleanup = "cleanup"
	StatusDone    = "done"
)

// Well-known kv keys.
const (
	KeyPausedMachine = "paused_machine" // "1" when paused with `farm-node pause`
	KeySnapshot      = "snapshot"       // JSON written by the daemon
	KeySlotCPUs      = "slot_cpus"
	KeySlotMemoryMB  = "slot_memory_mb"
	KeyFarmSlots     = "farm_slots" // the slot count the farm sent (the dashboard sets it)
)

// Prefixes of per-profile kv keys.
const (
	prefixLimit   = "limit_until:" // unix time when a limit resets
	prefixLimits  = "limits:"      // JSON of limits.Snapshot: what the runs showed about the usage windows
	prefixSignIn  = "signin:"      // "1" when the profile needs a new sign-in
	prefixUnreach = "unreach:"     // "1" when the model server of a local profile did not answer
	prefixNoModel = "nomodel:"     // "1" when the server answers but does not list the profile's model
	prefixVer     = "version:"
)

// Step is one row of the steps table.
type Step struct {
	StepID         int64
	Attempt        int
	TaskID         int64
	Title          string
	StepKey        string
	StepName       string
	StepType       string
	Profile        string
	Slots          int
	Phase          string
	Dir            string
	Container      string
	Network        string
	BaseSHA        string
	LogPath        string
	StartedUnix    int64 // step claimed
	RunStartedUnix int64 // container started (0 before)
	FinishedUnix   int64
	Status         string
	Outcome        string
}

// Stop is a request to stop a running step.
type Stop struct {
	StepID  int64
	Attempt int
	Reason  string
}

// DB wraps the SQLite handle.
type DB struct {
	db *sql.DB
	// limitsMu serialises the read-merge-write of usage limits: steps of one
	// profile can end together.
	limitsMu sync.Mutex
}

const schema = `
CREATE TABLE IF NOT EXISTS steps (
  step_id INTEGER NOT NULL, attempt INTEGER NOT NULL,
  task_id INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL DEFAULT '',
  step_key TEXT NOT NULL DEFAULT '', step_name TEXT NOT NULL DEFAULT '', step_type TEXT NOT NULL DEFAULT '',
  profile TEXT NOT NULL DEFAULT '', slots INTEGER NOT NULL DEFAULT 1,
  phase TEXT NOT NULL DEFAULT '', dir TEXT NOT NULL DEFAULT '',
  container TEXT NOT NULL DEFAULT '', network TEXT NOT NULL DEFAULT '', base_sha TEXT NOT NULL DEFAULT '',
  log_path TEXT NOT NULL DEFAULT '',
  started_unix INTEGER NOT NULL DEFAULT 0, run_started_unix INTEGER NOT NULL DEFAULT 0,
  finished_unix INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'running', outcome TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (step_id, attempt)
);
CREATE TABLE IF NOT EXISTS kv (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS stops (
  step_id INTEGER NOT NULL, attempt INTEGER NOT NULL, reason TEXT NOT NULL,
  PRIMARY KEY (step_id, attempt)
);`

// Open opens (and creates) state.db.
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("cannot open %s: %w", path, err)
	}
	return &DB{db: db}, nil
}

// Close closes the database.
func (d *DB) Close() error { return d.db.Close() }

const stepCols = `step_id, attempt, task_id, title, step_key, step_name, step_type, profile, slots, phase, dir,
 container, network, base_sha, log_path, started_unix, run_started_unix, finished_unix, status, outcome`

func scanStep(r interface{ Scan(...any) error }) (Step, error) {
	var s Step
	err := r.Scan(&s.StepID, &s.Attempt, &s.TaskID, &s.Title, &s.StepKey, &s.StepName, &s.StepType, &s.Profile,
		&s.Slots, &s.Phase, &s.Dir, &s.Container, &s.Network, &s.BaseSHA, &s.LogPath, &s.StartedUnix,
		&s.RunStartedUnix, &s.FinishedUnix, &s.Status, &s.Outcome)
	return s, err
}

// PutStep inserts or replaces a step row.
func (d *DB) PutStep(s Step) error {
	if s.Status == "" {
		s.Status = StatusRunning
	}
	_, err := d.db.Exec(`INSERT OR REPLACE INTO steps (`+stepCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.StepID, s.Attempt, s.TaskID, s.Title, s.StepKey, s.StepName, s.StepType, s.Profile, s.Slots, s.Phase, s.Dir,
		s.Container, s.Network, s.BaseSHA, s.LogPath, s.StartedUnix, s.RunStartedUnix, s.FinishedUnix, s.Status, s.Outcome)
	return err
}

// Step returns one step row.
func (d *DB) Step(stepID int64, attempt int) (Step, bool, error) {
	s, err := scanStep(d.db.QueryRow(`SELECT `+stepCols+` FROM steps WHERE step_id=? AND attempt=?`, stepID, attempt))
	if errors.Is(err, sql.ErrNoRows) {
		return Step{}, false, nil
	}
	return s, err == nil, err
}

// SetPhase records the phase shown in the heartbeat and in `status`.
func (d *DB) SetPhase(stepID int64, attempt int, phase string) error {
	_, err := d.db.Exec(`UPDATE steps SET phase=? WHERE step_id=? AND attempt=?`, phase, stepID, attempt)
	return err
}

// SetContainer records the container, its network and the run start time.
func (d *DB) SetContainer(stepID int64, attempt int, container, network string, runStarted int64) error {
	_, err := d.db.Exec(`UPDATE steps SET container=?, network=?, run_started_unix=? WHERE step_id=? AND attempt=?`,
		container, network, runStarted, stepID, attempt)
	return err
}

// SetNetwork records the step's network before it is created, so a cleanup after a
// crash finds it and the janitor knows it is in use.
func (d *DB) SetNetwork(stepID int64, attempt int, network string) error {
	_, err := d.db.Exec(`UPDATE steps SET network=? WHERE step_id=? AND attempt=?`, network, stepID, attempt)
	return err
}

// SetBaseSHA records the commit the step started from.
func (d *DB) SetBaseSHA(stepID int64, attempt int, sha string) error {
	_, err := d.db.Exec(`UPDATE steps SET base_sha=? WHERE step_id=? AND attempt=?`, sha, stepID, attempt)
	return err
}

// Finish marks a step done (the row stays for `logs` until the janitor prunes it).
func (d *DB) Finish(stepID int64, attempt int, outcome string, now int64) error {
	_, err := d.db.Exec(`UPDATE steps SET status='done', outcome=?, finished_unix=?, phase='' WHERE step_id=? AND attempt=?`,
		outcome, now, stepID, attempt)
	return err
}

// SetCleanup marks a step whose result was accepted: it no longer runs, but its
// container, network and folder still exist until Finish.
func (d *DB) SetCleanup(stepID int64, attempt int, outcome string, now int64) error {
	_, err := d.db.Exec(`UPDATE steps SET status='cleanup', outcome=?, finished_unix=?, phase='' WHERE step_id=? AND attempt=?`,
		outcome, now, stepID, attempt)
	return err
}

// Running returns steps that still run (or must be resumed), oldest first.
func (d *DB) Running() ([]Step, error) {
	return d.query(`WHERE status='running' ORDER BY started_unix, step_id`)
}

// Cleaning returns steps whose background cleanup was not finished.
func (d *DB) Cleaning() ([]Step, error) {
	return d.query(`WHERE status='cleanup' ORDER BY started_unix, step_id`)
}

// Active returns running steps and steps still being cleaned up: everything
// whose container, network or folder must not be removed by the janitor.
func (d *DB) Active() ([]Step, error) {
	return d.query(`WHERE status IN ('running','cleanup') ORDER BY started_unix, step_id`)
}

// ForTask returns every remembered step of a task, newest first.
func (d *DB) ForTask(taskID int64) ([]Step, error) {
	return d.query(`WHERE task_id=? ORDER BY started_unix DESC, step_id DESC, attempt DESC`, taskID)
}

// Finished returns done steps, oldest first.
func (d *DB) Finished() ([]Step, error) { return d.query(`WHERE status='done' ORDER BY finished_unix`) }

func (d *DB) query(where string, args ...any) ([]Step, error) {
	rows, err := d.db.Query(`SELECT `+stepCols+` FROM steps `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Step, 0)
	for rows.Next() {
		s, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Forget deletes a step row.
func (d *DB) Forget(stepID int64, attempt int) error {
	_, err := d.db.Exec(`DELETE FROM steps WHERE step_id=? AND attempt=?`, stepID, attempt)
	if err == nil {
		_, err = d.db.Exec(`DELETE FROM stops WHERE step_id=? AND attempt=?`, stepID, attempt)
	}
	return err
}

// Get returns a kv value.
func (d *DB) Get(key string) (string, bool, error) {
	var v string
	err := d.db.QueryRow(`SELECT value FROM kv WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// Set writes a kv value.
func (d *DB) Set(key, value string) error {
	_, err := d.db.Exec(`INSERT INTO kv(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// Delete removes a kv key.
func (d *DB) Delete(key string) error {
	_, err := d.db.Exec(`DELETE FROM kv WHERE key=?`, key)
	return err
}

// PausedByMachine reports the `farm-node pause` flag.
func (d *DB) PausedByMachine() bool {
	v, ok, _ := d.Get(KeyPausedMachine)
	return ok && v == "1"
}

// SetPausedByMachine sets or clears the flag.
func (d *DB) SetPausedByMachine(p bool) error {
	if !p {
		return d.Delete(KeyPausedMachine)
	}
	return d.Set(KeyPausedMachine, "1")
}

// SetLimitUntil records when a profile's usage limit resets (unix seconds).
func (d *DB) SetLimitUntil(profile string, until int64) error {
	return d.Set(prefixLimit+profile, strconv.FormatInt(until, 10))
}

// LimitUntil returns the reset time, or 0.
func (d *DB) LimitUntil(profile string) int64 {
	v, ok, _ := d.Get(prefixLimit + profile)
	if !ok {
		return 0
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

// ClearLimit forgets a limit.
func (d *DB) ClearLimit(profile string) error { return d.Delete(prefixLimit + profile) }

// MergeLimits merges a newer observation into what is stored for a profile and
// reports whether the stored value changed.
func (d *DB) MergeLimits(profile string, obs limits.Snapshot, now time.Time) (bool, error) {
	d.limitsMu.Lock()
	defer d.limitsMu.Unlock()
	old, _, _ := d.Get(prefixLimits + profile)
	merged := limits.Merge(limits.Decode(old), obs, now)
	if merged.Empty() {
		return false, nil
	}
	nv := limits.Encode(merged)
	if nv == old {
		return false, nil
	}
	return true, d.Set(prefixLimits+profile, nv)
}

// Limits returns what is known and still true at now (a snapshot that may be empty).
func (d *DB) Limits(profile string, now time.Time) limits.Snapshot {
	v, ok, _ := d.Get(prefixLimits + profile)
	if !ok {
		return limits.Snapshot{}
	}
	return limits.Decode(v).Clean(now)
}

// ClearLimits forgets the usage windows of a profile (a new sign-in is another account).
func (d *DB) ClearLimits(profile string) error { return d.Delete(prefixLimits + profile) }

// SetSignInRequired flags (or clears) a profile after an authentication error.
func (d *DB) SetSignInRequired(profile string, need bool) error {
	if !need {
		return d.Delete(prefixSignIn + profile)
	}
	return d.Set(prefixSignIn+profile, "1")
}

// SignInRequired reports the flag.
func (d *DB) SignInRequired(profile string) bool {
	v, ok, _ := d.Get(prefixSignIn + profile)
	return ok && v == "1"
}

// SetUnreachable flags (or clears) a local profile whose model server did not answer.
func (d *DB) SetUnreachable(profile string, v bool) error {
	if !v {
		return d.Delete(prefixUnreach + profile)
	}
	return d.Set(prefixUnreach+profile, "1")
}

// Unreachable reports the flag.
func (d *DB) Unreachable(profile string) bool {
	v, ok, _ := d.Get(prefixUnreach + profile)
	return ok && v == "1"
}

// SetModelMissing flags (or clears) a local profile whose model server answers
// and lists its models, but not the profile's model (auto: lists none).
func (d *DB) SetModelMissing(profile string, v bool) error {
	if !v {
		return d.Delete(prefixNoModel + profile)
	}
	return d.Set(prefixNoModel+profile, "1")
}

// ModelMissing reports the flag.
func (d *DB) ModelMissing(profile string) bool {
	v, ok, _ := d.Get(prefixNoModel + profile)
	return ok && v == "1"
}

// SetVersion caches a detected harness version.
func (d *DB) SetVersion(harness, v string) error { return d.Set(prefixVer+harness, v) }

// Version returns a cached harness version.
func (d *DB) Version(harness string) string {
	v, _, _ := d.Get(prefixVer + harness)
	return v
}

// RequestStop asks the daemon to stop a step.
func (d *DB) RequestStop(stepID int64, attempt int, reason string) error {
	_, err := d.db.Exec(`INSERT OR REPLACE INTO stops(step_id,attempt,reason) VALUES(?,?,?)`, stepID, attempt, reason)
	return err
}

// Stops returns pending stop requests.
func (d *DB) Stops() ([]Stop, error) {
	rows, err := d.db.Query(`SELECT step_id, attempt, reason FROM stops`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Stop, 0)
	for rows.Next() {
		var s Stop
		if err := rows.Scan(&s.StepID, &s.Attempt, &s.Reason); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ClearStop deletes a handled request.
func (d *DB) ClearStop(stepID int64, attempt int) error {
	_, err := d.db.Exec(`DELETE FROM stops WHERE step_id=? AND attempt=?`, stepID, attempt)
	return err
}
