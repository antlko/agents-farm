package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- users and sessions ----

func (q Q) CountUsers(ctx context.Context) (int, error) {
	return scalar[int](ctx, q.db, `SELECT count(*) FROM users`)
}

// CreateFirstUser inserts the admin only if no user exists yet; it returns
// ErrDuplicate when one does (so two racing setups cannot both win).
//
// The advisory lock lives as long as a transaction, so the check and the insert
// run in one (outside a transaction the lock would be gone before the insert).
func (s *Store) CreateFirstUser(ctx context.Context, email, name, hash string, now time.Time) (User, error) {
	var u User
	err := s.Tx(ctx, func(q Q) error {
		if _, err := q.db.Exec(ctx, `SELECT pg_advisory_xact_lock(727002)`); err != nil {
			return err
		}
		n, err := q.CountUsers(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrDuplicate
		}
		u, err = one[User](ctx, q.db, `INSERT INTO users (email, name, password_hash, created_at) VALUES ($1,$2,$3,$4) RETURNING `+cols[User](),
			strings.ToLower(email), name, hash, now)
		return err
	})
	return u, err
}

func (q Q) UserByEmail(ctx context.Context, email string) (User, error) {
	return one[User](ctx, q.db, `SELECT `+cols[User]()+` FROM users WHERE email = $1`, strings.ToLower(email))
}

func (q Q) UserByID(ctx context.Context, id int64) (User, error) {
	return one[User](ctx, q.db, `SELECT `+cols[User]()+` FROM users WHERE id = $1`, id)
}

func (q Q) SetPassword(ctx context.Context, userID int64, hash string) error {
	_, err := exec(ctx, q.db, `UPDATE users SET password_hash = $2 WHERE id = $1`, userID, hash)
	return err
}

func (q Q) CreateSession(ctx context.Context, hash []byte, userID int64, now, expires time.Time) error {
	_, err := exec(ctx, q.db, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at, last_seen_at) VALUES ($1,$2,$3,$4,$3)`,
		hash, userID, now, expires)
	return err
}

func (q Q) SessionByHash(ctx context.Context, hash []byte) (Session, error) {
	return one[Session](ctx, q.db, `SELECT `+cols[Session]()+` FROM sessions WHERE token_hash = $1`, hash)
}

func (q Q) TouchSession(ctx context.Context, hash []byte, now, expires time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE sessions SET last_seen_at = $2, expires_at = $3 WHERE token_hash = $1`, hash, now, expires)
	return err
}

func (q Q) DeleteSession(ctx context.Context, hash []byte) error {
	_, err := exec(ctx, q.db, `DELETE FROM sessions WHERE token_hash = $1`, hash)
	return err
}

func (q Q) DeleteOtherSessions(ctx context.Context, userID int64, keep []byte) error {
	_, err := exec(ctx, q.db, `DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`, userID, keep)
	return err
}

func (q Q) DeleteUserSessions(ctx context.Context, userID int64) error {
	_, err := exec(ctx, q.db, `DELETE FROM sessions WHERE user_id = $1`, userID)
	return err
}

func (q Q) DeleteExpiredSessions(ctx context.Context, now time.Time) error {
	_, err := exec(ctx, q.db, `DELETE FROM sessions WHERE expires_at < $1`, now)
	return err
}

// ---- pipelines ----

func (q Q) CountPipelines(ctx context.Context) (int, error) {
	return scalar[int](ctx, q.db, `SELECT count(*) FROM pipelines`)
}

func (q Q) ListPipelines(ctx context.Context) ([]Pipeline, error) {
	return many[Pipeline](ctx, q.db, `SELECT `+cols[Pipeline]()+` FROM pipelines ORDER BY id`)
}

func (q Q) PipelineByID(ctx context.Context, id int64) (Pipeline, error) {
	return one[Pipeline](ctx, q.db, `SELECT `+cols[Pipeline]()+` FROM pipelines WHERE id = $1`, id)
}

func (q Q) PipelineByName(ctx context.Context, name string) (Pipeline, error) {
	return one[Pipeline](ctx, q.db, `SELECT `+cols[Pipeline]()+` FROM pipelines WHERE name = $1`, name)
}

