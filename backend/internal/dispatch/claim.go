package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"unicode/utf8"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/catalog"
	"agent-farm/internal/compose"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/prompt"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// Dispatcher hands queued steps to workers.
type Dispatcher struct {
	F *flow.Flow
	// CodexHelpers is agents.CodexHelpers: whether Codex steps get their helpers.
	// It is a field so that tests can switch it on.
	CodexHelpers bool
}

// New builds a dispatcher on a flow.
func New(f *flow.Flow) *Dispatcher { return &Dispatcher{F: f, CodexHelpers: agents.CodexHelpers} }

// projectView is what a claim needs of a project, loaded once per claim.
type projectView struct {
	proj    store.Project
	allowed []int64
	started int
	agents  []agents.Agent // resolved, with the switches of the project
}

func loadProject(ctx context.Context, q store.Q, proj store.Project) (projectView, error) {
	v := projectView{proj: proj}
	var err error
	if v.allowed, err = q.ProjectWorkerIDs(ctx, proj.ID); err != nil {
		return v, err
	}
	if v.started, err = q.ProjectStartedActive(ctx, proj.ID); err != nil {
		return v, err
	}
	rows, err := q.AgentRows(ctx, &proj.ID)
	if err != nil {
		return v, err
	}
	off, err := q.AgentsOff(ctx, proj.ID)
	if err != nil {
		return v, err
	}
	v.agents = agents.Resolve(rows, off)
	return v, nil
}

func idle(reason string) protocol.ClaimResponse {
	return protocol.ClaimResponse{IdleReason: &reason}
}

// waitingStep is a queued step with its task and the run time the task has used.
type waitingStep struct {
	step store.Step
	task store.Task
	used int
}

// waiting goes through the queue in order, page by page, with three queries for a
// page however many steps it has: the flow lock is held meanwhile. There is no upper
// bound, because a step behind any number of steps that this worker cannot run has
// to be found; the caller stops at the first one it can use.
func waiting(ctx context.Context, t *flow.Tx) iter.Seq2[waitingStep, error] {
	return func(yield func(waitingStep, error) bool) {
		var after store.QueueCursor
		for {
			page, err := t.Q.QueuedSteps(ctx, after, store.QueuePage)
			if err != nil {
				yield(waitingStep{}, err)
				return
			}
			if len(page) == 0 {
				return
			}
			ids := make([]int64, len(page))
			for i, s := range page {
				ids[i] = s.TaskID
			}
			tasks, err := t.Q.TasksByIDs(ctx, ids)
			if err != nil {
				yield(waitingStep{}, err)
				return
			}
			used, err := t.Q.TasksRunSeconds(ctx, ids, t.Now())
			if err != nil {
				yield(waitingStep{}, err)
				return
			}
			for _, s := range page {
				task, ok := tasks[s.TaskID]
				if ok && !yield(waitingStep{step: s.Step, task: task, used: used[s.TaskID]}, nil) {
					return
				}
			}
			if len(page) < store.QueuePage {
				return
			}
			after = page[len(page)-1].Cursor()
		}
	}
}

