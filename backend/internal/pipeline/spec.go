// Package pipeline parses and validates pipeline YAML (spec section 4) and
// defines Spec, the JSON form used by the API and stored in tasks.pipeline.
// It is shared by the server and the dashboard DTOs and frozen after A.
package pipeline

import (
	"regexp"
	"strings"
)

// Step types.
const (
	TypePlan        = "plan"
	TypeAgent       = "agent"
	TypeCheck       = "check"
	TypeReviewer    = "reviewer"
	TypeApproval    = "approval"
	TypePullRequest = "pull_request"
)

// Types lists the valid step types in display order.
var Types = []string{TypePlan, TypeAgent, TypeCheck, TypeReviewer, TypeApproval, TypePullRequest}

// Node-lost policies.
const (
	NodeLostAsk   = "ask"
	NodeLostWait  = "wait"
	NodeLostRetry = "retry"
)

// NodeLostPolicies lists valid values for on_node_lost.
var NodeLostPolicies = []string{NodeLostAsk, NodeLostWait, NodeLostRetry}

// SlotsWholeWorker is Step.Slots for `slots: all`.
const SlotsWholeWorker = -1

// Limits.
const (
	MaxYAMLBytes = 64 << 10
	MaxLoops     = 10
	MaxSlots     = 64
	MaxSteps     = 40
	MaxNameLen   = 60
	MaxRunBytes  = 32 << 10
	MaxSkills    = 10
	MaxSubagents = 10
	// MaxWorkerNameLen is the longest Step.Worker or Step.Machine.
	MaxWorkerNameLen = 60
	// MaxDescriptionChars is the length of Spec.Description, which is one line.
	MaxDescriptionChars = 200
)

// MachineProfiles lists the profiles a step with a Machine may use ("" = opencode).
var MachineProfiles = []string{"opencode", "claude", "codex"}

// Efforts lists the valid values of Step.Effort (empty = the component's effort).
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// Values of Step.Asks: whether a plan or agent step may end with a question
// ("Needs you"). Empty = the component's value. The names are those of
// agents.AsksNever, AsksOnce and AsksUnlessPlanned.
const (
	AsksNever         = "never"
	AsksOnce          = "once"
	AsksUnlessPlanned = "unless_planned" // once, but not if a plan step ran before it
)

// AsksValues lists the valid values of Step.Asks.
var AsksValues = []string{AsksNever, AsksOnce, AsksUnlessPlanned}

var (
	// IDPattern is the rule for step ids.
	IDPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	// SecretNamePattern is the rule for secret names (also used by the API).
	SecretNamePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	needPattern       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	// ModelPattern is the rule for Step.Model.
	ModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,99}$`)
	// MachineModelPattern is the rule for Step.Model on a step with a Machine.
	MachineModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,127}$`)
	// SkillNamePattern is the rule for skill names (also used by the API).
	SkillNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
	// SubagentNamePattern is the rule for the names in Step.Component and
	// Step.Subagents (and for agent names in the Agents API). Whether a name
	// exists is checked by flow.AgentProblems, because that needs the database.
	SubagentNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
)

// OnFail is the loop-back rule of a check (on_fail) or reviewer (on_reject).
// Max counts returns to Goto: a check runs at most Max+1 times.
type OnFail struct {
	Goto string `json:"goto"`
	Max  int    `json:"max"`
}

