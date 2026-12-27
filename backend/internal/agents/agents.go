// Package agents holds the built-in components and helpers and resolves them
// against the rows of the `agents` table. It also writes
// and reads the agent files (md.go).
//
// A component is the main agent of a step (Planner, Coder, Reviewer, Tester,
// Analyst, or one the user adds). A helper is a subagent a component may call
// (Researcher, Adviser, or one the user adds). The built-in ones live here, in
// code; a row changes some fields of one of them or adds an agent. Every field a
// row leaves empty comes from the level below: the project's row, then the
// farm's row, then the built-in agent, then the usual value of the step type. So
// an untouched field improves with every farm release and "Reset" is a delete.
package agents

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"agent-farm/internal/catalog"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// Kinds and sources.
const (
	KindComponent = "component"
	KindHelper    = "helper"

	SourceBuiltin = "builtin"
	SourceFarm    = "farm"
	SourceProject = "project"
)

// Names of the built-in components.
const (
	Planner  = "planner"
	Coder    = "coder"
	Reviewer = "reviewer"
	Tester   = "tester"
	Analyst  = "analyst"
)

// Names of the built-in helpers.
const (
	Researcher = "researcher"
	Adviser    = "adviser"
)

// Values of Agent.Files: what a component may do with the workspace.
const (
	FilesRead    = protocol.WorkspaceRead    // cannot change files
	FilesScratch = protocol.WorkspaceScratch // may change files while it works, nothing is kept
	FilesKeep    = protocol.WorkspaceKeep    // its changes are the result; only for step type agent
)

// FilesValues lists the valid values of Agent.Files.
var FilesValues = []string{FilesRead, FilesScratch, FilesKeep}

// Values of Agent.Asks: whether a component may end its step with a question.
const (
	AsksNever         = "never"
	AsksOnce          = "once"
	AsksUnlessPlanned = "unless_planned" // once, but not if a plan step ran before it
)

// AsksValues lists the valid values of Agent.Asks.
var AsksValues = []string{AsksNever, AsksOnce, AsksUnlessPlanned}

// Values of Agent.Receives.
const (
	ReceiveRules   = "rules"
	ReceiveMemory  = "memory"
	ReceivePlan    = "plan"
	ReceiveReports = "reports"
	ReceiveDiff    = "diff"
	ReceiveChecks  = "checks"
)

// ReceiveKeys lists the valid entries of Agent.Receives, in the order they are
// kept in.
var ReceiveKeys = []string{ReceiveRules, ReceiveMemory, ReceivePlan, ReceiveReports, ReceiveDiff, ReceiveChecks}

// StepTypes lists what a component can work as.
var StepTypes = []string{pipeline.TypePlan, pipeline.TypeAgent, pipeline.TypeReviewer, pipeline.TypeCheck}

// HelperTools are the tools a helper may be limited to.
var HelperTools = []string{"Read", "Grep", "Glob", "WebFetch", "WebSearch", "Bash", "Edit", "Write"}

// Limits.
const (
	MaxInstructionsBytes = 16 << 10
	MaxDescriptionChars  = 300
	MaxTitleChars        = 60
	MaxAddedPerScope     = 50 // added agents per farm and per project
)

// NamePattern is the rule for an agent's name (the same as for the names in a
// pipeline step).
var NamePattern = pipeline.SubagentNamePattern

// reservedNames are pages of the dashboard under /agents/.
var reservedNames = []string{"new", "texts"}

// Agent is a component or helper as the farm uses it.
type Agent struct {
	Name, Title string
	Kind        string // component | helper
	StepType    string // components: what it works as (plan, agent, reviewer, check)
	Description string
	// Model and Effort are for Claude, CodexModel and CodexEffort for Codex. They
	// are never empty after Resolve.
	Model, Effort           string
	CodexModel, CodexEffort string
	Tools                   []string // helpers; empty = every tool the step has
	Files                   string   // components: read | scratch | keep
	Receives                []string // components: subset of ReceiveKeys, in that order
	Asks                    string   // components: never | once | unless_planned
	Instructions            string

	Source       string   // builtin | farm | project
	Replaces     string   // "" | builtin | farm: what a reset returns to
	Changed      []string // the fields that differ from what a reset returns to
	Off          bool     // switched off in this project
	SourcePath   string
	SourceTaskID *int64
	UpdatedAt    *time.Time
}