// Claim is POST /api/node/claim: one transaction, under the flow lock, that
// leases the first eligible queued step to the worker. A step that does not
// fit makes this worker reserve it and return nothing, so smaller steps
// cannot overtake it.
func (d *Dispatcher) Claim(ctx context.Context, workerID int64) (protocol.ClaimResponse, error) {
	resp := idle(protocol.IdleNoWork)
	err := d.F.Run(ctx, func(t *flow.Tx) error {
		views, err := Views(ctx, t.Q, t.Now(), d.F.Set.Lease)
		if err != nil {
			return err
		}
		byID := map[int64]*WorkerView{}
		var me *WorkerView
		for i := range views {
			byID[views[i].W.ID] = &views[i]
			if views[i].W.ID == workerID {
				me = &views[i]
			}
		}
		if me == nil {
			return flow.ErrStale()
		}
		if err := t.Q.TouchWorker(ctx, workerID, t.Now()); err != nil {
			return err
		}
		if !me.Live {
			t.Hint(dto.EventWorker, workerID) // back online
		}
		me.Live = true
		if me.Paused() {
			resp = idle(protocol.IdlePaused)
			return nil
		}
		if me.UpdateRequired() || me.Blocking() {
			resp = idle(protocol.IdleNeedsAttention)
			return nil
		}
		projects := map[int64]projectView{}
		repos := map[int64]store.Repository{}
		var machines *Machines // loaded when a step names a machine
		var services *Services // loaded with the first step that is looked at
		for w, err := range waiting(ctx, t) {
			if err != nil {
				return err
			}
			resp = idle(protocol.IdleNoMatch)
			st, task := w.step, w.task
			if w.used >= task.TimeLimitS {
				locked, err := t.Q.TaskForUpdate(ctx, task.ID)
				if err != nil {
					return err
				}
				if err := t.FailTimeLimit(ctx, &locked); err != nil {
					return err
				}
				continue
			}
			pv, ok := projects[task.ProjectID]
			if !ok {
				proj, err := t.Q.ProjectByID(ctx, task.ProjectID)
				if err != nil {
					// archived project: leave the step alone
					continue
				}
				if pv, err = loadProject(ctx, t.Q, proj); err != nil {
					return err
				}
				projects[proj.ID] = pv
			}
			repo, ok := repos[task.RepositoryID]
			if !ok {
				if repo, err = t.Q.RepositoryByID(ctx, task.RepositoryID); err != nil {
					return err
				}
				repos[repo.ID] = repo
			}
			spec, err := flow.SpecOf(task)
			if err != nil {
				return err
			}
			if st.Position >= len(spec.Steps) {
				continue
			}
			sp := spec.Steps[st.Position]
			c := Candidate{Step: st, Task: task, Spec: sp, Project: pv.proj, Allowed: pv.allowed, RepoURL: repo.URL,
				StartedActive: pv.started, Files: StepFiles(pv.agents, task.Action, sp)}
			if services == nil {
				if services, err = LoadServices(ctx, t.Q); err != nil {
					return err
				}
			}
			c.Services = services
			if sp.Machine != "" {
				if machines == nil {
					if machines, err = LoadMachines(ctx, t.Q, t.Now()); err != nil {
						return err
					}
				}
				c.Machines, c.PipelineMachines = machines, flow.MachinesFrom(spec, st.Position)
			}
			byOther := false
			if st.ReservedWorkerID != nil && *st.ReservedWorkerID != workerID {
				if o := byID[*st.ReservedWorkerID]; o != nil && o.Live {
					byOther = true
				}
			}
			code := Eligibility(*me, c, byOther, t.Now())
			if sp.Machine != "" && (code == dto.EligOK || code == dto.EligModelLoading || code == dto.EligModelUnavailable) {
				// the worker can run it: hold the machines, load the model, or fail the step
				run, err := d.machineStep(ctx, t, c, repo)
				if err != nil {
					return err
				}
				if !run {
					continue
				}
				code = dto.EligOK
			}
			switch code {
			case dto.EligOK:
				a, ok, err := d.lease(ctx, t, c, repo, *me, pv.agents)
				if err != nil {
					return err
				}
				if !ok {
					continue // the step failed (a skill or its component was deleted); try the next one
				}
				resp = protocol.ClaimResponse{Assignment: &a}
				return nil
			case dto.EligBusy:
				if st.ReservedWorkerID == nil || *st.ReservedWorkerID != workerID {
					fresh := st
					fresh.ReservedWorkerID = &workerID
					if err := t.Q.SaveStep(ctx, fresh); err != nil {
						return err
					}
					t.Hint(dto.EventWorker, workerID)
				}
				r := protocol.IdleReserved
				tid := task.ID
				resp = protocol.ClaimResponse{IdleReason: &r, ReservedFor: &tid}
				return nil
			}
		}
		return nil
	})
	return resp, err
}

