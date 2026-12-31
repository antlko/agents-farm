// Package prompt builds the text an agent receives. Prompts
// are built on the server so every program gets the same content. Parts builds the
// prompt as its parts, in one order for every step type; Build is the join of their
// texts. The claim and the preview endpoint use the same function, so what the user
// reads is what the agent gets. Every sentence the farm adds is a shared text
// (internal/texts) and its own part; only the headings that name the data after
// them are fixed here.
package prompt

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/texts"
)

// Caps on text pasted into a prompt.
const (
	MaxDiffBytes           = 200 << 10
	MaxPlanBytes           = 16 << 10
	MaxPreviousReportBytes = 8 << 10
	// MaxReportBytes cuts one report of an earlier step; MaxReportsBytes is the
	// limit of all of them together: whole reports are left out, oldest first.
	MaxReportBytes  = 8 << 10
	MaxReportsBytes = 24 << 10
	// MaxRemarksBytes cuts a tester's remarks in the lines of "Check results".
	MaxRemarksBytes = 2 << 10
	// MaxChangedFiles is how many file names the tester's hint lists.
	MaxChangedFiles = 40
	// MaxLineChars is the length of a description in a prompt (one line).
	MaxLineChars = 300
)

// Helper is a helper (subagent) the prompt mentions: a name and the one-line
// text that tells the main agent when to call it.
type Helper struct {
	Name        string
	Description string
}

// OfferedSkill is a skill that is available to every step but not listed by
// it. Its file is /farm/in/skills/<name>/SKILL.md.
type OfferedSkill struct {
	Name        string
	Description string
}

// Existing is what the farm already has for a project. A project function
// lists it, so a second run does not suggest the same things again.
type Existing struct {
	Rules       bool
	Skills      []string
	Helpers     []string
	Files       []string // paths of imported repository rules files
	SetupScript bool
}

// StepReport is the report an earlier agent step ended with.
type StepReport struct {
	Name string // the step's name
	Text string
}

// Input is everything a prompt may use. What the component does not receive
// (agents.Agent.Receives) is left out of the prompt, also when it is given here.
type Input struct {
	StepType string
	// Component is the agent that runs the step; the zero value = the built-in
	// component of the step type. A project function has none.
	Component agents.Agent
	// Files is what the step may do with the files (agents.Files*); "" = the
	// component's value.
	Files  string
	MayAsk bool // the step may ask its one question

	ProjectID    int64
	Instructions string // the project's rules
	Title        string
	Description  string
	DoneWhen     string
	// Restarts are the messages the user added when the task was started again, oldest
	// first; they stand under "Done when" in every step type.
	Restarts   []string
	StepPrompt string // extra instructions from the pipeline step

	Memory            []store.MemoryHit
	MemoryPlaceholder bool           // preview: one line says where the notes go
	Skills            []string       // names of skills the step lists, written to /farm/in/skills/NAME/SKILL.md
	Offered           []OfferedSkill // skills offered to every step, after the listed ones
	Subagents         []Helper       // helpers to mention
	Services          []ServiceLine  // services of the step (revision 9), after the skills

	Plan           string       // the newest plan before this step
	Reports        []StepReport // of the agent steps before this one, in step order
	Notes          []store.Note // answers, remarks and failures
	PreviousReport string       // this step's report from its previous attempt
	// Checks are the lines of "Check results": "Tests: passed", "Look at the site:
	// found problems (it only reports)", with a tester's remarks after a colon.
	// Continuation lines are indented.
	Checks       []string
	Diff         string
	ChangedFiles []string // a check gets the names of the changed files only

	// WorkFiles and WorkReports are "Work already done in this task": the files the
	// changes made so far touch, and the newest reports of agent steps after this one.
	// Set for a plan or agent step of a task that was started again; both empty = no part.
	WorkFiles   []string
	WorkReports []StepReport

	HasScript         bool   // check with a prompt: its script ran first
	NeedsBrowser      bool   // the step needs a browser: the browser image is in use
	AskFacts          bool   // the step ends with the request for facts
	FactsInstructions string // the project's text for it; "" = the shared text

	// Action is the id of a project function ("" = a normal task), ActionText its
	// text and Existing what the project already has.
	Action     string
	ActionText string
	Existing   Existing

	Texts texts.Set // the shared texts the user changed; nil = the built-in ones
}