// Step is one pipeline step in its JSON form. Slots is >= 1, or -1 for the
// whole worker; 0 means "not set" (1) in a wanted Spec, and in a Spec that Read
// or ApplySpec gives that the text has a number below 1. On a reviewer, OnFail holds the normalised on_reject.
type Step struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// Component is the name of the agent that runs the step (round 3). "" is the
	// built-in component of the step type (agents.ComponentFor).
	Component string `json:"component"`

	Name    string `json:"name"`
	Profile string `json:"profile"`
	// Worker (machine steps): the name of the worker that runs this step. ""
	// = the task's choice; set = wins over the task's worker. Any step type.
	// Whether the name exists is checked at task start (flow), not here.
	Worker string `json:"worker"`
	// Machine: the name of a model machine (an LLM node) whose model runs this
	// step. Only for steps that run an agent. With it Model is required
	// (MachineModelPattern), Profile is "", opencode, claude or codex ("" =
	// opencode), Subagents is empty and Effort is empty (the server's choice) or a level the machine's model takes. Existence is checked at task start.
	Machine string   `json:"machine"`
	Prompt  string   `json:"prompt"`
	Run     string   `json:"run"`
	Slots   int      `json:"slots"`
	Needs   []string `json:"needs"`
	Secrets []string `json:"secrets"`
	OnFail  *OnFail  `json:"on_fail"`
	// Round 1 (steps that run an agent: plan, agent, reviewer, and since round
	// 2 a check with a prompt). Empty Model/Effort = the component's.
	// Skills are project skill names; Subagents are helper names (at most
	// MaxSubagents, SubagentNamePattern).
	Model  string `json:"model"`
	Effort string `json:"effort"`
	// Asks (plan and agent steps): "" = the component's value; never, once or
	// unless_planned decides for this step whether it may stop with a question.
	Asks      string   `json:"asks"`
	Skills    []string `json:"skills"`
	Subagents []string `json:"subagents"`
	// Blocking (round 2, check steps): false = the step only reports, the task
	// goes on. Normalize sets nil to true, so API and stored JSON always carry
	// a boolean; a copy stored before round 2 has none, which means true.
	Blocking *bool `json:"blocking"`
	// Browser (steps that run an agent): nil = the step gets the browser of
	// its worker when it has one; false = it never does. true is the same as
	// nil, so Normalize clears it and stored JSON never carries it.
	Browser *bool `json:"browser,omitempty"`
}

// UsesBrowser reports whether the step may get the browser of its worker (a
// missing value means yes).
func (s Step) UsesBrowser() bool { return s.Browser == nil || *s.Browser }

// IsBlocking reports whether a failed check stops the task (a missing value
// means true).
func (s Step) IsBlocking() bool { return s.Blocking == nil || *s.Blocking }

// RunsAgent reports whether the step starts an agent: plan, agent, reviewer, or
// a check whose prompt is not blank. Every place that asks "is this an agent
// step" for prompts, models, skills, helpers or profiles uses it.
func (s Step) RunsAgent() bool {
	switch s.Type {
	case TypePlan, TypeAgent, TypeReviewer:
		return true
	case TypeCheck:
		return strings.TrimSpace(s.Prompt) != ""
	}
	return false
}

// Spec is the JSON form of a pipeline. Description is one line that says what
// the pipeline does ("" = none). OnNodeLost "" means "not set here: use the
// task's or project's policy".
type Spec struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	OnNodeLost  string `json:"on_node_lost"`
	Steps       []Step `json:"steps"`
}

// DefaultName is the display name used when a step has none.
func DefaultName(stepType string) string {
	switch stepType {
	case TypePlan:
		return "Plan"
	case TypeAgent:
		return "Code"
	case TypeCheck:
		return "Tests"
	case TypeReviewer:
		return "Review"
	case TypeApproval:
		return "Approve"
	case TypePullRequest:
		return "Pull request"
	}
	return stepType
}

// Index returns the position of the step with the id, or -1.
func (s Spec) Index(id string) int {
	for i, st := range s.Steps {
		if st.ID == id {
			return i
		}
	}
	return -1
}

// Normalize returns a deep copy with defaults filled in: display names,
// slots 0 -> 1, nil slices -> empty. It never fails.
func (s Spec) Normalize() Spec {
	out := Spec{Name: s.Name, Description: s.Description, OnNodeLost: s.OnNodeLost, Steps: make([]Step, len(s.Steps))}
	for i, st := range s.Steps {
		c := st
		if c.Name == "" {
			c.Name = DefaultName(c.Type)
		}
		if c.Slots == 0 {
			c.Slots = 1
		}
		c.Needs = append([]string{}, st.Needs...)
		c.Secrets = append([]string{}, st.Secrets...)
		c.Skills = append([]string{}, st.Skills...)
		c.Subagents = append([]string{}, st.Subagents...)
		b := st.IsBlocking()
		c.Blocking = &b
		c.Browser = nil
		if st.Browser != nil && !*st.Browser {
			f := false
			c.Browser = &f
		}
		if st.OnFail != nil {
			o := *st.OnFail
			c.OnFail = &o
		}
		out.Steps[i] = c
	}
	return out
}