// ModelFor returns the agent's model and effort for a program; ("", "") for a
// program without models.
func (a Agent) ModelFor(harness string) (model, effort string) {
	switch harness {
	case protocol.HarnessClaude:
		return a.Model, a.Effort
	case protocol.HarnessCodex:
		return a.CodexModel, a.CodexEffort
	}
	return "", ""
}

// Receive reports whether the component's prompt contains the part.
func (a Agent) Receive(key string) bool { return slices.Contains(a.Receives, key) }

// IsBuiltin reports whether name is one of the built-in agents. They can be
// changed and reset, but not deleted.
func IsBuiltin(name string) bool {
	return slices.ContainsFunc(builtins, func(a Agent) bool { return a.Name == name })
}

// ValidName reports whether name may be given to an agent the user adds: the
// pattern, not a built-in component and not a reserved word. (The name of a
// built-in helper is valid: a row with it changes that helper.)
func ValidName(name string) bool {
	if b, ok := Builtin(name); ok && b.Kind == KindComponent {
		return false
	}
	return NamePattern.MatchString(name) && !slices.Contains(reservedNames, name)
}

// ValidTools reports whether tools is a subset of HelperTools without
// duplicates. An empty list is valid: it means every tool the step has.
func ValidTools(tools []string) bool {
	for i, t := range tools {
		if !slices.Contains(HelperTools, t) || slices.Contains(tools[:i], t) {
			return false
		}
	}
	return true
}

// ComponentFor maps a step type to the built-in component that runs it when the
// step names none: plan to planner, agent to coder, reviewer to reviewer, check
// to tester. Other types have none ("").
func ComponentFor(stepType string) string {
	switch stepType {
	case pipeline.TypePlan:
		return Planner
	case pipeline.TypeAgent:
		return Coder
	case pipeline.TypeReviewer:
		return Reviewer
	case pipeline.TypeCheck:
		return Tester
	}
	return ""
}

// ComponentName is the name of the component of a step: the one it names, else
// the built-in one of its type; "" for a step that runs no agent.
func ComponentName(st pipeline.Step) string {
	if !st.RunsAgent() {
		return ""
	}
	if st.Component != "" {
		return st.Component
	}
	return ComponentFor(st.Type)
}

// ForStep returns the component of a step from a resolved list. false means the
// step runs no agent, or the component does not exist, is a helper, or works as
// another step type. A component that is switched off is returned: the switch
// matters only when a task is created.
func ForStep(list []Agent, st pipeline.Step) (Agent, bool) {
	name := ComponentName(st)
	if name == "" {
		return Agent{}, false
	}
	a, ok := Find(list, name)
	if !ok || a.Kind != KindComponent || a.StepType != st.Type {
		return Agent{}, false
	}
	return a, true
}

// FilesOf returns the file rights of steps for pipeline.Warnings: those of the
// step's component in a resolved list, else the usual value of the step type.
func FilesOf(list []Agent) func(pipeline.Step) string {
	return func(st pipeline.Step) string {
		if a, ok := ForStep(list, st); ok {
			return a.Files
		}
		return UsualFiles(st.Type)
	}
}

// UsualFiles is the Files value of a step type when nothing says otherwise; ""
// for a type that runs no component.
func UsualFiles(stepType string) string {
	switch stepType {
	case pipeline.TypePlan, pipeline.TypeReviewer:
		return FilesRead
	case pipeline.TypeAgent:
		return FilesKeep
	case pipeline.TypeCheck:
		return FilesScratch
	}
	return ""
}

// UsualReceives is the Receives value of a step type when nothing says
// otherwise. The result is a copy, never nil.
func UsualReceives(stepType string) []string {
	switch stepType {
	case pipeline.TypePlan:
		return []string{ReceiveRules, ReceiveMemory, ReceiveReports}
	case pipeline.TypeAgent:
		return []string{ReceiveRules, ReceiveMemory, ReceivePlan, ReceiveReports}
	case pipeline.TypeReviewer:
		return []string{ReceiveRules, ReceiveReports, ReceiveDiff, ReceiveChecks}
	case pipeline.TypeCheck:
		return []string{ReceiveRules, ReceiveMemory, ReceiveDiff}
	}
	return []string{}
}