// Part is one part of a prompt, in order. Source is one of dto.PromptSource*;
// Link is where the text can be edited ("" = nowhere).
type Part struct {
	Source string
	Title  string
	Text   string
	Link   string
}

// Build returns the prompt for plan, agent, reviewer and check steps (a check
// has a prompt only when its step has one; the caller asks RunsAgent first);
// other types get "".
func Build(in Input) string {
	var b strings.Builder
	for _, p := range Parts(in) {
		b.WriteString(p.Text)
	}
	return b.String()
}

// Parts builds the prompt as its parts; Build is the join of their texts. Parts
// with no text are left out.
func Parts(in Input) []Part {
	if in.Action != "" && in.StepType == pipeline.TypeAgent {
		return actionParts(in)
	}
	heading := ""
	stepTitle := "Extra instructions for this step"
	switch in.StepType {
	case pipeline.TypePlan:
		heading = "# How to plan"
	case pipeline.TypeAgent:
		heading = "# How to work"
	case pipeline.TypeReviewer:
		heading, stepTitle = "# Your job", "Extra instructions for this review"
	case pipeline.TypeCheck:
		heading, stepTitle = "# Your job", "What to test"
	default:
		return nil
	}
	b := newBuilder(in)
	b.start()
	b.memory()
	b.skills()
	b.services()
	if s := strings.TrimSpace(in.StepPrompt); s != "" {
		b.add(dto.PromptSourceStep, stepTitle, "# "+stepTitle+"\n\n"+s+"\n\n", "/pipelines")
	}
	if in.StepType == pipeline.TypeReviewer { // its job stands before the data (round 2, amendment 9)
		b.component(heading)
		b.rules()
		b.data()
	} else {
		b.data()
		b.component(heading)
		b.rules()
	}
	b.finish()
	return b.parts
}

// PreviewInput fills an Input for the preview endpoint: the project's rules and
// the step's own settings, the component and helpers from list (the resolved
// agents of the project), with a line such as "(the task you write)" where only a
// real task has text. What earlier steps leave is shown only when the pipeline has
// such steps; whole = the preview of a component on its own page, which has no
// pipeline: it shows everything the component receives.
func PreviewInput(proj store.Project, spec pipeline.Spec, i int, list []agents.Agent, whole bool) Input {
	st := spec.Steps[i]
	in := Input{
		StepType: st.Type, StepPrompt: st.Prompt, Instructions: proj.Instructions, ProjectID: proj.ID,
		Title: "(the task you write)", Description: "(the task you write)", Skills: st.Skills, MemoryPlaceholder: true,
		HasScript: strings.TrimSpace(st.Run) != "", NeedsBrowser: st.RunsAgent() && st.UsesBrowser(), // the worker decides at run time; the preview shows the part
		ChangedFiles: []string{"(the files the steps before changed)"},
	}
	in.Component, _ = agents.ForStep(list, st)
	files := agents.FilesOf(list)
	planned, changed, checked := false, whole, whole
	for _, x := range spec.Steps[:i] {
		switch x.Type {
		case pipeline.TypePlan:
			planned = true
		case pipeline.TypeAgent:
			in.Reports = append(in.Reports, StepReport{x.Name, "(the report of " + x.Name + ")"})
			changed = changed || files(x) == agents.FilesKeep
		case pipeline.TypeCheck:
			checked = true
		}
	}
	if whole && len(in.Reports) == 0 {
		in.Reports = []StepReport{{"Code", "(the report of the step before)"}}
	}
	if planned || whole {
		in.Plan = "(the plan)"
	}
	if checked {
		in.Checks = []string{"(the results of the checks)"}
	}
	if changed {
		in.Diff = "(the changes)"
	} else {
		in.ChangedFiles = nil
	}
	asks := agents.AsksFor(in.Component, st)
	in.MayAsk = agents.CanAsk(st.Type) && (asks == agents.AsksOnce || (asks == agents.AsksUnlessPlanned && !planned))
	if st.Type == pipeline.TypeAgent && !slices.ContainsFunc(spec.Steps[i+1:], func(x pipeline.Step) bool { return x.Type == pipeline.TypeAgent }) {
		in.AskFacts = proj.SuggestFacts
		in.FactsInstructions = proj.FactsInstructions
	}
	if agents.CodexHelpers || !guessCodex(st) {
		helpers, _, _ := HelpersFor(list, st)
		in.Subagents = HelperLines(helpers)
	}
	return in
}

