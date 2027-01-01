package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/httpx"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/questions"
	"agent-farm/internal/report"
	"agent-farm/internal/store"
)

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		httpx.Err(w, dto.ErrNotFound, "That does not exist.", nil)
		return 0, false
	}
	return id, true
}

func utc(t time.Time) time.Time { return t.UTC() }

func utcp(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// ---- task rows ----

type refs struct {
	projects map[int64]store.Project
	workers  map[int64]store.Worker
	steps    map[int64][]store.Step
	lastRun  map[int64]int64
	// problems names, by task id, the check steps that passed although their
	// newest run found problems (a check that only reports); filled only for
	// tasks that wait for approval, where the subtitle says so.
	problems map[int64][]string
	// component is, by task id, the title of the component that works now; filled
	// for running agent steps, where the subtitle names it ("" = none).
	component map[int64]string
	// runS is the run time of every task in seconds, from one query for the whole page.
	runS map[int64]int
}

func (a *App) loadRefs(ctx context.Context, q store.Q, tasks []store.Task) (refs, error) {
	ids := make([]int64, 0, len(tasks))
	pids := map[int64]bool{}
	for _, t := range tasks {
		ids = append(ids, t.ID)
		pids[t.ProjectID] = true
	}
	var err error
	rf := refs{projects: map[int64]store.Project{}, workers: map[int64]store.Worker{}, steps: map[int64][]store.Step{},
		problems: map[int64][]string{}, component: map[int64]string{}, runS: map[int64]int{}}
	if len(tasks) == 0 {
		return rf, nil
	}
	if rf.runS, err = q.TasksRunSeconds(ctx, ids, a.F.Now()); err != nil {
		return rf, err
	}
	ps, err := q.ProjectsByIDs(ctx, keys(pids))
	if err != nil {
		return rf, err
	}
	for _, p := range ps {
		rf.projects[p.ID] = p
	}
	steps, err := q.StepsOfTasks(ctx, ids)
	if err != nil {
		return rf, err
	}
	for _, s := range steps {
		rf.steps[s.TaskID] = append(rf.steps[s.TaskID], s)
	}
	if rf.lastRun, err = q.LastRunWorkers(ctx, ids); err != nil {
		return rf, err
	}
	lists := map[int64][]agents.Agent{} // by project
	for _, t := range tasks {
		cur := currentStep(t, rf.steps[t.ID])
		if t.Status != dto.TaskRunning || cur == nil || cur.Type != pipeline.TypeAgent || t.Action != "" {
			continue
		}
		spec, err := flow.SpecOf(t)
		if err != nil || cur.Position >= len(spec.Steps) {
			continue
		}
		list, ok := lists[t.ProjectID]
		if !ok {
			if _, list, err = resolveAgents(ctx, q, &t.ProjectID); err != nil {
				return rf, err
			}
			lists[t.ProjectID] = list
		}
		rf.component[t.ID] = componentTitle(list, spec.Steps[cur.Position])
	}
	for _, t := range tasks {
		if t.Status != dto.TaskNeedsHuman || deref(t.HumanReason) != dto.HumanApproval {
			continue
		}
		runs, err := q.RunsOfTask(ctx, t.ID)
		if err != nil {
			return rf, err
		}
		names, _ := foundProblems(rf.steps[t.ID], runs)
		rf.problems[t.ID] = names
	}
	wids := map[int64]bool{}
	for _, w := range rf.lastRun {
		wids[w] = true
	}
	for _, t := range tasks {
		if t.WorkerID != nil {
			wids[*t.WorkerID] = true
		}
	}
	ws, err := q.WorkersByIDs(ctx, keys(wids))
	if err != nil {
		return rf, err
	}
	for _, w := range ws {
		rf.workers[w.ID] = w
	}
	return rf, nil
}

// componentTitle is the title of the agent that runs a step; its name when it no
// longer exists, "" for a step without one.
func componentTitle(list []agents.Agent, st pipeline.Step) string {
	name := agents.ComponentName(st)
	if a, ok := agents.Find(list, name); ok {
		return a.Title
	}
	return name
}

func keys(m map[int64]bool) []int64 {
	out := make([]int64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (rf refs) workerRef(id int64) *dto.WorkerRef {
	if w, ok := rf.workers[id]; ok {
		return &dto.WorkerRef{ID: w.ID, Name: w.Name}
	}
	return nil
}

func currentStep(t store.Task, steps []store.Step) *store.Step {
	if t.CurrentStepID != nil {
		for i := range steps {
			if steps[i].ID == *t.CurrentStepID {
				return &steps[i]
			}
		}
	}
	if len(steps) > 0 {
		return &steps[0]
	}
	return nil
}

func segments(t store.Task, steps []store.Step) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		seg := dto.SegPending
		switch s.Status {
		case dto.StepPassed:
			seg = dto.SegPassed
		case dto.StepRunning:
			seg = dto.SegRunning
		case dto.StepLost:
			seg = dto.SegWaiting
		case dto.StepQueued:
			if t.Status == dto.TaskNeedsHuman && t.CurrentStepID != nil && *t.CurrentStepID == s.ID {
				seg = dto.SegWaiting
			}
		case dto.StepError:
			if t.Status != dto.TaskCanceled {
				seg = dto.SegFailed
			}
		case dto.StepRejected:
			seg = dto.SegFailed
		case dto.StepSkipped:
			seg = dto.SegSkipped
		}
		out[i] = seg
	}
	return out
}

func loopStep(t store.Task, steps []store.Step, spec pipeline.Spec) (loops, max int, ok bool) {
	best := -1
	for i, s := range steps {
		if i >= len(spec.Steps) || spec.Steps[i].OnFail == nil {
			continue
		}
		if t.CurrentStepID != nil && *t.CurrentStepID == s.ID {
			best = i
			break
		}
		if s.LoopsUsed > 0 && (best < 0 || s.LoopsUsed >= steps[best].LoopsUsed) {
			best = i
		}
	}
	if best < 0 {
		return 0, 0, false
	}
	return steps[best].LoopsUsed, spec.Steps[best].OnFail.Max, true
}

func stageLabel(t store.Task, cur *store.Step, steps []store.Step, workerName string) string {
	name := "Task"
	if cur != nil {
		name = cur.Name
	}
	switch t.Status {
	case dto.TaskQueued:
		return "Not started"
	case dto.TaskRunning:
		if cur != nil && cur.Status == dto.StepLost {
			return "Waiting for " + workerName + " to come back"
		}
		if cur != nil && deref(cur.Phase) == protocol.PhaseOpenPR {
			return "Opening pull request"
		}
		return name + ", running"
	case dto.TaskNeedsHuman:
		switch deref(t.HumanReason) {
		case dto.HumanApproval:
			return "Waiting for approval"
		case dto.HumanQuestion:
			return name + ", has a question"
		case dto.HumanWorkerLost:
			return name + ", worker lost"
		}
	case dto.TaskCompleted:
		if t.PRURL == nil && t.Branch == nil && t.PatchPath == nil && hasText(t, steps) {
			return "Report ready"
		}
		return "All steps passed"
	case dto.TaskCanceled:
		return "Canceled"
	case dto.TaskFailed:
		switch deref(t.FailureCode) {
		case dto.FailNoChanges:
			return name + ", no changes"
		case dto.FailTimeLimit:
			return "Time limit reached"
		}
		return name + ", failed"
	}
	return name
}

// hasText reports whether a completed task without changes has a report or a plan:
// a plan or agent step passes only with one. (A project function may have brought
// suggestions instead; it is shown the same way.)
func hasText(t store.Task, steps []store.Step) bool {
	return t.Action != "" || slices.ContainsFunc(steps, func(s store.Step) bool {
		return s.Status == dto.StepPassed && (s.Type == pipeline.TypePlan || s.Type == pipeline.TypeAgent)
	})
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func subtitle(t store.Task, cur *store.Step, steps []store.Step, spec pipeline.Spec, question *string, problems []string, component string) string {
	if loops, max, ok := loopStep(t, steps, spec); ok && (t.Status == dto.TaskRunning || t.Status == dto.TaskQueued) && (loops > 0 || (cur != nil && cur.Type != pipeline.TypeAgent)) {
		return fmt.Sprintf("Round %d of %d", loops+1, max+1)
	}
	switch t.Status {
	case dto.TaskRunning:
		if cur != nil && cur.Type == pipeline.TypePlan {
			return "Agent is studying the project"
		}
		if cur != nil && cur.Type == pipeline.TypeAgent {
			return firstNonEmpty(component, "The agent") + " is working"
		}
		if cur != nil && cur.Type == pipeline.TypeCheck {
			return "Running the checks"
		}
		if cur != nil && cur.Type == pipeline.TypeReviewer {
			return "Reviewer is reading the changes"
		}
	case dto.TaskNeedsHuman:
		switch deref(t.HumanReason) {
		case dto.HumanApproval:
			return approvalText(t, steps, problems)
		case dto.HumanQuestion:
			if question != nil {
				return questionSubtitle(*question)
			}
			return "The agent needs an answer"
		case dto.HumanWorkerLost:
			return "The worker stopped responding"
		}
	case dto.TaskFailed:
		return deref(t.FailureMessage)
	case dto.TaskCompleted:
		switch {
		case t.PRURL != nil:
			return "Pull request opened"
		case t.Branch != nil:
			return "Branch pushed"
		case t.PatchPath != nil:
			return "Changes ready, not pushed"
		case hasText(t, steps):
			return "Report ready, no code changes"
		}
		return "All steps passed"
	}
	return ""
}

// foundProblems finds the check steps that passed although their newest run did
// not end well (a check that only reports): their names in step order, and
// their step ids. The step status says "passed" for them; only the newest run
// tells (spec amendment 6).
func foundProblems(steps []store.Step, runs []store.StepRun) ([]string, map[int64]bool) {
	newest := map[int64]*store.StepRun{} // runs are ordered by step and attempt
	for i := range runs {
		newest[runs[i].StepID] = &runs[i]
	}
	var names []string
	flags := map[int64]bool{}
	for _, s := range steps {
		if flow.FoundProblems(s, newest[s.ID]) {
			names = append(names, s.Name)
			flags[s.ID] = true
		}
	}
	return names, flags
}

// joinNames writes "A", "A and B" or "A, B and C".
func joinNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// approvalText says what has passed, from the steps that actually ran: the
// built-in pipelines have no check step, and a pipeline may have no review. A
// check that only reports and found problems is named; "Checks and review
// passed" is never said while one did.
func approvalText(t store.Task, steps []store.Step, problems []string) string {
	checks, review := false, false
	for _, s := range steps {
		if s.Status != dto.StepPassed {
			continue
		}
		switch s.Type {
		case pipeline.TypeCheck:
			checks = true
		case pipeline.TypeReviewer:
			review = true
		}
	}
	var text string
	switch {
	case len(problems) > 0:
		text = joinNames(problems) + " found problems"
		if review {
			text += ", review passed"
		}
	case checks && review:
		text = "Checks and review passed"
	case checks:
		text = "Checks passed"
	case review:
		text = "Review passed"
	default:
		text = "Ready for your review"
	}
	if t.TestsChanged {
		text += ", tests were changed"
	}
	return text
}

// questionSubtitle is the list line of an open question: the title of one
// question, or "3 questions: <first title>".
func questionSubtitle(raw string) string {
	qs := questions.Parse(raw)
	switch len(qs) {
	case 0:
		return firstLine(raw, 100)
	case 1:
		return qs[0].Title
	}
	return fmt.Sprintf("%d questions: %s", len(qs), qs[0].Title)
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "..."
	}
	return s
}

func (a *App) taskRow(rf refs, t store.Task, spec pipeline.Spec, question *string, queueText *string) dto.TaskRow {
	steps := rf.steps[t.ID]
	cur := currentStep(t, steps)
	wname := ""
	var wref *dto.WorkerRef
	if id, ok := rf.lastRun[t.ID]; ok {
		wref = rf.workerRef(id)
	}
	if cur != nil && cur.WorkerID != nil {
		if r := rf.workerRef(*cur.WorkerID); r != nil {
			wref = r
		}
	}
	if wref != nil {
		wname = wref.Name
	}
	p := rf.projects[t.ProjectID]
	row := dto.TaskRow{
		ID: t.ID, Title: t.Title, Subtitle: subtitle(t, cur, steps, spec, question, rf.problems[t.ID], rf.component[t.ID]),
		Project: dto.ProjectRef{ID: p.ID, Name: p.Name, Color: p.Color},
		Status:  t.Status, HumanReason: t.HumanReason, FailureCode: t.FailureCode,
		StageLabel: stageLabel(t, cur, steps, wname), Segments: segments(t, steps),
		Additions: t.Additions, Deletions: t.Deletions, Worker: wref, PRURL: t.PRURL, Branch: t.Branch, UpdatedAt: utc(t.UpdatedAt),
		StartedAt: utcp(t.StartedAt), FinishedAt: utcp(t.FinishedAt), RunTimeS: rf.runS[t.ID],
	}
	if queueText != nil && t.Status == dto.TaskQueued {
		row.Subtitle = *queueText
	}
	return row
}

// queueTexts explains why each queued task is waiting ("Starts when X is free").
func (a *App) queueTexts(ctx context.Context, q store.Q, tasks []store.Task, rf refs) (map[int64]string, error) {
	out := map[int64]string{}
	var queued []store.Task
	for _, t := range tasks {
		if t.Status == dto.TaskQueued {
			queued = append(queued, t)
		}
	}
	if len(queued) == 0 {
		return out, nil
	}
	now := a.F.Now()
	views, err := dispatch.Views(ctx, q, now, a.Cfg.Lease)
	if err != nil {
		return nil, err
	}
	lists := map[int64][]agents.Agent{} // by project
	var machines *dispatch.Machines
	services, err := dispatch.LoadServices(ctx, q)
	if err != nil {
		return nil, err
	}
	for _, t := range queued {
		spec, err := flow.SpecOf(t)
		if err != nil {
			continue
		}
		cur := currentStep(t, rf.steps[t.ID])
		if cur == nil || cur.Position >= len(spec.Steps) {
			continue
		}
		proj := rf.projects[t.ProjectID]
		repo, err := q.RepositoryByID(ctx, t.RepositoryID)
		if err != nil {
			continue
		}
		allowed, _ := q.ProjectWorkerIDs(ctx, proj.ID)
		started, _ := q.ProjectStartedActive(ctx, proj.ID)
		list, ok := lists[proj.ID]
		if !ok {
			if _, list, err = resolveAgents(ctx, q, &t.ProjectID); err != nil {
				return nil, err
			}
			lists[proj.ID] = list
		}
		sp := spec.Steps[cur.Position]
		cand := dispatch.Candidate{Step: *cur, Task: t, Spec: sp, Project: proj, Allowed: allowed, RepoURL: repo.URL, StartedActive: started,
			Files: dispatch.StepFiles(list, t.Action, sp), Services: services}
		if sp.Machine != "" {
			if machines == nil {
				if machines, err = dispatch.LoadMachines(ctx, q, now); err != nil {
					return nil, err
				}
			}
			cand.Machines, cand.PipelineMachines = machines, flow.MachinesFrom(spec, cur.Position)
		}
		out[t.ID] = queueText(views, cand, now)
	}
	return out, nil
}

// queueText names every worker the step waits for. A worker that is offline counts
// only if it could run the step when it is back. For a task with a chosen worker only
// that worker counts: what the others lack is not why the task waits.
func queueText(views []dispatch.WorkerView, c dispatch.Candidate, now time.Time) string {
	if len(views) == 0 {
		return "Waiting for a worker. Connect one with Control room > Connect worker."
	}
	var free, attention, other string
	var busy, offline []string
	// a step pinned to a worker that is gone, or that the project does not use, waits for ever: say so
	if note := dispatch.StepWorkerNote(views, c); note != "" {
		return "Waiting: This step runs on " + c.Spec.Worker + note
	}
	// the machine is the reason when it cannot run the step now, whichever worker is free
	if c.Spec.Machine != "" {
		if r := dispatch.MachineCode(c, now); r.Code != dto.EligOK && r.Text != "" {
			return r.Text
		}
	}
	for _, v := range views {
		if c.Spec.Worker != "" && c.Spec.Worker != v.W.Name {
			continue
		}
		if c.Spec.Worker == "" && c.Task.WorkerID != nil && *c.Task.WorkerID != v.W.ID {
			continue
		}
		code := dispatch.Eligibility(v, c, false, now)
		if code == dto.EligOffline {
			if back := dispatch.EligibilityOnline(v, c, now); structural[back] {
				if other == "" {
					other = dispatch.Explain(v, c, back)
				}
				continue
			}
		}
		switch code {
		case dto.EligOK:
			if free == "" {
				free = v.W.Name
			}
		case dto.EligBusy, dto.EligReserved, dto.EligProfileBusy:
			busy = append(busy, v.W.Name)
		case dto.EligProjectLimit:
			return "Starts when another task of this project finishes"
		case dto.EligOffline:
			offline = append(offline, v.W.Name)
		case dto.EligNeedsAttention, dto.EligUpdateRequired:
			if attention == "" {
				attention = dispatch.Explain(v, c, code)
			}
		default:
			if other == "" {
				other = dispatch.Explain(v, c, code)
			}
		}
	}
	// a worker that needs attention is the reason to name, before one that is
	// merely offline
	switch {
	case free != "":
		return free + " is free, the step starts in a moment"
	case len(busy) > 0:
		return "Starts when " + anyOf(busy) + " is free"
	case attention != "":
		return "Waiting: " + attention
	case len(offline) > 0:
		return "Starts when " + anyOf(offline) + " is online"
	case other != "":
		return "Waiting: " + other
	}
	return "Waiting for a worker"
}

// structural are the reasons that do not go away by waiting.
var structural = map[string]bool{dto.EligNotAllowed: true, dto.EligNotSelected: true, dto.EligMissingCapability: true,
	dto.EligNoProfile: true, dto.EligTooSmall: true, dto.EligSignInRequired: true, dto.EligUpdateRequired: true,
	dto.EligMissingService: true}

// anyOf writes "a", "a or b", "a, b or c", or "one of a, b, c and 2 more".
func anyOf(names []string) string {
	const most = 3
	switch n := len(names); {
	case n == 1:
		return names[0]
	case n <= most:
		return strings.Join(names[:n-1], ", ") + " or " + names[n-1]
	default:
		return fmt.Sprintf("one of %s and %d more", strings.Join(names[:most], ", "), n-most)
	}
}

// ---- list ----

func intParam(r *http.Request, name string, def, min, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return def
	}
	return min2(max2(n, min), max)
}