// machineStep is the claim's part for a step on a model machine, after the worker
// checks passed: it fails a step whose machine cannot run it, takes the hold on
// every machine of the pipeline (all or none, id order, under the row locks),
// asks the machine to load the model, and says whether the step may start now.
// Everything happens in the claim's transaction, which holds the flow lock; the
// hold is a conditional update under row locks, so a person's manual load on the
// same machine cannot slip between the check and the hold.
func (d *Dispatcher) machineStep(ctx context.Context, t *flow.Tx, c Candidate, repo store.Repository) (bool, error) {
	r := MachineCode(c, t.Now())
	if r.Fail {
		return false, d.failMachineStep(ctx, t, c, r.Text)
	}
	if r.Code != dto.EligOK && r.Code != dto.EligModelLoading {
		return false, nil // busy, offline, unavailable: the step waits
	}
	var ids []int64
	for _, v := range c.Machines.Of(c.PipelineMachines) {
		ids = append(ids, v.Node.ID)
	}
	nodes, held, err := t.Q.HoldLLMNodes(ctx, c.Task.ID, ids, t.Now())
	if err != nil {
		return false, err
	}
	for _, n := range nodes {
		t.Hint(flow.EventLLMNode, n.ID)
	}
	c.Machines.Replace(nodes)
	if !held {
		return false, nil // another task got there first: the step waits "in use by task #N"
	}
	// the rows were read again under the locks: decide on them
	r = MachineCode(c, t.Now())
	switch {
	case r.Fail:
		return false, d.failMachineStep(ctx, t, c, r.Text)
	case r.Code == dto.EligModelLoading && r.Load:
		own, _ := c.Machines.Get(c.Spec.Machine)
		task := c.Task.ID
		cmd, err := t.Q.IssueLLMCommandCtx(ctx, own.Node.ID, protocol.LLMCommandLoad, c.Spec.Model, false, r.Context, t.Now(), &task)
		switch {
		case err == nil:
			replaced := []string{}
			for _, l := range own.Rep.Loaded {
				if l.Model != c.Spec.Model && !slices.Contains(replaced, l.Model) {
					replaced = append(replaced, l.Model)
				}
			}
			rb, _ := json.Marshal(replaced)
			nid := own.Node.ID
			if err := t.Q.InsertMachineRun(ctx, store.MachineRun{TaskID: c.Task.ID, StepID: c.Step.ID, Attempt: max(c.Step.Attempt, 1), NodeID: &nid,
				Machine: own.Name(), CommandID: cmd.ID, Model: c.Spec.Model, Replaced: rb, StartedAt: t.Now()}); err != nil {
				return false, err
			}
			if err := t.Event(ctx, c.Task, c.Step.Key, r.Text); err != nil {
				return false, err
			}
			t.Hint(dto.EventTask, c.Task.ID)
			t.Hint(flow.EventLLMNode, own.Node.ID)
		case errors.Is(err, store.ErrLLMBusy), errors.Is(err, store.ErrLLMOffline), errors.Is(err, store.ErrLLMModel):
			// it will be decided on the next claim
		default:
			return false, err
		}
		return false, nil
	}
	return r.Code == dto.EligOK, nil
}

// failMachineStep ends the step and the task with the machine's own words (the
// hold goes with the task).
func (d *Dispatcher) failMachineStep(ctx context.Context, t *flow.Tx, c Candidate, text string) error {
	// the open machine run ends as failed with the reason (the hold's release would call it stopped)
	if err := t.Q.CloseMachineRuns(ctx, c.Task.ID, 0, dto.MachineRunFailed, text, t.Now()); err != nil {
		return err
	}
	task, err := t.Q.TaskForUpdate(ctx, c.Task.ID)
	if err != nil {
		return err
	}
	step, err := t.Q.StepForUpdate(ctx, c.Step.ID)
	if err != nil {
		return err
	}
	return t.FailStep(ctx, &task, &step, dto.FailBlocked, text)
}