// guessCodex says whether a step surely runs on Codex: the preview has no
// worker to ask.
func guessCodex(st pipeline.Step) bool {
	return st.Profile == protocol.HarnessCodex || (st.Model != "" && strings.HasPrefix(st.Model, "gpt-"))
}

// ---- small helpers ----

// capText cuts s to at most max bytes on a UTF-8 boundary.
func capText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "\n(cut here)"
}

// cutBytes cuts s to at most max bytes on a UTF-8 boundary, with no marker.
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

// oneLine makes text one line of at most max characters: a heading, a list
// item or a prompt-like line inside it cannot start a new block of the prompt.
func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = strings.TrimSpace(string(r[:max])) + "..."
	}
	return s
}

func projectLink(id int64, page string) string {
	if id == 0 {
		return ""
	}
	return fmt.Sprintf("/projects/%d/%s", id, page)
}

func skillPath(name string) string {
	return fmt.Sprintf("%s/%s/%s/%s", protocol.ContainerIn, protocol.DirSkills, name, protocol.FileSkill)
}

// ---- the parts ----

// builder collects the parts of one prompt.
type builder struct {
	in    Input
	comp  agents.Agent
	files string
	parts []Part
}

// newBuilder completes the component: a missing one, or one without a text, is the
// built-in one of the step type, and a missing value is the usual one of the type.
func newBuilder(in Input) *builder {
	b := &builder{in: in, comp: in.Component}
	if strings.TrimSpace(b.comp.Instructions) == "" {
		b.comp, _ = agents.Builtin(agents.ComponentFor(in.StepType))
	}
	if b.comp.Receives == nil {
		b.comp.Receives = agents.UsualReceives(in.StepType)
	}
	b.files = in.Files
	if b.files == "" {
		b.files = b.comp.Files
	}
	if b.files == "" {
		b.files = agents.UsualFiles(in.StepType)
	}
	return b
}

func (b *builder) add(source, title, text, link string) {
	if text != "" {
		b.parts = append(b.parts, Part{Source: source, Title: title, Text: text, Link: link})
	}
}

// shared adds a shared text between before and after. list replaces a placeholder:
// the placeholder, then its text. Other braces stay as they are, also those in the
// list. A text the user emptied leaves nothing, not even what is around it.
func (b *builder) shared(key, before, after string, list ...string) {
	b.sharedFrom(dto.PromptSourceFarm, key, before, after, list...)
}

func (b *builder) sharedFrom(source, key, before, after string, list ...string) {
	body := b.in.Texts.Get(key)
	if body == "" {
		return
	}
	if len(list) == 2 {
		body = strings.ReplaceAll(body, list[0], list[1])
	}
	t, _ := texts.Find(key)
	b.add(source, t.Title, before+body+after, "/agents/texts#"+key)
}

