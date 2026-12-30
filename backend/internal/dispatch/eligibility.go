// Package dispatch decides which queued step a worker may take (spec 5.2).
// Eligibility is one pure function shared by the claim, the New task preview
// and the "why is this queued" text.
package dispatch

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// WorkerView is a worker with its parsed reports and current load.
type WorkerView struct {
	W           store.Worker
	Info        store.WorkerInfo
	HB          protocol.HeartbeatRequest
	Problems    []store.ProblemRec
	Used        int            // slots held by running and lost steps
	ProfileUsed map[string]int // running steps per profile
	Live        bool
}

// Total is the worker's effective slot count: the number set on the dashboard
// or taken from its first hello, 1 if neither exists yet (COALESCE(slots, 1)).
func (v WorkerView) Total() int { return v.W.EffectiveSlots() }

// UpdateRequired is true for a worker that has said hello but runs an older
// farm-node (protocol revision below protocol.MinRevision). It gets no new steps;
// a step it already runs finishes normally. A worker that only registered and
// has not said hello yet is not flagged: register does not set HelloAt.
func (v WorkerView) UpdateRequired() bool {
	return !v.Info.HelloAt.IsZero() && v.Info.Revision < protocol.MinRevision
}

// minRevision is the protocol revision a worker needs to run the step correctly.
// A revision 2 worker would run a check with a prompt as its
// script alone (and report success) and would mount the workspace of a project
// function writable. Only a revision 4 worker knows file rights other than the
// usual ones of the step type: an older one drops the question of a read-only agent
// step and sends a patch where none is kept. Every other step runs anywhere.
func minRevision(c Candidate, workerID int64) int {
	switch {
	case c.Services.UsesSecrets(c.Project.ID, workerID, c.Spec, c.Task.Action):
		return protocol.RevisionServiceSecrets
	case c.Services.Wanted(c.Project.ID, c.Spec, c.Task.Action):
		return protocol.RevisionServices
	case c.Spec.Machine != "" && c.Spec.Effort != "":
		return protocol.RevisionMachineEffort
	case c.Spec.Machine != "":
		return protocol.RevisionMachine
	case c.Task.Action != "":
		return protocol.RevisionTesters
	case c.Files != "" && c.Files != agents.UsualFiles(c.Spec.Type):
		return revisionFiles
	case c.Spec.Type == pipeline.TypeCheck && strings.TrimSpace(c.Spec.Prompt) != "":
		return protocol.RevisionTesters
	}
	return protocol.MinRevision
}

// revisionFiles is the first revision that follows Assignment.Workspace and writes
// Assignment.HelperFiles.
const revisionFiles = 4

// stepNeedsUpdate is true for a worker that has said hello and is too old for
// this step. A worker that has not said hello is not flagged (see
// UpdateRequired).
func stepNeedsUpdate(v WorkerView, c Candidate) bool {
	need := minRevision(c, v.W.ID)
	if localEffort(v, c.Spec) != "" {
		need = max(need, protocol.RevisionLocalEffort)
	}
	return !v.Info.HelloAt.IsZero() && v.Info.Revision < need
}

// localEffort is the effort of a step that runs on a local profile of this worker, ""
// for every other step. Only the step's own effort counts: a component's is meant for
// the models of Claude and Codex.
func localEffort(v WorkerView, sp pipeline.Step) string {
	if sp.Machine != "" || !sp.RunsAgent() {
		return ""
	}
	if p := v.Profile(sp.Profile); p == nil || !p.Local {
		return ""
	}
	return sp.Effort
}

// Paused is true for a dashboard pause and a machine-side pause or drain.
func (v WorkerView) Paused() bool {
	return v.W.Paused || v.W.State == protocol.StatePaused || v.W.State == protocol.StateDraining
}

// Blocking reports a problem that stops all work.
func (v WorkerView) Blocking() bool {
	for _, p := range v.Problems {
		if p.Blocking {
			return true
		}
	}
	return false
}

// Profile finds a profile by name.
func (v WorkerView) Profile(name string) *protocol.Profile {
	for i := range v.Info.Profiles {
		if v.Info.Profiles[i].Name == name {
			return &v.Info.Profiles[i]
		}
	}
	return nil
}

