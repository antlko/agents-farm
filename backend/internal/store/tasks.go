package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- tasks, steps, runs ----

// NewTask holds the creation fields.
type NewTask struct {
	ProjectID, RepositoryID int64
	CreatedBy               *int64
	Title, Description      string
	DoneWhen, BaseBranch    string
	WorkerID                *int64
	OnNodeLost              string
	TimeLimitS              int
	PipelineName            string
	Pipeline                []byte
	// Round 2: SuggestFacts asks the last agent step for facts; Action is the
	// project function id ('' = a normal task).
	SuggestFacts bool
	Action       string
	// CommitAuthorID is the profile commits are made as (nil = the farm's own).
	CommitAuthorID *int64
}

func (q Q) InsertTask(ctx context.Context, n NewTask, now time.Time) (Task, error) {
	return one[Task](ctx, q.db, `INSERT INTO tasks (project_id, repository_id, created_by, title, description, done_when, base_branch,
		worker_id, on_node_lost, time_limit_s, pipeline_name, pipeline, suggest_facts, action, commit_author_id, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$16,$15,$15) RETURNING `+cols[Task](),
		n.ProjectID, n.RepositoryID, n.CreatedBy, n.Title, n.Description, n.DoneWhen, n.BaseBranch, n.WorkerID,
		n.OnNodeLost, n.TimeLimitS, n.PipelineName, n.Pipeline, n.SuggestFacts, n.Action, now, n.CommitAuthorID)
}

func (q Q) InsertStep(ctx context.Context, s Step, now time.Time) (Step, error) {
	return one[Step](ctx, q.db, `INSERT INTO steps (task_id, position, key, type, name, slots, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+cols[Step](), s.TaskID, s.Position, s.Key, s.Type, s.Name, s.Slots, now)
}

func (q Q) TaskByID(ctx context.Context, id int64) (Task, error) {
	return one[Task](ctx, q.db, `SELECT `+cols[Task]()+` FROM tasks WHERE id=$1`, id)
}

// TasksByIDs loads several tasks in one query; one that does not exist is not in
// the map.
func (q Q) TasksByIDs(ctx context.Context, ids []int64) (map[int64]Task, error) {
	l, err := many[Task](ctx, q.db, `SELECT `+cols[Task]()+` FROM tasks WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]Task, len(l))
	for _, t := range l {
		out[t.ID] = t
	}
	return out, nil
}

// TaskForUpdate locks the row (use inside FlowTx).
func (q Q) TaskForUpdate(ctx context.Context, id int64) (Task, error) {
	return one[Task](ctx, q.db, `SELECT `+cols[Task]()+` FROM tasks WHERE id=$1 FOR UPDATE`, id)
}

func (q Q) SaveTask(ctx context.Context, t Task, now time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE tasks SET status=$2, human_reason=$3, failure_code=$4, failure_message=$5, current_step_id=$6,
		base_sha=$7, patch_path=$8, patch_sha256=$9, additions=$10, deletions=$11, tests_changed=$12,
		branch=$13, head_sha=$14, pr_url=$15, started_at=$16, finished_at=$17, worker_id=$18, on_node_lost=$19, updated_at=$20
		WHERE id=$1`,
		t.ID, t.Status, t.HumanReason, t.FailureCode, t.FailureMessage, t.CurrentStepID, t.BaseSHA, t.PatchPath, t.PatchSHA256,
		t.Additions, t.Deletions, t.TestsChanged, t.Branch, t.HeadSHA, t.PRURL, t.StartedAt, t.FinishedAt,
		t.WorkerID, t.OnNodeLost, now)
	return err
}

// SetTaskPipeline replaces the task's own copy of its pipeline (never the saved one).
func (q Q) SetTaskPipeline(ctx context.Context, id int64, pipeline []byte, now time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE tasks SET pipeline=$2, updated_at=$3 WHERE id=$1`, id, pipeline, now)
	return err
}

// SetStepSettings makes a step's name and slots follow the task's own pipeline copy.
func (q Q) SetStepSettings(ctx context.Context, id int64, name string, slots int) error {
	_, err := exec(ctx, q.db, `UPDATE steps SET name=$2, slots=$3 WHERE id=$1`, id, name, slots)
	return err
}

