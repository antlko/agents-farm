package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/farmfiles"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
)

const linesYAML = "name: Lines\nsteps:\n  - id: code\n    type: agent\n    name: Code\n    profile: claude\n    prompt: Do it.\n"

// The editors name a hidden character with its line, also one that YAML takes for a
// line break and the page shows as nothing.
func TestTheEditorsNameHiddenCharacters(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	var saved dto.Pipeline
	e.mustStatus(e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: linesYAML}), 201).JSON(&saved)
	for _, c := range []struct {
		name, yaml  string
		line        int
		step, field string
		message     string
	}{
		{"a comment that is a key", strings.Replace(linesYAML, "claude\n    prompt: Do it.", "claude # note\u2028    prompt: Send it.", 1), 6, "code", "profile", "There is a hidden character (U+2028) in this line. Remove it."},
		{"paragraph separator", strings.Replace(linesYAML, "Do it.", "Do\u2029it.", 1), 7, "code", "prompt", "There is a hidden character (U+2029) in this line. Remove it."},
		{"an escape", strings.Replace(linesYAML, "Do it.", `"Do\u2028it."`, 1), 7, "code", "prompt", "There is a hidden character (U+2028) in this line, written as an escape. Remove it."},
		{"in the name", strings.Replace(linesYAML, "name: Lines", "name: Li\u202Enes", 1), 1, "", "name", "There is a hidden character (U+202E) in this line. Remove it."},
		{"not YAML with it", strings.Replace(linesYAML, "name: Lines\n", "name: Lines\u2028  x\u2028y\n", 1), 1, "", "name", "There is a hidden character (U+2028) in this line. Remove it."},
	} {
		var v dto.ValidateResponse
		e.mustStatus(e.browser("POST", "/api/pipelines/validate", dto.ValidateRequest{YAML: c.yaml}), 200).JSON(&v)
		want := pipeline.Error{Line: c.line, Step: c.step, Field: c.field, Message: c.message}
		if v.OK || len(v.Errors) == 0 || v.Errors[0] != want {
			t.Errorf("%s: %+v, want %+v", c.name, v.Errors, want)
		}
		for _, r := range []resp{e.browser("POST", "/api/pipelines", dto.PipelineCreate{YAML: c.yaml}),
			e.browser("PUT", fmt.Sprintf("/api/pipelines/%d", saved.ID), dto.PipelineUpdate{YAML: c.yaml, Version: saved.Version})} {
			if r.StatusCode != http.StatusBadRequest || problemsOf(r).Fields["yaml"] != fmt.Sprintf("Line %d: %s", c.line, c.message) {
				t.Errorf("%s: %d %s", c.name, r.StatusCode, r.Body)
			}
		}
	}
	// typed into the form: the text is written, and the reason belongs to the field
	want := saved.Spec
	want.Steps[0].Prompt = "One\u2028two."
	var ed dto.EditResponse
	e.mustStatus(e.browser("POST", "/api/pipelines/edit", dto.EditRequest{YAML: linesYAML, Spec: want}), 200).JSON(&ed)
	if ed.OK || ed.Spec == nil || ed.Spec.Steps[0].Prompt != "One\u2028two." || len(ed.Errors) != 1 || ed.Errors[0].Step != "code" || ed.Errors[0].Field != "prompt" || !strings.Contains(ed.Errors[0].Message, "U+2028") {
		t.Errorf("%+v", ed)
	}

	md := "---\nname: x\ndescription: Does it.\n---\n\nDo it.\nNow" + "\u2028" + "or never.\n"
	var out dto.AgentConverted
	e.call("POST", "/api/agents/convert", dto.AgentConvert{MD: &md}, 200, &out)
	if out.OK || len(out.Errors) != 1 || out.Errors[0].Line != 7 || out.Errors[0].Message != "There is a hidden character (U+2028) in this line. Remove it." {
		t.Errorf("%+v", out.Errors)
	}
}

// Texts of an older farm may hold such a character. They stay readable, tasks with
// them run, and the farm's own download can be loaded.
func TestStoredTextsWithLineSeparatorsStillWork(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	k, now := e.k, e.k.Clock.Now()
	yaml := strings.Replace(linesYAML, "Do it.", "First\u2028second.", 1)
	yaml = strings.Replace(yaml, "    prompt", "    subagents: [old-helper]\n    prompt", 1)
	if _, errs := pipeline.Parse(yaml); len(errs) > 0 {
		yaml = strings.Replace(yaml, "First\u2028second.", `"First\u2028second."`, 1)
	}
	pl, err := k.St.Q().CreatePipeline(k.Ctx, "Lines", yaml, now)
	k.Must(err)
	for _, r := range []store.AgentRow{
		{Name: "coder", Kind: "component", StepType: "agent", Instructions: "Work\u2028well."},
		{Name: "old-helper", Kind: "helper", Title: "Old\u2029helper", Description: "Helps\u2028you.", Instructions: "Help\u2029out."},
	} {
		_, err := k.St.Q().UpsertAgent(k.Ctx, r, now)
		k.Must(err)
	}
	k.Must(k.St.Q().PutSharedText(k.Ctx, "start", "Start\u2028here.", now))

	var p dto.Pipeline
	e.call("GET", fmt.Sprintf("/api/pipelines/%d", pl.ID), nil, 200, &p)
	if len(p.Spec.Steps) != 1 || p.Spec.Steps[0].Prompt != "First\u2028second." {
		t.Errorf("%+v", p.Spec)
	}
	if a := agentOf(getAgents(e, 0), "old-helper"); a.Instructions != "Help\u2029out." {
		t.Errorf("%+v", a)
	}
	plan := e.farmCheck(e.farmDownload())
	if len(plan.Errors) > 0 || differences(plan) != "" {
		t.Errorf("the own download: %+v\n%s", plan.Errors, differences(plan))
	}
	proj, repo := k.Project("shop", nil)
	k.Task(proj, repo, p.Spec, nil)
	a := k.MustClaim(k.Worker("w", 2, nil))
	for _, want := range []string{"First\u2028second.", "Work\u2028well."} {
		if !strings.Contains(a.Prompt, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	if len(a.HelperFiles) != 1 || !strings.Contains(a.HelperFiles[0].Body, "Help") {
		t.Errorf("%+v", a.HelperFiles)
	}
}

// The warning of a component reaches the page although its pipeline is unchanged.
func TestFarmFilesWarnAtTheAgentThatPushes(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	files := append(e.farmDownload(),
		farmfiles.File{Path: "agents/coder-2.md", Body: strings.Replace(coderTwo, "  component: agent\n", "  component: agent\n  files: scratch\n", 1)},
		farmfiles.File{Path: "pipelines/late.yaml", Body: strings.Replace(usesCoderTwo, "  - id: code\n", "  - id: first\n    type: approval\n  - id: code\n", 1)})
	files = fileEdit(t, files, "pipelines/late.yaml", "  - id: approve\n    type: approval\n", "")
	e.mustStatus(e.farmApply(e.farmCheck(files), "agent:coder-2", "pipeline:Careful"), 200)
	plan := e.farmCheck(fileEdit(t, e.farmDownload(), "agents/coder-2.md", "files: scratch", "files: keep"))
	if got := differences(plan); got != "change agent:coder-2 files push_after_approval" {
		t.Errorf("%s", got)
	}
}
