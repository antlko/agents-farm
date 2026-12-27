package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Project memory (round 2): facts, task summaries, copies of repository rules
// and the suggestions agents make. Text search uses the `russian` Postgres
// configuration, which stems Cyrillic words with the Russian stemmer and Latin
// words with the English one and needs no extension. Searches never put user
// text into SQL: they take lexemes out of Postgres and pass them as parameters.

// Limits of the memory that goes into a prompt (spec 5.3 and amendment 22).
const (
	MemoryMaxRecords   = 5    // facts and summaries together
	MemoryMaxSummaries = 2    // of those, at most
	MemoryBodyChars    = 600  // each body is cut to this many characters
	MemoryMaxBytes     = 4096 // all records together, in bytes; records that do not fit are left out whole, last first
	// MemoryRecordOverhead is added to a record's text when its size is counted
	// ("- [F12] ... (task #31)" and the like).
	MemoryRecordOverhead = 48
	// MemoryAllFactsUpTo: a project with at most this many facts gives all of
	// them to every prompt without matching (amendment 13b).
	MemoryAllFactsUpTo = 5
	// MemoryMinFactMatches and MemoryMinSummaryMatches are the lexeme matches a
	// record needs; a fact with fewer lexemes needs all of them.
	MemoryMinFactMatches    = 2
	MemoryMinSummaryMatches = 3
	// MemoryQueryBytes is how much of the task text the lexemes are taken from.
	MemoryQueryBytes = 8 << 10
	// SameFactThreshold: shared lexemes divided by all of them, at or above
	// which two facts are "the same" (spec 5.4 step 3).
	SameFactThreshold = 0.6
	// MaxSearchChars cuts the search box text.
	MaxSearchChars = 256
)