// SetTaskTimeLimit changes the task's own time limit.
func (q Q) SetTaskTimeLimit(ctx context.Context, id int64, limitS int, now time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE tasks SET time_limit_s=$2, updated_at=$3 WHERE id=$1`, id, limitS, now)
	return err
}

func (q Q) StepsOfTask(ctx context.Context, taskID int64) ([]Step, error) {
	return many[Step](ctx, q.db, `SELECT `+cols[Step]()+` FROM steps WHERE task_id=$1 ORDER BY position`, taskID)
}

func (q Q) StepsOfTasks(ctx context.Context, ids []int64) ([]Step, error) {
	return many[Step](ctx, q.db, `SELECT `+cols[Step]()+` FROM steps WHERE task_id = ANY($1) ORDER BY task_id, position`, ids)
}

func (q Q) StepByID(ctx context.Context, id int64) (Step, error) {
	return one[Step](ctx, q.db, `SELECT `+cols[Step]()+` FROM steps WHERE id=$1`, id)
}

func (q Q) StepForUpdate(ctx context.Context, id int64) (Step, error) {
	return one[Step](ctx, q.db, `SELECT `+cols[Step]()+` FROM steps WHERE id=$1 FOR UPDATE`, id)
}

func (q Q) SaveStep(ctx context.Context, s Step) error {
	_, err := exec(ctx, q.db, `UPDATE steps SET status=$2, attempt=$3, loops_used=$4, queued_at=$5, worker_id=$6,
		lease_expires_at=$7, reserved_worker_id=$8, phase=$9 WHERE id=$1`,
		s.ID, s.Status, s.Attempt, s.LoopsUsed, s.QueuedAt, s.WorkerID, s.LeaseExpiresAt, s.ReservedWorkerID, s.Phase)
	return err
}

// InsertRun creates the run row of an attempt. files and mayAsk are what the
// step's component may do (StepRun.Files, StepRun.MayAsk).
func (q Q) InsertRun(ctx context.Context, stepID int64, attempt int, workerID int64, logPath, files string, mayAsk *bool, now time.Time) (StepRun, error) {
	return one[StepRun](ctx, q.db, `INSERT INTO step_runs (step_id, attempt, worker_id, log_path, files, may_ask, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING `+cols[StepRun](), stepID, attempt, workerID, logPath, files, mayAsk, now)
}

func (q Q) RunByStepAttempt(ctx context.Context, stepID int64, attempt int) (StepRun, error) {
	return one[StepRun](ctx, q.db, `SELECT `+cols[StepRun]()+` FROM step_runs WHERE step_id=$1 AND attempt=$2`, stepID, attempt)
}

func (q Q) RunForUpdate(ctx context.Context, stepID int64, attempt int) (StepRun, error) {
	return one[StepRun](ctx, q.db, `SELECT `+cols[StepRun]()+` FROM step_runs WHERE step_id=$1 AND attempt=$2 FOR UPDATE`, stepID, attempt)
}

func (q Q) SaveRun(ctx context.Context, r StepRun) error {
	_, err := exec(ctx, q.db, `UPDATE step_runs SET status=$2, started_at=$3, finished_at=$4, duration_s=$5, exit_code=$6,
		reason_code=$7, message=$8, review=$9, question=$10, answer=$11, peak_ram_mb=$12, usage=$13, patch_path=$14,
		patch_sha256=$15, log_path=$16, log_size=$17, log_truncated=$18, lost_s=$19,
		report=$20, report_source=$21, model=$22 WHERE id=$1`,
		r.ID, r.Status, r.StartedAt, r.FinishedAt, r.DurationS, r.ExitCode, r.ReasonCode, r.Message, nilIfEmpty(r.Review),
		r.Question, r.Answer, r.PeakRAMMB, nilIfEmpty(r.Usage), r.PatchPath, r.PatchSHA256, r.LogPath, r.LogSize, r.LogTruncated, r.LostS,
		r.Report, r.ReportSource, r.Model)
	return err
}

func nilIfEmpty(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// SetRunPatch records an uploaded patch without touching other columns.
func (q Q) SetRunPatch(ctx context.Context, runID int64, path, sha string) error {
	_, err := exec(ctx, q.db, `UPDATE step_runs SET patch_path=$2, patch_sha256=$3 WHERE id=$1`, runID, path, sha)
	return err
}

// SetRunLog updates the log counters (the caller holds the run row lock).
func (q Q) SetRunLog(ctx context.Context, runID, size int64, truncated bool) error {
	_, err := exec(ctx, q.db, `UPDATE step_runs SET log_size=$2, log_truncated=$3 WHERE id=$1`, runID, size, truncated)
	return err
}

func (q Q) RunsOfTask(ctx context.Context, taskID int64) ([]StepRun, error) {
	return many[StepRun](ctx, q.db, `SELECT `+prefixCols[StepRun]("r")+` FROM step_runs r JOIN steps s ON s.id=r.step_id
		WHERE s.task_id=$1 ORDER BY r.step_id, r.attempt`, taskID)
}

// CountQuestionRuns counts the runs of a step that ended with a question
// (spec 5.2: an agent may ask once).
func (q Q) CountQuestionRuns(ctx context.Context, stepID int64) (int, error) {
	return scalar[int](ctx, q.db, `SELECT count(*) FROM step_runs WHERE step_id=$1 AND status='question'`, stepID)
}

// LatestReportRun returns the newest finished run (highest id) with a report
// among the steps of a task of the given type, and that step's key. ok=false
// when there is none. keepOnly leaves out the runs whose changes are not kept
// (files read or scratch), for texts that describe the changes.
func (q Q) LatestReportRun(ctx context.Context, taskID int64, stepType string, keepOnly bool) (run StepRun, stepKey string, ok bool, err error) {
	type row struct {
		StepRun
		StepKey string `db:"step_key"`
	}
	rows, err := q.db.Query(ctx, `SELECT `+prefixCols[StepRun]("r")+`, s.key AS step_key FROM step_runs r JOIN steps s ON s.id=r.step_id
		WHERE s.task_id=$1 AND s.type=$2 AND r.report IS NOT NULL AND r.finished_at IS NOT NULL
		AND (NOT $3 OR r.files IN ('keep', ''))
		ORDER BY r.finished_at DESC, r.id DESC LIMIT 1`, taskID, stepType, keepOnly)
	if err != nil {
		return StepRun{}, "", false, err
	}
	v, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[row])
	if err != nil {
		if mapErr(err) == ErrNotFound {
			return StepRun{}, "", false, nil
		}
		return StepRun{}, "", false, err
	}
	return v.StepRun, v.StepKey, true, nil
}

// StepReport is the report one agent step of a task ended with.
type StepReport struct {
	StepID   int64      `db:"step_id"`
	Position int        `db:"position"`
	Key      string     `db:"key"`
	Name     string     `db:"name"`
	Attempt  int        `db:"attempt"`
	Text     string     `db:"text"`
	Source   string     `db:"source"` // file | final_message
	At       *time.Time `db:"at"`
}

// ReportsBefore lists the newest finished report of each agent step that has
// passed and stands before position, in step order.
func (q Q) ReportsBefore(ctx context.Context, taskID int64, position int) ([]StepReport, error) {
	return many[StepReport](ctx, q.db, `SELECT * FROM (
			SELECT DISTINCT ON (s.id) s.id AS step_id, s.position, s.key, s.name, r.attempt, r.report AS text,
				COALESCE(r.report_source, '') AS source, r.finished_at AS at
			FROM steps s JOIN step_runs r ON r.step_id=s.id
			WHERE s.task_id=$1 AND s.position < $2 AND s.type='agent' AND s.status='passed'
				AND r.report IS NOT NULL AND r.finished_at IS NOT NULL
			ORDER BY s.id, r.attempt DESC
		) x ORDER BY position`, taskID, position)
}

// PlanBefore is the newest plan a step gets: the report of the last plan step that
// passed and stands before position, "" when there is none.
func (q Q) PlanBefore(ctx context.Context, taskID int64, position int) (string, error) {
	plans, err := texts(ctx, q.db, `SELECT r.report FROM steps s JOIN step_runs r ON r.step_id=s.id
		WHERE s.task_id=$1 AND s.position < $2 AND s.type='plan' AND s.status='passed' AND r.report IS NOT NULL AND r.finished_at IS NOT NULL
		ORDER BY s.position DESC, r.attempt DESC LIMIT 1`, taskID, position)
	if err != nil || len(plans) == 0 {
		return "", err
	}
	return plans[0], nil
}

// LatestStepReport returns the report of the newest finished run of one step
// that has one (for "notes from the previous attempt").
func (q Q) LatestStepReport(ctx context.Context, stepID int64) (string, bool, error) {
	rows, err := q.db.Query(ctx, `SELECT report FROM step_runs WHERE step_id=$1 AND report IS NOT NULL AND finished_at IS NOT NULL
		ORDER BY attempt DESC LIMIT 1`, stepID)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return "", false, rows.Err()
	}
	var s string
	if err := rows.Scan(&s); err != nil {
		return "", false, err
	}
	return s, true, nil
}

func prefixCols[T any](p string) string {
	parts := strings.Split(cols[T](), ", ")
	for i := range parts {
		parts[i] = p + "." + parts[i]
	}
	return strings.Join(parts, ", ")
}

// TaskRunSeconds is the run time used so far: finished attempts plus open
// ones that have started (waiting time is not counted, and neither is a run that
// ended on a usage limit: the agent did not get to work).
func (q Q) TaskRunSeconds(ctx context.Context, taskID int64, now time.Time) (int, error) {
	used, err := q.TasksRunSeconds(ctx, []int64{taskID}, now)
	return used[taskID], err
}

// TasksRunSeconds is TaskRunSeconds of several tasks in one query. A task that has
// not run yet is not in the map.
func (q Q) TasksRunSeconds(ctx context.Context, taskIDs []int64, now time.Time) (map[int64]int, error) {
	rows, err := q.db.Query(ctx, `SELECT s.task_id, COALESCE(sum(CASE
			WHEN r.status = 'released' AND r.reason_code = 'usage_limit' THEN 0
			WHEN r.finished_at IS NOT NULL THEN COALESCE(r.duration_s, 0)
			WHEN r.started_at IS NOT NULL AND r.status = 'running' THEN greatest(extract(epoch FROM ($2::timestamptz - r.started_at))::int - r.lost_s, 0)
			ELSE 0 END), 0)::int
		FROM step_runs r JOIN steps s ON s.id=r.step_id WHERE s.task_id = ANY($1) GROUP BY s.task_id`, taskIDs, now)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var used int
		if err := rows.Scan(&id, &used); err != nil {
			return nil, err
		}
		out[id] = used
	}
	return out, mapErr(rows.Err())
}

// OverTimeTasks lists running tasks whose run time reached their limit.
func (q Q) OverTimeTasks(ctx context.Context, now time.Time) ([]int64, error) {
	rows, err := q.db.Query(ctx, `SELECT t.id FROM tasks t WHERE t.status = 'running' AND t.time_limit_s <= COALESCE((
		SELECT sum(CASE WHEN r.status = 'released' AND r.reason_code = 'usage_limit' THEN 0
			WHEN r.finished_at IS NOT NULL THEN COALESCE(r.duration_s, 0)
			WHEN r.started_at IS NOT NULL AND r.status = 'running' THEN greatest(extract(epoch FROM ($1::timestamptz - r.started_at))::int - r.lost_s, 0)
			ELSE 0 END) FROM step_runs r JOIN steps s ON s.id=r.step_id WHERE s.task_id=t.id), 0)`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanIDs(rows)
}

type idRows interface {
	Next() bool
	Scan(...any) error
	Err() error
}

func scanIDs(rows idRows) ([]int64, error) {
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ---- notes and events ----

func (q Q) InsertNote(ctx context.Context, taskID int64, kind, stepKey, body string, now time.Time) error {
	_, err := exec(ctx, q.db, `INSERT INTO task_notes (task_id, kind, step_key, body, created_at) VALUES ($1,$2,$3,$4,$5)`,
		taskID, kind, stepKey, body, now)
	return err
}

func (q Q) NotesOfTask(ctx context.Context, taskID int64) ([]Note, error) {
	return many[Note](ctx, q.db, `SELECT `+cols[Note]()+` FROM task_notes WHERE task_id=$1 ORDER BY id`, taskID)
}

func (q Q) InsertEvent(ctx context.Context, taskID int64, now time.Time, status, stepKey, text string) error {
	_, err := exec(ctx, q.db, `INSERT INTO task_events (task_id, at, status, step_key, text) VALUES ($1,$2,$3,$4,$5)`,
		taskID, now, status, stepKey, text)
	return err
}

func (q Q) EventsOfTask(ctx context.Context, taskID int64) ([]TaskEvent, error) {
	return many[TaskEvent](ctx, q.db, `SELECT at, status, step_key, text FROM task_events WHERE task_id=$1 ORDER BY at, id`, taskID)
}

// ---- queue, leases, sweeper ----

// QueuePage is how many waiting steps a claim reads at a time.
const QueuePage = 200

// QueuedStep is a waiting step with its place in the queue.
type QueuedStep struct {
	Step
	TaskCreatedAt time.Time `db:"task_created_at"`
}

// QueueCursor is a place in the queue; the zero value is its start.
type QueueCursor struct {
	createdAt time.Time
	taskID    int64
	position  int
}

// Cursor is the place of the step: the next page starts after it.
func (s QueuedStep) Cursor() QueueCursor {
	return QueueCursor{createdAt: s.TaskCreatedAt, taskID: s.TaskID, position: s.Position}
}

// QueuedSteps lists at most limit claimable steps after a place in the queue, in
// queue order (task creation, position). Fewer than limit means the queue ends
// there. The place holds its values, not a row, so a page may follow a step that
// has left the queue meanwhile.
func (q Q) QueuedSteps(ctx context.Context, after QueueCursor, limit int) ([]QueuedStep, error) {
	return many[QueuedStep](ctx, q.db, `SELECT `+prefixCols[Step]("s")+`, t.created_at AS task_created_at
		FROM steps s JOIN tasks t ON t.id=s.task_id
		WHERE s.status='queued' AND s.type <> 'approval' AND t.status='queued'
		AND (t.created_at, t.id, s.position) > ($1::timestamptz, $2::bigint, $3::int)
		ORDER BY t.created_at, t.id, s.position LIMIT $4`, after.createdAt, after.taskID, after.position, limit)
}

// RunningRow is a step holding slots, with what is needed to describe it.
type RunningRow struct {
	StepID    int64      `db:"step_id"`
	TaskID    int64      `db:"task_id"`
	Title     string     `db:"title"`
	Key       string     `db:"key"`
	Name      string     `db:"name"`
	Status    string     `db:"status"`
	Slots     int        `db:"slots"`
	Attempt   int        `db:"attempt"`
	Phase     *string    `db:"phase"`
	Pipeline  []byte     `db:"pipeline"`
	StartedAt *time.Time `db:"started_at"`
}

// RunningOnWorkers lists running and lost steps of all workers (a step in the
// open_pr phase holds no slot and is left out) with their worker id in the map key order of WorkerID.
type RunningWorkerRow struct {
	WorkerID int64 `db:"worker_id"`
	RunningRow
}

func (q Q) RunningOnWorkers(ctx context.Context) ([]RunningWorkerRow, error) {
	return many[RunningWorkerRow](ctx, q.db, `SELECT s.worker_id AS worker_id, s.id AS step_id, s.task_id, t.title, s.key, s.name, s.status,
		s.slots, s.attempt, s.phase, t.pipeline, r.started_at
		FROM steps s JOIN tasks t ON t.id=s.task_id
		LEFT JOIN step_runs r ON r.step_id=s.id AND r.attempt=s.attempt
		WHERE s.status IN ('running','lost') AND s.worker_id IS NOT NULL
		AND s.phase IS DISTINCT FROM 'open_pr' ORDER BY s.id`)
}

func (q Q) ExpiredLeases(ctx context.Context, now time.Time) ([]Step, error) {
	return many[Step](ctx, q.db, `SELECT `+cols[Step]()+` FROM steps WHERE status='running' AND lease_expires_at IS NOT NULL AND lease_expires_at < $1 ORDER BY id`, now)
}

// UnstartedSteps lists running steps whose worker has not said "started" although
// the step was handed out before the given time (a worker stuck while preparing
// keeps its lease alive, so the lease alone never ends it).
func (q Q) UnstartedSteps(ctx context.Context, handedOutBefore time.Time) ([]Step, error) {
	return many[Step](ctx, q.db, `SELECT `+prefixCols[Step]("s")+` FROM steps s JOIN step_runs r ON r.step_id=s.id AND r.attempt=s.attempt
		WHERE s.status='running' AND r.status='running' AND r.started_at IS NULL AND r.created_at < $1
		AND s.phase IS DISTINCT FROM 'open_pr' ORDER BY s.id`, handedOutBefore)
}

// WorkersWentOffline lists workers whose last contact is in (after, upTo].
func (q Q) WorkersWentOffline(ctx context.Context, after, upTo time.Time) ([]int64, error) {
	rows, err := q.db.Query(ctx, `SELECT id FROM workers WHERE revoked_at IS NULL AND last_seen_at > $1 AND last_seen_at <= $2 ORDER BY id`, after, upTo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanIDs(rows)
}

func (q Q) ExtendLeases(ctx context.Context, until time.Time) (int64, error) {
	return exec(ctx, q.db, `UPDATE steps SET lease_expires_at=$1 WHERE status='running' AND lease_expires_at IS NOT NULL`, until)
}

func (q Q) OpenPRSteps(ctx context.Context) ([]Step, error) {
	return many[Step](ctx, q.db, `SELECT `+cols[Step]()+` FROM steps WHERE status='running' AND phase='open_pr' ORDER BY id`)
}

// WorkerSteps lists running and lost steps held by a worker (not open_pr ones,
// which hold no slot and are finished by the server).
func (q Q) WorkerSteps(ctx context.Context, workerID int64) ([]Step, error) {
	return many[Step](ctx, q.db, `SELECT `+cols[Step]()+` FROM steps WHERE worker_id=$1 AND status IN ('running','lost') AND phase IS DISTINCT FROM 'open_pr' ORDER BY id`, workerID)
}

// ---- dashboard lists ----

// TaskFilter selects tasks for the list.
type TaskFilter struct {
	Status    string
	ProjectID int64
	WorkerID  int64
	Query     string
	Oldest    bool
	Limit     int
	Offset    int
}

func (f TaskFilter) where(withStatus bool) (string, []any) {
	var conds []string
	var args []any
	add := func(c string, a any) {
		args = append(args, a)
		conds = append(conds, strings.ReplaceAll(c, "?", fmt.Sprintf("$%d", len(args))))
	}
	if f.ProjectID > 0 {
		add("t.project_id = ?", f.ProjectID)
	}
	if withStatus && f.Status != "" && f.Status != "all" {
		add("t.status = ?", f.Status)
	}
	if f.WorkerID > 0 {
		add("EXISTS (SELECT 1 FROM step_runs r JOIN steps s ON s.id=r.step_id WHERE s.task_id=t.id AND r.worker_id = ?)", f.WorkerID)
	}
	if qs := strings.TrimSpace(f.Query); qs != "" {
		args = append(args, escapeLike(qs), qs)
		conds = append(conds, fmt.Sprintf("(t.title ILIKE '%%' || $%d || '%%' OR t.id::text = $%d)", len(args)-1, len(args)))
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ListTasks returns one page and the total for the filter.
func (q Q) ListTasks(ctx context.Context, f TaskFilter) ([]Task, int, error) {
	where, args := f.where(true)
	total, err := scalar[int](ctx, q.db, `SELECT count(*) FROM tasks t`+where, args...)
	if err != nil {
		return nil, 0, err
	}
	order := "t.created_at DESC, t.id DESC"
	if f.Oldest {
		order = "t.created_at ASC, t.id ASC"
	}
	args = append(args, f.Limit, f.Offset)
	items, err := many[Task](ctx, q.db, fmt.Sprintf(`SELECT %s FROM tasks t%s ORDER BY %s LIMIT $%d OFFSET $%d`,
		prefixCols[Task]("t"), where, order, len(args)-1, len(args)), args...)
	return items, total, err
}

// StatusCounts counts tasks by status under the project/worker/query filter.
func (q Q) StatusCounts(ctx context.Context, f TaskFilter) (map[string]int, error) {
	where, args := f.where(false)
	rows, err := q.db.Query(ctx, `SELECT t.status, count(*) FROM tasks t`+where+` GROUP BY t.status`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
	}
	return out, rows.Err()
}

// LastRunWorkers maps task id to the worker of its latest run.
func (q Q) LastRunWorkers(ctx context.Context, taskIDs []int64) (map[int64]int64, error) {
	rows, err := q.db.Query(ctx, `SELECT DISTINCT ON (s.task_id) s.task_id, r.worker_id FROM step_runs r JOIN steps s ON s.id=r.step_id
		WHERE s.task_id = ANY($1) AND r.worker_id IS NOT NULL ORDER BY s.task_id, r.created_at DESC, r.id DESC`, taskIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var t, w int64
		if err := rows.Scan(&t, &w); err != nil {
			return nil, err
		}
		out[t] = w
	}
	return out, rows.Err()
}

// CounterRow is the card data for one status.
type CounterRow struct {
	Count int
	Since *time.Time
}

// OverviewCounters returns count and since (oldest updated_at; latest for failed).
func (q Q) OverviewCounters(ctx context.Context) (map[string]CounterRow, error) {
	rows, err := q.db.Query(ctx, `SELECT status, count(*), CASE WHEN status='failed' THEN max(updated_at) ELSE min(updated_at) END
		FROM tasks WHERE status IN ('needs_human','failed','running','queued') GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]CounterRow{}
	for rows.Next() {
		var s string
		var c CounterRow
		if err := rows.Scan(&s, &c.Count, &c.Since); err != nil {
			return nil, err
		}
		out[s] = c
	}
	return out, rows.Err()
}