// start is the project's rules, the first shared text and the task.
func (b *builder) start() {
	in := b.in
	if s := strings.TrimSpace(in.Instructions); s != "" && (in.Action != "" || b.comp.Receive(agents.ReceiveRules)) {
		b.add(dto.PromptSourceRules, "Project instructions", "# Project instructions\n\n"+s+"\n\n", projectLink(in.ProjectID, "memory"))
	}
	b.shared(texts.KeyStart, "", "\n\n")
	var t strings.Builder
	t.WriteString("# Task\n\n" + strings.TrimSpace(in.Description) + "\n")
	if s := strings.TrimSpace(in.DoneWhen); s != "" {
		t.WriteString("\n## Done when\n\n" + s + "\n")
	}
	var later []string
	for _, r := range in.Restarts {
		if r = strings.TrimSpace(r); r != "" {
			later = append(later, r)
		}
	}
	if len(later) > 0 {
		t.WriteString("\n## Added by the user later\n\n" + strings.Join(later, "\n\n") + "\n")
	}
	b.add(dto.PromptSourceTask, "The task", t.String()+"\n", "")
}

// memory is what the farm remembers: facts and summaries of earlier tasks.
func (b *builder) memory() {
	in := b.in
	if !b.comp.Receive(agents.ReceiveMemory) {
		return
	}
	var lines []string
	if in.MemoryPlaceholder {
		lines = []string{"- (the notes that fit this task are listed here)"}
	}
	for _, h := range in.Memory {
		body := oneLine(h.Body, 1000)
		switch {
		case h.Kind == "fact" && h.TaskID != nil:
			lines = append(lines, fmt.Sprintf("- [F%d] %s (task #%d)", h.ID, body, *h.TaskID))
		case h.Kind == "fact":
			lines = append(lines, fmt.Sprintf("- [F%d] %s", h.ID, body))
		default:
			lines = append(lines, fmt.Sprintf("- Task #%d, \"%s\": %s", h.ID, strings.ReplaceAll(oneLine(h.Title, 120), `"`, "'"), body))
		}
	}
	// the stored size is counted before formatting; check the rendered text too,
	// and leave out whole records, last first
	for len(lines) > 1 && memoryBytes(lines) > store.MemoryMaxBytes {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return
	}
	b.shared(texts.KeyMemory, "# What the farm remembers\n\n", "\n\n")
	b.add(dto.PromptSourceMemory, "Notes", strings.Join(lines, "\n")+"\n\n", projectLink(in.ProjectID, "memory"))
}

func memoryBytes(lines []string) int {
	n := 0
	for _, l := range lines {
		n += len(l) + 1
	}
	return n
}

// skills names the skills the step lists, then the offered ones.
func (b *builder) skills() {
	if len(b.in.Skills) > 0 {
		paths := make([]string, len(b.in.Skills))
		for i, n := range b.in.Skills {
			paths[i] = skillPath(n)
		}
		b.sharedFrom(dto.PromptSourceSkills, texts.KeySkillsRequired, "", "\n\n", texts.SkillsPlaceholder, strings.Join(paths, ", "))
	}
	if len(b.in.Offered) > 0 {
		lines := make([]string, len(b.in.Offered))
		for i, s := range b.in.Offered {
			lines[i] = "- " + skillPath(s.Name)
			if d := oneLine(s.Description, MaxLineChars); d != "" {
				lines[i] += ": " + d
			}
		}
		b.sharedFrom(dto.PromptSourceSkills, texts.KeySkillsOffered, "", "\n\n", texts.SkillsPlaceholder, strings.Join(lines, "\n"))
	}
}

// component is the component's own text under a fixed heading.
func (b *builder) component(heading string) {
	a := b.comp
	link := "/agents/" + a.Name
	if a.Source == agents.SourceProject && b.in.ProjectID != 0 {
		link = projectLink(b.in.ProjectID, "agents/"+a.Name)
	}
	end := "\n"
	if b.in.StepType == pipeline.TypeCheck {
		end = "\n\n" // the rules of the test have their own heading
	}
	b.add(dto.PromptSourceRole, a.Title, heading+"\n\n"+strings.TrimSpace(a.Instructions)+end, link)
}

