package store

import (
	"context"
	"encoding/json"
	"time"

	"agent-farm/internal/protocol"
)

// The worker cache (migration 0014, protocol revision 8).

// CacheReportRec is a row of worker_cache.
type CacheReportRec struct {
	WorkerID   int64     `db:"worker_id"`
	Report     []byte    `db:"report"`
	ReportedAt time.Time `db:"reported_at"`
}

// Parse decodes the report; a damaged one is empty.
func (r CacheReportRec) Parse() protocol.CacheReport {
	var rep protocol.CacheReport
	_ = json.Unmarshal(r.Report, &rep)
	return rep
}

// SaveCacheReport replaces the latest report of a worker.
func (q Q) SaveCacheReport(ctx context.Context, workerID int64, report protocol.CacheReport, now time.Time) error {
	report.Cleared = []int64{}
	b, _ := json.Marshal(report)
	_, err := exec(ctx, q.db, `INSERT INTO worker_cache (worker_id, report, reported_at) VALUES ($1,$2,$3)
		ON CONFLICT (worker_id) DO UPDATE SET report=$2, reported_at=$3`, workerID, b, now)
	return err
}

// CacheReports lists the latest report of every worker that sent one.
func (q Q) CacheReports(ctx context.Context) ([]CacheReportRec, error) {
	return many[CacheReportRec](ctx, q.db, `SELECT `+cols[CacheReportRec]()+` FROM worker_cache`)
}

// CacheClearRec is a row of cache_clears: a request to clear what a project takes on a worker.
type CacheClearRec struct {
	ID        int64     `db:"id"`
	WorkerID  int64     `db:"worker_id"`
	ProjectID *int64    `db:"project_id"` // null for a clear of a kind on the whole worker
	Kind      string    `db:"kind"`       // "" for a clear of a project
	Mirrors   []byte    `db:"mirrors"`
	Steps     []byte    `db:"steps"`
	CreatedAt time.Time `db:"created_at"`
}

// Protocol is the request as the worker gets it.
func (r CacheClearRec) Protocol() protocol.CacheClear {
	c := protocol.CacheClear{ID: r.ID, Mirrors: []string{}, Steps: []int64{}, Kind: r.Kind}
	_ = json.Unmarshal(r.Mirrors, &c.Mirrors)
	_ = json.Unmarshal(r.Steps, &c.Steps)
	if c.Mirrors == nil {
		c.Mirrors = []string{}
	}
	if c.Steps == nil {
		c.Steps = []int64{}
	}
	return c
}

// AddCacheClear stores a request unless one of the same project is already open on
// that worker (a second click changes nothing). created is false then.
func (q Q) AddCacheClear(ctx context.Context, workerID, projectID int64, mirrors []string, steps []int64, now time.Time) (created bool, err error) {
	if mirrors == nil {
		mirrors = []string{}
	}
	if steps == nil {
		steps = []int64{}
	}
	mb, _ := json.Marshal(mirrors)
	sb, _ := json.Marshal(steps)
	n, err := exec(ctx, q.db, `INSERT INTO cache_clears (worker_id, project_id, mirrors, steps, created_at)
		SELECT $1,$2,$3,$4,$5 WHERE NOT EXISTS (SELECT 1 FROM cache_clears WHERE worker_id=$1 AND project_id=$2)`,
		workerID, projectID, mb, sb, now)
	return n > 0, err
}

// AddKindClear stores a clear of one kind on the whole worker unless one of that kind is
// already open on it (a second click changes nothing). created is false then.
func (q Q) AddKindClear(ctx context.Context, workerID int64, kind string, now time.Time) (created bool, err error) {
	n, err := exec(ctx, q.db, `INSERT INTO cache_clears (worker_id, project_id, kind, mirrors, steps, created_at)
		VALUES ($1, NULL, $2, '[]'::jsonb, '[]'::jsonb, $3) ON CONFLICT (worker_id, kind) WHERE kind <> '' DO NOTHING`,
		workerID, kind, now)
	return n > 0, err
}

// WorkerKindClears lists the kinds with an open clear on a worker.
func (q Q) WorkerKindClears(ctx context.Context, workerID int64) ([]string, error) {
	rows, err := many[CacheClearRec](ctx, q.db, `SELECT `+cols[CacheClearRec]()+` FROM cache_clears WHERE worker_id=$1 AND kind <> '' ORDER BY id`, workerID)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Kind)
	}
	return out, err
}

// OpenCacheClears lists what a worker still has to clear, oldest first.
func (q Q) OpenCacheClears(ctx context.Context, workerID int64) ([]CacheClearRec, error) {
	return many[CacheClearRec](ctx, q.db, `SELECT `+cols[CacheClearRec]()+` FROM cache_clears WHERE worker_id=$1 ORDER BY id LIMIT $2`,
		workerID, protocol.MaxCacheClears)
}

// ProjectCacheClears lists the open requests of a project, for every worker.
func (q Q) ProjectCacheClears(ctx context.Context, projectID int64) ([]CacheClearRec, error) {
	return many[CacheClearRec](ctx, q.db, `SELECT `+cols[CacheClearRec]()+` FROM cache_clears WHERE project_id=$1`, projectID)
}

// AckCacheClears drops the requests of this worker that its report names. An id of
// another worker, or an unknown one, is ignored.
func (q Q) AckCacheClears(ctx context.Context, workerID int64, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := exec(ctx, q.db, `DELETE FROM cache_clears WHERE worker_id=$1 AND id = ANY($2)`, workerID, ids)
	return err
}

// StepsOfProject returns, of the step ids given, the ones that belong to a task of the project.
func (q Q) StepsOfProject(ctx context.Context, projectID int64, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return []int64{}, nil
	}
	rows, err := many[idRow](ctx, q.db, `SELECT s.id FROM steps s JOIN tasks t ON t.id=s.task_id WHERE t.project_id=$1 AND s.id = ANY($2) ORDER BY s.id`, projectID, ids)
	out := make([]int64, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out, err
}

// ProjectRepositoryURLs lists the URLs of the project's repositories.
func (q Q) ProjectRepositoryURLs(ctx context.Context, projectID int64) ([]string, error) {
	repos, err := q.ListRepositories(ctx, projectID)
	out := make([]string, 0, len(repos))
	for _, r := range repos {
		out = append(out, r.URL)
	}
	return out, err
}