// Series returns, per status, 12 hourly samples (oldest first, the last one is
// "now"): how many tasks had that status as their latest event at that moment.
func (q Q) Series(ctx context.Context, now time.Time) (map[string][]int, error) {
	rows, err := q.db.Query(ctx, `WITH hours AS (
			SELECT generate_series($1::timestamptz - interval '11 hours', $1::timestamptz, interval '1 hour') AS h
		)
		SELECT (extract(epoch FROM ($1::timestamptz - hours.h)) / 3600)::int AS back, e.status, count(*)
		FROM hours JOIN LATERAL (
			SELECT DISTINCT ON (task_id) task_id, status FROM task_events WHERE at <= hours.h ORDER BY task_id, at DESC, id DESC
		) e ON true GROUP BY back, e.status`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]int{}
	for rows.Next() {
		var back, n int
		var s string
		if err := rows.Scan(&back, &s, &n); err != nil {
			return nil, err
		}
		if back < 0 || back > 11 {
			continue
		}
		if out[s] == nil {
			out[s] = make([]int, 12)
		}
		out[s][11-back] = n
	}
	return out, rows.Err()
}

// ClearReservations drops a worker's reservations on queued steps.
func (q Q) ClearReservations(ctx context.Context, workerID int64) (int64, error) {
	return exec(ctx, q.db, `UPDATE steps SET reserved_worker_id=NULL WHERE reserved_worker_id=$1`, workerID)
}