// rules is what the farm adds about files, questions, tests and helpers.
func (b *builder) rules() {
	in := b.in
	before := ""
	keys := []string{texts.KeyFilesKeep}
	switch b.files {
	case agents.FilesRead:
		keys[0] = texts.KeyFilesRead
	case agents.FilesScratch:
		keys[0] = texts.KeyFilesScratch
	}
	switch in.StepType {
	case pipeline.TypePlan, pipeline.TypeAgent:
		switch {
		case !in.MayAsk:
			keys = append(keys, texts.KeyCannotAsk)
		case in.StepType == pipeline.TypePlan:
			keys = append(keys, texts.KeyAskPlan)
		default:
			keys = append(keys, texts.KeyAsk)
		}
	case pipeline.TypeCheck:
		before = "# Rules of the test\n\n"
		keys = append(keys, texts.KeyTestRules)
		if in.HasScript {
			keys = append(keys, texts.KeyTestScript)
		}
	}
	// every step that runs with the browser image is told how to use it
	if in.NeedsBrowser {
		keys = append(keys, texts.KeyTestBrowser)
	}
	for i, key := range keys {
		after := "\n"
		if i == len(keys)-1 {
			after = "\n\n"
		}
		b.shared(key, before, after)
		before = ""
	}
	if len(in.Subagents) > 0 {
		lines := make([]string, len(in.Subagents))
		for i, h := range in.Subagents {
			lines[i] = "- " + h.Name + ": " + oneLine(h.Description, MaxLineChars)
		}
		b.shared(texts.KeyHelpers, "", "\n\n", texts.HelpersPlaceholder, strings.Join(lines, "\n"))
	}
}

// data is what the steps before left, in the order of the step type and only what
// the component receives. Feedback is for the steps that do the work: it is always
// there for a plan and an agent step, and never for a reviewer or a check.
func (b *builder) data() {
	switch b.in.StepType {
	case pipeline.TypeAgent:
		b.plan()
		b.reports()
		b.work()
		b.feedback()
		b.checks()
		b.changes()
	case pipeline.TypePlan:
		b.reports()
		b.work()
		b.feedback()
		b.plan()
		b.checks()
		b.changes()
	case pipeline.TypeCheck:
		b.changedFiles()
		b.plan()
		b.reports()
		b.checks()
	case pipeline.TypeReviewer:
		b.plan()
		b.checks()
		b.reports()
		b.changes()
	}
}

func (b *builder) task(title, text string) { b.add(dto.PromptSourceTask, title, text, "") }

func (b *builder) plan() {
	if s := capText(b.in.Plan, MaxPlanBytes); s != "" && b.comp.Receive(agents.ReceivePlan) {
		b.task("The plan", "# The plan\n\n"+s+"\n\n")
	}
}

// reports is what the agent steps before wrote. A reviewer with one report reads
// it as the author's.
func (b *builder) reports() {
	if !b.comp.Receive(agents.ReceiveReports) {
		return
	}
	var list []StepReport
	for _, r := range b.in.Reports {
		if s := capText(r.Text, MaxReportBytes); s != "" {
			list = append(list, StepReport{r.Name, s})
		}
	}
	if len(list) == 0 {
		return
	}
	if b.in.StepType == pipeline.TypeReviewer && len(list) == 1 {
		b.shared(texts.KeyReportsNote, "# The author's report\n\n", "\n\n")
		b.task("The author's report", list[0].Text+"\n\n")
		return
	}
	b.shared(texts.KeyReportsNote, "# Reports of earlier steps\n\n", "\n\n")
	b.task("Reports of earlier steps", reportsText(list))
}

