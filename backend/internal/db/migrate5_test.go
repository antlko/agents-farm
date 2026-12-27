package db_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/db"
	"agent-farm/internal/db/dbtest"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/events"
	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// r2Agent is a built-in agent as round 2 shipped it. The migration 0005 compares
// rows with these values, so they stand here and in the SQL, and never change.
type r2Agent struct {
	title, description, instructions, model, effort string
	tools                                           []string
}

var r2 = map[string]r2Agent{
	"planner": {title: "Planner", description: "Studies the task and writes a plan. Cannot change files.", model: "", effort: "", tools: nil,
		instructions: `You are planning, not coding.
- Study the code, tests, docs and configuration that matter for this task.
- Prefer the smallest change that fully does the task. Name the files you expect to change.
- Say how the result will be checked in this project.`},
	"coder": {title: "Coder", description: "Makes the changes and writes the report.", model: "", effort: "", tools: nil,
		instructions: `You are the author of this change.
- Investigate first. Look for the answer in the code, tests, docs, configuration, CI files and git history before you decide that something is unclear.
- If something is still unclear, choose the most reasonable option, continue, and record the assumption under Decisions in the report.
- Find out how this project is checked locally (project instructions, README, CI, Makefile, package files) and run the checks that cover your change. What the project instructions say about testing is mandatory.
- If checking locally is not practical, review your changes carefully and say in the report what was not run and why.
- Leave only intended changes: no build output, caches, or formatting changes in files you did not need to edit.
- If the task is a question or an investigation, changing code is not required. The report is the result.`},
	"reviewer": {title: "Reviewer", description: "Reads the changes and says ok or asks for changes. Cannot change files.", model: "", effort: "", tools: nil,
		instructions: `You are the reviewer, not the author. Check that the changes below do what the task asks, match the done criteria and contain no obvious bugs, missing tests or unrelated edits.
Ask for changes only for problems the author must fix. Be specific: file, line, what is wrong, what to do.`},
	"tester": {title: "Tester", description: "Uses the result like a person and reports what works and what does not.", model: "", effort: "", tools: nil,
		instructions: `You are the tester. Use the result the way a person would and compare it with the task.
- Follow "What to test" step by step. Then try one or two likely mistakes, such as an empty field, a wrong value or going back.
- Report what you saw, not what the code suggests. Do not fix the code.
- For each problem say where it is, what you did, what happened and what you expected.
- Take a screenshot of the final state and one of each problem.`},
	"researcher": {title: "Researcher", description: "Broad reading and searching of the code or the web. Give it one precise question.", model: "claude-haiku-5-5", effort: "medium", tools: []string{"Read", "Grep", "Glob", "WebFetch", "WebSearch"},
		instructions: "Answer the question you are given from the code or the web. Do not change anything. Return at most 300 words with file paths and line numbers or links. Say what you could not find."},
	"adviser": {title: "Adviser", description: "Senior architect for hard design decisions or a bug you could not solve. Send the evidence with the question.", model: "claude-opus-5-6", effort: "high", tools: []string{"Read", "Grep", "Glob"},
		instructions: "You are a senior architect. Decide the question you are given from the evidence and the code. Return the decision, the reason and the main risk in at most 400 words. Do not write code."},
}