// Views loads every live-key worker with its load, for the dispatcher and the
// dashboard.
func Views(ctx context.Context, q store.Q, now time.Time, lease time.Duration) ([]WorkerView, error) {
	ws, err := q.ListWorkers(ctx)
	if err != nil {
		return nil, err
	}
	running, err := q.RunningOnWorkers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]WorkerView, len(ws))
	idx := map[int64]int{}
	for i, w := range ws {
		info := store.ParseInfo(w.Info)
		out[i] = WorkerView{
			W: w, Info: info, HB: store.ParseHeartbeat(w.Heartbeat), Problems: store.ParseProblems(w.Problems),
			ProfileUsed: map[string]int{},
			Live:        w.RevokedAt == nil && w.LastSeenAt != nil && now.Sub(*w.LastSeenAt) < lease,
		}
		idx[w.ID] = i
	}
	for _, r := range running {
		i, ok := idx[r.WorkerID]
		if !ok {
			continue
		}
		out[i].Used += ResolveSlots(r.Slots, out[i].Total())
		if sp := StepSpec(r.Pipeline, r.Key); sp != nil && sp.Profile != "" {
			out[i].ProfileUsed[sp.Profile]++
		}
	}
	return out, nil
}

// ResolveSlots turns the stored -1 (whole worker) into the worker's total.
func ResolveSlots(slots, total int) int {
	if slots == pipeline.SlotsWholeWorker {
		return max(total, 1)
	}
	return slots
}

// StepSpec finds a step's pipeline definition in a task's pipeline copy.
func StepSpec(pipelineJSON []byte, key string) *pipeline.Step {
	spec, err := flow.SpecOf(store.Task{Pipeline: pipelineJSON})
	if err != nil {
		return nil
	}
	if i := spec.Index(key); i >= 0 {
		return &spec.Steps[i]
	}
	return nil
}

// Candidate is a queued step with what eligibility needs to know.
type Candidate struct {
	Step          store.Step
	Task          store.Task
	Spec          pipeline.Step
	Project       store.Project
	Allowed       []int64 // project workers when !AllWorkers
	RepoURL       string
	StartedActive int // started tasks of the project that are queued or running
	// Files is what the step may do with the files (StepFiles).
	Files string
	// Machines and PipelineMachines are for a step with a Machine: every model
	// machine, and the names the task's whole pipeline uses (the hold takes all).
	Machines         *Machines
	PipelineMachines []string
	// Services are the services of every owner (LoadServices); nil = none.
	Services *Services
}

// StepFiles is what a step may do with the files: the value of its component in
// the project's resolved agents, or the usual one of the step type when the
// component is missing or the step has none. action is the task's project function
// ("" = a normal task), which only reads.
func StepFiles(list []agents.Agent, action string, st pipeline.Step) string {
	if action != "" {
		return agents.FilesRead
	}
	return agents.FilesOf(list)(st)
}

// Eligibility returns the dispatch code for a worker and a step (spec 5.2).
// reservedByOther says another live worker holds the step's reservation.
func Eligibility(v WorkerView, c Candidate, reservedByOther bool, now time.Time) string {
	switch {
	case !v.Live:
		return dto.EligOffline
	case v.Paused():
		return dto.EligPaused
	case v.UpdateRequired():
		return dto.EligUpdateRequired
	case v.Blocking():
		return dto.EligNeedsAttention
	}
	if !c.Project.AllWorkers && !slices.Contains(c.Allowed, v.W.ID) {
		return dto.EligNotAllowed
	}
	// the worker of the step wins over the task's
	if c.Spec.Worker != "" {
		if c.Spec.Worker != v.W.Name {
			return dto.EligNotSelected
		}
	} else if c.Task.WorkerID != nil && *c.Task.WorkerID != v.W.ID {
		return dto.EligNotSelected
	}
	if stepNeedsUpdate(v, c) {
		return dto.EligUpdateRequired
	}
	// a service the project needs is not on this worker: the step waits
	if _, problem := c.Services.For(c.Project.ID, v.W.ID, c.Spec, c.Task.Action, StepSecrets(c.Task, c.Project, c.Spec, c.Files)); problem != "" {
		return dto.EligMissingService
	}
	needs := c.Spec.Needs
	if strings.HasPrefix(c.RepoURL, "file://") {
		needs = append(slices.Clone(needs), protocol.CapLocalRepos)
	}
	for _, n := range needs {
		if !slices.Contains(v.Info.Capabilities, n) {
			return dto.EligMissingCapability
		}
	}
	var prof *protocol.Profile
	// a step on a model machine needs no profile on the worker: the farm sends the model
	if c.Spec.Profile != "" && c.Spec.Machine == "" {
		if prof = v.Profile(c.Spec.Profile); prof == nil {
			return dto.EligNoProfile
		}
		switch prof.Status {
		case protocol.ProfileSignInRequired:
			return dto.EligSignInRequired
		case protocol.ProfileUnreachable:
			return dto.EligUnreachable
		case protocol.ProfileModelMissing:
			return dto.EligModelMissing
		case protocol.ProfileLimitReached:
			if at, ok := v.Info.AvailableAt[prof.Name]; !ok || at.After(now) {
				return dto.EligLimitReached
			}
		}
	}
	need := ResolveSlots(c.Step.Slots, v.Total())
	if v.Total() < 1 || need > v.Total() {
		return dto.EligTooSmall
	}
	if c.Task.StartedAt == nil && c.StartedActive >= c.Project.MaxTasks {
		return dto.EligProjectLimit
	}
	if prof != nil && prof.MaxConcurrent > 0 && v.ProfileUsed[prof.Name] >= prof.MaxConcurrent {
		return dto.EligProfileBusy
	}
	free := v.Total() - v.Used
	fits := free >= need
	if c.Step.Slots == pipeline.SlotsWholeWorker {
		fits = v.Used == 0
	}
	switch {
	case fits:
		if c.Spec.Machine != "" {
			return MachineCode(c, now).Code
		}
		return dto.EligOK
	case reservedByOther:
		return dto.EligReserved
	}
	return dto.EligBusy
}