func (q Q) CreatePipeline(ctx context.Context, name, yaml string, now time.Time) (Pipeline, error) {
	return one[Pipeline](ctx, q.db, `INSERT INTO pipelines (name, yaml, created_at, updated_at) VALUES ($1,$2,$3,$3) RETURNING `+cols[Pipeline](),
		name, yaml, now)
}

// UpdatePipeline applies the new YAML if version still matches; ok=false means
// the version moved on (or the row is gone).
func (q Q) UpdatePipeline(ctx context.Context, id int64, version int, name, yaml string, now time.Time) (Pipeline, bool, error) {
	p, err := one[Pipeline](ctx, q.db, `UPDATE pipelines SET name=$3, yaml=$4, version=version+1, updated_at=$5
		WHERE id=$1 AND version=$2 RETURNING `+cols[Pipeline](), id, version, name, yaml, now)
	if err == ErrNotFound {
		return Pipeline{}, false, nil
	}
	return p, err == nil, err
}

// DeletePipeline deletes a pipeline that no project in use has as its default. An archived project, which
// nobody can open any more, lets go of it.
func (q Q) DeletePipeline(ctx context.Context, id int64) error {
	if _, err := exec(ctx, q.db, `UPDATE projects SET default_pipeline_id = NULL WHERE default_pipeline_id = $1 AND archived_at IS NOT NULL`, id); err != nil {
		return err
	}
	_, err := exec(ctx, q.db, `DELETE FROM pipelines WHERE id = $1`, id)
	return err
}

func (q Q) PipelineIsDefault(ctx context.Context, id int64) (bool, error) {
	return scalar[bool](ctx, q.db, `SELECT EXISTS (SELECT 1 FROM projects WHERE default_pipeline_id = $1 AND archived_at IS NULL)`, id)
}

// ---- projects ----

func (q Q) ListProjects(ctx context.Context) ([]Project, error) {
	return many[Project](ctx, q.db, `SELECT `+cols[Project]()+` FROM projects WHERE archived_at IS NULL ORDER BY lower(name), id`)
}

func (q Q) ProjectByID(ctx context.Context, id int64) (Project, error) {
	return one[Project](ctx, q.db, `SELECT `+cols[Project]()+` FROM projects WHERE id = $1 AND archived_at IS NULL`, id)
}

func (q Q) CreateProject(ctx context.Context, p Project, now time.Time) (Project, error) {
	return one[Project](ctx, q.db, `INSERT INTO projects (name, color, instructions, setup_script, setup_secrets, test_command, all_workers,
		default_pipeline_id, max_tasks, time_limit_s, on_node_lost, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING `+cols[Project](),
		p.Name, p.Color, p.Instructions, p.SetupScript, nonNil(p.SetupSecrets), p.TestCommand, p.AllWorkers, p.DefaultPipelineID,
		p.MaxTasks, p.TimeLimitS, p.OnNodeLost, now)
}

func (q Q) UpdateProject(ctx context.Context, p Project) error {
	_, err := exec(ctx, q.db, `UPDATE projects SET name=$2, color=$3, instructions=$4, setup_script=$5, setup_secrets=$6, test_command=$7,
		all_workers=$8, default_pipeline_id=$9, max_tasks=$10, time_limit_s=$11, on_node_lost=$12,
		suggest_facts=$13, facts_instructions=$14 WHERE id=$1`,
		p.ID, p.Name, p.Color, p.Instructions, p.SetupScript, nonNil(p.SetupSecrets), p.TestCommand, p.AllWorkers, p.DefaultPipelineID,
		p.MaxTasks, p.TimeLimitS, p.OnNodeLost, p.SuggestFacts, p.FactsInstructions)
	return err
}

