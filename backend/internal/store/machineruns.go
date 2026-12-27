package store

import (
	"context"
	"encoding/json"
	"time"
)

// Machine runs: the load of a model on a model machine for a task step, shown in
// the task's Details next to the step's runs (migration 0008). One row per load
// command a task issued. Status: running, done, failed, stopped (the task let go of
// the machine, or ended, before the command ended).

// Machine run statuses (mirror dto.MachineRun*).
const (
	MachineRunRunning = "running"
	MachineRunDone    = "done"
	MachineRunFailed  = "failed"
	MachineRunStopped = "stopped"
)

// MachineRun is a row of machine_runs.
type MachineRun struct {
	ID         int64      `db:"id"`
	TaskID     int64      `db:"task_id"`
	StepID     int64      `db:"step_id"`
	Attempt    int        `db:"attempt"`
	NodeID     *int64     `db:"node_id"`
	Machine    string     `db:"machine"`
	CommandID  int64      `db:"command_id"`
	Model      string     `db:"model"`
	Replaced   []byte     `db:"replaced"`
	Status     string     `db:"status"`
	Message    string     `db:"message"`
	StartedAt  time.Time  `db:"started_at"`
	FinishedAt *time.Time `db:"finished_at"`
}

// ParseReplaced decodes MachineRun.Replaced (never nil).
func (r MachineRun) ParseReplaced() []string {
	out := []string{}
	_ = json.Unmarshal(r.Replaced, &out)
	if out == nil {
		out = []string{}
	}
	return out
}

// InsertMachineRun records a load command of a task step. The same command twice is ignored.
func (q Q) InsertMachineRun(ctx context.Context, r MachineRun) error {
	if r.Replaced == nil {
		r.Replaced = []byte("[]")
	}
	_, err := exec(ctx, q.db, `INSERT INTO machine_runs (task_id, step_id, attempt, node_id, machine, command_id, model, replaced, status, started_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'running',$9) ON CONFLICT (node_id, command_id) DO NOTHING`,
		r.TaskID, r.StepID, r.Attempt, r.NodeID, r.Machine, r.CommandID, r.Model, r.Replaced, r.StartedAt)
	return err
}

// MachineRunsOfTask lists the machine runs of a task, oldest first.
func (q Q) MachineRunsOfTask(ctx context.Context, taskID int64) ([]MachineRun, error) {
	return many[MachineRun](ctx, q.db, `SELECT `+cols[MachineRun]()+` FROM machine_runs WHERE task_id=$1 ORDER BY started_at, id`, taskID)
}

// CloseMachineRunOfCommand ends the open run of a node's command with its outcome
// and returns the task it belongs to (0: no open run).
func (q Q) CloseMachineRunOfCommand(ctx context.Context, nodeID, commandID int64, status, message string, now time.Time) (int64, error) {
	rows, err := many[idRow](ctx, q.db, `UPDATE machine_runs SET status=$3, message=$4, finished_at=$5
		WHERE node_id=$1 AND command_id=$2 AND status='running' RETURNING task_id AS id`, nodeID, commandID, status, message, now)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return rows[0].ID, nil
}

// CloseMachineRuns ends the open runs of a task (of one node, or of all when node is 0).
func (q Q) CloseMachineRuns(ctx context.Context, taskID, nodeID int64, status, message string, now time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE machine_runs SET status=$3, message=$4, finished_at=$5
		WHERE task_id=$1 AND status='running' AND ($2 = 0 OR node_id=$2)`, taskID, nodeID, status, message, now)
	return err
}

// CloseStaleMachineRuns ends the open runs that started before `before` (the
// command is long over by then; nobody reported it) and returns their task ids.
func (q Q) CloseStaleMachineRuns(ctx context.Context, before time.Time, message string, now time.Time) ([]int64, error) {
	return idsOf(ctx, q.db, `UPDATE machine_runs SET status='failed', message=$2, finished_at=$3
		WHERE status='running' AND started_at < $1 RETURNING task_id AS id`, before, message, now)
}

// HeldLoads lists the nodes a task holds with a load command it issued and whose step has not started yet.
func (q Q) HeldLoads(ctx context.Context) ([]LLMNode, error) {
	return many[LLMNode](ctx, q.db, `SELECT `+cols[LLMNode]()+` FROM llm_nodes WHERE held_by_task IS NOT NULL AND held_command_id IS NOT NULL`+llmLive+` ORDER BY id`)
}