// EligibilityOnline is Eligibility for a worker that is offline as if it were back,
// with nothing running: whether waiting for it makes sense at all.
func EligibilityOnline(v WorkerView, c Candidate, now time.Time) string {
	v.Live, v.Used, v.ProfileUsed, v.Problems = true, 0, nil, nil
	return Eligibility(v, c, false, now)
}

// Explain is Text with the details a person needs: the numbers behind
// too_small and the blocking problem behind needs_attention (spec 5.9, 5.12).
func Explain(v WorkerView, c Candidate, code string) string {
	name := v.W.Name
	switch code {
	case dto.EligTooSmall:
		step := c.Spec.Name
		if step == "" {
			step = c.Step.Key
		}
		return fmt.Sprintf("Step %s needs %d slots, %s has %d. Change slots on the worker's page or in the step.",
			step, ResolveSlots(c.Step.Slots, v.Total()), name, v.Total())
	case dto.EligNeedsAttention:
		for _, p := range v.Problems {
			if p.Blocking && strings.TrimSpace(p.Message) != "" {
				return name + " needs attention: " + strings.TrimSpace(p.Message)
			}
		}
	case dto.EligLimitReached:
		if t := LimitText(v, c.Spec.Profile, c.Spec.Model); t != "" {
			return t
		}
	case dto.EligUpdateRequired:
		if stepNeedsUpdate(v, c) && !v.UpdateRequired() { // a worker that is only too old for this step
			return StepUpdateText(name)
		}
	case dto.EligMissingService:
		if _, problem := c.Services.For(c.Project.ID, v.W.ID, c.Spec, c.Task.Action, StepSecrets(c.Task, c.Project, c.Spec, c.Files)); problem != "" {
			return problem
		}
	case dto.EligNotSelected:
		if c.Spec.Worker != "" {
			return "This step runs on " + c.Spec.Worker
		}
	case dto.EligMachineOffline, dto.EligMachineBusy, dto.EligModelLoading, dto.EligModelUnavailable:
		if r := MachineCode(c, c.Machines.Now()); r.Code == code && r.Text != "" {
			return r.Text
		}
	case dto.EligMissingCapability:
		if slices.Contains(c.Spec.Needs, protocol.CapBrowser) && !slices.Contains(v.Info.Capabilities, protocol.CapBrowser) {
			return name + " has no browser. Run on it: farm-node setup --browser"
		}
	}
	return Text(code, name)
}

// Where a person turns on usage credits at the provider. Both addresses are on the
// providers' own help pages (Claude: support.claude.com, how usage and length limits
// work; Codex: developers.openai.com/codex/pricing). The farm buys nothing.
const (
	ClaudeUsageURL = "https://claude.ai/settings/usage"
	CodexUsageURL  = "https://chatgpt.com/codex/settings/usage"
)