// Fact is a short thing worth knowing about a project. TaskID is the task it
// came from (NULL = written by the user).
type Fact struct {
	ID        int64     `db:"id"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
	ProjectID int64     `db:"project_id"`
	Body      string    `db:"body"`
	TaskID    *int64    `db:"task_id"`
}

// TaskSummary is built by the server when a task completes (spec 5.2).
// InPrompts is true only for work a person approved; Hidden means the user
// removed it from the memory (the row is kept so it is not built again).
type TaskSummary struct {
	TaskID    int64     `db:"task_id"`
	ProjectID int64     `db:"project_id"`
	CreatedAt time.Time `db:"created_at"`
	Title     string    `db:"title"`
	Body      string    `db:"body"`
	InPrompts bool      `db:"in_prompts"`
	Hidden    bool      `db:"hidden"`
}

// ProjectFile is a read-only copy of a rules file of the repository.
type ProjectFile struct {
	ID        int64     `db:"id"`
	UpdatedAt time.Time `db:"updated_at"`
	ProjectID int64     `db:"project_id"`
	Path      string    `db:"path"`
	Body      string    `db:"body"`
	TaskID    *int64    `db:"task_id"`
}

// Proposal statuses and kinds (kinds are protocol.Proposal*).
const (
	ProposalProposed = "proposed"
	ProposalApproved = "approved"
	ProposalRejected = "rejected"
)

// Proposal is something an agent suggests to save. It has no effect until a
// person approves it. Meta holds, for an agent: title, description, model,
// effort and tools, as JSON.
type Proposal struct {
	ID        int64      `db:"id"`
	CreatedAt time.Time  `db:"created_at"`
	DecidedAt *time.Time `db:"decided_at"`
	ProjectID int64      `db:"project_id"`
	TaskID    int64      `db:"task_id"`
	Kind      string     `db:"kind"`
	Name      string     `db:"name"`
	Body      string     `db:"body"`
	Meta      []byte     `db:"meta"`
	Path      string     `db:"path"`
	Note      string     `db:"note"`
	UpdatesID *int64     `db:"updates_id"`
	Status    string     `db:"status"`
}

// NewProposal is a suggestion to insert (status proposed). A nil Meta is {}.
type NewProposal struct {
	ProjectID, TaskID int64
	Kind, Name, Body  string
	Meta              []byte
	Path, Note        string
	UpdatesID         *int64
}

// MemoryHit is one record for a prompt. Kind is "fact" or "summary"; ID is the
// fact id or the task id; Title is empty for a fact; TaskID is the task the
// record is about or came from.
type MemoryHit struct {
	Kind   string
	ID     int64
	Title  string
	Body   string
	TaskID *int64
}

// ---- lexemes ----

// cutBytes cuts s to at most max bytes on a UTF-8 boundary.
func cutBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// cleanText drops NUL bytes and invalid UTF-8, which Postgres text cannot hold.
func cleanText(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
}

func cutChars(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimRight(string(r[:max]), " \n\t") + "..."
}

// Lexemes returns the lexemes Postgres takes out of text with the `russian`
// configuration (stop words dropped, words stemmed), without duplicates.
func (q Q) Lexemes(ctx context.Context, text string) ([]string, error) {
	rows, err := q.db.Query(ctx, `SELECT lexeme FROM unnest(to_tsvector('russian', $1)) ORDER BY lexeme`, cleanText(text))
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

// tsQuote writes lexemes as a tsquery joined by op ("|" or "&"). Each lexeme is
// quoted, so no text can change the structure of the query.
func tsQuote(lex []string, op string) string {
	parts := make([]string, len(lex))
	for i, l := range lex {
		l = strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(l)
		parts[i] = "'" + l + "'"
	}
	return strings.Join(parts, " "+op+" ")
}

// ---- facts ----

func (q Q) InsertFact(ctx context.Context, projectID int64, body string, taskID *int64, now time.Time) (Fact, error) {
	return one[Fact](ctx, q.db, `INSERT INTO project_facts (project_id, body, task_id, created_at, updated_at) VALUES ($1,$2,$3,$4,$4) RETURNING `+cols[Fact](),
		projectID, body, taskID, now)
}

// FactWithText finds a fact of the project whose text is body apart from case
// and spacing, among all of its facts (SimilarFact returns one fact only, and
// a newer one with the same words in another order can hide the identical one).
// It returns nil when there is none.
func (q Q) FactWithText(ctx context.Context, projectID int64, body string) (*Fact, error) {
	rows, err := many[Fact](ctx, q.db, `SELECT `+cols[Fact]()+` FROM project_facts WHERE project_id=$1 ORDER BY updated_at DESC, id DESC`, projectID)
	if err != nil {
		return nil, err
	}
	want := normalFactText(body)
	for i := range rows {
		if normalFactText(rows[i].Body) == want {
			return &rows[i], nil
		}
	}
	return nil, nil
}

func normalFactText(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// FactByID finds a fact of the project; a fact of another project is not found.
func (q Q) FactByID(ctx context.Context, projectID, id int64) (Fact, error) {
	return one[Fact](ctx, q.db, `SELECT `+cols[Fact]()+` FROM project_facts WHERE id=$1 AND project_id=$2`, id, projectID)
}

// UpdateFactBody changes the text of a fact the user edited; the link to its
// task stays.
func (q Q) UpdateFactBody(ctx context.Context, projectID, id int64, body string, now time.Time) (Fact, error) {
	return one[Fact](ctx, q.db, `UPDATE project_facts SET body=$3, updated_at=$4 WHERE id=$1 AND project_id=$2 RETURNING `+cols[Fact](), id, projectID, body, now)
}

// UpdateFactFromTask replaces the text of a fact an approved suggestion
// corrects, and points it to the suggesting task.
func (q Q) UpdateFactFromTask(ctx context.Context, projectID, id int64, body string, taskID int64, now time.Time) (Fact, error) {
	return one[Fact](ctx, q.db, `UPDATE project_facts SET body=$3, task_id=$4, updated_at=$5 WHERE id=$1 AND project_id=$2 RETURNING `+cols[Fact](),
		id, projectID, body, taskID, now)
}

func (q Q) DeleteFact(ctx context.Context, projectID, id int64) (bool, error) {
	n, err := exec(ctx, q.db, `DELETE FROM project_facts WHERE id=$1 AND project_id=$2`, id, projectID)
	return n > 0, err
}

func (q Q) CountFacts(ctx context.Context, projectID int64) (int, error) {
	return scalar[int](ctx, q.db, `SELECT count(*) FROM project_facts WHERE project_id=$1`, projectID)
}

// searchWhere builds the search condition for the memory tab: every lexeme of
// the query matches, or the text appears in the body (so half-typed words work).
func (q Q) searchWhere(ctx context.Context, query string, args []any, bodyCols ...string) (string, []any, error) {
	query = strings.TrimSpace(cutChars(cleanText(query), MaxSearchChars))
	if query == "" {
		return "", args, nil
	}
	lex, err := q.Lexemes(ctx, query)
	if err != nil {
		return "", nil, err
	}
	var tsq any
	if len(lex) > 0 {
		tsq = tsQuote(lex, "&")
	}
	args = append(args, tsq, escapeLike(query))
	n := len(args)
	like := make([]string, len(bodyCols))
	for i, c := range bodyCols {
		like[i] = fmt.Sprintf("%s ILIKE '%%' || $%d || '%%'", c, n)
	}
	return fmt.Sprintf(" AND (search @@ $%d::tsquery OR %s)", n-1, strings.Join(like, " OR ")), args, nil
}

// SearchFacts lists the project's facts, newest change first, filtered by the
// search text (empty = all), with the total for the filter.
func (q Q) SearchFacts(ctx context.Context, projectID int64, query string, limit, offset int) ([]Fact, int, error) {
	cond, args, err := q.searchWhere(ctx, query, []any{projectID}, "body")
	if err != nil {
		return nil, 0, err
	}
	total, err := scalar[int](ctx, q.db, `SELECT count(*) FROM project_facts WHERE project_id=$1`+cond, args...)
	if err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	items, err := many[Fact](ctx, q.db, fmt.Sprintf(`SELECT %s FROM project_facts WHERE project_id=$1%s ORDER BY updated_at DESC, id DESC LIMIT $%d OFFSET $%d`,
		cols[Fact](), cond, len(args)-1, len(args)), args...)
	return items, total, err
}

// ---- summaries ----

// UpsertSummary stores the summary of a completed task. Finishing a reopened
// task again replaces the text and keeps Hidden as the user left it.
func (q Q) UpsertSummary(ctx context.Context, s TaskSummary, now time.Time) (TaskSummary, error) {
	return one[TaskSummary](ctx, q.db, `INSERT INTO task_summaries (task_id, project_id, created_at, title, body, in_prompts)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (task_id) DO UPDATE SET title=EXCLUDED.title, body=EXCLUDED.body, in_prompts=EXCLUDED.in_prompts, created_at=EXCLUDED.created_at
		RETURNING `+cols[TaskSummary](), s.TaskID, s.ProjectID, now, s.Title, s.Body, s.InPrompts)
}

func (q Q) SummaryOfTask(ctx context.Context, taskID int64) (TaskSummary, error) {
	return one[TaskSummary](ctx, q.db, `SELECT `+cols[TaskSummary]()+` FROM task_summaries WHERE task_id=$1`, taskID)
}

// HideSummary removes a task's summary from the memory. The row stays, so
// BackfillSummaries does not build it again. false = the project has none.
func (q Q) HideSummary(ctx context.Context, projectID, taskID int64) (bool, error) {
	n, err := exec(ctx, q.db, `UPDATE task_summaries SET hidden=true WHERE task_id=$1 AND project_id=$2`, taskID, projectID)
	return n > 0, err
}

// SearchSummaries lists the project's visible summaries, newest first.
func (q Q) SearchSummaries(ctx context.Context, projectID int64, query string, limit, offset int) ([]TaskSummary, int, error) {
	cond, args, err := q.searchWhere(ctx, query, []any{projectID}, "title", "body")
	if err != nil {
		return nil, 0, err
	}
	cond = " AND NOT hidden" + cond
	total, err := scalar[int](ctx, q.db, `SELECT count(*) FROM task_summaries WHERE project_id=$1`+cond, args...)
	if err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	items, err := many[TaskSummary](ctx, q.db, fmt.Sprintf(`SELECT %s FROM task_summaries WHERE project_id=$1%s ORDER BY created_at DESC, task_id DESC LIMIT $%d OFFSET $%d`,
		cols[TaskSummary](), cond, len(args)-1, len(args)), args...)
	return items, total, err
}

// CompletedWithoutSummary lists up to limit completed tasks that have no
// summary row yet (oldest first), for BackfillSummaries.
func (q Q) CompletedWithoutSummary(ctx context.Context, limit int) ([]int64, error) {
	rows, err := q.db.Query(ctx, `SELECT t.id FROM tasks t WHERE t.status='completed'
		AND NOT EXISTS (SELECT 1 FROM task_summaries s WHERE s.task_id=t.id) ORDER BY t.id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanIDs(rows)
}