// StepSecrets is the list of secret names a step may read: its own, plus the
// project's setup secrets when the setup script runs in it (flow.RunsSetup), without
// duplicates. files is what the step may do with the files (flow.RunFiles). The
// assignment and the secrets call (which authorises and audits exactly this list)
// both use it. A project function gets none, and the list is empty, not nil, because
// protocol slices are never null.
func StepSecrets(task store.Task, proj store.Project, sp pipeline.Step, files string) []string {
	if task.Action != "" {
		return []string{}
	}
	out := append([]string{}, sp.Secrets...)
	if !flow.RunsSetup(sp.Type, files) {
		return out
	}
	for _, n := range proj.SetupSecrets {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// MaxOfferedSkillBytes is the most skill text the farm writes for one step.
const MaxOfferedSkillBytes = 256 << 10

// OfferedTo says whether an unlisted skill is offered to a step that runs on
// the harness. A skill someone wrote in the farm is offered when its offer flag
// is set. An unchanged import (source_path set) lies in the repository, where
// Claude reads .claude/skills and Codex reads .agents/skills by themselves: it
// is offered exactly when the step's program does not read its folder.
func OfferedTo(s store.ProjectSkill, harness string) bool {
	switch {
	case s.SourcePath == "":
		return s.Offer
	case strings.HasPrefix(s.SourcePath, ".claude/skills/"):
		return harness != protocol.HarnessClaude
	case strings.HasPrefix(s.SourcePath, ".agents/skills/"):
		return harness != protocol.HarnessCodex
	}
	return s.Offer
}

// StepModel is the model and effort of a step for the
// program of the worker's profile: the step's own model, else the component's;
// the step's own effort, else the component's if that model has the level, else
// the model's default. For a program without models nothing is sent unless the
// step names it.
func StepModel(comp agents.Agent, sp pipeline.Step, harness string) (model, effort string) {
	compModel, compEffort := comp.ModelFor(harness)
	if compModel == "" {
		return sp.Model, sp.Effort
	}
	model, effort = sp.Model, sp.Effort
	if model == "" {
		model = compModel
	}
	switch {
	case effort != "":
	case catalog.ValidEffort(model, compEffort):
		effort = compEffort
	default:
		effort = catalog.DefaultEffort(model)
	}
	return model, effort
}

// lease starts the step on the worker and builds its assignment. ok=false
// means the step failed instead (a skill or the component of the step no longer
// exists, or the project function is not known to this server). list are the
// project's resolved agents, the same ones c.Files was read from.
func (d *Dispatcher) lease(ctx context.Context, t *flow.Tx, c Candidate, repo store.Repository, v WorkerView, list []agents.Agent) (protocol.Assignment, bool, error) {
	task, err := t.Q.TaskForUpdate(ctx, c.Task.ID)
	if err != nil {
		return protocol.Assignment{}, false, err
	}
	step, err := t.Q.StepForUpdate(ctx, c.Step.ID)
	if err != nil {
		return protocol.Assignment{}, false, err
	}
	spec, err := flow.SpecOf(task)
	if err != nil {
		return protocol.Assignment{}, false, err
	}
	if task.PatchPath != nil {
		// the changes are checked against their checksum before anything starts on them:
		// a missing file must not read as "no changes", and a broken one fails this task only
		if err := d.F.Files.Verify(*task.PatchPath, ptrStr(task.PatchSHA256)); err != nil {
			msg := flow.PatchProblem(err)
			if msg == "" {
				msg = "The stored changes of this task cannot be read from the server's disk."
			}
			return protocol.Assignment{}, false, t.FailStep(ctx, &task, &step, dto.FailBlocked, msg+" Start the task again.")
		}
	}
	runsAgent := c.Spec.RunsAgent()
	isAction := task.Action != ""
	harness, local := "", false
	var onMachine *protocol.AssignmentLocal
	if c.Spec.Machine != "" {
		// the model of a machine's share: the worker needs no profile for it
		if onMachine = LocalFor(c); onMachine == nil {
			return protocol.Assignment{}, false, t.FailStep(ctx, &task, &step, dto.FailBlocked,
				fmt.Sprintf("%s does not have %s loaded any more.", c.Spec.Machine, c.Spec.Model))
		}
		harness, local = onMachine.Harness, true
	} else if p := v.Profile(c.Spec.Profile); p != nil {
		harness, local = p.Harness, p.Local
	}
	actionText := ""
	if isAction {
		ok := false
		if d.F.ActionPrompt != nil {
			actionText, _, ok = d.F.ActionPrompt(task.Action)
		}
		if !ok {
			return protocol.Assignment{}, false, t.FailStep(ctx, &task, &step, dto.FailBlocked,
				"This project function is not available on this server. Start it again from the project page.")
		}
	}
	var skills []protocol.SkillFile
	var offered []prompt.OfferedSkill
	var projectSkills []store.ProjectSkill
	if runsAgent {
		if projectSkills, err = t.Q.ListSkills(ctx, c.Project.ID); err != nil {
			return protocol.Assignment{}, false, err
		}
	}
	// a project function has no component: its model comes from the dialog
	comp := agents.Complete(agents.Agent{}, nil)
	if runsAgent && !isAction {
		ok := false
		if comp, ok = agents.ForStep(list, c.Spec); !ok {
			return protocol.Assignment{}, false, t.FailStep(ctx, &task, &step, dto.FailComponentMissing,
				fmt.Sprintf("The component %s no longer exists or works differently now. Add it again or start a new task.", agents.ComponentName(c.Spec)))
		}
		byName := map[string]store.ProjectSkill{}
		for _, s := range projectSkills {
			byName[s.Name] = s
		}
		total := 0
		for _, n := range c.Spec.Skills {
			s, ok := byName[n]
			if !ok {
				return protocol.Assignment{}, false, t.FailSkillMissing(ctx, &task, &step, n)
			}
			skills = append(skills, protocol.SkillFile{Name: s.Name, Body: s.Body})
			total += len(s.Body)
		}
		// offered skills follow the listed ones, by name, up to 256 KB in all
		for _, s := range projectSkills {
			if slices.Contains(c.Spec.Skills, s.Name) || !OfferedTo(s, harness) || total+len(s.Body) > MaxOfferedSkillBytes {
				continue
			}
			total += len(s.Body)
			skills = append(skills, protocol.SkillFile{Name: s.Name, Body: s.Body})
			offered = append(offered, prompt.OfferedSkill{Name: s.Name, Description: s.Description})
		}
	}
	files := c.Files
	mayAsk, err := t.AskAllowed(ctx, task, spec, step, agents.AsksFor(comp, c.Spec))
	if err != nil {
		return protocol.Assignment{}, false, err
	}
	if err := t.StartStep(ctx, &task, &step, v.W, files, mayAsk); err != nil {
		return protocol.Assignment{}, false, err
	}
	used, err := t.Q.TaskRunSeconds(ctx, task.ID, t.Now())
	if err != nil {
		return protocol.Assignment{}, false, err
	}
	slots := ResolveSlots(step.Slots, v.Total())
	needs := append([]string{}, c.Spec.Needs...)
	browser := slices.Contains(needs, protocol.NeedBrowser)
	if !browser && !isAction && usesBrowserHere(c.Spec, v.Info.Capabilities) {
		needs = append(needs, protocol.NeedBrowser)
		browser = true
	}
	stepSecrets := StepSecrets(task, c.Project, c.Spec, files)
	svcs, _ := c.Services.For(c.Project.ID, v.W.ID, c.Spec, task.Action, stepSecrets) // Eligibility said it has no problem
	stepSecrets = append(stepSecrets, svcs.SecretNames()...)
	a := protocol.Assignment{
		StepID: step.ID, Attempt: step.Attempt, TaskID: task.ID, TaskTitle: task.Title, Project: c.Project.Name,
		Step:    protocol.AssignmentStep{Key: step.Key, Type: step.Type, Name: step.Name},
		Profile: c.Spec.Profile, Slots: slots,
		Limits:   protocol.Limits{CPUs: d.F.Set.SlotCPUs * slots, MemoryMB: stepMemoryMB(d.F.Set.SlotMemoryMB, slots, v.Total(), v.Info.DockerMemoryMB, svcs.Run)},
		TimeoutS: max(task.TimeLimitS-used, 1),
		Repo: protocol.AssignmentRepo{URL: repo.URL, BaseBranch: task.BaseBranch, BaseSHA: task.BaseSHA,
			NeedsCredential: len(repo.TokenEnc) > 0 || repo.GitAccountID != nil},
		HasPatch:  task.PatchPath != nil && d.F.Files.Size(*task.PatchPath) > 0,
		Secrets:   stepSecrets,
		Skills:    []protocol.SkillFile{},
		Subagents: []protocol.Subagent{},
		Needs:     needs,
		Workspace: files,
		ReadOnly:  files == agents.FilesRead && (step.Type == pipeline.TypeAgent || step.Type == pipeline.TypeCheck),
		Proposals: flow.ProposalsFor(task, spec, step.Key),

		HelperFiles: []protocol.HelperFile{},
		Env:         svcs.Env,
		Services:    svcs.Run,

		ServiceSecrets: svcs.ServiceSecrets,
	}
	if skills != nil {
		a.Skills = skills
	}
	if onMachine != nil {
		a.Local = onMachine
		a.Profile = onMachine.Harness
	}
	if err := t.Q.TouchLLMHold(ctx, task.ID, t.Now()); err != nil { // the idle clock of the machines the task holds
		return a, false, err
	}
	if onMachine != nil {
		if err := t.Q.ClearLLMHoldCommand(ctx, task.ID); err != nil {
			return a, false, err
		}
	}
	if runsAgent {
		// a local profile has its own model on the worker: none is sent, only the effort the
		// step names (on a model machine it travels in a.Local)
		if local {
			a.Effort = localEffort(v, c.Spec)
		} else {
			a.Model, a.Effort = StepModel(comp, c.Spec, harness)
		}
	}
	if flow.RunsSetup(step.Type, files) {
		a.SetupCommand = c.Project.SetupScript
	}
	switch step.Type {
	case pipeline.TypeCheck:
		a.Run = strings.TrimSpace(c.Spec.Run)
		if a.Run == "" && !runsAgent {
			// a task created before round 1 keeps using the project's test command
			a.Run = c.Project.TestCommand
		}
	case pipeline.TypePullRequest:
		text, err := d.F.PRTextFor(ctx, t.Q, task)
		if err != nil {
			return a, false, err
		}
		branch, err := d.F.BranchFor(ctx, t.Q, task)
		if err != nil {
			return a, false, err
		}
		name, email, err := d.F.CommitAuthorFor(ctx, t.Q, task)
		if err != nil {
			return a, false, err
		}
		a.Push = &protocol.Push{Branch: branch, Message: text.CommitMessage, AuthorName: name, AuthorEmail: email}
	}
	if runsAgent {
		in, err := d.promptInput(ctx, t, task, spec, step, c, comp)
		if err != nil {
			return a, false, err
		}
		in.MayAsk = mayAsk
		in.NeedsBrowser = browser
		in.AskFacts = a.Proposals == protocol.ProposalsFacts
		in.Skills = slices.Clone(c.Spec.Skills)
		in.Offered = offered
		in.Services = svcs.Lines
		changed, err := t.Q.SharedTexts(ctx)
		if err != nil {
			return a, false, err
		}
		in.Texts = changed
		if isAction {
			in.Action, in.ActionText = task.Action, actionText
			if key := "function-" + task.Action; changed[key] != "" {
				in.ActionText = in.Texts.Get(key)
			}
			if in.Existing, err = d.existing(ctx, t, c.Project, list, projectSkills); err != nil {
				return a, false, err
			}
		}
		// a worker older than revision 4 does not know the files of Codex, and its
		// prompt must not name helpers it does not have
		if !local && (harness == protocol.HarnessClaude || (harness == protocol.HarnessCodex && d.CodexHelpers && v.Info.Revision >= revisionFiles)) {
			if in.Subagents, err = d.addHelpers(ctx, t, task, step, c.Spec, list, harness, &a); err != nil {
				return a, false, err
			}
		}
		a.Prompt = prompt.Build(in)
	}
	return a, true, nil
}

// stepMemoryMB is the memory limit of a step's container. SLOT_MEMORY_MB is the least a
// slot gets; a worker with more memory than its slots need shares all of it between them,
// so that a step does not run out of memory on a machine that has plenty. One eighth (at
// least 1 GB) stays for the system, and the step's own services come out of its share.
func stepMemoryMB(slotMB, slots, total, dockerMB int, services []protocol.Service) int {
	least := slotMB * slots
	if dockerMB <= 0 || total < 1 {
		return least // the worker did not say what it has
	}
	share := (dockerMB - max(dockerMB/8, 1024)) / total * slots
	for _, s := range services {
		mb := s.MemoryMB
		if mb <= 0 {
			mb = compose.DefaultMemoryMB
		}
		share -= mb
	}
	return max(least, share)
}

// usesBrowserHere reports whether a step that did not tick "only on a worker with a
// browser" still gets the browser on this worker: the worker has one (the capability
// means the browser image exists), and the step runs an agent (plan, agent of any file
// mode, reviewer, a test with a prompt) that does not say browser: false. Eligibility is
// not affected: only needs: [browser] restricts the worker.
func usesBrowserHere(sp pipeline.Step, caps []string) bool {
	return slices.Contains(caps, protocol.CapBrowser) && sp.RunsAgent() && sp.UsesBrowser()
}

// addHelpers puts the step's helpers into the assignment, as files for the program
// of the step, and returns the lines about them for the prompt. A helper that is
// gone, switched off or does not fit is left out with a line in the timeline.
func (d *Dispatcher) addHelpers(ctx context.Context, t *flow.Tx, task store.Task, step store.Step, sp pipeline.Step, list []agents.Agent, harness string, a *protocol.Assignment) ([]prompt.Helper, error) {
	helpers, missing, off := prompt.HelpersFor(list, sp)
	var lines []string
	for _, n := range missing {
		lines = append(lines, fmt.Sprintf("The helper %s no longer exists; %s ran without it.", n, step.Name))
	}
	for _, n := range off {
		lines = append(lines, fmt.Sprintf("%s is switched off in this project; %s ran without it.", n, step.Name))
	}
	build := prompt.CodexFiles
	if harness == protocol.HarnessClaude {
		build = prompt.ClaudeFiles
	}
	files := build(helpers)
	for len(helpers) > 0 && helperBytes(files) > protocol.MaxHelperFilesBytes {
		last := len(helpers) - 1
		lines = append(lines, fmt.Sprintf("The helpers of %s are too large together; it ran without %s.", step.Name, helpers[last].Title))
		helpers = helpers[:last]
		files = build(helpers)
	}
	for _, l := range lines {
		if err := t.Event(ctx, task, step.Key, l); err != nil {
			return nil, err
		}
	}
	a.HelperFiles = files
	if harness == protocol.HarnessClaude {
		a.Subagents = prompt.HelperDefs(helpers) // for a worker of revision 3 and older
	}
	return prompt.HelperLines(helpers), nil
}

func helperBytes(files []protocol.HelperFile) int {
	n := 0
	for _, f := range files {
		n += len(f.Body)
	}
	return n
}

// existing lists what a project function must not suggest again.
func (d *Dispatcher) existing(ctx context.Context, t *flow.Tx, proj store.Project, list []agents.Agent, skills []store.ProjectSkill) (prompt.Existing, error) {
	e := prompt.Existing{Rules: strings.TrimSpace(proj.Instructions) != "", SetupScript: strings.TrimSpace(proj.SetupScript) != ""}
	for _, s := range skills {
		e.Skills = append(e.Skills, s.Name)
	}
	for _, a := range list {
		// a helper added here, or one that changes a built-in or farm helper of the same name
		if a.Kind == agents.KindHelper && (a.Source == agents.SourceProject || (a.Replaces == "" && a.Source != agents.SourceBuiltin)) {
			e.Helpers = append(e.Helpers, a.Name)
		}
	}
	files, err := t.Q.ListProjectFiles(ctx, proj.ID)
	if err != nil {
		return e, err
	}
	for _, f := range files {
		e.Files = append(e.Files, f.Path)
	}
	return e, nil
}

// promptInput gathers what the prompt of a step that runs an agent is made of:
// only what its component receives (a project function has no component).
func (d *Dispatcher) promptInput(ctx context.Context, t *flow.Tx, task store.Task, spec pipeline.Spec, step store.Step, c Candidate, comp agents.Agent) (prompt.Input, error) {
	in := prompt.Input{StepType: step.Type, Component: comp, Files: c.Files, StepPrompt: c.Spec.Prompt, Instructions: c.Project.Instructions,
		Title: task.Title, Description: task.Description, DoneWhen: task.DoneWhen, ProjectID: c.Project.ID,
		FactsInstructions: c.Project.FactsInstructions,
		HasScript:         strings.TrimSpace(c.Spec.Run) != "", NeedsBrowser: slices.Contains(c.Spec.Needs, protocol.CapBrowser)}
	var err error
	// what the user added when the task was started again: every step type reads it
	allNotes, err := t.Q.NotesOfTask(ctx, task.ID)
	if err != nil {
		return in, err
	}
	restarted := false
	for _, n := range allNotes {
		if n.Kind == "restart" {
			restarted = true
			if strings.TrimSpace(n.Body) != "" {
				in.Restarts = append(in.Restarts, n.Body)
			}
		}
	}
	if step.Type == pipeline.TypePlan || step.Type == pipeline.TypeAgent {
		notes := allNotes
		steps, err := t.Q.StepsOfTask(ctx, task.ID)
		if err != nil {
			return in, err
		}
		runs, err := t.Q.RunsOfTask(ctx, task.ID)
		if err != nil {
			return in, err
		}
		settled := settledSteps(steps, runs)
		for _, n := range notes {
			// a retry note belongs to the step that failed
			if n.Kind == "retry" && n.StepKey != step.Key {
				continue
			}
			if (n.Kind == "check_failed" || n.Kind == "review") && settled[n.StepKey] {
				continue
			}
			in.Notes = append(in.Notes, n)
		}
		if in.PreviousReport, _, err = t.Q.LatestStepReport(ctx, step.ID); err != nil {
			return in, err
		}
		if restarted && task.Action == "" {
			if err := d.workDone(ctx, t, task, steps, step, &in); err != nil {
				return in, err
			}
		}
	}
	if task.Action != "" {
		return in, nil
	}
	if comp.Receive(agents.ReceiveMemory) { // facts, then at most two summaries (round 2, spec 5.3)
		if in.Memory, err = t.Q.RelevantMemory(ctx, task.ProjectID, task.ID, task.Title+"\n"+task.Description+"\n"+task.DoneWhen); err != nil {
			return in, err
		}
	}
	if comp.Receive(agents.ReceivePlan) {
		if in.Plan, err = t.Q.PlanBefore(ctx, task.ID, step.Position); err != nil {
			return in, err
		}
	}
	if comp.Receive(agents.ReceiveReports) {
		reports, err := t.Q.ReportsBefore(ctx, task.ID, step.Position)
		if err != nil {
			return in, err
		}
		for _, r := range reports {
			in.Reports = append(in.Reports, prompt.StepReport{Name: r.Name, Text: r.Text})
		}
	}
	if comp.Receive(agents.ReceiveChecks) {
		if in.Checks, err = d.checkLines(ctx, t, task, spec); err != nil {
			return in, err
		}
	}
	if comp.Receive(agents.ReceiveDiff) && task.PatchPath != nil {
		b, err := d.F.ReadPatch(task)
		if err != nil {
			return in, err
		}
		if step.Type != pipeline.TypeCheck {
			in.Diff = string(b)
			return in, nil
		}
		for _, f := range flow.ParseDiff(b) { // a check gets the names only
			in.ChangedFiles = append(in.ChangedFiles, f.Path)
		}
	}
	return in, nil
}

// workDone fills "Work already done in this task" of a task that was started again: the
// files the changes so far touch, and the newest reports of the agent steps that come
// after this one (the earlier ones are in the prompt already).
func (d *Dispatcher) workDone(ctx context.Context, t *flow.Tx, task store.Task, steps []store.Step, step store.Step, in *prompt.Input) error {
	if task.PatchPath != nil {
		// a patch that cannot be read is left out here: the step that needs the diff says so
		if b, err := d.F.ReadPatch(task); err == nil {
			for _, f := range flow.ParseDiff(b) {
				in.WorkFiles = append(in.WorkFiles, f.Path)
			}
		}
	}
	for _, s := range steps {
		if s.Type != pipeline.TypeAgent || s.Position <= step.Position {
			continue
		}
		text, ok, err := t.Q.LatestStepReport(ctx, s.ID)
		if err != nil {
			return err
		}
		if ok {
			in.WorkReports = append(in.WorkReports, prompt.StepReport{Name: s.Name, Text: text})
		}
	}
	return nil
}

// settledSteps are the keys of the checks and reviews whose last verdict was good:
// their earlier remarks are done with, and no step must read them as open. A run
// that ended without a verdict (lost, stopped, an error) says nothing about them.
// A skipped one had nothing left to judge, so its remarks are about changes that are gone.
func settledSteps(steps []store.Step, runs []store.StepRun) map[string]bool {
	last := map[int64]string{}
	for _, r := range runs { // ordered by step, then attempt
		if r.Status == protocol.OutcomePassed || r.Status == protocol.OutcomeRejected {
			last[r.StepID] = r.Status
		}
	}
	out := map[string]bool{}
	for _, s := range steps {
		out[s.Key] = last[s.ID] == protocol.OutcomePassed || s.Status == dto.StepSkipped
	}
	return out
}

// checkLines are the "Check results" of a prompt. They read the outcome of each
// step's newest run, not the step's status: a test that only reports leaves its
// step passed, and the reviewer must not be told "passed" (amendment 6). A
// tester's line carries its remarks, cut to 2 KB.
func (d *Dispatcher) checkLines(ctx context.Context, t *flow.Tx, task store.Task, spec pipeline.Spec) ([]string, error) {
	steps, err := t.Q.StepsOfTask(ctx, task.ID)
	if err != nil {
		return nil, err
	}
	runs, err := t.Q.RunsOfTask(ctx, task.ID)
	if err != nil {
		return nil, err
	}
	newest := map[int64]store.StepRun{}
	for _, r := range runs { // ordered by step, then attempt
		newest[r.StepID] = r
	}
	var out []string
	for _, s := range steps {
		if s.Type != pipeline.TypeCheck || s.Status == dto.StepSkipped {
			continue
		}
		run, has := newest[s.ID]
		status := s.Status
		var rp *store.StepRun
		if has {
			rp = &run
		}
		if flow.FoundProblems(s, rp) {
			status = "found problems (it only reports)"
		}
		line := fmt.Sprintf("%s: %s", s.Name, status)
		if has && s.Position < len(spec.Steps) && spec.Steps[s.Position].RunsAgent() {
			remarks := ""
			if len(run.Review) > 0 {
				var rv protocol.Review
				if json.Unmarshal(run.Review, &rv) == nil {
					remarks = strings.TrimSpace(rv.Remarks)
				}
			}
			if remarks == "" && run.Message != nil && run.Status != protocol.OutcomePassed {
				remarks = strings.TrimSpace(*run.Message)
			}
			if remarks != "" {
				line += ". The tester wrote:\n" + cutRemarks(remarks)
			}
		}
		out = append(out, line)
	}
	return out, nil
}

func cutRemarks(s string) string {
	if len(s) <= prompt.MaxRemarksBytes {
		return s
	}
	s = s[:prompt.MaxRemarksBytes]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + " (cut here)"
}

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
