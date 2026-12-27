package store

import (
	"context"
	"time"
)

// AgentRow is a row of `agents`: only what the user changed or added. The
// built-in agents live in code (internal/agents). ProjectID nil = the whole
// farm. An empty value (Receives: nil) means "as the level below": the farm's
// row for a project's row, then the built-in agent. Tools is the exception: it
// is stored as it is, because empty means every tool.
type AgentRow struct {
	ID          int64     `db:"id"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
	ProjectID   *int64    `db:"project_id"`
	Name        string    `db:"name"`
	Kind        string    `db:"kind"`      // component | helper
	StepType    string    `db:"step_type"` // components the user added only
	Title       string    `db:"title"`
	Description string    `db:"description"`
	// Model and Effort are for Claude, CodexModel and CodexEffort for Codex.
	Model        string    `db:"model"`
	Effort       string    `db:"effort"`
	CodexModel   string    `db:"codex_model"`
	CodexEffort  string    `db:"codex_effort"`
	Tools        []string  `db:"tools"`
	Files        string    `db:"files"`    // '' | read | scratch | keep
	Receives     *[]string `db:"receives"` // nil = inherited; empty = only the task
	Asks         string    `db:"asks"`     // '' | never | once | unless_planned
	Instructions string    `db:"instructions"`
	SourcePath   string    `db:"source_path"`
	SourceTaskID *int64    `db:"source_task_id"`
}

// AgentRows lists the farm's rows and, if projectID is set, that project's
// rows too. Farm rows come first, then the project's, each by name.
func (q Q) AgentRows(ctx context.Context, projectID *int64) ([]AgentRow, error) {
	return many[AgentRow](ctx, q.db, `SELECT `+cols[AgentRow]()+` FROM agents WHERE project_id IS NULL OR project_id = $1
		ORDER BY project_id NULLS FIRST, name`, projectID)
}

// AgentByName finds one row of the farm (projectID nil) or of the project.
func (q Q) AgentByName(ctx context.Context, projectID *int64, name string) (AgentRow, error) {
	return one[AgentRow](ctx, q.db, `SELECT `+cols[AgentRow]()+` FROM agents WHERE project_id IS NOT DISTINCT FROM $1 AND name=$2`, projectID, name)
}

// CountAgents counts the rows of the farm (nil) or of one project.
func (q Q) CountAgents(ctx context.Context, projectID *int64) (int, error) {
	return scalar[int](ctx, q.db, `SELECT count(*) FROM agents WHERE project_id IS NOT DISTINCT FROM $1`, projectID)
}

// UpsertAgent creates or replaces the row with the same project and name
// (created_at is kept on replace). Tools is stored as given, never null. A row
// without a kind is a helper.
func (q Q) UpsertAgent(ctx context.Context, a AgentRow, now time.Time) (AgentRow, error) {
	if a.Kind == "" {
		a.Kind = "helper"
	}
	return one[AgentRow](ctx, q.db, `INSERT INTO agents (project_id, name, kind, step_type, title, description, model, effort, codex_model, codex_effort,
			tools, files, receives, asks, instructions, source_path, source_task_id, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$18)
		ON CONFLICT (project_id, name) DO UPDATE SET kind=EXCLUDED.kind, step_type=EXCLUDED.step_type, title=EXCLUDED.title,
			description=EXCLUDED.description, model=EXCLUDED.model, effort=EXCLUDED.effort, codex_model=EXCLUDED.codex_model,
			codex_effort=EXCLUDED.codex_effort, tools=EXCLUDED.tools, files=EXCLUDED.files, receives=EXCLUDED.receives, asks=EXCLUDED.asks,
			instructions=EXCLUDED.instructions, source_path=EXCLUDED.source_path,
			source_task_id=EXCLUDED.source_task_id, updated_at=EXCLUDED.updated_at
		RETURNING `+cols[AgentRow](),
		a.ProjectID, a.Name, a.Kind, a.StepType, a.Title, a.Description, a.Model, a.Effort, a.CodexModel, a.CodexEffort,
		nonNil(a.Tools), a.Files, a.Receives, a.Asks, a.Instructions, a.SourcePath, a.SourceTaskID, now)
}

// DeleteAgent removes the row (a reset, or the deletion of an added helper).
// false = there was none.
func (q Q) DeleteAgent(ctx context.Context, projectID *int64, name string) (bool, error) {
	n, err := exec(ctx, q.db, `DELETE FROM agents WHERE project_id IS NOT DISTINCT FROM $1 AND name=$2`, projectID, name)
	return n > 0, err
}

// DeleteFarmAgent removes an agent the farm added: its row, the versions of it
// in every project and every "switched off" mark. false = the farm had no row.
// Call it in a transaction. (Without this a project's version of a component
// would live on as a component of one project.)
func (q Q) DeleteFarmAgent(ctx context.Context, name string) (bool, error) {
	n, err := exec(ctx, q.db, `DELETE FROM agents WHERE project_id IS NULL AND name=$1`, name)
	if err != nil || n == 0 {
		return false, err
	}
	if _, err := exec(ctx, q.db, `DELETE FROM agents WHERE name=$1`, name); err != nil {
		return false, err
	}
	_, err = exec(ctx, q.db, `DELETE FROM project_agents_off WHERE name=$1`, name)
	return true, err
}

// AgentsOff lists the names of the agents that are switched off in a project.
func (q Q) AgentsOff(ctx context.Context, projectID int64) ([]string, error) {
	return texts(ctx, q.db, `SELECT name FROM project_agents_off WHERE project_id=$1 ORDER BY name`, projectID)
}

// SetAgentOff switches an agent off or on in a project. Doing it twice is fine.
func (q Q) SetAgentOff(ctx context.Context, projectID int64, name string, off bool) error {
	sql := `DELETE FROM project_agents_off WHERE project_id=$1 AND name=$2`
	if off {
		sql = `INSERT INTO project_agents_off (project_id, name) VALUES ($1,$2) ON CONFLICT DO NOTHING`
	}
	_, err := exec(ctx, q.db, sql, projectID, name)
	return err
}

// AgentProjects maps an agent's name to the names of the projects that changed
// it, added it or switched it off, each once and in order. Archived projects
// are left out: their names are kept only so that their tasks can be read. So is
// a row in which every value is inherited: it changes nothing (the migration 0005
// leaves such rows of agents nobody had changed). An empty tool list means "every
// tool", so it is a change when the farm's row has a list.
func (q Q) AgentProjects(ctx context.Context) (map[string][]string, error) {
	rows, err := q.db.Query(ctx, `SELECT x.name, p.name FROM (
			SELECT a.project_id, a.name FROM agents a WHERE a.project_id IS NOT NULL
				AND (a.title || a.description || a.model || a.effort || a.codex_model || a.codex_effort || a.files || a.asks
						|| a.instructions || a.source_path <> '' OR a.receives IS NOT NULL OR a.tools <> '{}'
					OR EXISTS (SELECT 1 FROM agents f WHERE f.project_id IS NULL AND f.name = a.name AND f.kind = a.kind AND f.tools <> '{}'))
			UNION SELECT project_id, name FROM project_agents_off
		) x JOIN projects p ON p.id = x.project_id WHERE p.archived_at IS NULL ORDER BY x.name, lower(p.name), p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var agent, project string
		if err := rows.Scan(&agent, &project); err != nil {
			return nil, err
		}
		out[agent] = append(out[agent], project)
	}
	return out, rows.Err()
}