// ApprovalPassed reports whether a person approved the task's result: an
// approval step passed, and no agent or plan step after it did. It is the rule for
// TaskSummary.InPrompts: the summary is made from the last report or plan, so an
// approval does not count for what was written after it.
func (q Q) ApprovalPassed(ctx context.Context, taskID int64) (bool, error) {
	return scalar[bool](ctx, q.db, `SELECT EXISTS (SELECT 1 FROM steps a WHERE a.task_id=$1 AND a.type='approval' AND a.status='passed'
		AND NOT EXISTS (SELECT 1 FROM steps g WHERE g.task_id=$1 AND g.type IN ('agent','plan') AND g.status='passed' AND g.position > a.position))`, taskID)
}

// ---- repository file copies ----

func (q Q) UpsertProjectFile(ctx context.Context, projectID int64, path, body string, taskID *int64, now time.Time) (ProjectFile, error) {
	return one[ProjectFile](ctx, q.db, `INSERT INTO project_files (project_id, path, body, task_id, updated_at) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (project_id, path) DO UPDATE SET body=EXCLUDED.body, task_id=EXCLUDED.task_id, updated_at=EXCLUDED.updated_at
		RETURNING `+cols[ProjectFile](), projectID, path, body, taskID, now)
}

func (q Q) ListProjectFiles(ctx context.Context, projectID int64) ([]ProjectFile, error) {
	return many[ProjectFile](ctx, q.db, `SELECT `+cols[ProjectFile]()+` FROM project_files WHERE project_id=$1 ORDER BY path`, projectID)
}