// UsualAsks is the Asks value of a step type when nothing says otherwise: no
// component stops with a question unless its own settings, or the step, say so.
func UsualAsks(stepType string) string {
	switch stepType {
	case pipeline.TypePlan, pipeline.TypeAgent, pipeline.TypeReviewer, pipeline.TypeCheck:
		return AsksNever
	}
	return ""
}

// AsksFor is what decides whether a step may end with a question: the step's own
// asks, else its component's.
func AsksFor(comp Agent, st pipeline.Step) string {
	if st.Asks != "" {
		return st.Asks
	}
	return comp.Asks
}

// CanAsk reports whether a component that works as this step type may ask at all.
func CanAsk(stepType string) bool {
	return stepType == pipeline.TypePlan || stepType == pipeline.TypeAgent
}

// Builtins returns the built-in agents in display order, complete. The result
// is a copy.
func Builtins() []Agent {
	out := make([]Agent, len(builtins))
	for i, a := range builtins {
		out[i] = Complete(a, nil)
		out[i].Source = SourceBuiltin
	}
	return out
}

// Builtin returns one built-in agent by name.
func Builtin(name string) (Agent, bool) {
	for _, a := range builtins {
		if a.Name == name {
			a = Complete(a, nil)
			a.Source = SourceBuiltin
			return a, true
		}
	}
	return Agent{}, false
}

// Complete fills in every missing value of a (the zero value; Receives: nil)
// from the level below, or, when below is nil or another kind of agent, from the
// usual values: the farm's default models, and the values of the step type. The
// step type of an agent that has a level below is always the one below. Tools
// are never inherited: an empty list means every tool. The result shares no
// slices with its inputs; its lists are never nil.
func Complete(a Agent, below *Agent) Agent {
	if a.Kind == "" {
		a.Kind = KindHelper
		if below != nil {
			a.Kind = below.Kind
		}
	}
	if below != nil && below.Kind == a.Kind {
		a.StepType = below.StepType
		a.Title = first(a.Title, below.Title)
		a.Description = first(a.Description, below.Description)
		a.Model = first(a.Model, below.Model)
		a.Effort = effortOver(a.Model, a.Effort, below.Effort)
		a.CodexModel = first(a.CodexModel, below.CodexModel)
		a.CodexEffort = effortOver(a.CodexModel, a.CodexEffort, below.CodexEffort)
		a.Files = first(a.Files, below.Files)
		if a.Receives == nil {
			a.Receives = below.Receives
		}
		a.Asks = first(a.Asks, below.Asks)
		a.Instructions = first(a.Instructions, below.Instructions)
	}
	a.Title = first(a.Title, a.Name)
	cm, ce := catalog.Default(protocol.HarnessClaude)
	a.Model = first(a.Model, cm)
	a.Effort = effortOver(a.Model, a.Effort, ce)
	xm, xe := catalog.Default(protocol.HarnessCodex)
	a.CodexModel = first(a.CodexModel, xm)
	a.CodexEffort = effortOver(a.CodexModel, a.CodexEffort, xe)
	if a.Kind == KindComponent {
		a.Tools = []string{}
		a.Files = first(a.Files, UsualFiles(a.StepType))
		if a.Receives == nil {
			a.Receives = UsualReceives(a.StepType)
		}
		a.Receives = orderReceives(a.Receives)
		a.Asks = first(a.Asks, UsualAsks(a.StepType))
	} else {
		a.StepType, a.Files, a.Receives, a.Asks = "", "", []string{}, ""
		a.Tools = append([]string{}, a.Tools...)
	}
	return a
}

// effortOver is an effort that is set, else the one below if the model has that
// level, else the model's own default.
func effortOver(model, effort, below string) string {
	switch {
	case effort != "":
		return effort
	case below == "" || catalog.ValidEffort(model, below):
		return below
	}
	return catalog.DefaultEffort(model)
}

