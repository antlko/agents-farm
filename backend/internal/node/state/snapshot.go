package state

import (
	"encoding/json"

	"agent-farm/internal/protocol"
)

// RunningInfo is one running step in a snapshot.
type RunningInfo struct {
	TaskID   int64  `json:"task_id"`
	StepID   int64  `json:"step_id"`
	Title    string `json:"title"`
	StepName string `json:"step_name"`
	Profile  string `json:"profile"`
	Phase    string `json:"phase"`
	Slots    int    `json:"slots"`
	RunningS int    `json:"running_s"`
	IdleS    int    `json:"idle_s"`
}

// Snapshot is what the daemon writes to state.db for `farm-node status`.
type Snapshot struct {
	UpdatedUnix     int64              `json:"updated_unix"`
	StartedUnix     int64              `json:"started_unix"`
	PID             int                `json:"pid"`
	Version         string             `json:"version"`
	Name            string             `json:"name"`
	Server          string             `json:"server"`
	Online          bool               `json:"online"`
	LastOKUnix      int64              `json:"last_ok_unix"`
	LatencyMS       int                `json:"latency_ms"`
	LastError       string             `json:"last_error"`
	KeyRejected     bool               `json:"key_rejected"`
	UpgradeRequired string             `json:"upgrade_required"`
	SlotsTotal      int                `json:"slots_total"`
	SlotsUsed       int                `json:"slots_used"`
	RAMTotalMB      int                `json:"ram_total_mb"`
	RAMFreeMB       int                `json:"ram_free_mb"`
	DiskFreeMB      int                `json:"disk_free_mb"`
	FarmDiskMB      int                `json:"farm_disk_mb"`
	PausedMachine   bool               `json:"paused_machine"`
	PausedDashboard bool               `json:"paused_dashboard"`
	IdleReason      string             `json:"idle_reason"`
	ReservedFor     int64              `json:"reserved_for"`
	Problems        []protocol.Problem `json:"problems"`
	Profiles        []protocol.Profile `json:"profiles"`
	Running         []RunningInfo      `json:"running"`
}

// SaveSnapshot stores the snapshot.
func (d *DB) SaveSnapshot(s Snapshot) error {
	if s.Problems == nil {
		s.Problems = []protocol.Problem{}
	}
	if s.Profiles == nil {
		s.Profiles = []protocol.Profile{}
	}
	if s.Running == nil {
		s.Running = []RunningInfo{}
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return d.Set(KeySnapshot, string(b))
}

// LoadSnapshot returns the last snapshot, or ok=false when the daemon never ran.
func (d *DB) LoadSnapshot() (Snapshot, bool, error) {
	v, ok, err := d.Get(KeySnapshot)
	if err != nil || !ok {
		return Snapshot{}, false, err
	}
	var s Snapshot
	if err := json.Unmarshal([]byte(v), &s); err != nil {
		return Snapshot{}, false, err
	}
	return s, true, nil
}
