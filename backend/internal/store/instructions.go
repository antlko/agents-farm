package store

import (
	"context"
	"strings"
	"time"
	"unicode"

	"agent-farm/internal/protocol"
)

// Worker instructions (migration 0010): the dashboard asks a worker to add or remove
// a local model profile. States: pending (not given yet), sent (given in a heartbeat
// answer, no result yet), done, failed, canceled. Only pending and sent are given to the
// worker, every heartbeat until the result arrives.

// Instruction states.
const (
	InstrPending  = "pending"
	InstrSent     = "sent"
	InstrDone     = "done"
	InstrFailed   = "failed"
	InstrCanceled = "canceled"
)

// InstructionKeepDays is how long finished instructions stay listed in the database.
const InstructionKeepDays = 14

// InstructionLostText is the failure of a sent request that got no answer.
const InstructionLostText = "The worker did not answer in time."

// InstructionLostS is how long a sent instruction waits for its result before it is failed.
const InstructionLostS = 30 * 60

// InstructionRec is a row of worker_instructions.
type InstructionRec struct {
	ID         int64      `db:"id"`
	WorkerID   int64      `db:"worker_id"`
	Kind       string     `db:"kind"`
	Name       string     `db:"name"`
	Endpoint   string     `db:"endpoint"`
	Model      string     `db:"model"`
	Context    int        `db:"context"`
	Machine    string     `db:"machine"`
	ModelName  string     `db:"model_name"`
	State      string     `db:"state"`
	Message    string     `db:"message"`
	CreatedAt  time.Time  `db:"created_at"`
	SentAt     *time.Time `db:"sent_at"`
	FinishedAt *time.Time `db:"finished_at"`
}

// Open reports whether the instruction is waiting for the worker.
func (r InstructionRec) Open() bool { return r.State == InstrPending || r.State == InstrSent }

// Protocol is the instruction as the worker gets it.
func (r InstructionRec) Protocol() protocol.Instruction {
	return protocol.Instruction{ID: r.ID, Kind: r.Kind, Name: r.Name, Endpoint: r.Endpoint, Model: r.Model, Context: r.Context}
}