// ArchiveProject hides a project; its name is freed for reuse.
func (q Q) ArchiveProject(ctx context.Context, id int64, now time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE projects SET archived_at=$2, name = name || ' (archived #' || id || ')' WHERE id=$1`, id, now)
	return err
}

func (q Q) ProjectActiveTasks(ctx context.Context, projectID int64) (int, error) {
	return scalar[int](ctx, q.db, `SELECT count(*) FROM tasks WHERE project_id=$1 AND status IN ('queued','running','needs_human')`, projectID)
}

// ProjectStartedActive counts started tasks that are queued or running (the
// max_tasks rule of the dispatcher).
func (q Q) ProjectStartedActive(ctx context.Context, projectID int64) (int, error) {
	return scalar[int](ctx, q.db, `SELECT count(*) FROM tasks WHERE project_id=$1 AND started_at IS NOT NULL AND status IN ('queued','running')`, projectID)
}

func (q Q) ProjectWorkerIDs(ctx context.Context, projectID int64) ([]int64, error) {
	rows, err := q.db.Query(ctx, `SELECT pw.worker_id FROM project_workers pw JOIN workers w ON w.id = pw.worker_id WHERE pw.project_id=$1 AND w.revoked_at IS NULL ORDER BY pw.worker_id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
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

func (q Q) SetProjectWorkers(ctx context.Context, projectID int64, ids []int64) error {
	if _, err := exec(ctx, q.db, `DELETE FROM project_workers WHERE project_id=$1`, projectID); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := exec(ctx, q.db, `INSERT INTO project_workers (project_id, worker_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, projectID, id); err != nil {
			return err
		}
	}
	return nil
}

// ---- repositories and secrets ----

func (q Q) ListRepositories(ctx context.Context, projectID int64) ([]Repository, error) {
	return many[Repository](ctx, q.db, `SELECT `+cols[Repository]()+` FROM repositories WHERE project_id=$1 ORDER BY id`, projectID)
}

func (q Q) RepositoryByID(ctx context.Context, id int64) (Repository, error) {
	return one[Repository](ctx, q.db, `SELECT `+cols[Repository]()+` FROM repositories WHERE id=$1`, id)
}

func (q Q) CreateRepository(ctx context.Context, r Repository, now time.Time) (Repository, error) {
	return one[Repository](ctx, q.db, `INSERT INTO repositories (project_id, name, url, provider, base_branch, token_enc, git_account_id, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+cols[Repository](),
		r.ProjectID, r.Name, r.URL, r.Provider, r.BaseBranch, r.TokenEnc, r.GitAccountID, now)
}

func (q Q) UpdateRepository(ctx context.Context, r Repository) error {
	_, err := exec(ctx, q.db, `UPDATE repositories SET name=$2, url=$3, provider=$4, base_branch=$5, token_enc=$6, git_account_id=$7 WHERE id=$1`,
		r.ID, r.Name, r.URL, r.Provider, r.BaseBranch, r.TokenEnc, r.GitAccountID)
	return err
}

func (q Q) RepositoryTaskCount(ctx context.Context, id int64) (int, error) {
	return scalar[int](ctx, q.db, `SELECT count(*) FROM tasks WHERE repository_id=$1`, id)
}

func (q Q) DeleteRepository(ctx context.Context, id int64) error {
	_, err := exec(ctx, q.db, `DELETE FROM repositories WHERE id=$1`, id)
	return err
}

// ---- git accounts ----

func (q Q) ListGitAccounts(ctx context.Context) ([]GitAccount, error) {
	return many[GitAccount](ctx, q.db, `SELECT `+cols[GitAccount]()+` FROM git_accounts ORDER BY lower(name), id`)
}

func (q Q) GitAccountByID(ctx context.Context, id int64) (GitAccount, error) {
	return one[GitAccount](ctx, q.db, `SELECT `+cols[GitAccount]()+` FROM git_accounts WHERE id=$1`, id)
}

func (q Q) GitAccountsByIDs(ctx context.Context, ids []int64) ([]GitAccount, error) {
	return many[GitAccount](ctx, q.db, `SELECT `+cols[GitAccount]()+` FROM git_accounts WHERE id = ANY($1)`, ids)
}

// InsertGitAccount inserts the row with an empty token. Call it, then
// SetGitAccountToken, in one transaction (or use Store.CreateGitAccount).
func (q Q) InsertGitAccount(ctx context.Context, a GitAccount, now time.Time) (GitAccount, error) {
	return one[GitAccount](ctx, q.db, `INSERT INTO git_accounts (provider, base_url, name, username, token_enc, checked_at, check_error, created_at)
		VALUES ($1,$2,$3,$4,''::bytea,$5,$6,$7) RETURNING `+cols[GitAccount](),
		a.Provider, a.BaseURL, a.Name, a.Username, a.CheckedAt, a.CheckError, now)
}

func (q Q) SetGitAccountToken(ctx context.Context, id int64, enc []byte) error {
	_, err := exec(ctx, q.db, `UPDATE git_accounts SET token_enc=$2 WHERE id=$1`, id, enc)
	return err
}

func (q Q) RenameGitAccount(ctx context.Context, id int64, name string) error {
	_, err := exec(ctx, q.db, `UPDATE git_accounts SET name=$2 WHERE id=$1`, id, name)
	return err
}

// SetGitAccountCheck records the outcome of a token check (checkErr "" = ok).
func (q Q) SetGitAccountCheck(ctx context.Context, id int64, at time.Time, checkErr string) error {
	_, err := exec(ctx, q.db, `UPDATE git_accounts SET checked_at=$2, check_error=$3 WHERE id=$1`, id, at, checkErr)
	return err
}

// SetGitAccountIdentity replaces the token and the user name together (the
// username comes from the provider when a token is replaced).
func (q Q) SetGitAccountIdentity(ctx context.Context, id int64, username string, enc []byte, at time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE git_accounts SET username=$2, token_enc=$3, checked_at=$4, check_error='' WHERE id=$1`, id, username, enc, at)
	return err
}

// GitAccountRepoCounts maps account id to the number of linked repositories.
func (q Q) GitAccountRepoCounts(ctx context.Context) (map[int64]int, error) {
	rows, err := q.db.Query(ctx, `SELECT git_account_id, count(*) FROM repositories WHERE git_account_id IS NOT NULL GROUP BY git_account_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// GitAccountUses lists the projects with a repository linked to the account
// (archived ones included, flagged).
func (q Q) GitAccountUses(ctx context.Context, id int64) ([]GitAccountUse, error) {
	return many[GitAccountUse](ctx, q.db, `SELECT DISTINCT p.id AS project_id, p.name, (p.archived_at IS NOT NULL) AS archived
		FROM repositories r JOIN projects p ON p.id=r.project_id WHERE r.git_account_id=$1 ORDER BY p.name`, id)
}

// ClearArchivedGitAccountLinks removes the account from repositories of archived
// projects (they cannot be opened, so nobody could unlink them).
func (q Q) ClearArchivedGitAccountLinks(ctx context.Context, id int64) error {
	_, err := exec(ctx, q.db, `UPDATE repositories SET git_account_id=NULL
		WHERE git_account_id=$1 AND project_id IN (SELECT id FROM projects WHERE archived_at IS NOT NULL)`, id)
	return err
}

func (q Q) DeleteGitAccount(ctx context.Context, id int64) error {
	_, err := exec(ctx, q.db, `DELETE FROM git_accounts WHERE id=$1`, id)
	return err
}

// ---- project skills ----

// SkillWrite is what SaveSkill stores. A nil Offer, SourcePath or SourceTaskID
// keeps the stored value when the skill exists and uses false, "" and NULL when
// it is new; set SourcePath to a pointer to "" to clear it (an edit in the farm
// makes the skill the farm's own, spec round 2 amendment 12).
type SkillWrite struct {
	ProjectID    int64
	Name         string
	Description  string
	Body         string
	Offer        *bool
	SourcePath   *string
	SourceTaskID *int64
}

// SaveSkill creates or replaces a skill with the round 2 columns. UpsertSkill
// below keeps working for callers that know nothing about them.
func (q Q) SaveSkill(ctx context.Context, w SkillWrite, now time.Time) (ProjectSkill, error) {
	offer, path := false, ""
	if w.Offer != nil {
		offer = *w.Offer
	}
	if w.SourcePath != nil {
		path = *w.SourcePath
	}
	return one[ProjectSkill](ctx, q.db, `INSERT INTO project_skills (project_id, name, description, body, offer, source_path, source_task_id, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$8)
		ON CONFLICT (project_id, name) DO UPDATE SET description=EXCLUDED.description, body=EXCLUDED.body, updated_at=EXCLUDED.updated_at,
			offer = CASE WHEN $9 THEN EXCLUDED.offer ELSE project_skills.offer END,
			source_path = CASE WHEN $10 THEN EXCLUDED.source_path ELSE project_skills.source_path END,
			source_task_id = CASE WHEN $11 THEN EXCLUDED.source_task_id ELSE project_skills.source_task_id END
		RETURNING `+cols[ProjectSkill](),
		w.ProjectID, w.Name, w.Description, w.Body, offer, path, w.SourceTaskID, now, w.Offer != nil, w.SourcePath != nil, w.SourceTaskID != nil)
}

// SetSkillOffer changes only the offer flag.
func (q Q) SetSkillOffer(ctx context.Context, projectID int64, name string, offer bool, now time.Time) (ProjectSkill, error) {
	return one[ProjectSkill](ctx, q.db, `UPDATE project_skills SET offer=$3, updated_at=$4 WHERE project_id=$1 AND name=$2 RETURNING `+cols[ProjectSkill](),
		projectID, name, offer, now)
}

func (q Q) ListSkills(ctx context.Context, projectID int64) ([]ProjectSkill, error) {
	return many[ProjectSkill](ctx, q.db, `SELECT `+cols[ProjectSkill]()+` FROM project_skills WHERE project_id=$1 ORDER BY name`, projectID)
}

func (q Q) SkillByName(ctx context.Context, projectID int64, name string) (ProjectSkill, error) {
	return one[ProjectSkill](ctx, q.db, `SELECT `+cols[ProjectSkill]()+` FROM project_skills WHERE project_id=$1 AND name=$2`, projectID, name)
}

func (q Q) SkillsByNames(ctx context.Context, projectID int64, names []string) ([]ProjectSkill, error) {
	return many[ProjectSkill](ctx, q.db, `SELECT `+cols[ProjectSkill]()+` FROM project_skills WHERE project_id=$1 AND name = ANY($2) ORDER BY name`, projectID, names)
}

func (q Q) CountSkills(ctx context.Context, projectID int64) (int, error) {
	return scalar[int](ctx, q.db, `SELECT count(*) FROM project_skills WHERE project_id=$1`, projectID)
}

// UpsertSkill creates or replaces a skill (created_at is kept on replace).
func (q Q) UpsertSkill(ctx context.Context, projectID int64, name, description, body string, now time.Time) (ProjectSkill, error) {
	return one[ProjectSkill](ctx, q.db, `INSERT INTO project_skills (project_id, name, description, body, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$5)
		ON CONFLICT (project_id, name) DO UPDATE SET description=EXCLUDED.description, body=EXCLUDED.body, updated_at=EXCLUDED.updated_at
		RETURNING `+cols[ProjectSkill](), projectID, name, description, body, now)
}

func (q Q) DeleteSkill(ctx context.Context, projectID int64, name string) (bool, error) {
	n, err := exec(ctx, q.db, `DELETE FROM project_skills WHERE project_id=$1 AND name=$2`, projectID, name)
	return n > 0, err
}

// ---- artifacts ----

// UpsertArtifact stores the row; an earlier file with the same step, attempt
// and name is replaced and its path returned so the caller can delete it.
func (q Q) UpsertArtifact(ctx context.Context, a Artifact, now time.Time) (Artifact, string, error) {
	var old *string
	rows, err := q.db.Query(ctx, `WITH old AS (SELECT path FROM artifacts WHERE step_id=$2 AND attempt=$3 AND name=$4)
		INSERT INTO artifacts (task_id, step_id, attempt, name, content_type, size, sha256, path, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (step_id, attempt, name) DO UPDATE SET content_type=EXCLUDED.content_type, size=EXCLUDED.size,
			sha256=EXCLUDED.sha256, path=EXCLUDED.path, created_at=EXCLUDED.created_at
		RETURNING `+cols[Artifact]()+`, (SELECT path FROM old) AS old_path`,
		a.TaskID, a.StepID, a.Attempt, a.Name, a.ContentType, a.Size, a.SHA256, a.Path, now)
	if err != nil {
		return Artifact{}, "", mapErr(err)
	}
	type withOld struct {
		Artifact
		OldPath *string `db:"old_path"`
	}
	v, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[withOld])
	if err != nil {
		return Artifact{}, "", mapErr(err)
	}
	old = v.OldPath
	if old != nil && *old != v.Path {
		return v.Artifact, *old, nil
	}
	return v.Artifact, "", nil
}

// ArtifactStats counts the artifacts of one attempt and their total size,
// leaving out the one called except (it is about to be replaced).
func (q Q) ArtifactStats(ctx context.Context, stepID int64, attempt int, except string) (count int, total int64, err error) {
	err = q.db.QueryRow(ctx, `SELECT count(*), COALESCE(sum(size), 0)::bigint FROM artifacts WHERE step_id=$1 AND attempt=$2 AND name <> $3`,
		stepID, attempt, except).Scan(&count, &total)
	return count, total, err
}

func (q Q) ArtifactByID(ctx context.Context, id int64) (Artifact, error) {
	return one[Artifact](ctx, q.db, `SELECT `+cols[Artifact]()+` FROM artifacts WHERE id=$1`, id)
}

// ArtifactsOfTask lists every artifact of a task, oldest first.
func (q Q) ArtifactsOfTask(ctx context.Context, taskID int64) ([]Artifact, error) {
	return many[Artifact](ctx, q.db, `SELECT `+cols[Artifact]()+` FROM artifacts WHERE task_id=$1 ORDER BY created_at, id`, taskID)
}

func (q Q) ListSecrets(ctx context.Context, projectID int64) ([]Secret, error) {
	return many[Secret](ctx, q.db, `SELECT `+cols[Secret]()+` FROM secrets WHERE project_id=$1 ORDER BY name`, projectID)
}

func (q Q) SecretsByNames(ctx context.Context, projectID int64, names []string) ([]Secret, error) {
	return many[Secret](ctx, q.db, `SELECT `+cols[Secret]()+` FROM secrets WHERE project_id=$1 AND name = ANY($2) ORDER BY name`, projectID, names)
}

func (q Q) UpsertSecret(ctx context.Context, projectID int64, name string, enc []byte, now time.Time) error {
	_, err := exec(ctx, q.db, `INSERT INTO secrets (project_id, name, value_enc, created_at, updated_at) VALUES ($1,$2,$3,$4,$4)
		ON CONFLICT (project_id, name) DO UPDATE SET value_enc=EXCLUDED.value_enc, updated_at=EXCLUDED.updated_at`,
		projectID, name, enc, now)
	return err
}

func (q Q) DeleteSecret(ctx context.Context, projectID int64, name string) (bool, error) {
	n, err := exec(ctx, q.db, `DELETE FROM secrets WHERE project_id=$1 AND name=$2`, projectID, name)
	return n > 0, err
}

func (q Q) InsertSecretLog(ctx context.Context, now time.Time, projectID int64, name string, taskID, stepID int64, attempt int, workerID int64) error {
	_, err := exec(ctx, q.db, `INSERT INTO secret_log (at, project_id, secret_name, task_id, step_id, attempt, worker_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, now, projectID, name, taskID, stepID, attempt, workerID)
	return err
}

func (q Q) ListSecretLog(ctx context.Context, projectID int64, limit int) ([]SecretLog, error) {
	return many[SecretLog](ctx, q.db, `SELECT l.at, l.secret_name, l.task_id, s.key AS step_key, l.attempt, l.worker_id, w.name AS worker_name
		FROM secret_log l LEFT JOIN steps s ON s.id = l.step_id LEFT JOIN workers w ON w.id = l.worker_id
		WHERE l.project_id=$1 ORDER BY l.at DESC, l.id DESC LIMIT $2`, projectID, limit)
}

// ---- workers and tokens ----

func (q Q) ListWorkers(ctx context.Context) ([]Worker, error) {
	return many[Worker](ctx, q.db, `SELECT `+cols[Worker]()+` FROM workers WHERE revoked_at IS NULL ORDER BY lower(name), id`)
}

func (q Q) WorkerByID(ctx context.Context, id int64) (Worker, error) {
	return one[Worker](ctx, q.db, `SELECT `+cols[Worker]()+` FROM workers WHERE id=$1`, id)
}

// WorkerByKeyHash finds a live (not revoked) worker.
func (q Q) WorkerByKeyHash(ctx context.Context, hash []byte) (Worker, error) {
	return one[Worker](ctx, q.db, `SELECT `+cols[Worker]()+` FROM workers WHERE key_hash=$1 AND revoked_at IS NULL`, hash)
}

func (q Q) CreateWorker(ctx context.Context, name string, keyHash []byte, now time.Time) (Worker, error) {
	return one[Worker](ctx, q.db, `INSERT INTO workers (name, key_hash, created_at, last_seen_at) VALUES ($1,$2,$3,$3) RETURNING `+cols[Worker](),
		name, keyHash, now)
}

// FreeWorkerName returns name, or name-2, name-3... if taken.
func (q Q) FreeWorkerName(ctx context.Context, name string) (string, error) {
	cand := name
	for i := 2; i < 1000; i++ {
		taken, err := scalar[bool](ctx, q.db, `SELECT EXISTS (SELECT 1 FROM workers WHERE name=$1)`, cand)
		if err != nil {
			return "", err
		}
		if !taken {
			return cand, nil
		}
		cand = fmt.Sprintf("%s-%d", name, i)
	}
	return "", fmt.Errorf("too many workers named %s", name)
}

func (q Q) RenameWorker(ctx context.Context, id int64, name string) error {
	_, err := exec(ctx, q.db, `UPDATE workers SET name=$2 WHERE id=$1`, id, name)
	return err
}

// SetWorkerSlots stores the number chosen on the dashboard (1..64).
func (q Q) SetWorkerSlots(ctx context.Context, id int64, slots int) error {
	_, err := exec(ctx, q.db, `UPDATE workers SET slots=$2 WHERE id=$1`, id, slots)
	return err
}

// InitWorkerSlots stores the worker's own number only if none was set yet. It
// reports whether it wrote.
func (q Q) InitWorkerSlots(ctx context.Context, id int64, slots int) (bool, error) {
	n, err := exec(ctx, q.db, `UPDATE workers SET slots=$2 WHERE id=$1 AND slots IS NULL`, id, slots)
	return n == 1, err
}

func (q Q) SetWorkerPaused(ctx context.Context, id int64, paused bool) error {
	_, err := exec(ctx, q.db, `UPDATE workers SET paused=$2 WHERE id=$1`, id, paused)
	return err
}

func (q Q) SaveHello(ctx context.Context, id int64, info []byte, now time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE workers SET info=$2, last_seen_at=$3 WHERE id=$1`, id, info, now)
	return err
}

func (q Q) SaveHeartbeat(ctx context.Context, id int64, state string, hb, problems []byte, now time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE workers SET state=$2, heartbeat=$3, problems=$4, last_seen_at=$5 WHERE id=$1`,
		id, state, hb, problems, now)
	return err
}

func (q Q) TouchWorker(ctx context.Context, id int64, now time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE workers SET last_seen_at=$2 WHERE id=$1`, id, now)
	return err
}

// RevokeWorker disables the key and frees the name.
func (q Q) RevokeWorker(ctx context.Context, id int64, now time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE workers SET revoked_at=$2, key_hash=NULL, name = name || ' (removed #' || id || ')' WHERE id=$1`, id, now)
	return err
}

func (q Q) CreateWorkerToken(ctx context.Context, hash []byte, now, expires time.Time) (WorkerToken, error) {
	return one[WorkerToken](ctx, q.db, `INSERT INTO worker_tokens (token_hash, created_at, expires_at) VALUES ($1,$2,$3) RETURNING `+cols[WorkerToken](),
		hash, now, expires)
}

func (q Q) WorkerTokenByHash(ctx context.Context, hash []byte) (WorkerToken, error) {
	return one[WorkerToken](ctx, q.db, `SELECT `+cols[WorkerToken]()+` FROM worker_tokens WHERE token_hash=$1`, hash)
}

func (q Q) WorkerTokenByID(ctx context.Context, id int64) (WorkerToken, error) {
	return one[WorkerToken](ctx, q.db, `SELECT `+cols[WorkerToken]()+` FROM worker_tokens WHERE id=$1`, id)
}

func (q Q) UseWorkerToken(ctx context.Context, id, workerID int64, now time.Time) (bool, error) {
	n, err := exec(ctx, q.db, `UPDATE worker_tokens SET used_at=$2, worker_id=$3 WHERE id=$1 AND used_at IS NULL`, id, now, workerID)
	return n == 1, err
}

// ---- lookups that include archived/removed rows (for history) ----

func (q Q) ProjectsByIDs(ctx context.Context, ids []int64) ([]Project, error) {
	return many[Project](ctx, q.db, `SELECT `+cols[Project]()+` FROM projects WHERE id = ANY($1)`, ids)
}

func (q Q) WorkersByIDs(ctx context.Context, ids []int64) ([]Worker, error) {
	return many[Worker](ctx, q.db, `SELECT `+cols[Worker]()+` FROM workers WHERE id = ANY($1)`, ids)
}

func (q Q) RepositoriesByIDs(ctx context.Context, ids []int64) ([]Repository, error) {
	return many[Repository](ctx, q.db, `SELECT `+cols[Repository]()+` FROM repositories WHERE id = ANY($1)`, ids)
}

// TaskTokens sums the usage reported by every run of a task.
func (q Q) TaskTokens(ctx context.Context, taskID int64) (in, out int64, err error) {
	err = q.db.QueryRow(ctx, `SELECT COALESCE(sum((r.usage->>'input_tokens')::bigint), 0), COALESCE(sum((r.usage->>'output_tokens')::bigint), 0)
		FROM step_runs r JOIN steps s ON s.id=r.step_id WHERE s.task_id=$1 AND r.usage IS NOT NULL`, taskID).Scan(&in, &out)
	return in, out, err
}

// RunUsage is the usage a run reported and the model it said it used.
type RunUsage struct {
	Model *string `db:"model"`
	Usage []byte  `db:"usage"`
}

// TaskRunUsages lists the usage of every run of a task that reported one, retries included.
func (q Q) TaskRunUsages(ctx context.Context, taskID int64) ([]RunUsage, error) {
	return many[RunUsage](ctx, q.db, `SELECT r.model, r.usage FROM step_runs r JOIN steps s ON s.id=r.step_id
		WHERE s.task_id=$1 AND r.usage IS NOT NULL ORDER BY r.id`, taskID)
}

// TaskCost sums the cost_usd reported by every run of a task.
func (q Q) TaskCost(ctx context.Context, taskID int64) (float64, error) {
	return scalar[float64](ctx, q.db, `SELECT COALESCE(sum((r.usage->>'cost_usd')::float8), 0)::float8
		FROM step_runs r JOIN steps s ON s.id=r.step_id WHERE s.task_id=$1 AND r.usage IS NOT NULL`, taskID)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// SeedPipelines inserts the built-in pipelines on a fresh install: no
// pipelines and no users yet. It reports whether it seeded.
func (s *Store) SeedPipelines(ctx context.Context, seeds map[string]string, order []string, now time.Time) (bool, error) {
	seeded := false
	err := s.FlowTx(ctx, func(q Q) error {
		np, err := q.CountPipelines(ctx)
		if err != nil {
			return err
		}
		nu, err := q.CountUsers(ctx)
		if err != nil {
			return err
		}
		if np > 0 || nu > 0 {
			return nil
		}
		for _, name := range order {
			if _, err := q.CreatePipeline(ctx, name, seeds[name], now); err != nil {
				return err
			}
		}
		seeded = true
		return nil
	})
	return seeded, err
}