func first(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

// orderReceives keeps the known keys, once each, in the order of ReceiveKeys.
func orderReceives(in []string) []string {
	out := []string{}
	for _, k := range ReceiveKeys {
		if slices.Contains(in, k) {
			out = append(out, k)
		}
	}
	return out
}

// field is one editable value of an agent under its JSON name.
type field struct {
	name string
	same func(a, b *Agent) bool
}

var fields = []field{
	{"title", func(a, b *Agent) bool { return a.Title == b.Title }},
	{"description", func(a, b *Agent) bool { return a.Description == b.Description }},
	{"model", func(a, b *Agent) bool { return a.Model == b.Model }},
	{"effort", func(a, b *Agent) bool { return a.Effort == b.Effort }},
	{"codex_model", func(a, b *Agent) bool { return a.CodexModel == b.CodexModel }},
	{"codex_effort", func(a, b *Agent) bool { return a.CodexEffort == b.CodexEffort }},
	{"tools", func(a, b *Agent) bool { return slices.Equal(a.Tools, b.Tools) }},
	{"files", func(a, b *Agent) bool { return a.Files == b.Files }},
	{"receives", func(a, b *Agent) bool { return slices.Equal(a.Receives, b.Receives) }},
	{"asks", func(a, b *Agent) bool { return a.Asks == b.Asks }},
	{"instructions", func(a, b *Agent) bool { return a.Instructions == b.Instructions }},
}

// Differences lists the fields in which two complete agents differ, by their
// JSON names, in the order of the form. It is never nil.
func Differences(a, b Agent) []string {
	out := []string{}
	for _, f := range fields {
		if !f.same(&a, &b) {
			out = append(out, f.name)
		}
	}
	return out
}

// fromRow reads a row as an agent with only the row's own values.
func fromRow(r store.AgentRow) Agent {
	t := r.UpdatedAt
	a := Agent{Name: r.Name, Title: r.Title, Kind: r.Kind, StepType: r.StepType, Description: r.Description,
		Model: r.Model, Effort: r.Effort, CodexModel: r.CodexModel, CodexEffort: r.CodexEffort, Tools: r.Tools, Files: r.Files,
		Asks: r.Asks, Instructions: r.Instructions, SourcePath: r.SourcePath, SourceTaskID: r.SourceTaskID, UpdatedAt: &t}
	if r.Receives != nil {
		a.Receives = append([]string{}, *r.Receives...)
	}
	return a
}

// Row is the row to store for a over the level below (nil = the user adds the
// agent). Every value that is missing in a or equal to the level below is stored
// empty, so that it keeps following that level; tools are stored as they are.
// The project, the source and the times are the caller's.
func Row(a Agent, below *Agent) store.AgentRow {
	r := store.AgentRow{Name: a.Name, Kind: a.Kind, StepType: a.StepType, Title: a.Title, Description: a.Description, Model: a.Model, Effort: a.Effort,
		CodexModel: a.CodexModel, CodexEffort: a.CodexEffort, Tools: append([]string{}, a.Tools...), Files: a.Files, Asks: a.Asks, Instructions: a.Instructions}
	if a.Receives != nil {
		v := orderReceives(a.Receives)
		r.Receives = &v
	}
	if below != nil && (a.Kind == "" || a.Kind == below.Kind) {
		r.Kind, r.StepType = below.Kind, ""
	} else {
		// no agent below: only the usual values of the step type can be inherited
		below = nil
		if r.Kind == "" {
			r.Kind = KindHelper
		}
	}
	base := Agent{Files: UsualFiles(a.StepType), Receives: UsualReceives(a.StepType), Asks: UsualAsks(a.StepType)}
	if below != nil {
		base = *below
	}
	for _, v := range []struct {
		val  *string
		base string
	}{
		{&r.Title, base.Title}, {&r.Description, base.Description}, {&r.CodexModel, base.CodexModel}, {&r.Files, base.Files},
		{&r.Asks, base.Asks}, {&r.Instructions, base.Instructions},
	} {
		if *v.val == v.base {
			*v.val = ""
		}
	}
	// an effort goes with its model: it is compared with what the model would get
	r.Model, r.Effort = modelRow(a.Model, a.Effort, base.Model, base.Effort)
	r.CodexModel, r.CodexEffort = modelRow(a.CodexModel, a.CodexEffort, base.CodexModel, base.CodexEffort)
	if r.Receives != nil && slices.Equal(*r.Receives, base.Receives) {
		r.Receives = nil
	}
	if r.Kind == KindComponent {
		r.Tools = []string{}
	} else {
		r.StepType, r.Files, r.Receives, r.Asks = "", "", nil, ""
	}
	return r
}

// modelRow empties a model and an effort that equal the level below.
func modelRow(model, effort, belowModel, belowEffort string) (string, string) {
	m := first(model, belowModel)
	if effort != "" && belowModel != "" && effort == effortOver(m, "", belowEffort) {
		effort = ""
	}
	if model == belowModel {
		model = ""
	}
	return model, effort
}

// Resolve applies the rows to the built-in agents. rows holds the farm's rows
// (ProjectID nil) and, for a project, that project's rows (store.AgentRows); off
// holds the names switched off in the project (store.AgentsOff). The result
// lists the built-in agents in display order, then the added ones by name.
//
// The kind of a row decides: a helper the user called `analyst` hides the
// built-in component of that name, and inherits nothing from it. A row that
// changes nothing is left out, as if it did not exist, unless it is a copy of a
// repository file.
func Resolve(rows []store.AgentRow, off []string) []Agent {
	farm := map[string]store.AgentRow{}
	proj := map[string]store.AgentRow{}
	for _, r := range rows {
		if r.ProjectID == nil {
			farm[r.Name] = r
		} else {
			proj[r.Name] = r
		}
	}
	var out []Agent
	seen := map[string]bool{}
	add := func(name string, cur *Agent) {
		seen[name] = true
		if r, ok := farm[name]; ok {
			cur = overlay(cur, r, SourceFarm)
		}
		if r, ok := proj[name]; ok {
			cur = overlay(cur, r, SourceProject)
		}
		if cur == nil {
			return
		}
		cur.Off = slices.Contains(off, name)
		out = append(out, *cur)
	}
	for _, b := range Builtins() {
		add(b.Name, &b)
	}
	var added []string
	for _, m := range []map[string]store.AgentRow{farm, proj} {
		for name := range m {
			if !seen[name] {
				seen[name] = true
				added = append(added, name)
			}
		}
	}
	sort.Strings(added)
	for _, name := range added {
		add(name, nil)
	}
	return out
}

// overlay puts a row over the level below (nil = nothing below).
func overlay(below *Agent, r store.AgentRow, source string) *Agent {
	own := fromRow(r)
	if own.Kind == "" {
		own.Kind = KindHelper
		if below != nil {
			own.Kind = below.Kind
		}
	}
	if below != nil && below.Kind != own.Kind {
		below = nil
	}
	if below == nil && own.Kind == KindComponent && own.StepType == "" {
		return nil // the version of a component that no longer exists
	}
	a := Complete(own, below)
	a.Source, a.Changed = source, []string{}
	if below != nil {
		a.Replaces = below.Source
		a.Changed = Differences(a, *below)
		if len(a.Changed) == 0 && a.SourcePath == "" {
			return below
		}
	}
	return &a
}

// Below returns the agent that a reset in the scope returns to: for the farm the
// built-in one, for a project the farm's. nil means that the scope adds the
// agent: there is none below, or one of another kind, of which nothing is
// inherited. rows are as for Resolve.
func Below(rows []store.AgentRow, project bool, name, kind string) *Agent {
	var under []store.AgentRow
	for _, r := range rows {
		if project && r.ProjectID == nil {
			under = append(under, r)
		}
	}
	if a, ok := Find(Resolve(under, nil), name); ok && a.Kind == kind {
		return &a
	}
	return nil
}

// Find returns the agent with the name from a resolved list.
func Find(list []Agent, name string) (Agent, bool) {
	for _, a := range list {
		if a.Name == name {
			return a, true
		}
	}
	return Agent{}, false
}

// Problem is a value of an agent that is not allowed. Field is its JSON name.
type Problem struct {
	Field, Message string
}

// Problems checks the values of a that are set. Missing ones are not a problem:
// Complete fills them in. A description and instructions are required of the
// complete agent, so the caller checks those.
func Problems(a Agent) []Problem {
	var out []Problem
	add := func(field, msg string) { out = append(out, Problem{field, msg}) }
	quoted := func(s string) string { return "'" + s + "'" }
	// the file of the agent could not be read back, and nobody sees what it says
	hidden := func(field, value string) {
		if i := strings.IndexFunc(value, protocol.Hidden); i >= 0 {
			r, _ := utf8.DecodeRuneInString(value[i:])
			add(field, fmt.Sprintf("There is a hidden character (U+%04X) in the %s. Remove it.", r, field))
		}
	}
	hidden("title", a.Title)
	hidden("description", a.Description)
	hidden("instructions", a.Instructions)
	if len([]rune(a.Title)) > MaxTitleChars {
		add("title", "The title is too long (at most 60 characters).")
	}
	if len([]rune(a.Description)) > MaxDescriptionChars {
		add("description", "The description is too long (at most 300 characters).")
	}
	model := func(field, effortField, model, effort, harness, where string) {
		switch h := catalog.HarnessOf(model); {
		case model == "":
		case !pipeline.ModelPattern.MatchString(model):
			add(field, quoted(model)+" is not a valid model name.")
		case h != "" && h != harness:
			add(field, where)
		}
		switch {
		case effort == "":
		case !slices.Contains(pipeline.Efforts, effort):
			add(effortField, "effort must be one of: "+strings.Join(pipeline.Efforts, ", ")+" (not "+quoted(effort)+").")
		case model != "" && !catalog.ValidEffort(model, effort):
			add(effortField, "The model "+model+" has no effort "+quoted(effort)+". Use one of: "+strings.Join(catalog.EffortsFor(model), ", ")+".")
		}
	}
	model("model", "effort", a.Model, a.Effort, protocol.HarnessClaude, quoted(a.Model)+" is a Codex model. Choose a Claude model here and set this one for Codex.")
	model("codex_model", "codex_effort", a.CodexModel, a.CodexEffort, protocol.HarnessCodex, quoted(a.CodexModel)+" is a Claude model. Choose a Codex model here.")
	if a.Kind == KindComponent {
		known := slices.Contains(StepTypes, a.StepType)
		if !known {
			add("step_type", "component must be one of: "+strings.Join(StepTypes, ", ")+" (not "+quoted(a.StepType)+").")
		}
		switch {
		case a.Files == "":
		case !slices.Contains(FilesValues, a.Files):
			add("files", "files must be one of: "+strings.Join(FilesValues, ", ")+" (not "+quoted(a.Files)+").")
		case a.Files == FilesKeep && known && a.StepType != pipeline.TypeAgent:
			add("files", "'keep' is only for a component that works as an agent.")
		}
		for _, k := range a.Receives {
			if !slices.Contains(ReceiveKeys, k) {
				add("receives", "receives must be a list of: "+strings.Join(ReceiveKeys, ", ")+" (not "+quoted(k)+").")
				break
			}
		}
		switch {
		case a.Asks == "":
		case !slices.Contains(AsksValues, a.Asks):
			add("asks", "asks must be one of: "+strings.Join(AsksValues, ", ")+" (not "+quoted(a.Asks)+").")
		case a.Asks != AsksNever && known && !CanAsk(a.StepType):
			add("asks", "Only a component that works as a plan or an agent can ask. Use never.")
		}
	} else {
		for i, t := range a.Tools {
			if !slices.Contains(HelperTools, t) {
				add("tools", "Unknown tool "+quoted(t)+". Use Read, Grep, Glob, WebFetch, WebSearch, Bash, Edit, Write, or remove the line to allow every tool.")
				break
			}
			if slices.Contains(a.Tools[:i], t) {
				add("tools", "The tool "+quoted(t)+" is listed twice.")
				break
			}
		}
	}
	if len(a.Instructions) > MaxInstructionsBytes {
		add("instructions", "The instructions are too long (at most 16 KB).")
	}
	return out
}