// ---- shared texts ----

// SharedTexts returns the shared texts the user changed, by key. The built-in
// texts live in code (internal/texts).
func (q Q) SharedTexts(ctx context.Context) (map[string]string, error) {
	rows, err := q.db.Query(ctx, `SELECT key, body FROM shared_texts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, body string
		if err := rows.Scan(&key, &body); err != nil {
			return nil, err
		}
		out[key] = body
	}
	return out, rows.Err()
}

// SharedTextTimes says when the user changed each shared text last.
func (q Q) SharedTextTimes(ctx context.Context) (map[string]time.Time, error) {
	rows, err := q.db.Query(ctx, `SELECT key, updated_at FROM shared_texts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var key string
		var at time.Time
		if err := rows.Scan(&key, &at); err != nil {
			return nil, err
		}
		out[key] = at
	}
	return out, rows.Err()
}

// PutSharedText stores the user's text for a key.
func (q Q) PutSharedText(ctx context.Context, key, body string, now time.Time) error {
	_, err := exec(ctx, q.db, `INSERT INTO shared_texts (key, body, updated_at) VALUES ($1,$2,$3)
		ON CONFLICT (key) DO UPDATE SET body=EXCLUDED.body, updated_at=EXCLUDED.updated_at`, key, body, now)
	return err
}

// DeleteSharedText goes back to the built-in text. false = it was not changed.
func (q Q) DeleteSharedText(ctx context.Context, key string) (bool, error) {
	n, err := exec(ctx, q.db, `DELETE FROM shared_texts WHERE key=$1`, key)
	return n > 0, err
}

// LockFarmFiles blocks every other change of pipelines, agents and shared texts
// until the transaction ends. Reading stays possible. The comparison of farm
// files is only worth something if nothing changes between it and the writes.
func (q Q) LockFarmFiles(ctx context.Context) error {
	_, err := exec(ctx, q.db, `LOCK TABLE pipelines, agents, shared_texts IN SHARE ROW EXCLUSIVE MODE`)
	return err
}

// texts runs a query that returns one text column.
func texts(ctx context.Context, db DBTX, sql string, args ...any) ([]string, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