// The texts in the SQL are the ones round 2 shipped.
func TestMigration0005HoldsTheRound2Texts(t *testing.T) {
	b, err := os.ReadFile("migrations/0005_round3.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(b)
	for name, a := range r2 {
		for _, s := range []string{a.title, a.description, a.instructions} {
			if !strings.Contains(sql, "$t$"+s+"$t$") {
				t.Errorf("%s: the SQL lacks %.60q", name, s)
			}
		}
	}
	round2 := []string{pipeline.Round2DefaultYAML, pipeline.Round2QuickFixYAML, pipeline.Round2PlanFirstYAML}
	for i, sd := range pipeline.Seeds() {
		if !strings.Contains(sql, "$y$"+sd.YAML+"$y$") {
			t.Errorf("%s: the SQL lacks the new text", sd.Name)
		}
		if i < 3 && !strings.Contains(sql, "WHERE yaml = $y$"+round2[i]+"$y$") {
			t.Errorf("%s: the SQL lacks the round 2 text", sd.Name)
		}
	}
}

type v4 struct {
	v3
	p2 int64 // a second project
}

// seedV4 is a farm of round 2 in use: the tasks of seedV3 (whose pipelines have
// the round 2 texts by then) and the agents the user changed.
func seedV4(t *testing.T, pool *pgxpool.Pool) v4 {
	t.Helper()
	ctx := context.Background()
	if err := db.MigrateTo(ctx, pool, 3); err != nil {
		t.Fatal(err)
	}
	s := v4{v3: seedV3(t, pool)}
	if err := db.MigrateTo(ctx, pool, 4); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `UPDATE pipelines SET yaml = yaml || '# mine' || chr(10) WHERE name = 'Quick fix'`) // edited
	s.p2 = scanInt(t, pool, `INSERT INTO projects (name) VALUES ('website') RETURNING id`)
	return s
}