// reportsText writes reports under their step names; whole reports are left out,
// oldest first, when together they pass MaxReportsBytes.
func reportsText(list []StepReport) string {
	first, size := len(list), 0
	for first > 0 {
		size += min(len(list[first-1].Text), MaxReportBytes) // without the mark of a cut one
		if size > MaxReportsBytes {
			break
		}
		first--
	}
	var t strings.Builder
	for _, r := range list[first:] {
		t.WriteString("## " + oneLine(r.Name, MaxLineChars) + "\n\n" + r.Text + "\n\n")
	}
	return t.String()
}

// work is what a task that was started again already holds: the workspace has the
// changes made so far, and the steps that come later wrote reports the agent has not
// seen. Plan and agent steps only; nothing when there is neither a change nor a report.
func (b *builder) work() {
	in := b.in
	if in.StepType != pipeline.TypePlan && in.StepType != pipeline.TypeAgent {
		return
	}
	var list []StepReport
	if b.comp.Receive(agents.ReceiveReports) {
		for _, r := range in.WorkReports {
			if s := capText(r.Text, MaxReportBytes); s != "" {
				list = append(list, StepReport{r.Name, s})
			}
		}
	}
	if len(in.WorkFiles) == 0 && len(list) == 0 {
		return
	}
	b.shared(texts.KeyWorkDone, "# Work already done in this task\n\n", "\n\n")
	var t strings.Builder
	if len(in.WorkFiles) > 0 {
		t.WriteString("Files changed so far:\n")
		for i, f := range in.WorkFiles {
			if i >= MaxChangedFiles {
				fmt.Fprintf(&t, "- and %d more\n", len(in.WorkFiles)-i)
				break
			}
			t.WriteString("- " + oneLine(f, 200) + "\n")
		}
		t.WriteString("\n")
	}
	if len(list) > 0 {
		t.WriteString("Reports of steps that ran before:\n\n" + reportsText(list))
	}
	b.task("Work already done", t.String())
}

func (b *builder) feedback() {
	if fb := feedback(b.in.Notes); fb != "" {
		b.task("Feedback", "# Feedback on earlier work\n\n"+fb)
	}
	if s := capText(b.in.PreviousReport, MaxPreviousReportBytes); s != "" {
		b.task("Notes from the previous attempt", "# Your notes from the previous attempt\n\n"+s+"\n\n")
	}
}

func (b *builder) checks() {
	if len(b.in.Checks) == 0 || !b.comp.Receive(agents.ReceiveChecks) {
		return
	}
	var t strings.Builder
	t.WriteString("# Check results\n\n")
	for _, c := range b.in.Checks {
		t.WriteString("- " + strings.ReplaceAll(strings.TrimSpace(c), "\n", "\n  ") + "\n")
	}
	b.task("Check results", t.String()+"\n")
}

// changes is the full diff. Only a reviewer is told when there is none.
func (b *builder) changes() {
	if !b.comp.Receive(agents.ReceiveDiff) {
		return
	}
	diff, note := b.in.Diff, ""
	if diff == "" {
		if b.in.StepType == pipeline.TypeReviewer {
			b.task("The changes", "# The changes\n\nThere are no file changes. Review the report.\n\n")
		}
		return
	}
	if len(diff) > MaxDiffBytes {
		diff = cutBytes(diff, MaxDiffBytes)
		note = "\n(The diff was cut here. Read the files in the workspace for the rest.)\n"
	}
	b.task("The changes", "# The changes\n\n```diff\n"+diff+"\n```\n"+note+"\n")
}

// changedFiles is what a check gets of the changes: it tests the result.
func (b *builder) changedFiles() {
	files := b.in.ChangedFiles
	if len(files) == 0 || !b.comp.Receive(agents.ReceiveDiff) {
		return
	}
	var t strings.Builder
	t.WriteString("# Changed files\n\n")
	for i, f := range files {
		if i >= MaxChangedFiles {
			fmt.Fprintf(&t, "- and %d more\n", len(files)-i)
			break
		}
		t.WriteString("- " + oneLine(f, 200) + "\n")
	}
	b.task("Changed files", t.String()+"\n")
}