// UnpinTasks clears the worker pin of unfinished tasks and returns their ids.
func (q Q) UnpinTasks(ctx context.Context, workerID int64, now time.Time) ([]int64, error) {
	rows, err := q.db.Query(ctx, `UPDATE tasks SET worker_id=NULL, updated_at=$2 WHERE worker_id=$1 AND status IN ('queued','running','needs_human') RETURNING id`, workerID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanIDs(rows)
}

// WorkerCostRow is the estimated cost of the runs of one worker.
type WorkerCostRow struct {
	WorkerID int64   `db:"worker_id"`
	Day      float64 `db:"day"`
	Week     float64 `db:"week"`
}

// WorkerCosts sums the cost_usd the agents reported (API prices: an estimate,
// not a bill) for the runs of each worker that ended in the last 24 hours and
// the last 7 days. A run counts at its finish time, or its creation if it has none.
func (q Q) WorkerCosts(ctx context.Context, now time.Time) ([]WorkerCostRow, error) {
	return many[WorkerCostRow](ctx, q.db, `SELECT r.worker_id AS worker_id,
		COALESCE(sum((r.usage->>'cost_usd')::float8) FILTER (WHERE COALESCE(r.finished_at, r.created_at) >= $1), 0)::float8 AS day,
		COALESCE(sum((r.usage->>'cost_usd')::float8), 0)::float8 AS week
		FROM step_runs r WHERE r.worker_id IS NOT NULL AND r.usage IS NOT NULL
		AND COALESCE(r.finished_at, r.created_at) >= $2 GROUP BY r.worker_id`, now.Add(-24*time.Hour), now.Add(-7*24*time.Hour))
}