// ProjectFileByID finds a file of the project; one of another project is not found.
func (q Q) ProjectFileByID(ctx context.Context, projectID, id int64) (ProjectFile, error) {
	return one[ProjectFile](ctx, q.db, `SELECT `+cols[ProjectFile]()+` FROM project_files WHERE id=$1 AND project_id=$2`, id, projectID)
}

func (q Q) ProjectFileByPath(ctx context.Context, projectID int64, path string) (ProjectFile, error) {
	return one[ProjectFile](ctx, q.db, `SELECT `+cols[ProjectFile]()+` FROM project_files WHERE project_id=$1 AND path=$2`, projectID, path)
}

func (q Q) DeleteProjectFile(ctx context.Context, projectID, id int64) (bool, error) {
	n, err := exec(ctx, q.db, `DELETE FROM project_files WHERE id=$1 AND project_id=$2`, id, projectID)
	return n > 0, err
}

// ---- proposals ----

// InsertProposals stores new suggestions (status proposed) in the order given.
func (q Q) InsertProposals(ctx context.Context, items []NewProposal, now time.Time) ([]Proposal, error) {
	out := make([]Proposal, 0, len(items))
	for _, n := range items {
		meta := n.Meta
		if len(meta) == 0 {
			meta = []byte("{}")
		}
		p, err := one[Proposal](ctx, q.db, `INSERT INTO proposals (created_at, project_id, task_id, kind, name, body, meta, path, note, updates_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10) RETURNING `+cols[Proposal](),
			now, n.ProjectID, n.TaskID, n.Kind, n.Name, n.Body, string(meta), n.Path, n.Note, n.UpdatesID)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// DeleteOpenProposals removes a task's suggestions that nobody decided yet
// (a retry replaces them; canceling the task drops them). Rejected ones stay.
func (q Q) DeleteOpenProposals(ctx context.Context, taskID int64) (int64, error) {
	return exec(ctx, q.db, `DELETE FROM proposals WHERE task_id=$1 AND status='proposed'`, taskID)
}

// OpenProposals lists a project's undecided suggestions of completed tasks,
// oldest first (a suggestion of a task that is still running or waiting for
// approval is shown on that task's page only, amendment 14).
func (q Q) OpenProposals(ctx context.Context, projectID int64) ([]Proposal, error) {
	return many[Proposal](ctx, q.db, `SELECT `+prefixCols[Proposal]("p")+` FROM proposals p JOIN tasks t ON t.id=p.task_id
		WHERE p.project_id=$1 AND p.status='proposed' AND t.status='completed' ORDER BY p.id`, projectID)
}

// ProposalsOfTask lists every suggestion of a task, in any status, oldest first.
func (q Q) ProposalsOfTask(ctx context.Context, taskID int64) ([]Proposal, error) {
	return many[Proposal](ctx, q.db, `SELECT `+cols[Proposal]()+` FROM proposals WHERE task_id=$1 ORDER BY id`, taskID)
}

// OpenProposalCount counts what OpenProposals lists.
func (q Q) OpenProposalCount(ctx context.Context, projectID int64) (int, error) {
	return scalar[int](ctx, q.db, `SELECT count(*) FROM proposals p JOIN tasks t ON t.id=p.task_id
		WHERE p.project_id=$1 AND p.status='proposed' AND t.status='completed'`, projectID)
}

// OpenProposalCounts counts them for every project that has some.
func (q Q) OpenProposalCounts(ctx context.Context) (map[int64]int, error) {
	rows, err := q.db.Query(ctx, `SELECT p.project_id, count(*) FROM proposals p JOIN tasks t ON t.id=p.task_id
		WHERE p.status='proposed' AND t.status='completed' GROUP BY p.project_id`)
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

func (q Q) ProposalByID(ctx context.Context, id int64) (Proposal, error) {
	return one[Proposal](ctx, q.db, `SELECT `+cols[Proposal]()+` FROM proposals WHERE id=$1`, id)
}

// ProposalForUpdate locks the row (use inside a transaction) so two approvals
// of the same suggestion cannot both win.
func (q Q) ProposalForUpdate(ctx context.Context, id int64) (Proposal, error) {
	return one[Proposal](ctx, q.db, `SELECT `+cols[Proposal]()+` FROM proposals WHERE id=$1 FOR UPDATE`, id)
}

// DecideProposal marks a proposed suggestion approved or rejected. false = it
// was decided already (the API answers 409 already_decided).
func (q Q) DecideProposal(ctx context.Context, id int64, status string, now time.Time) (bool, error) {
	n, err := exec(ctx, q.db, `UPDATE proposals SET status=$2, decided_at=$3 WHERE id=$1 AND status='proposed'`, id, status, now)
	return n > 0, err
}

// ---- similarity ----

func overlap(shared, a, b int) float64 {
	if union := a + b - shared; union > 0 {
		return float64(shared) / float64(union)
	}
	return 0
}

// SimilarFact finds the project's fact that is most like body: shared lexemes
// divided by all of them in both texts. It returns nil and 0 when the project
// has no facts or nothing is shared. The caller decides with SameFactThreshold.
func (q Q) SimilarFact(ctx context.Context, projectID int64, body string) (*Fact, float64, error) {
	lex, err := q.Lexemes(ctx, body)
	if err != nil || len(lex) == 0 {
		return nil, 0, err
	}
	type row struct {
		Fact
		Shared int `db:"shared"`
		Own    int `db:"own"`
	}
	rows, err := many[row](ctx, q.db, `SELECT `+prefixCols[Fact]("f")+`,
		(SELECT count(*) FROM unnest(tsvector_to_array(f.search)) x WHERE x = ANY($2))::int AS shared,
		cardinality(tsvector_to_array(f.search)) AS own
		FROM project_facts f WHERE f.project_id=$1 ORDER BY f.updated_at DESC, f.id DESC`, projectID, lex)
	if err != nil {
		return nil, 0, err
	}
	var best *Fact
	bestScore := 0.0
	for i := range rows {
		if s := overlap(rows[i].Shared, len(lex), rows[i].Own); s > bestScore {
			bestScore = s
			f := rows[i].Fact
			best = &f
		}
	}
	return best, bestScore, nil
}

// SimilarRejected is the highest similarity between body and a fact the user
// rejected earlier in this project (the newest 200 are compared).
func (q Q) SimilarRejected(ctx context.Context, projectID int64, body string) (float64, error) {
	lex, err := q.Lexemes(ctx, body)
	if err != nil || len(lex) == 0 {
		return 0, err
	}
	type row struct {
		Shared int `db:"shared"`
		Own    int `db:"own"`
	}
	rows, err := many[row](ctx, q.db, `SELECT cardinality(tsvector_to_array(v)) AS own,
		(SELECT count(*) FROM unnest(tsvector_to_array(v)) x WHERE x = ANY($2))::int AS shared
		FROM (SELECT to_tsvector('russian', p.body) AS v FROM proposals p
			WHERE p.project_id=$1 AND p.kind='fact' AND p.status='rejected' ORDER BY p.id DESC LIMIT 200) t`, projectID, lex)
	if err != nil {
		return 0, err
	}
	best := 0.0
	for _, r := range rows {
		if s := overlap(r.Shared, len(lex), r.Own); s > best {
			best = s
		}
	}
	return best, nil
}

// ---- memory for a prompt ----

// RelevantMemory picks the records that go into the prompt of a plan, agent or
// check step (spec 5.3). text is the task's title, description and done-when
// joined; taskID is the task itself (its own summary is never returned).
//
// Facts come first: all of them when the project has MemoryAllFactsUpTo or
// fewer, otherwise those that share at least MemoryMinFactMatches lexemes with
// the text (or all of theirs, if they have fewer). Then at most
// MemoryMaxSummaries summaries that share MemoryMinSummaryMatches lexemes, were
// approved (in_prompts), are not hidden and belong to another task. Within a
// kind: more matches first, then ts_rank, then newest. At most
// MemoryMaxRecords records, bodies cut to MemoryBodyChars, and together at most
// MemoryMaxBytes (records that do not fit are left out whole, last first).
func (q Q) RelevantMemory(ctx context.Context, projectID, taskID int64, text string) ([]MemoryHit, error) {
	lex, err := q.Lexemes(ctx, cutBytes(text, MemoryQueryBytes))
	if err != nil {
		return nil, err
	}
	var tsq any
	if len(lex) > 0 {
		tsq = tsQuote(lex, "|")
	}
	nFacts, err := q.CountFacts(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var out []MemoryHit
	type frow struct {
		Fact
		Matches int     `db:"matches"`
		Own     int     `db:"own"`
		Rank    float64 `db:"rank"`
	}
	const matchSQL = `(SELECT count(*) FROM unnest(tsvector_to_array(%s.search)) x WHERE x = ANY($2))::int`
	if nFacts > 0 && nFacts <= MemoryAllFactsUpTo {
		facts, err := many[Fact](ctx, q.db, `SELECT `+cols[Fact]()+` FROM project_facts WHERE project_id=$1 ORDER BY updated_at DESC, id DESC`, projectID)
		if err != nil {
			return nil, err
		}
		for _, f := range facts {
			out = append(out, MemoryHit{Kind: "fact", ID: f.ID, Body: f.Body, TaskID: f.TaskID})
		}
	} else if nFacts > 0 && len(lex) > 0 {
		rows, err := many[frow](ctx, q.db, `SELECT * FROM (SELECT `+prefixCols[Fact]("f")+`, `+fmt.Sprintf(matchSQL, "f")+` AS matches,
			cardinality(tsvector_to_array(f.search)) AS own, ts_rank(f.search, $3::tsquery) AS rank
			FROM project_facts f WHERE f.project_id=$1) t
			WHERE matches > 0 AND matches >= LEAST($4, own)
			ORDER BY matches DESC, rank DESC, updated_at DESC, id DESC LIMIT $5`,
			projectID, lex, tsq, MemoryMinFactMatches, MemoryMaxRecords)
		if err != nil {
			return nil, err
		}
		for _, f := range rows {
			out = append(out, MemoryHit{Kind: "fact", ID: f.ID, Body: f.Body, TaskID: f.TaskID})
		}
	}
	if room := min(MemoryMaxSummaries, MemoryMaxRecords-len(out)); room > 0 && len(lex) > 0 {
		type srow struct {
			TaskSummary
			Matches int     `db:"matches"`
			Rank    float64 `db:"rank"`
		}
		rows, err := many[srow](ctx, q.db, `SELECT * FROM (SELECT `+prefixCols[TaskSummary]("s")+`, `+fmt.Sprintf(matchSQL, "s")+` AS matches,
			ts_rank(s.search, $3::tsquery) AS rank
			FROM task_summaries s WHERE s.project_id=$1 AND s.in_prompts AND NOT s.hidden AND s.task_id <> $4) t
			WHERE matches >= $5 ORDER BY matches DESC, rank DESC, created_at DESC, task_id DESC LIMIT $6`,
			projectID, lex, tsq, taskID, MemoryMinSummaryMatches, room)
		if err != nil {
			return nil, err
		}
		for _, s := range rows {
			id := s.TaskID
			out = append(out, MemoryHit{Kind: "summary", ID: id, Title: s.Title, Body: s.Body, TaskID: &id})
		}
	}
	for i := range out {
		out[i].Body = cutChars(out[i].Body, MemoryBodyChars)
	}
	// stable order: facts stay before summaries; drop what does not fit, last first
	sort.SliceStable(out, func(a, b int) bool { return out[a].Kind == "fact" && out[b].Kind != "fact" })
	size := func() int {
		n := 0
		for _, h := range out {
			n += len(h.Title) + len(h.Body) + MemoryRecordOverhead
		}
		return n
	}
	for len(out) > 0 && size() > MemoryMaxBytes {
		out = out[:len(out)-1]
	}
	if out == nil {
		out = []MemoryHit{}
	}
	return out, nil
}

// ---- small helpers for the API ----

// TaskTitles maps task ids to their titles (for "from task #31" links).
func (q Q) TaskTitles(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.db.Query(ctx, `SELECT id, title FROM tasks WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var t string
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// ActionTasks: the newest task of a project function, and whether one is
// active (queued, running or waiting). A second start is refused while one is
// active (checked inside the CreateTask transaction).
func (q Q) ActiveActionTask(ctx context.Context, projectID int64, action string) (Task, bool, error) {
	t, err := one[Task](ctx, q.db, `SELECT `+cols[Task]()+` FROM tasks WHERE project_id=$1 AND action=$2 AND status IN ('queued','running','needs_human')
		ORDER BY id DESC LIMIT 1`, projectID, action)
	if err == ErrNotFound {
		return Task{}, false, nil
	}
	return t, err == nil, err
}

// LastActionTask returns the newest task of a project function that is not
// active any more.
func (q Q) LastActionTask(ctx context.Context, projectID int64, action string) (Task, bool, error) {
	t, err := one[Task](ctx, q.db, `SELECT `+cols[Task]()+` FROM tasks WHERE project_id=$1 AND action=$2 AND status IN ('completed','failed','canceled')
		ORDER BY id DESC LIMIT 1`, projectID, action)
	if err == ErrNotFound {
		return Task{}, false, nil
	}
	return t, err == nil, err
}