// Error is a validation problem. Line is 1-based; 0 means no position (a Spec
// that did not come from YAML). Step is the id of the step and Field the YAML
// key the problem belongs to, so a form can show it in the right place. For a
// problem of the whole pipeline Step is "" and Field is "", or the top-level
// key ("name", "description", "on_node_lost") when there is one to blame.
type Error struct {
	Line    int    `json:"line"`
	Step    string `json:"step"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e Error) Error() string { return e.Message }

// Seed pipelines created at first start (spec section 4).
type Seed struct {
	Name string
	YAML string
}

// Seed texts as shipped before round 1. The migration 0003 compares pipelines
// in the database with these two exactly; do not edit them.
const (
	OldDefaultYAML = `name: Default
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, slots: 2, on_fail: {goto: code, max: 3}}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`
	OldQuickFixYAML = `name: Quick fix
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, slots: 2, on_fail: {goto: code, max: 3}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`
)

// Seed texts of round 1, one line per step. The migration 0003 writes them and
// the migration 0004 compares pipelines in the database with them exactly; do
// not edit them.
const (
	Round1DefaultYAML = `name: Default
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`
	Round1QuickFixYAML = `name: Quick fix
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`
	Round1PlanFirstYAML = `name: Plan first
on_node_lost: ask
steps:
  - {id: plan, type: plan, profile: claude, subagents: [researcher, adviser]}
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`
)

// Seed texts of round 2, one field per line. The migration 0005 compares
// pipelines in the database with them exactly; do not edit them.
const (
	Round2DefaultYAML = `name: Default
on_node_lost: ask
steps:
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: review
    type: reviewer
    profile: claude
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: pr
    type: pull_request
`
	Round2QuickFixYAML = `name: Quick fix
on_node_lost: ask
steps:
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: approve
    type: approval
  - id: pr
    type: pull_request
`
	Round2PlanFirstYAML = `name: Plan first
on_node_lost: ask
steps:
  - id: plan
    type: plan
    profile: claude
    subagents: [researcher, adviser]
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: review
    type: reviewer
    profile: claude
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: pr
    type: pull_request
`
)

// There is no check step in the built-in pipelines: the agent finds and runs
// the project's local checks itself (round 1, spec 4.1). One field per line, so
// the lines of a step are easy to read and to highlight on the Pipelines page.
const defaultYAML = `name: Default
description: Code, an independent review, your approval, then a pull request.
on_node_lost: ask
steps:
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: review
    type: reviewer
    profile: claude
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: pr
    type: pull_request
`

const quickFixYAML = `name: Quick fix
description: Code, your approval, then a pull request. No review.
on_node_lost: ask
steps:
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: approve
    type: approval
  - id: pr
    type: pull_request
`

const planFirstYAML = `name: Plan first
description: A plan with questions first, then code, review, your approval and a pull request.
on_node_lost: ask
steps:
  - id: plan
    type: plan
    profile: claude
    subagents: [researcher, adviser]
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: review
    type: reviewer
    profile: claude
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: pr
    type: pull_request
`

// researchYAML is the built-in pipeline that is not about code: one agent step
// whose result is a report (round 3, spec 4.1).
const researchYAML = `name: Research
description: Answers a question with a written report. Nothing is changed or pushed.
on_node_lost: ask
steps:
  - id: research
    type: agent
    name: Research
    component: analyst
    profile: claude
    subagents: [researcher, adviser]
`

// Seeds returns the pipelines inserted at the first server start, in the order
// Default, Quick fix, Plan first, Research. The migration 0005 holds the same
// texts for farms that exist already.
func Seeds() []Seed {
	return []Seed{{"Default", defaultYAML}, {"Quick fix", quickFixYAML}, {"Plan first", planFirstYAML}, {"Research", researchYAML}}
}