// AddInstruction queues an instruction. An open instruction for the same profile of
// the same worker is canceled first: the newest word wins and nothing piles up.
func (q Q) AddInstruction(ctx context.Context, r InstructionRec, now time.Time) (InstructionRec, error) {
	// one statement: the older request is cancelled and the new one inserted together
	return one[InstructionRec](ctx, q.db, `WITH c AS (
		UPDATE worker_instructions SET state='canceled', finished_at=$9, message='Replaced by a newer request.'
		WHERE worker_id=$1 AND name=$3 AND state IN ('pending','sent'))
		INSERT INTO worker_instructions (worker_id, kind, name, endpoint, model, context, machine, model_name, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+cols[InstructionRec](),
		r.WorkerID, r.Kind, r.Name, r.Endpoint, r.Model, r.Context, r.Machine, r.ModelName, now)
}

// InstructionByID finds one instruction.
func (q Q) InstructionByID(ctx context.Context, id int64) (InstructionRec, error) {
	return one[InstructionRec](ctx, q.db, `SELECT `+cols[InstructionRec]()+` FROM worker_instructions WHERE id=$1`, id)
}

// TakeInstructions lists what a worker still has to do, oldest first, and marks the
// pending ones as sent. A sent one that got no result for InstructionLostS fails first.
func (q Q) TakeInstructions(ctx context.Context, workerID int64, now time.Time) ([]InstructionRec, error) {
	// most heartbeats have nothing to give: one cheap read decides
	open, err := many[idRow](ctx, q.db, `SELECT id FROM worker_instructions WHERE worker_id=$1 AND state IN ('pending','sent') LIMIT 1`, workerID)
	if err != nil || len(open) == 0 {
		return []InstructionRec{}, err
	}
	if _, err := exec(ctx, q.db, `UPDATE worker_instructions SET state='failed', finished_at=$2, message='`+InstructionLostText+`'
		WHERE worker_id=$1 AND state='sent' AND sent_at < $3`, workerID, now, now.Add(-InstructionLostS*time.Second)); err != nil {
		return nil, err
	}
	if _, err := exec(ctx, q.db, `UPDATE worker_instructions SET state='sent', sent_at=$2 WHERE worker_id=$1 AND state='pending'`, workerID, now); err != nil {
		return nil, err
	}
	return many[InstructionRec](ctx, q.db, `SELECT `+cols[InstructionRec]()+` FROM worker_instructions WHERE worker_id=$1 AND state='sent' ORDER BY id`, workerID)
}

// FinishInstruction records a worker's result for a sent instruction of that worker
// (anything else is ignored: a canceled or unknown one).
func (q Q) FinishInstruction(ctx context.Context, workerID, id int64, state, message string, now time.Time) error {
	if state != InstrDone && state != InstrFailed {
		return nil
	}
	message = CleanMessage(message, 500)
	// a success that arrives after the request was failed for silence still counts
	_, err := exec(ctx, q.db, `UPDATE worker_instructions SET state=$3, message=$4, finished_at=$5
		WHERE id=$1 AND worker_id=$2 AND (state IN ('pending','sent') OR (state='failed' AND message=$6 AND $3='done'))`, id, workerID, state, message, now, InstructionLostText)
	return err
}

// CancelInstruction cancels an instruction the worker has not been given yet (pending); false
// when there was none. One already sent may be applied at any moment: it is not cancelled.
func (q Q) CancelInstruction(ctx context.Context, workerID, id int64, now time.Time) (bool, error) {
	n, err := exec(ctx, q.db, `UPDATE worker_instructions SET state='canceled', finished_at=$3, message=''
		WHERE id=$1 AND worker_id=$2 AND state='pending'`, id, workerID, now)
	return n > 0, err
}

// WorkerInstructions lists a worker's instructions: every open one and the
// finished ones of the last InstructionKeepDays days, newest first.
func (q Q) WorkerInstructions(ctx context.Context, workerID int64, now time.Time) ([]InstructionRec, error) {
	return many[InstructionRec](ctx, q.db, `SELECT `+cols[InstructionRec]()+` FROM worker_instructions
		WHERE worker_id=$1 AND (state IN ('pending','sent') OR created_at > $2) ORDER BY id DESC LIMIT 200`,
		workerID, now.AddDate(0, 0, -InstructionKeepDays))
}

// AllInstructions lists the instructions of every worker (as WorkerInstructions does for one).
func (q Q) AllInstructions(ctx context.Context, now time.Time) ([]InstructionRec, error) {
	return many[InstructionRec](ctx, q.db, `SELECT `+cols[InstructionRec]()+` FROM worker_instructions
		WHERE state IN ('pending','sent') OR created_at > $1 ORDER BY id DESC LIMIT 2000`, now.AddDate(0, 0, -InstructionKeepDays))
}

// AddedLocal is the newest finished add of a local profile that no later remove undid:
// which machine the profile was made for. It is how the dashboard knows the machine
// of a profile (the worker keeps the address to itself).
type AddedLocal struct {
	WorkerID  int64  `db:"worker_id"`
	Name      string `db:"name"`
	Machine   string `db:"machine"`
	ModelName string `db:"model_name"`
}

// AddedLocals lists them for every worker.
func (q Q) AddedLocals(ctx context.Context) ([]AddedLocal, error) {
	return many[AddedLocal](ctx, q.db, `SELECT worker_id, name, machine, model_name FROM (
		SELECT DISTINCT ON (worker_id, name) worker_id, name, machine, model_name, kind
		FROM worker_instructions WHERE state='done' ORDER BY worker_id, name, id DESC) x WHERE kind='add_local'`)
}

// CleanMessage makes text from a worker fit for the database and the page: valid UTF-8, no
// NUL or other control characters (a newline or tab becomes a space), at most max runes.
// Postgres refuses a NUL in text, and a refused write would fail the whole heartbeat.
func CleanMessage(s string, max int) string {
	s = strings.ToValidUTF8(s, "?")
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= max {
			break
		}
		if unicode.IsControl(r) {
			if r != '\n' && r != '\t' && r != '\r' {
				continue
			}
			r = ' '
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// SaveWorkerInfo replaces the stored hello of a worker without touching when it was last seen
// (a change the farm makes itself, such as forgetting a usage limit, must not make an offline
// worker look online).
func (q Q) SaveWorkerInfo(ctx context.Context, id int64, info []byte) error {
	_, err := exec(ctx, q.db, `UPDATE workers SET info=$2 WHERE id=$1`, id, info)
	return err
}