// addR2 stores an agent the way the round 2 server did: a full copy with the
// user's changes.
func addR2(t *testing.T, pool *pgxpool.Pool, project *int64, name string, change func(a *r2Agent)) {
	t.Helper()
	a := r2[name]
	if change != nil {
		change(&a)
	}
	if a.tools == nil {
		a.tools = []string{}
	}
	exec(t, pool, `INSERT INTO agents (project_id, name, title, description, model, effort, tools, instructions) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		project, name, a.title, a.description, a.model, a.effort, a.tools, a.instructions)
}

// agentRow is a row as one line: kind|title|description|model/effort|codex/effort|tools|instructions.
func agentRow(t *testing.T, pool *pgxpool.Pool, project *int64, name string) string {
	t.Helper()
	return scanStr(t, pool, `SELECT kind || '|' || title || '|' || description || '|' || model || '/' || effort || '|' || codex_model || '/' || codex_effort || '|' || array_to_string(tools, ',') || '|' || instructions
		FROM agents WHERE project_id IS NOT DISTINCT FROM $1 AND name=$2 AND step_type='' AND files='' AND asks='' AND receives IS NULL`, project, name)
}

func TestMigration0005Agents(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	s := seedV4(t, pool)
	p1, p2 := &s.proj, &s.p2
	// the farm: a Coder whose text and model changed, a Reviewer on a Codex model, a Tester with
	// only an effort, a Researcher where only the text differs, an added helper with tools
	addR2(t, pool, nil, "coder", func(a *r2Agent) { a.instructions, a.model, a.effort = "My coder.", "claude-opus-5-6", "high" })
	addR2(t, pool, nil, "reviewer", func(a *r2Agent) { a.model, a.effort = "gpt-6.2-sol", "xhigh" })
	addR2(t, pool, nil, "tester", func(a *r2Agent) { a.effort = "low" })
	addR2(t, pool, nil, "researcher", func(a *r2Agent) { a.instructions = "My researcher." })
	exec(t, pool, `INSERT INTO agents (name, title, description, model, effort, tools, instructions) VALUES ('db-expert','DB expert','Schema','o3','high','{Read,Grep}','You know the schema.')`)
	// project 1 has a farm row for the coder and none for the adviser and the planner
	addR2(t, pool, p1, "coder", func(a *r2Agent) { a.title = "Our coder" })
	addR2(t, pool, p1, "adviser", func(a *r2Agent) { a.description = "Ours." })
	addR2(t, pool, p1, "planner", func(a *r2Agent) { a.instructions = "Plan ours." })
	addR2(t, pool, p1, "researcher", nil)
	// project 2: a changed tool list and only a changed effort; a full copy without any change
	addR2(t, pool, p2, "adviser", func(a *r2Agent) { a.tools, a.effort = []string{"Read", "Bash"}, "max" })
	addR2(t, pool, p2, "planner", nil)

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 4 -> 5: %v", err)
	}
	coder, researcher := r2["coder"], r2["researcher"]
	for _, c := range []struct {
		project    *int64
		name, want string
	}{
		{nil, "coder", "component|||claude-opus-5-6/high|/||My coder."},
		{nil, "reviewer", "component|||/|gpt-6.2-sol/xhigh||"},
		{nil, "tester", "component|||/low|/low||"},
		{nil, "researcher", "helper|||/|/||My researcher."}, // the built-in tool list becomes "every tool"
		{nil, "db-expert", "helper|DB expert|Schema|/|o3/high|Read,Grep|You know the schema."},
		// the farm has a row of that name: the project's copy stays complete, or it would follow the farm's text
		{p1, "coder", "component|Our coder|" + coder.description + "|/|/||" + coder.instructions},
		{p1, "researcher", "helper|Researcher|" + researcher.description + "|claude-haiku-5-5/medium|/|Read,Grep,Glob,WebFetch,WebSearch|" + researcher.instructions},
		// no farm row: only the difference stays
		{p1, "adviser", "helper||Ours.|/|/||"},
		{p1, "planner", "component|||/|/||Plan ours."},
		{p2, "adviser", "helper|||claude-opus-5-6/max|/|Read,Bash|"},
		{p2, "planner", "component|||/|/||"},
	} {
		if got := agentRow(t, pool, c.project, c.name); got != c.want {
			t.Errorf("%s in %v:\n got %q\nwant %q", c.name, c.project, got, c.want)
		}
	}

	// the current code reads them
	q := store.New(pool).Q()
	rows, err := q.AgentRows(ctx, p1)
	if err != nil {
		t.Fatal(err)
	}
	list := agents.Resolve(rows, nil)
	get := func(n string) agents.Agent { a, _ := agents.Find(list, n); return a }
	if a := get("coder"); a.Instructions != coder.instructions || a.Title != "Our coder" || a.StepType != "agent" || a.Source != "project" {
		t.Errorf("coder of the project: %+v", a)
	}
	if a := get("reviewer"); a.Model != "claude-sonnet-5-6" || a.Effort != "high" || a.CodexModel != "gpt-6.2-sol" || a.CodexEffort != "xhigh" || strings.Join(a.Changed, ",") != "codex_effort" {
		t.Errorf("reviewer: %+v", a)
	}
	if a := get("adviser"); a.Description != "Ours." || a.Instructions != r2["adviser"].instructions || a.Model != "claude-opus-5-6" || len(a.Tools) != 0 {
		t.Errorf("adviser: %+v", a)
	}
	rows, _ = q.AgentRows(ctx, p2)
	if a, _ := agents.Find(agents.Resolve(rows, nil), "planner"); a.Source != "builtin" {
		t.Errorf("an unchanged copy is no version of its own: %+v", a)
	}
	// constraints
	for why, sql := range map[string]string{
		"kind": `UPDATE agents SET kind='role'`, "step type": `UPDATE agents SET step_type='approval'`, "files": `UPDATE agents SET files='all'`,
		"asks": `UPDATE agents SET asks='always'`, "run files": `UPDATE step_runs SET files='x'`,
		"off twice": `INSERT INTO project_agents_off (project_id, name) SELECT id, 'x' FROM projects, generate_series(1,2)`,
	} {
		if _, err := pool.Exec(ctx, sql); err == nil {
			t.Errorf("should fail: %s", why)
		}
	}
}

func TestMigration0005KeepsTasksAndGoesOn(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	s := seedV4(t, pool)
	addR2(t, pool, nil, "coder", func(a *r2Agent) { a.instructions = "My coder." })
	tables := []struct {
		table, order string
		minus        []string
	}{
		{"projects", "id", []string{"time_limit_s"}}, {"tasks", "id", []string{"commit_author_id", "pr_title", "pr_body", "commit_message"}}, {"steps", "id", nil}, {"step_runs", "id", []string{"files", "may_ask"}}, {"workers", "id", nil},
		{"project_skills", "id", nil}, {"repositories", "id", nil}, {"secrets", "id", nil}, {"task_notes", "id", nil}, {"task_events", "id", nil},
		{"project_facts", "id", nil}, {"task_summaries", "task_id", nil}, {"proposals", "id", nil},
	}
	exec(t, pool, `INSERT INTO project_facts (project_id, body, task_id) VALUES ($1,'Migrations run with make migrate.',$2)`, s.proj, s.completed)
	exec(t, pool, `INSERT INTO task_summaries (task_id, project_id, title, body, in_prompts) VALUES ($1,$2,'Added limits','Done.',true)`, s.completed, s.proj)
	exec(t, pool, `INSERT INTO proposals (project_id, task_id, kind, body) VALUES ($1,$2,'fact','x')`, s.proj, s.completed)
	before := map[string]string{}
	for _, tb := range tables {
		before[tb.table] = fingerprint(t, pool, tb.table, tb.order, tb.minus...)
	}
	customVersion := scanInt(t, pool, `SELECT version FROM pipelines WHERE id=$1`, s.pCustom)
	defaultVersion := scanInt(t, pool, `SELECT version FROM pipelines WHERE id=$1`, s.pDefault)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate 4 -> 5: %v", err)
	}
	for _, tb := range tables {
		if got := fingerprint(t, pool, tb.table, tb.order, tb.minus...); got != before[tb.table] {
			t.Errorf("table %s changed by the migration", tb.table)
		}
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM step_runs WHERE files <> '' OR may_ask IS NOT NULL`); n != 0 {
		t.Errorf("runs from before round 3 say nothing about files and questions: %d", n)
	}

	// only untouched pipelines have a description
	seeds := map[string]string{}
	for _, sd := range pipeline.Seeds() {
		seeds[sd.Name] = sd.YAML
	}
	for _, n := range []string{"Default", "Plan first", "Research"} {
		if got := scanStr(t, pool, `SELECT yaml FROM pipelines WHERE name=$1`, n); got != seeds[n] {
			t.Errorf("%s:\n%s", n, got)
		}
	}
	if got := scanStr(t, pool, `SELECT yaml FROM pipelines WHERE name='Quick fix'`); got != pipeline.Round2QuickFixYAML+"# mine\n" {
		t.Errorf("an edited pipeline must not change:\n%s", got)
	}
	if got := scanStr(t, pool, `SELECT yaml FROM pipelines WHERE id=$1`, s.pCustom); got != customV3YAML || scanInt(t, pool, `SELECT version FROM pipelines WHERE id=$1`, s.pCustom) != customVersion {
		t.Errorf("custom pipeline changed:\n%s", got)
	}
	if n := scanInt(t, pool, `SELECT version FROM pipelines WHERE id=$1`, s.pDefault); n != defaultVersion+1 {
		t.Errorf("an open editor must notice the new text: version %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM pipelines`); n != 5 {
		t.Errorf("pipelines: %d", n)
	}
	// a second run is a no-op
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM pipelines WHERE name='Research'`); n != 1 {
		t.Errorf("Research once: %d", n)
	}

	// the engine runs on the migrated data
	clock := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	fs, err := files.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	f := flow.New(st, fs, events.NewHub(), flow.Settings{Lease: time.Minute, Undo: 10 * time.Second, SlotCPUs: 2, SlotMemoryMB: 4096,
		CommitName: "Agent Farm", CommitEmail: "agent-farm@localhost"}, func() time.Time { return clock })
	d := dispatch.New(f)
	code := stepID(t, pool, s.running, "code")
	if _, err := f.Heartbeat(ctx, s.worker, protocol.HeartbeatRequest{State: "ready", Problems: []protocol.Problem{},
		Steps: []protocol.RunningStep{{StepID: code, Attempt: 1, Phase: "agent", Slots: 1}}}); err != nil {
		t.Fatal(err)
	}
	// a step that ran during the upgrade may still ask, as before
	if err := f.Result(ctx, s.worker, code, 1, protocol.ResultRequest{Outcome: "question", DurationS: 5, Question: ptrStr("## Which one?\nOptions:\n- a\n- b")}); err != nil {
		t.Fatalf("question of a step that was running before the upgrade: %v", err)
	}
	if got := scanStr(t, pool, `SELECT status || ' ' || coalesce(human_reason, '') FROM tasks WHERE id=$1`, s.running); got != "needs_human question" {
		t.Errorf("the running task: %s", got)
	}
	// the queued task is claimed by a worker of round 1 and keeps its own pipeline copy, now with the component's text
	resp, err := d.Claim(ctx, s.worker)
	if err != nil {
		t.Fatal(err)
	}
	a := resp.Assignment
	if a == nil || a.TaskID != s.queued || a.Model != "opus" || a.Effort != "high" || !strings.Contains(a.Prompt, "My coder.") {
		t.Fatalf("claim: %+v idle=%v", a, resp.IdleReason)
	}
	patch := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n x\n+y\n"
	rel := files.DiffPath(s.queued, a.StepID, a.Attempt)
	sum, _, err := fs.Write(rel, strings.NewReader(patch), protocol.MaxPatchBytes)
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.Q().RunByStepAttempt(ctx, a.StepID, a.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Q().SetRunPatch(ctx, run.ID, rel, sum); err != nil {
		t.Fatal(err)
	}
	if err := f.Result(ctx, s.worker, a.StepID, a.Attempt, protocol.ResultRequest{Outcome: "passed", DurationS: 5, Patch: &protocol.PatchInfo{SHA256: sum, Additions: 1}}); err != nil {
		t.Fatal(err)
	}
	if got := scanStr(t, pool, `SELECT status FROM steps WHERE task_id=$1 AND key='review'`, s.queued); got != "queued" {
		t.Errorf("the claimed task goes on to review: %s", got)
	}
	// the waiting and the finished ones are where they were
	for id, want := range map[int64]string{s.waiting: dto.TaskNeedsHuman, s.approval: dto.TaskNeedsHuman, s.completed: dto.TaskCompleted, s.failed: dto.TaskFailed} {
		if got := scanStr(t, pool, `SELECT status FROM tasks WHERE id=$1`, id); got != want {
			t.Errorf("task %d: %s", id, got)
		}
	}
}

func ptrStr(s string) *string { return &s }

func TestMigration0005Research(t *testing.T) {
	ctx := context.Background()
	names := func(pool *pgxpool.Pool) string {
		return scanStr(t, pool, `SELECT coalesce(string_agg(name, ',' ORDER BY id), '') FROM pipelines`)
	}
	// a fresh database: the migration adds nothing, the server's seed adds all four
	fresh, _ := dbtest.New(t)
	if got := names(fresh); got != "" {
		t.Fatalf("a fresh database must start without pipelines: %s", got)
	}
	seeds, order := map[string]string{}, []string{}
	for _, sd := range pipeline.Seeds() {
		seeds[sd.Name] = sd.YAML
		order = append(order, sd.Name)
	}
	if ok, err := store.New(fresh).SeedPipelines(ctx, seeds, order, time.Now()); err != nil || !ok {
		t.Fatalf("seed: %v %v", ok, err)
	}
	if got := names(fresh); got != "Default,Quick fix,Plan first,Research" {
		t.Errorf("fresh: %s", got)
	}
	for why, prepare := range map[string]string{
		"a helper of the user has the component's name": `INSERT INTO agents (name, title, instructions) VALUES ('analyst','A','x')`,
		"a project has such a helper":                   `INSERT INTO agents (project_id, name, title, instructions) VALUES (1,'analyst','A','x')`,
		"the user has a pipeline of that name":          `INSERT INTO pipelines (name, yaml) VALUES ('research','name: research')`,
	} {
		pool, _ := dbtest.Empty(t)
		if err := db.MigrateTo(ctx, pool, 4); err != nil {
			t.Fatal(err)
		}
		exec(t, pool, `INSERT INTO projects (name) VALUES ('p')`)
		exec(t, pool, `INSERT INTO pipelines (name, yaml) VALUES ('Default', $1)`, pipeline.Round2DefaultYAML)
		exec(t, pool, prepare)
		if err := db.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
		if got := names(pool); strings.Contains(got, "Research") {
			t.Errorf("%s: %s", why, got)
		}
		// the user's helper stays a helper and hides the built-in component
		if strings.Contains(why, "helper") {
			if got := scanStr(t, pool, `SELECT kind FROM agents WHERE name='analyst'`); got != "helper" {
				t.Errorf("%s: %s", why, got)
			}
		}
	}
}

func TestMigration0005DownAndUpAgain(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	s := seedV4(t, pool)
	addR2(t, pool, nil, "coder", func(a *r2Agent) { a.instructions = "My coder." })
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `INSERT INTO agents (name, kind, step_type, title, instructions) VALUES ('coder-2','component','agent','Coder 2.0','x')`)
	exec(t, pool, `INSERT INTO shared_texts (key, body) VALUES ('start','x')`)
	exec(t, pool, `INSERT INTO project_agents_off (project_id, name) VALUES ($1,'reviewer')`, s.proj)
	if err := db.DownTo(ctx, pool, 4); err != nil {
		t.Fatalf("down: %v", err)
	}
	// the parser of round 2 can read what is left of the built-in pipelines
	for name, y := range map[string]string{"Default": pipeline.Round2DefaultYAML, "Plan first": pipeline.Round2PlanFirstYAML} {
		if got := scanStr(t, pool, `SELECT yaml FROM pipelines WHERE name=$1`, name); got != y {
			t.Errorf("%s after down:\n%s", name, got)
		}
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM pipelines WHERE name='Research'`); n != 0 {
		t.Error("an unused, unchanged Research goes away")
	}
	if got := scanStr(t, pool, `SELECT string_agg(name, ',') FROM agents`); got != "coder" {
		t.Errorf("components of round 3 go away: %s", got)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if got := scanStr(t, pool, `SELECT kind || instructions FROM agents WHERE name='coder'`); got != "componentMy coder." {
		t.Errorf("coder after down and up: %s", got)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM pipelines WHERE name='Research'`); n != 1 {
		t.Errorf("Research after down and up: %d", n)
	}
	// a project uses Research: it stays
	exec(t, pool, `UPDATE projects SET default_pipeline_id=(SELECT id FROM pipelines WHERE name='Research') WHERE id=$1`, s.proj)
	if err := db.DownTo(ctx, pool, 4); err != nil {
		t.Fatalf("down with Research in use: %v", err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM pipelines WHERE name='Research'`); n != 1 {
		t.Error("a pipeline a project uses must not disappear")
	}
	if err := db.Down(ctx, pool); err != nil {
		t.Fatalf("all the way down: %v", err)
	}
}

// 0005 adds columns with constant defaults: Postgres does not rewrite the tables,
// and no constraint of an existing table is lost.
func TestMigration0005RewritesNoTable(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	seedV4(t, pool)
	list := func() map[string]string {
		out := map[string]string{}
		for _, tb := range []string{"agents", "step_runs", "tasks", "steps", "projects", "workers"} {
			out[tb] = scanStr(t, pool, fmt.Sprintf(`SELECT pg_relation_filenode('%s')::text`, tb))
		}
		return out
	}
	before := list()
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for tb, node := range list() {
		if before[tb] != node {
			t.Errorf("table %s was rewritten", tb)
		}
	}
}

func TestMigration0006AddsLLMNodes(t *testing.T) {
	ctx := context.Background()
	pool, _ := dbtest.Empty(t)
	s := seedV4(t, pool)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM llm_nodes`); n != 0 {
		t.Fatalf("llm_nodes starts empty: %d", n)
	}
	if n := scanInt(t, pool, `SELECT count(*) FROM projects WHERE id=$1`, s.proj); n != 1 {
		t.Fatal("the data of the older release must stay")
	}
	exec(t, pool, `INSERT INTO llm_nodes (name) VALUES ('pc')`)
	exec(t, pool, `INSERT INTO llm_nodes (name, revoked_at) VALUES ('pc', now())`)
	exec(t, pool, `INSERT INTO llm_nodes (token_hash) VALUES ('\x01')`)
	exec(t, pool, `INSERT INTO llm_nodes (token_hash) VALUES ('\x02')`) // pending rows have no name and do not collide
	if _, err := pool.Exec(ctx, `INSERT INTO llm_nodes (name) VALUES ('pc')`); err == nil {
		t.Fatal("two live nodes must not share a name")
	}
	if err := db.DownTo(ctx, pool, 5); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