// LimitText says which sign-in on a worker reached which usage limit and when it
// resets, as far as the worker told: the window that is used up comes from its limit
// numbers. model is the model the step runs on: a window of one model family is named
// only when it applies to it. A reset time is written only when a used-up window says it;
// otherwise (Codex reports no window, or the worker guessed 60 minutes) the text gives the
// time the worker looks again, which is not the same thing. When the weekly window is the
// one that is used up, it adds that usage credits can be turned on in the provider
// account. "" for a profile that is not known.
func LimitText(v WorkerView, profile, model string) string {
	prof := v.Profile(profile)
	if prof == nil {
		return ""
	}
	program, url := prof.Harness, ""
	switch prof.Harness {
	case protocol.HarnessClaude:
		program, url = "Claude", ClaudeUsageURL
	case protocol.HarnessCodex:
		program, url = "Codex", CodexUsageURL
	}
	var names []string
	weekly := false
	var resets time.Time // when the used-up windows end, as the agent said it
	if prof.Limits != nil {
		for _, w := range prof.Limits.Windows {
			if w.Status != protocol.LimitRejected {
				continue
			}
			if w.Kind == protocol.LimitWeeklyModel && (model == "" || w.Label == "" || !strings.Contains(strings.ToLower(model), strings.ToLower(w.Label))) {
				continue // another model family's week does not hold this step back
			}
			if w.ResetsInS != nil && !v.Info.HelloAt.IsZero() {
				if t := v.Info.HelloAt.Add(time.Duration(*w.ResetsInS) * time.Second); t.After(resets) {
					resets = t
				}
			}
			switch w.Kind {
			case protocol.LimitSession:
				names = append(names, "session")
			case protocol.LimitWeekly:
				names, weekly = append(names, "weekly"), true
			case protocol.LimitWeeklyModel:
				names, weekly = append(names, strings.TrimSpace("weekly "+w.Label)), true
			default:
				names = append(names, strings.TrimSpace(w.Label))
			}
		}
	}
	which := "usage limit"
	if len(names) > 0 {
		which = strings.Join(names, " and ") + " limit"
	}
	text := program + " on " + v.W.Name + " reached its " + which + "."
	next, hasNext := v.Info.AvailableAt[profile]
	switch {
	case !resets.IsZero():
		text += " It resets " + resets.UTC().Format("Mon 2 Jan, 15:04") + " UTC."
	case hasNext:
		text += " The worker checks again at " + next.UTC().Format("Mon 2 Jan, 15:04") + " UTC."
	}
	if weekly && url != "" {
		text += " You can turn on usage credits in your provider account (" + url + ")."
	}
	return text
}

// UpdateRequiredText is shown for a worker that runs an older farm-node.
const UpdateRequiredText = "Update this worker: it runs an older farm-node and gets no new tasks."

// StepUpdateText is shown when a worker is too old for one step only (a test
// with a prompt, a project function, a step with special file rights). The dispatcher does not know the
// farm's public address, so the command is on the worker's page.
func StepUpdateText(worker string) string {
	return worker + " must be updated to run this step. The command is on the worker's page."
}

// Text is the plain-language form of a code, for the preview and queue text.
func Text(code, worker string) string {
	switch code {
	case dto.EligOK:
		return "Free now"
	case dto.EligOffline:
		return worker + " is offline"
	case dto.EligPaused:
		return worker + " is paused"
	case dto.EligNotAllowed:
		return "This project does not use " + worker
	case dto.EligNotSelected:
		return "Another worker was chosen for this task"
	case dto.EligMissingCapability:
		return worker + " lacks something this step needs"
	case dto.EligNoProfile:
		return worker + " has no agent for this step"
	case dto.EligSignInRequired:
		return "The agent needs signing in on " + worker
	case dto.EligUnreachable:
		return "The local model does not answer on " + worker
	case dto.EligModelMissing:
		return "The local model is not loaded on " + worker
	case dto.EligLimitReached:
		return "The agent reached its usage limit on " + worker
	case dto.EligTooSmall:
		return worker + " has too few slots for this step"
	case dto.EligNeedsAttention:
		return worker + " needs attention"
	case dto.EligUpdateRequired:
		return UpdateRequiredText
	case dto.EligMissingService:
		return worker + " lacks a service this project needs"
	case dto.EligBusy:
		return worker + " is busy"
	case dto.EligReserved:
		return worker + " is saving room for a larger step"
	case dto.EligProjectLimit:
		return "The project already runs its maximum number of tasks"
	case dto.EligProfileBusy:
		return "The agent is busy on " + worker
	}
	return fmt.Sprintf("%s: %s", worker, code)
}

// StepWorkerNote says why a step pinned to a worker cannot start although it waits:
// the worker is gone, or the project does not use it. "" when it can.
func StepWorkerNote(views []WorkerView, c Candidate) string {
	if c.Spec.Worker == "" {
		return ""
	}
	for _, v := range views {
		if v.W.Name != c.Spec.Worker {
			continue
		}
		if !c.Project.AllWorkers && !slices.Contains(c.Allowed, v.W.ID) {
			return ", but this project does not use it. Allow it in the project settings or change the step"
		}
		return ""
	}
	return ", which no longer exists. Change the step or add a worker with that name"
}