func min2(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func max2(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (a *App) listTasks(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), a.St.Q()
	qs := r.URL.Query()
	f := store.TaskFilter{Status: qs.Get("status"), Query: qs.Get("q"), Oldest: qs.Get("sort") == dto.SortOldest,
		Limit: intParam(r, "limit", dto.DefaultTaskPageSize, 1, 100), Offset: intParam(r, "offset", 0, 0, 1<<30)}
	f.ProjectID, _ = strconv.ParseInt(qs.Get("project_id"), 10, 64)
	f.WorkerID, _ = strconv.ParseInt(qs.Get("worker_id"), 10, 64)
	if f.Status != "" && f.Status != "all" && !slices.Contains([]string{dto.TaskQueued, dto.TaskRunning, dto.TaskNeedsHuman, dto.TaskCompleted, dto.TaskFailed, dto.TaskCanceled}, f.Status) {
		httpx.Err(w, dto.ErrInvalid, "Unknown status filter.", map[string]string{"status": "Unknown status."})
		return
	}
	tasks, total, err := q.ListTasks(ctx, f)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	counts, err := q.StatusCounts(ctx, store.TaskFilter{ProjectID: f.ProjectID})
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	rf, err := a.loadRefs(ctx, q, tasks)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	qt, err := a.queueTexts(ctx, q, tasks, rf)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	items := make([]dto.TaskRow, 0, len(tasks))
	for _, t := range tasks {
		spec, _ := flow.SpecOf(t)
		var qtp *string
		if s, ok := qt[t.ID]; ok {
			qtp = &s
		}
		var question *string
		if t.Status == dto.TaskNeedsHuman && deref(t.HumanReason) == dto.HumanQuestion {
			question = a.latestQuestion(ctx, q, rf.steps[t.ID], t)
		}
		items = append(items, a.taskRow(rf, t, spec, question, qtp))
	}
	sc := dto.StatusCounts{NeedsHuman: counts[dto.TaskNeedsHuman], Failed: counts[dto.TaskFailed], Running: counts[dto.TaskRunning],
		Queued: counts[dto.TaskQueued], Completed: counts[dto.TaskCompleted], Canceled: counts[dto.TaskCanceled]}
	sc.All = sc.NeedsHuman + sc.Failed + sc.Running + sc.Queued + sc.Completed + sc.Canceled
	httpx.JSON(w, http.StatusOK, dto.TaskList{Items: items, Total: total, StatusCounts: sc})
}

func (a *App) latestQuestion(ctx context.Context, q store.Q, steps []store.Step, t store.Task) *string {
	cur := currentStep(t, steps)
	if cur == nil {
		return nil
	}
	run, err := q.RunByStepAttempt(ctx, cur.ID, cur.Attempt)
	if err != nil {
		return nil
	}
	return run.Question
}

// ---- detail ----

func (a *App) detail(ctx context.Context, q store.Q, id int64) (dto.TaskDetail, error) {
	t, err := q.TaskByID(ctx, id)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	tasks := []store.Task{t}
	rf, err := a.loadRefs(ctx, q, tasks)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	spec, err := flow.SpecOf(t)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	repo, err := q.RepositoryByID(ctx, t.RepositoryID)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	steps := rf.steps[t.ID]
	runs, err := q.RunsOfTask(ctx, t.ID)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	runWorkers := map[int64]bool{}
	for _, r := range runs {
		if r.WorkerID != nil {
			runWorkers[*r.WorkerID] = true
		}
	}
	ws, err := q.WorkersByIDs(ctx, keys(runWorkers))
	if err != nil {
		return dto.TaskDetail{}, err
	}
	for _, w := range ws {
		rf.workers[w.ID] = w
	}
	runsBy := map[int64][]dto.StepRun{}
	newest := map[int64]store.StepRun{} // runs are ordered by step and attempt
	var question *string
	for _, r := range runs {
		sr := dto.StepRun{Attempt: r.Attempt, Status: r.Status, StartedAt: utcp(r.StartedAt), FinishedAt: utcp(r.FinishedAt),
			DurationS: r.DurationS, ExitCode: r.ExitCode, ReasonCode: r.ReasonCode, Message: r.Message,
			Question: r.Question, Answer: r.Answer, LogSize: r.LogSize, LogTruncated: r.LogTruncated, Model: r.Model}
		if r.WorkerID != nil {
			sr.Worker = rf.workerRef(*r.WorkerID)
		}
		if len(r.Review) > 0 {
			var rv dto.Review
			if json.Unmarshal(r.Review, &rv) == nil {
				sr.Review = &rv
			}
		}
		runsBy[r.StepID] = append(runsBy[r.StepID], sr)
		newest[r.StepID] = r
	}
	qlist := []dto.Question{}
	if (t.Status == dto.TaskNeedsHuman && deref(t.HumanReason) == dto.HumanQuestion) ||
		(t.Status == dto.TaskFailed && deref(t.FailureCode) == dto.FailBlocked) {
		question = a.latestQuestion(ctx, q, steps, t)
		if question != nil {
			qlist = questions.Parse(*question)
		}
	}
	idle := map[int64]int{}
	for _, wid := range workerIDsOf(steps) {
		if w, ok := rf.workers[wid]; ok {
			for _, hs := range store.ParseHeartbeat(w.Heartbeat).Steps {
				idle[hs.StepID] = hs.IdleS
			}
		}
	}
	_, flagged := foundProblems(steps, runs)
	_, list, err := resolveAgents(ctx, q, &t.ProjectID)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	mruns, err := a.machineRuns(ctx, q, t.ID)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	sd := make([]dto.StepDetail, len(steps))
	for i, s := range steps {
		profile := ""
		if i < len(spec.Steps) {
			profile = spec.Steps[i].Profile
		}
		d := dto.StepDetail{ID: s.ID, Key: s.Key, Type: s.Type, Name: s.Name, Profile: profile, Status: s.Status, Attempt: s.Attempt,
			LoopsUsed: s.LoopsUsed, Phase: s.Phase, Runs: runsBy[s.ID], Blocking: true, FoundProblems: flagged[s.ID]}
		if i < len(spec.Steps) {
			d.Blocking = spec.Steps[i].IsBlocking()
			if spec.Steps[i].RunsAgent() {
				// what the newest run may do, else what the next one will
				d.Files = dispatch.StepFiles(list, t.Action, spec.Steps[i])
				if run, ok := newest[s.ID]; ok {
					d.Files = flow.RunFiles(t, s, run)
				}
				if t.Action == "" {
					d.Component = componentTitle(list, spec.Steps[i])
				}
			}
		}
		if d.Runs == nil {
			d.Runs = []dto.StepRun{}
		}
		d.MachineRuns = mruns[s.ID]
		if d.MachineRuns == nil {
			d.MachineRuns = []dto.MachineRun{}
		}
		if s.Status == dto.StepRunning {
			if v, ok := idle[s.ID]; ok {
				d.IdleS = &v
			}
		}
		sd[i] = d
	}
	evs, err := q.EventsOfTask(ctx, t.ID)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	events := make([]dto.TimelineEvent, len(evs))
	for i, e := range evs {
		events[i] = dto.TimelineEvent{At: utc(e.At), Status: e.Status, StepKey: e.StepKey, Text: e.Text}
	}
	qt, err := a.queueTexts(ctx, q, tasks, rf)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	var qtp *string
	if s, ok := qt[t.ID]; ok {
		qtp = &s
	}
	used := rf.runS[t.ID]
	tin, tout, err := q.TaskTokens(ctx, t.ID)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	cost, err := q.TaskCost(ctx, t.ID)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	runUsages, err := q.TaskRunUsages(ctx, t.ID)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	var pin *dto.WorkerRef
	if t.WorkerID != nil {
		pin = rf.workerRef(*t.WorkerID)
	}
	rep, err := a.taskReport(ctx, q, t, pipeline.TypeAgent)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	plan, err := a.taskReport(ctx, q, t, pipeline.TypePlan)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	arts, err := a.taskArtifacts(ctx, q, t.ID, steps)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	props, err := q.ProposalsOfTask(ctx, t.ID)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	proposals, err := a.proposalDTOs(ctx, q, props)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	env := a.actionEnv(rf, t, steps)
	actions := flow.ActionsIn(t, steps, used, env)
	retryFrom := []string{}
	if slices.Contains(actions, dto.ActionRetry) || slices.Contains(actions, dto.ActionRetryElsewhere) {
		retryFrom = flow.RetryFrom(t, steps)
	}
	notes, err := q.NotesOfTask(ctx, t.ID)
	if err != nil {
		return dto.TaskDetail{}, err
	}
	retryMessages := []dto.RetryMessage{}
	for _, n := range flow.RetryMessages(notes) {
		retryMessages = append(retryMessages, dto.RetryMessage{At: utc(n.CreatedAt), Text: n.Body})
	}
	return dto.TaskDetail{
		TaskRow: a.taskRow(rf, t, spec, question, nil), Description: t.Description, DoneWhen: t.DoneWhen,
		Repository: dto.RepositoryRef{ID: repo.ID, Name: repo.Name, URL: repo.URL, Provider: repo.Provider, BaseBranch: t.BaseBranch},
		BaseSHA:    t.BaseSHA, PipelineName: t.PipelineName, Pipeline: spec, OnNodeLost: t.OnNodeLost, TimeLimitS: t.TimeLimitS,
		WorkerPin: pin, QueueReason: qtp, FailureMsg: t.FailureMessage, Question: question,
		PatchSHA256: t.PatchSHA256, TestsChanged: t.TestsChanged, Tokens: dto.Tokens{Input: tin, Output: tout, CostUSD: cost, Models: modelTokens(runUsages)},
		Questions: qlist, Report: rep, Plan: plan, Artifacts: arts,
		Steps: sd, Events: events, Actions: actions,
		Action: t.Action, SuggestFacts: t.SuggestFacts, Proposals: proposals, EarlierReports: a.earlierReports(t, steps, runs, rep),
		RetryFrom: retryFrom, CommitAuthorID: t.CommitAuthorID, RetryMessages: retryMessages,
	}, nil
}

// actionEnv is what makes some actions of the task impossible: its project is
// archived, or the worker it waits for was removed.
func (a *App) actionEnv(rf refs, t store.Task, steps []store.Step) flow.ActionEnv {
	env := flow.ActionEnv{}
	if p, ok := rf.projects[t.ProjectID]; ok && p.ArchivedAt != nil {
		env.ProjectArchived = true
	}
	if st := currentStep(t, steps); st != nil && st.WorkerID != nil {
		if w, ok := rf.workers[*st.WorkerID]; ok && w.RevokedAt != nil {
			env.WorkerRemoved = true
		}
	}
	return env
}

// taskReport is the report of the newest finished run of a step of the given
// type that has one (the plan for a plan step).
func (a *App) taskReport(ctx context.Context, q store.Q, t store.Task, stepType string) (*dto.Report, error) {
	run, key, ok, err := q.LatestReportRun(ctx, t.ID, stepType, false)
	if err != nil || !ok || run.Report == nil {
		return nil, err
	}
	rp := a.reportDTO(t, run, key)
	return &rp, nil
}

func (a *App) reportDTO(t store.Task, run store.StepRun, stepKey string) dto.Report {
	rp := report.Parse(deref(run.Report), t.Title)
	at := a.F.Now()
	if run.FinishedAt != nil {
		at = *run.FinishedAt
	}
	return dto.Report{Title: rp.Title, Body: rp.Body, Details: rp.Details, Source: deref(run.ReportSource), StepKey: stepKey, Attempt: run.Attempt, At: utc(at)}
}

// earlierReports is the newest report of every agent step except the one that is
// shown as the task's report, in step order. runs are ordered by step and attempt.
func (a *App) earlierReports(t store.Task, steps []store.Step, runs []store.StepRun, shown *dto.Report) []dto.Report {
	out := []dto.Report{}
	for _, s := range steps {
		if s.Type != pipeline.TypeAgent || (shown != nil && shown.StepKey == s.Key) {
			continue
		}
		var newest *store.StepRun
		for i, r := range runs {
			if r.StepID == s.ID && r.Report != nil && r.FinishedAt != nil {
				newest = &runs[i]
			}
		}
		if newest != nil {
			out = append(out, a.reportDTO(t, *newest, s.Key))
		}
	}
	return out
}

// taskArtifacts lists the screenshots of the newest run that has any, of each
// step (a task with two test steps shows both), in step order.
func (a *App) taskArtifacts(ctx context.Context, q store.Q, taskID int64, steps []store.Step) ([]dto.Artifact, error) {
	all, err := q.ArtifactsOfTask(ctx, taskID)
	out := []dto.Artifact{}
	if err != nil || len(all) == 0 {
		return out, err
	}
	newest := map[int64]int{} // step id -> attempt of its newest run with screenshots
	for _, x := range all {   // oldest first: the last row of a step is its newest
		newest[x.StepID] = x.Attempt
	}
	for _, s := range steps {
		for _, x := range all {
			if x.StepID == s.ID && x.Attempt == newest[s.ID] {
				out = append(out, dto.Artifact{ID: x.ID, Name: x.Name, ContentType: x.ContentType, Size: x.Size, StepKey: s.Key, Attempt: x.Attempt})
			}
		}
	}
	return out, nil
}

func workerIDsOf(steps []store.Step) []int64 {
	var ids []int64
	for _, s := range steps {
		if s.WorkerID != nil {
			ids = append(ids, *s.WorkerID)
		}
	}
	return ids
}

func (a *App) getTask(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	d, err := a.detail(r.Context(), a.St.Q(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

// ---- create and preview ----

func (a *App) resolveSpec(ctx context.Context, spec pipeline.Spec, name string) (pipeline.Spec, string, error) {
	if len(spec.Steps) == 0 && name != "" {
		p, err := a.St.Q().PipelineByName(ctx, name)
		if err != nil {
			return spec, name, &flow.Error{Code: dto.ErrInvalid, Msg: "There is no pipeline named " + name + ".", Fields: map[string]string{"pipeline_name": "Unknown pipeline."}}
		}
		s, errs := pipeline.Parse(p.YAML)
		if len(errs) > 0 {
			return spec, name, &flow.Error{Code: dto.ErrInvalid, Msg: "The pipeline " + name + " is not valid: " + errs[0].Message}
		}
		return *s, name, nil
	}
	return spec, firstNonEmpty(name, spec.Name), nil
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func (a *App) createTask(w http.ResponseWriter, r *http.Request, u store.User) {
	var req dto.CreateTaskRequest
	if !httpx.Read(w, r, &req, 512<<10) {
		return
	}
	spec, pname, err := a.resolveSpec(r.Context(), req.Pipeline, req.PipelineName)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	t, err := a.F.CreateTask(r.Context(), flow.NewTaskInput{
		ProjectID: req.ProjectID, RepositoryID: req.RepositoryID, CreatedBy: &u.ID, BaseBranch: strings.TrimSpace(req.BaseBranch),
		Description: req.Description, DoneWhen: req.DoneWhen, PipelineName: pname, Spec: spec, WorkerID: req.WorkerID,
		OnNodeLost: req.OnNodeLost, TimeLimitS: req.TimeLimitS, SuggestFacts: req.SuggestFacts,
		CommitAuthorID: req.CommitAuthorID,
	})
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	d, err := a.detail(r.Context(), a.St.Q(), t.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, d)
}

func (a *App) previewTask(w http.ResponseWriter, r *http.Request) {
	var req dto.PreviewRequest
	if !httpx.Read(w, r, &req, 512<<10) {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	proj, err := q.ProjectByID(ctx, req.ProjectID)
	if err != nil {
		httpx.Err(w, dto.ErrInvalid, "Choose a project.", map[string]string{"project_id": "Choose a project."})
		return
	}
	repo, err := q.RepositoryByID(ctx, req.RepositoryID)
	if err != nil || repo.ProjectID != proj.ID {
		httpx.Err(w, dto.ErrInvalid, "Choose a repository of this project.", map[string]string{"repository_id": "Choose a repository."})
		return
	}
	if len(req.Pipeline.Steps) == 0 {
		httpx.Err(w, dto.ErrInvalid, "Choose a pipeline.", map[string]string{"pipeline": "Choose a pipeline."})
		return
	}
	spec, errs := pipeline.ValidateSpec(req.Pipeline)
	if len(errs) > 0 {
		httpx.FromError(w, flow.PipelineError(errs))
		return
	}
	// the same checks as task creation: a script for every check, and the
	// secrets and skills the steps use (a legacy test command fills a check)
	spec, problems, err := flow.CheckSpec(ctx, q, proj, spec)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	views, err := dispatch.Views(ctx, q, a.F.Now(), a.Cfg.Lease)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	allowed, _ := q.ProjectWorkerIDs(ctx, proj.ID)
	started, _ := q.ProjectStartedActive(ctx, proj.ID)
	// a step that names its worker wins over the task's, so every worker stays in the list
	if req.WorkerID != nil && !slices.ContainsFunc(spec.Steps, func(st pipeline.Step) bool { return st.Worker != "" }) {
		var keep []dispatch.WorkerView
		for _, v := range views {
			if v.W.ID == *req.WorkerID {
				keep = append(keep, v)
			}
		}
		views = keep
	}
	now := a.F.Now()
	_, list, err := resolveAgents(ctx, q, &proj.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	resp := dto.PreviewResponse{BlockedSteps: []dto.BlockedStep{}, Workers: []dto.PreviewWorker{}, Warnings: pipeline.Warnings(spec, "", agents.FilesOf(list))}
	machines, err := dispatch.LoadMachines(ctx, q, now)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	services, err := dispatch.LoadServices(ctx, q)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	candidate := func(i int) dispatch.Candidate {
		st := spec.Steps[i]
		// a task that has not started yet; slots as stored (-1 for whole worker)
		return dispatch.Candidate{
			Step: store.Step{Key: st.ID, Type: st.Type, Slots: st.Slots}, Task: store.Task{WorkerID: req.WorkerID}, Spec: st,
			Project: proj, Allowed: allowed, RepoURL: repo.URL, StartedActive: started,
			Files: dispatch.StepFiles(list, "", st), Machines: machines, PipelineMachines: dispatch.PipelineMachines(spec), Services: services}
	}
	for _, pr := range problems {
		resp.BlockedSteps = append(resp.BlockedSteps, dto.BlockedStep{StepID: pr.StepID, Field: pr.Field, Text: pr.Text})
	}
	for i, st := range spec.Steps {
		if st.Type != pipeline.TypePlan && st.Type != pipeline.TypeAgent && st.Type != pipeline.TypeCheck && st.Type != pipeline.TypeReviewer && st.Type != pipeline.TypePullRequest {
			continue
		}
		if slices.ContainsFunc(problems, func(p flow.StepProblem) bool { return p.StepID == st.ID }) {
			continue // already blocked, with a more specific reason
		}
		able := false
		var why string
		for _, v := range views {
			code := dispatch.Eligibility(v, candidate(i), false, now)
			if code == dto.EligOffline { // it may be able to run the step when it is back
				code = dispatch.EligibilityOnline(v, candidate(i), now)
			}
			if !structural[code] {
				able = true
				break
			}
			if why == "" {
				why = dispatch.Explain(v, candidate(i), code)
			}
		}
		if !able {
			text := "No worker can run " + st.Name
			if why != "" {
				text += ": " + why
			}
			resp.BlockedSteps = append(resp.BlockedSteps, dto.BlockedStep{StepID: st.ID, Text: text})
		}
	}
	var freeNow []string
	for _, v := range views {
		code := dispatch.Eligibility(v, candidate(0), false, now)
		resp.Workers = append(resp.Workers, dto.PreviewWorker{ID: v.W.ID, Name: v.W.Name, Code: code, Text: dispatch.Explain(v, candidate(0), code)})
		if code == dto.EligOK {
			freeNow = append(freeNow, v.W.Name)
		}
	}
	switch {
	case len(resp.BlockedSteps) > 0:
		resp.State = dto.PreviewBlocked
		resp.Text = "Change that step or the worker. Otherwise the task will wait there."
	case len(freeNow) > 0:
		resp.State = dto.PreviewStartsNow
		resp.Text = "First step runs on " + freeNow[0] + "."
	default:
		resp.State = dto.PreviewWillQueue
		resp.Text = "Waits for a worker."
		for _, v := range views {
			if c := dispatch.Eligibility(v, candidate(0), false, now); c == dto.EligBusy || c == dto.EligProfileBusy || c == dto.EligProjectLimit {
				resp.Text = "Starts when " + v.W.Name + " has a free slot."
				break
			}
		}
	}
	httpx.JSON(w, http.StatusOK, resp)
}

// ---- actions ----

func (a *App) respondTask(w http.ResponseWriter, r *http.Request, id int64) {
	d, err := a.detail(r.Context(), a.St.Q(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

func (a *App) taskAction(fn func(context.Context, int64) error) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		if err := fn(r.Context(), id); err != nil {
			httpx.FromError(w, err)
			return
		}
		a.respondTask(w, r, id)
	}
}

// retry has an optional body (dto.RetryRequest); an empty one is the plain retry of the
// step the task stands at.
func (a *App) retry(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req dto.RetryRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512<<10))
	if err != nil {
		httpx.Err(w, dto.ErrInvalid, "The request body is not valid JSON for this call.", nil)
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			httpx.Err(w, dto.ErrInvalid, "The request body is not valid JSON for this call.", nil)
			return
		}
	}
	if err := a.F.RetryWith(r.Context(), id, flow.RetryInput{From: req.From, Text: req.Text, Pipeline: req.Pipeline, TimeLimitS: req.TimeLimitS}); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.respondTask(w, r, id)
}

func (a *App) taskText(fn func(context.Context, int64, string) error) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		var req dto.TextRequest
		if !httpx.Read(w, r, &req, 64<<10) {
			return
		}
		if err := fn(r.Context(), id, req.Text); err != nil {
			httpx.FromError(w, err)
			return
		}
		a.respondTask(w, r, id)
	}
}

// answer is POST /api/tasks/{id}/answer. The body is an AnswerRequest: exactly
// one of text or answers (spec 5.2). answers needs one non-empty entry per
// question; the error names the field.
func (a *App) answer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req dto.AnswerRequest
	if !httpx.Read(w, r, &req, 64<<10) {
		return
	}
	hasText, hasAnswers := req.Text != nil, req.Answers != nil
	if hasText == hasAnswers {
		httpx.Err(w, dto.ErrInvalid, "Send either text or answers.", map[string]string{"text": "Send either text or answers."})
		return
	}
	var err error
	if hasText {
		err = a.F.Answer(r.Context(), id, *req.Text)
	} else {
		err = a.F.AnswerQuestions(r.Context(), id, req.Answers)
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.respondTask(w, r, id)
}

func (a *App) approve(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req dto.ApproveRequest
	if !httpx.Read(w, r, &req, 4<<10) {
		return
	}
	if _, err := a.F.ApproveStep(r.Context(), id, req.PatchSHA256, req.Step); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.respondTask(w, r, id)
}

func (a *App) workerLost(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req dto.WorkerLostRequest
	if !httpx.Read(w, r, &req, 4<<10) {
		return
	}
	if err := a.F.WorkerLost(r.Context(), id, req.Action); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.respondTask(w, r, id)
}

// ---- diff and log ----

func (a *App) taskDiff(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	t, err := a.St.Q().TaskByID(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := dto.TaskDiff{BaseSHA: deref(t.BaseSHA), PatchSHA256: deref(t.PatchSHA256), Files: []dto.DiffFile{}}
	if t.PatchPath != nil {
		b, err := a.F.ReadPatch(t)
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		out.Files = flow.ParseDiff(b)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// taskPatch is GET /api/tasks/{id}/patch: the changes as a file for git apply.
func (a *App) taskPatch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	t, err := a.St.Q().TaskByID(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if t.PatchPath == nil {
		httpx.Err(w, dto.ErrNotFound, "This task has no code changes.", nil)
		return
	}
	b, err := a.F.ReadPatch(t)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="task-%d.patch"`, id))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}

const maxLogRead = 2 << 20

func (a *App) stepLog(w http.ResponseWriter, r *http.Request) {
	tid, ok1 := pathID(w, r, "id")
	sid, ok2 := pathID(w, r, "step_id")
	if !ok1 || !ok2 {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	step, err := q.StepByID(ctx, sid)
	if err != nil || step.TaskID != tid {
		httpx.Err(w, dto.ErrNotFound, "That step does not exist.", nil)
		return
	}
	attempt := step.Attempt
	if v := r.URL.Query().Get("attempt"); v != "" {
		if attempt, err = strconv.Atoi(v); err != nil || attempt < 1 {
			httpx.Err(w, dto.ErrInvalid, "attempt must be a number.", nil)
			return
		}
	}
	offset, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	run, err := q.RunByStepAttempt(ctx, sid, attempt)
	if err != nil {
		// nothing ran yet: an empty, incomplete log
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set(protocol.HeaderLogSize, "0")
		w.Header().Set(protocol.HeaderLogDone, "false")
		return
	}
	var body []byte
	var size int64
	if run.LogPath != nil {
		if body, size, err = a.Files.ReadFrom(*run.LogPath, offset, maxLogRead); err != nil {
			httpx.FromError(w, err)
			return
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(protocol.HeaderLogSize, strconv.FormatInt(size, 10))
	w.Header().Set(protocol.HeaderLogDone, strconv.FormatBool(run.Status != "running" && run.Status != "lost"))
	_, _ = w.Write(body)
}

// logTimes is GET /api/tasks/{id}/steps/{step_id}/log-times?attempt=N&offset=K: when the
// bytes of the stored log were written (see files.LogTimesPath), for the log route's offsets.
func (a *App) logTimes(w http.ResponseWriter, r *http.Request) {
	tid, ok1 := pathID(w, r, "id")
	sid, ok2 := pathID(w, r, "step_id")
	if !ok1 || !ok2 {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	step, err := q.StepByID(ctx, sid)
	if err != nil || step.TaskID != tid {
		httpx.Err(w, dto.ErrNotFound, "That step does not exist.", nil)
		return
	}
	attempt := step.Attempt
	if v := r.URL.Query().Get("attempt"); v != "" {
		if attempt, err = strconv.Atoi(v); err != nil || attempt < 1 {
			httpx.Err(w, dto.ErrInvalid, "attempt must be a number.", nil)
			return
		}
	}
	offset, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	out := dto.LogTimes{Times: [][2]int64{}}
	if _, err := q.RunByStepAttempt(ctx, sid, attempt); err == nil {
		if out.Times, err = a.Files.ReadLogTimes(files.LogTimesPath(tid, sid, attempt), max(offset, 0)); err != nil {
			httpx.FromError(w, err)
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, out)
}

// machineRuns are the model switches of a task by step. A run that is still
// open while its machine has stopped reporting shows as failed (not stored: the
// machine's next report decides).
func (a *App) machineRuns(ctx context.Context, q store.Q, taskID int64) (map[int64][]dto.MachineRun, error) {
	rows, err := q.MachineRunsOfTask(ctx, taskID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	var ids []int64
	for _, r := range rows {
		if r.NodeID != nil {
			ids = append(ids, *r.NodeID)
		}
	}
	nodes, err := q.LLMNodesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := map[int64]store.LLMNode{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	now := a.F.Now()
	out := map[int64][]dto.MachineRun{}
	for _, r := range rows {
		m := dto.MachineRun{Attempt: r.Attempt, MachineName: r.Machine, Model: r.Model, Replaced: r.ParseReplaced(), Status: r.Status,
			Message: r.Message, StartedAt: utc(r.StartedAt), FinishedAt: utcp(r.FinishedAt)}
		if r.NodeID != nil {
			if n, ok := byID[*r.NodeID]; ok {
				m.Machine = &dto.LLMRef{ID: n.ID, Name: n.Name}
				m.MachineName = n.Name
				if r.Status == dto.MachineRunRunning && !store.LLMOnline(n, now) {
					m.Status, m.Message = dto.MachineRunFailed, store.LLMSilentText
				}
			}
		}
		end := now
		if r.FinishedAt != nil {
			end = *r.FinishedAt
		}
		d := max(int(end.Sub(r.StartedAt).Seconds()), 0)
		m.DurationS = &d
		out[r.StepID] = append(out[r.StepID], m)
	}
	return out, nil
}