// finish says how the step ends, and asks for facts.
func (b *builder) finish() {
	in := b.in
	switch in.StepType {
	case pipeline.TypePlan:
		b.shared(texts.KeyFinishPlan, "", "\n")
		return
	case pipeline.TypeReviewer:
		b.shared(texts.KeyVerdictReview, "", "\n")
		return
	case pipeline.TypeCheck:
		b.shared(texts.KeyVerdictTest, "", "\n")
		return
	}
	if b.files == agents.FilesKeep || in.Action != "" {
		b.shared(texts.KeyFinish, "", "\n")
	} else {
		b.shared(texts.KeyFinishText, "", "\n")
	}
	if !in.AskFacts {
		return
	}
	const heading = "\n# Notes for later tasks\n\n"
	if own := strings.TrimSpace(in.FactsInstructions); own != "" {
		t, _ := texts.Find(texts.KeyFacts)
		b.add(dto.PromptSourceFarm, t.Title, heading+own+"\n", projectLink(in.ProjectID, "memory"))
	} else {
		b.shared(texts.KeyFacts, heading, "\n")
	}
	b.shared(texts.KeyFactsFormat, "", "\n")
}

// feedback renders the notes an agent needs: the last failed check, the last
// review remarks, the last retry, and every answer and send-back, oldest first.
func feedback(notes []store.Note) string {
	lastCheck, lastReview, lastRetry := -1, -1, -1
	for i, n := range notes {
		switch n.Kind {
		case "check_failed":
			lastCheck = i
		case "review":
			lastReview = i
		case "retry":
			lastRetry = i
		}
	}
	var b strings.Builder
	for i, n := range notes {
		switch n.Kind {
		case "check_failed":
			if i != lastCheck {
				continue
			}
			b.WriteString("## The last check failed\n\n" + n.Body + "\n\n")
		case "review":
			if i != lastReview {
				continue
			}
			b.WriteString("## The reviewer asked for changes\n\n" + n.Body + "\n\n")
		case "retry":
			if i != lastRetry {
				continue
			}
			b.WriteString("## The previous attempt failed\n\n" + n.Body + "\n\n")
		case "send_back":
			b.WriteString("## The user sent the work back\n\n" + n.Body + "\n\n")
		case "answer":
			b.WriteString("## Your question was answered\n\n" + n.Body + "\n\n")
		}
	}
	return b.String()
}

// actionParts is a project function: the rules and the task, the texts of the
// function, feedback, what the project already has, then the fixed end. It has no
// component. Send back and Retry work as for any report: the user's remark and the
// earlier report reach the second run.
func actionParts(in Input) []Part {
	b := newBuilder(in)
	b.start()
	b.shared(texts.KeyFunctionStart, "", "\n\n")
	link := ""
	title := "What to do"
	if t, ok := texts.Find("function-" + in.Action); ok {
		title, link = t.Title, "/agents/texts#"+t.Key
	}
	b.add(dto.PromptSourceFarm, title, strings.TrimSpace(in.ActionText)+"\n\n", link)
	b.feedback()
	b.add(dto.PromptSourceFarm, "What the farm already has", existingText(in.Existing), "")
	b.add(dto.PromptSourceFarm, "Questions", "You cannot ask questions in this step.\n\n", "")
	b.finish()
	return b.parts
}

func existingText(e Existing) string {
	list := func(l []string) string {
		if len(l) == 0 {
			return "none"
		}
		return strings.Join(l, ", ")
	}
	yes := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	return "# What the farm already has\n\n" +
		"Do not suggest these again. Suggest only what is missing or clearly wrong.\n" +
		"- Project rules (shown above as project instructions): " + yes(e.Rules) + "\n" +
		"- Skills: " + list(e.Skills) + "\n" +
		"- Helpers added to the project: " + list(e.Helpers) + "\n" +
		"- Imported repository rules files: " + list(e.Files) + "\n" +
		"- Setup script: " + yes(e.SetupScript) + "\n\n"
}
