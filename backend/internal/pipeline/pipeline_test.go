package pipeline

import (
	"encoding/json"
	"strings"
	"testing"
)

// valid is a minimal valid pipeline; the tests below break one rule at a time.
const valid = `name: T
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, on_fail: {goto: code, max: 2}}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`

func mustParse(t *testing.T, src string) {
	t.Helper()
	if _, errs := Parse(src); len(errs) != 0 {
		t.Errorf("should be valid: %v\n%s", errs, src)
	}
}

func lines(l ...string) string { return strings.Join(l, "\n") + "\n" }

type want struct {
	line int
	msg  string // substring
}

// expectErrors asserts the exact error set (line + message substring).
func expectErrors(t *testing.T, src string, wants ...want) {
	t.Helper()
	spec, errs := Parse(src)
	if len(errs) != len(wants) {
		t.Fatalf("want %d errors, got %d: %+v", len(wants), len(errs), errs)
	}
	if spec != nil {
		t.Fatal("spec must be nil when there are errors")
	}
	for i, w := range wants {
		if errs[i].Line != w.line || !strings.Contains(errs[i].Message, w.msg) {
			t.Errorf("error %d: want line %d containing %q, got line %d %q", i, w.line, w.msg, errs[i].Line, errs[i].Message)
		}
	}
}

func TestSeedsAreValid(t *testing.T) {
	for _, s := range Seeds() {
		spec, errs := Parse(s.YAML)
		if len(errs) != 0 {
			t.Fatalf("%s: %+v", s.Name, errs)
		}
		if spec.Name != s.Name {
			t.Errorf("name %q", spec.Name)
		}
	}
	seeds := Seeds()
	if len(seeds) != 4 || seeds[3].Name != "Research" || seeds[0].Name != "Default" || seeds[1].Name != "Quick fix" || seeds[2].Name != "Plan first" {
		t.Fatalf("seed order: %+v", seeds)
	}
	kinds := func(y string) string {
		sp, errs := Parse(y)
		if len(errs) != 0 {
			t.Fatal(errs)
		}
		var types []string
		for _, st := range sp.Steps {
			types = append(types, st.Type)
			if st.Slots != 1 {
				t.Errorf("seed step %s must use 1 slot, has %d", st.ID, st.Slots)
			}
		}
		return strings.Join(types, ",")
	}
	// round 1: no check step in any built-in pipeline
	if got := kinds(seeds[0].YAML); got != "agent,reviewer,approval,pull_request" {
		t.Errorf("default steps %v", got)
	}
	if got := kinds(seeds[1].YAML); got != "agent,approval,pull_request" {
		t.Errorf("quick fix steps %v", got)
	}
	if got := kinds(seeds[2].YAML); got != "plan,agent,reviewer,approval,pull_request" {
		t.Errorf("plan first steps %v", got)
	}
	// round 3: a pipeline that is not about code is one agent step
	if got := kinds(seeds[3].YAML); got != "agent" {
		t.Errorf("research steps %v", got)
	}
	d, _ := Parse(seeds[0].YAML)
	if got := strings.Join(d.Steps[0].Subagents, ","); got != "researcher,adviser" {
		t.Errorf("default code subagents %q", got)
	}
	// the old seed texts stay valid (the migration compares with them)
	for _, y := range []string{OldDefaultYAML, OldQuickFixYAML, Round1DefaultYAML, Round1QuickFixYAML, Round1PlanFirstYAML,
		Round2DefaultYAML, Round2QuickFixYAML, Round2PlanFirstYAML} {
		if _, errs := Parse(y); len(errs) != 0 {
			t.Errorf("old seed: %v", errs)
		}
	}
}

func TestNormalisation(t *testing.T) {
	spec, errs := Parse(lines(
		"name: N",
		"on_node_lost: retry",
		"steps:",
		"  - {id: code, type: agent, profile: claude, slots: all, secrets: [KEY_A], needs: [docker]}",
		"  - {id: test, type: check, slots: 2, run: make test, on_fail: {goto: code, max: 3}}",
		"  - {id: review, type: reviewer, profile: codex, name: Look, on_reject: {goto: code, max: 2}}",
		"  - {id: approve, type: approval}",
		"  - {id: pr, type: pull_request}",
	))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	s := spec.Steps
	if s[0].Slots != SlotsWholeWorker || s[0].Name != "Code" || s[0].Secrets[0] != "KEY_A" || s[0].Needs[0] != "docker" {
		t.Errorf("agent: %+v", s[0])
	}
	if s[1].Slots != 2 || s[1].Name != "Tests" || s[1].Run != "make test" || s[1].OnFail.Max != 3 {
		t.Errorf("check: %+v", s[1])
	}
	if s[2].Name != "Look" || s[2].OnFail == nil || s[2].OnFail.Goto != "code" || s[2].OnFail.Max != 2 {
		t.Errorf("on_reject must be normalised into on_fail: %+v", s[2])
	}
	if s[3].Name != "Approve" || s[4].Name != "Pull request" || s[3].Slots != 1 || s[3].Needs == nil || s[3].OnFail != nil {
		t.Errorf("fixed steps: %+v %+v", s[3], s[4])
	}
	if spec.OnNodeLost != "retry" {
		t.Errorf("on_node_lost %q", spec.OnNodeLost)
	}
	b, _ := json.Marshal(s[3])
	if !strings.Contains(string(b), `"needs":[]`) || !strings.Contains(string(b), `"on_fail":null`) {
		t.Errorf("json form: %s", b)
	}
}

func TestSyntax(t *testing.T) {
	expectErrors(t, "", want{1, "empty"})
	expectErrors(t, "# nothing\n", want{1, "empty"})
	expectErrors(t, "name: x\nsteps: [\n", want{2, "Invalid YAML"})
	// the line of the problem, whichever part of the YAML library finds it
	expectErrors(t, "name: x\nsteps:\n  - id: a\n    needs: [b\n    type: agent\n", want{4, "Invalid YAML: did not find expected ',' or ']'"})
	expectErrors(t, "name: x\nsteps:\n  - id: a\n    on_fail: {goto: b\n", want{4, "Invalid YAML: did not find expected ',' or '}'"})
	expectErrors(t, "name: x\nsteps:\n  - id: a\n    name: a: b\n", want{4, "Invalid YAML: mapping values are not allowed"})
	expectErrors(t, valid+"---\nname: other\n", want{7, "Only one YAML document"})
	expectErrors(t, "- a\n- b\n", want{1, "must be a mapping"})
	expectErrors(t, strings.Repeat("a", MaxYAMLBytes+1), want{1, "too large"})
}

func TestStrictDecoding(t *testing.T) {
	expectErrors(t, lines("name: T", "colour: red", "steps: []"), want{2, "Unknown key 'colour'"})
	expectErrors(t, lines("name: T", "name: U", "steps: []"), want{2, "appears twice"})
	expectErrors(t, lines("name: T", "steps:",
		"  - {id: code, type: agent, profile: claude, modle: x}",
	), want{3, "Unknown key 'modle'"})
	expectErrors(t, lines("name: T", "steps:",
		"  - id: code",
		"    type: check",
		"    on_fail: {goto: code, max: 2, extra: 1}",
	), want{5, "Unknown key 'extra'"})
	expectErrors(t, lines("name: T", "steps: nope"), want{2, "'steps' must be a list"})
	expectErrors(t, lines("name: T", "steps:", "  - just text"), want{3, "mapping"})
	expectErrors(t, lines("name: T", "steps:",
		"  - {id: code, type: agent, profile: [claude]}",
	), want{3, "'profile' must be text"})
	expectErrors(t, lines("name:", "steps: []"), want{1, "The pipeline needs a name."}, want{2, "has no steps"})
	expectErrors(t, lines("name: T"), want{1, "no 'steps:' list"})
	expectErrors(t, lines("name: &a T", "other: *a", "steps: []"), want{2, "Unknown key"})
}

func tmpl(steps ...string) string {
	return "name: T\nsteps:\n  " + strings.Join(steps, "\n  ") + "\n"
}

const (
	code    = "- {id: code, type: agent, profile: claude}"
	test    = "- {id: test, type: check, on_fail: {goto: code, max: 2}}"
	review  = "- {id: review, type: reviewer, profile: claude}"
	approve = "- {id: approve, type: approval}"
	pr      = "- {id: pr, type: pull_request}"
)

func TestValidBase(t *testing.T) {
	if _, errs := Parse(valid); len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestIDRules(t *testing.T) {
	for _, id := range []string{"Code", "1code", "co de", "co.de", "_x", strings.Repeat("a", 33)} {
		src := tmpl("- {id: '"+id+"', type: agent, profile: claude}", approve, pr)
		expectErrors(t, src, want{3, "not valid"})
	}
	for _, id := range []string{"a", "code-2", "step_1", strings.Repeat("a", 32)} {
		if _, errs := Parse(tmpl("- {id: "+id+", type: agent, profile: claude}", approve, pr)); len(errs) != 0 {
			t.Errorf("%q should be valid: %v", id, errs)
		}
	}
	expectErrors(t, tmpl(code, "- {id: code, type: agent, profile: claude}", approve, pr), want{4, "already used by step 1"})
	expectErrors(t, tmpl("- {type: agent, profile: claude}", approve, pr), want{3, "has no id"})
	expectErrors(t, tmpl(code, "- {id: x, profile: claude}", approve, pr), want{4, "no type"})
	expectErrors(t, tmpl(code, "- {id: x, type: robot}", approve, pr), want{4, "Unknown step type 'robot'"})
}

func TestAgentAndProfileRules(t *testing.T) {
	expectErrors(t, tmpl(approve), want{2, "The pipeline needs at least one step that does work: plan, agent, check or reviewer."})
	expectErrors(t, tmpl("- {id: code, type: agent}", approve, pr), want{3, "needs a profile"})
	expectErrors(t, tmpl(code, "- {id: review, type: reviewer}", approve, pr), want{4, "needs a profile"})
	// round 2: a check may have a prompt, then it needs a profile; the agent fields need a prompt
	expectErrors(t, tmpl(code, "- {id: test, type: check, profile: claude}", approve, pr), want{4, "'profile' is used only with a 'prompt'; the check step 'test' has none."})
	expectErrors(t, tmpl(code, "- {id: look, type: check, prompt: hi}", approve, pr), want{4, "The check step 'look' has a prompt, so it needs a profile, for example: profile: claude"})
	mustParse(t, tmpl(code, "- {id: look, type: check, prompt: hi, profile: claude}", approve, pr))
	expectErrors(t, tmpl(code, "- {id: look, type: approval, prompt: hi}", pr), want{4, "'prompt' is only for plan, agent and reviewer steps"})
	expectErrors(t, tmpl(code, "- {id: look, type: approval, profile: claude}", pr), want{4, "'profile' is only for plan, agent and reviewer steps"})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, run: make}", approve, pr), want{3, "'run' is only for check"})
}

func TestApprovalAndPullRequestRules(t *testing.T) {
	// round 3: approval and pull request are optional, at any place, and several approvals are allowed
	approve2 := "- {id: approve2, type: approval}"
	for _, steps := range [][]string{
		{code}, {code, pr}, {code, approve}, {code, approve, approve2, pr}, {code, approve, review, pr}, {code, approve, pr, review},
		{code, pr, approve}, {"- {id: plan, type: plan, profile: claude}"}, {test[:len("- {id: test, type: check")] + "}"}, {review}, {approve, code},
	} {
		mustParse(t, tmpl(steps...))
	}
	expectErrors(t, tmpl(code, approve, pr, "- {id: pr2, type: pull_request}"), want{6, "Only one pull_request step is allowed."})
	// a push needs a commit to start from
	const noAgent = "There is no agent step before 'Pull request'. Add one or remove the pull request."
	expectErrors(t, tmpl(approve, pr), want{2, "at least one step that does work"}, want{4, noAgent})
	expectErrors(t, tmpl("- {id: plan, type: plan, profile: claude}", approve, pr), want{5, noAgent})
	expectErrors(t, tmpl(pr, code), want{3, noAgent})
	// a way back does not cross the pull request
	after := "- {id: smoke, type: check, on_fail: {goto: code, max: 1}}"
	expectErrors(t, tmpl(code, pr, after), want{5, "'goto: code' is before the pull request. A step after the pull request cannot send the task back across it."})
	mustParse(t, tmpl(code, pr, "- {id: fix, type: agent, profile: claude}", "- {id: smoke, type: check, on_fail: {goto: fix, max: 1}}"))
}

func TestOnFailRules(t *testing.T) {
	mk := func(of string) string {
		return tmpl(code, "- {id: test, type: check, on_fail: "+of+"}", approve, pr)
	}
	expectErrors(t, mk("{goto: nope, max: 2}"), want{4, "does not match any step id"})
	expectErrors(t, mk("{goto: test, max: 2}"), want{4, "must name an earlier step"})
	expectErrors(t, mk("{goto: code, max: 0}"), want{4, "'max' must be a whole number from 1 to 10"})
	expectErrors(t, mk("{goto: code, max: 11}"), want{4, "from 1 to 10"})
	expectErrors(t, mk("{goto: code, max: many}"), want{4, "from 1 to 10"})
	expectErrors(t, mk("{max: 2}"), want{4, "needs a 'goto'"})
	expectErrors(t, tmpl(code, "- {id: gate, type: check}", "- {id: test, type: check, on_fail: {goto: gate, max: 1}}", approve, pr),
		want{5, "names a check step; it must name an agent"})
	expectErrors(t, tmpl("- {id: test, type: check, on_fail: {goto: code, max: 1}}", code, approve, pr), want{3, "must name an earlier step"})
	// a later agent is not "earlier"
	expectErrors(t, tmpl(code, "- {id: test, type: check, on_fail: {goto: code2, max: 1}}", "- {id: code2, type: agent, profile: claude}", approve, pr),
		want{4, "must name an earlier step"})
	// valid boundaries
	for _, m := range []string{"1", "10"} {
		if _, errs := Parse(mk("{goto: code, max: " + m + "}")); len(errs) != 0 {
			t.Errorf("max %s: %v", m, errs)
		}
	}
	// the right key per type
	expectErrors(t, tmpl(code, "- {id: review, type: reviewer, profile: claude, on_fail: {goto: code, max: 1}}", approve, pr),
		want{4, "'on_fail' is for check steps"})
	expectErrors(t, tmpl(code, "- {id: test, type: check, on_reject: {goto: code, max: 1}}", approve, pr),
		want{4, "'on_reject' is for review steps"})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, on_fail: {goto: code, max: 1}}", approve, pr),
		want{3, "only for check steps"})
	// line numbers inside a block-style on_fail
	expectErrors(t, lines("name: T", "steps:", "  - {id: code, type: agent, profile: claude}",
		"  - id: test", "    type: check", "    on_fail:", "      goto: code", "      max: 99",
		"  - {id: approve, type: approval}", "  - {id: pr, type: pull_request}"),
		want{8, "from 1 to 10"})
	expectErrors(t, tmpl(code, "- {id: test, type: check, on_fail: {goto: code, max: 1}, on_reject: {goto: code, max: 1}}", approve, pr),
		want{4, "either 'on_fail'"})
}

func TestUnsupportedKeys(t *testing.T) {
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, visual_test: true}", approve, pr), want{3, "'visual_test' is not supported in this version"})
	expectErrors(t, tmpl(code, "- {id: shots, type: visual_test}", approve, pr), want{4, "'visual_test' is not a step type. Use type: check with a prompt and needs: [browser]."})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, skill: x}", approve, pr), want{3, `"skill" is not a field. Use skills: [name].`})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, output: x}", approve, pr), want{3, "'output' is not supported"})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, when: x}", approve, pr), want{3, "'when' (conditional steps) is not supported"})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, project: x}", approve, pr), want{3, "'project' is not set in the pipeline"})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, nodes: [a]}", approve, pr), want{3, "'nodes' is not set in the pipeline"})
	expectErrors(t, lines("name: T", "project: payments", "steps:", "  "+code, "  "+approve, "  "+pr), want{2, "'project' is not set"})
	expectErrors(t, lines("name: T", "nodes: [a]", "steps:", "  "+code, "  "+approve, "  "+pr), want{2, "'nodes' is not set"})
}

func TestSlotsNeedsSecretsRules(t *testing.T) {
	ag := func(extra string) string {
		return tmpl("- {id: code, type: agent, profile: claude, "+extra+"}", approve, pr)
	}
	expectErrors(t, ag("slots: 0"), want{3, "slots must be 1 or more"})
	expectErrors(t, ag("slots: -1"), want{3, "slots must be 1 or more"})
	expectErrors(t, ag("slots: two"), want{3, "whole number"})
	expectErrors(t, ag("slots: 1.5"), want{3, "whole number"})
	expectErrors(t, ag("slots: 65"), want{3, "from 1 to 64"})
	expectErrors(t, ag("needs: docker"), want{3, "'needs' must be a list"})
	expectErrors(t, ag("needs: [Docker]"), want{3, "not a valid capability"})
	expectErrors(t, ag("secrets: [lower]"), want{3, "not a valid secret name"})
	expectErrors(t, tmpl(code, "- {id: approve, type: approval, slots: 2}", pr), want{4, "'slots' cannot be set on a approval"})
	expectErrors(t, tmpl(code, "- {id: approve, type: approval, secrets: [A_B]}", pr), want{4, "'secrets' cannot be set"})
	expectErrors(t, tmpl(code, "- {id: approve, type: approval, needs: [docker]}", pr), want{4, "'needs' cannot be set"})
	for _, ok := range []string{"slots: 1", "slots: 64", "slots: all", "needs: [docker, local_repos]", "secrets: [A, STRIPE_TEST_KEY]", "needs: []"} {
		if _, errs := Parse(ag(ok)); len(errs) != 0 {
			t.Errorf("%s: %v", ok, errs)
		}
	}
}

func TestTopLevelFields(t *testing.T) {
	expectErrors(t, valid[len("name: T\n"):], want{1, "needs a name"})
	expectErrors(t, "name: T\non_node_lost: sometimes\n"+valid[len("name: T\n"):], want{2, "ask, wait, retry"})
	expectErrors(t, "name: "+strings.Repeat("x", 61)+"\n"+valid[len("name: T\n"):], want{1, "too long"})
	expectErrors(t, "name: T\nsteps: []\n", want{2, "no steps"})
	for _, p := range NodeLostPolicies {
		if _, errs := Parse("name: T\non_node_lost: " + p + "\n" + valid[len("name: T\n"):]); len(errs) != 0 {
			t.Errorf("%s: %v", p, errs)
		}
	}
}

func TestMultipleErrorsReportedTogetherInLineOrder(t *testing.T) {
	_, errs := Parse(lines("name: T", "steps:",
		"  - {id: Code, type: agent}",
		"  - {id: x, type: robot}",
		"  - {id: y, type: check, run: ok}",
		"  - {id: approve, type: approval}",
		"  - {id: pr, type: pull_request}"))
	if len(errs) != 3 {
		t.Fatalf("want several errors, got %+v", errs)
	}
	for i := 1; i < len(errs); i++ {
		if errs[i].Line < errs[i-1].Line {
			t.Fatalf("not sorted: %+v", errs)
		}
	}
}

func TestEveryErrorHasALine(t *testing.T) {
	bad := []string{
		"", "name: T\nsteps: [", tmpl(pr, code), tmpl(approve, pr), tmpl(code, "- {id: t, type: check, on_fail: {goto: x, max: 0}}", approve, pr),
		tmpl("- {id: c, type: agent}", pr, approve), "name: T\nsteps:\n  - {id: c, nope: 1}\n",
	}
	for _, b := range bad {
		_, errs := Parse(b)
		if len(errs) == 0 {
			t.Errorf("expected errors for %q", b)
		}
		for _, e := range errs {
			if e.Line < 1 {
				t.Errorf("error without a line: %+v for %q", e, b)
			}
		}
	}
}

func TestValidateSpecJSONForm(t *testing.T) {
	raw := `{"name":"X","on_node_lost":"ask","steps":[
	  {"id":"code","type":"agent","profile":"claude"},
	  {"id":"test","type":"check","slots":2,"on_fail":{"goto":"code","max":3}},
	  {"id":"approve","type":"approval"},{"id":"pr","type":"pull_request"}]}`
	var s Spec
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	n, errs := ValidateSpec(s)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if n.Steps[0].Slots != 1 || n.Steps[0].Name != "Code" || n.Steps[0].Needs == nil {
		t.Errorf("not normalised: %+v", n.Steps[0])
	}
	if s.Steps[0].Name != "" {
		t.Error("input must not be modified")
	}
	// the same rules apply, without line numbers
	s.Steps[1].OnFail.Goto = "pr"
	s.Steps[0].Profile = ""
	_, errs = ValidateSpec(s)
	if len(errs) < 2 {
		t.Fatalf("want errors, got %v", errs)
	}
	for _, e := range errs {
		if e.Line != 0 {
			t.Errorf("JSON-form errors have no line: %+v", e)
		}
	}
	_, errs = ValidateSpec(Spec{Name: "X", Steps: []Step{{ID: "a", Type: "visual_test"}}})
	found := false
	for _, e := range errs {
		found = found || strings.Contains(e.Message, "is not a step type")
	}
	if !found {
		t.Errorf("visual_test: %v", errs)
	}
}

func TestRound1StepFields(t *testing.T) {
	spec, errs := Parse(lines(
		"name: R",
		"steps:",
		"  - {id: plan, type: plan, profile: claude, model: opus, effort: high, skills: [style-guide], subagents: [researcher]}",
		"  - id: code",
		"    type: agent",
		"    profile: codex",
		"    model: gpt-5.5",
		"    effort: xhigh",
		"  - id: test",
		"    type: check",
		"    run: |",
		"      set -e",
		"      make lint",
		"      make test",
		"    on_fail: {goto: code, max: 2}",
		"  - {id: approve, type: approval}",
		"  - {id: pr, type: pull_request}",
	))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	p, c, k := spec.Steps[0], spec.Steps[1], spec.Steps[2]
	if p.Name != "Plan" || p.Model != "opus" || p.Effort != "high" || p.Skills[0] != "style-guide" || p.Subagents[0] != "researcher" {
		t.Errorf("plan: %+v", p)
	}
	if c.Skills == nil || c.Subagents == nil || len(c.Skills) != 0 || c.Model != "gpt-5.5" {
		t.Errorf("agent slices must be empty, not nil: %+v", c)
	}
	if k.Run != "set -e\nmake lint\nmake test\n" {
		t.Errorf("multi-line run: %q", k.Run)
	}
	b, _ := json.Marshal(c)
	for _, w := range []string{`"skills":[]`, `"subagents":[]`, `"model":"gpt-5.5"`, `"effort":"xhigh"`} {
		if !strings.Contains(string(b), w) {
			t.Errorf("json form lacks %s: %s", w, b)
		}
	}
}

func TestRound1Validation(t *testing.T) {
	plan := "- {id: plan, type: plan, profile: claude}"
	mustParse(t, tmpl(plan, code, approve, pr))
	mustParse(t, tmpl(plan, code, review, approve, pr))
	// plan rules
	mustParse(t, tmpl(plan, "- {id: plan2, type: plan, profile: claude}", code, approve, pr)) // round 3: several, anywhere
	mustParse(t, tmpl(code, plan, approve, pr))
	expectErrors(t, tmpl("- {id: plan, type: plan}", code, approve, pr), want{3, "needs a profile"})
	expectErrors(t, tmpl("- {id: plan, type: plan, profile: claude, run: make}", code, approve, pr), want{3, "'run' is only for check"})
	expectErrors(t, tmpl("- {id: plan, type: plan, profile: claude, on_fail: {goto: code, max: 1}}", code, approve, pr), want{3, "only for check steps"})
	expectErrors(t, tmpl("- {id: plan, type: plan, profile: claude, on_reject: {goto: code, max: 1}}", code, approve, pr), want{3, "'on_reject' is for review steps"})
	expectErrors(t, tmpl(plan, code, "- {id: test, type: check, on_fail: {goto: plan, max: 1}}", approve, pr), want{5, "names a plan step; it must name an agent"})
	mustParse(t, tmpl("- {id: plan, type: plan, profile: claude, prompt: study, secrets: [KEY_A], needs: [docker], slots: 2}", code, approve, pr))
	// model, effort, skills, subagents
	for _, m := range []string{"opus", "claude-opus-4-7", "gpt-5.5", "anthropic/claude:v1", "opus[1m]"} {
		mustParse(t, tmpl("- {id: code, type: agent, profile: claude, model: '"+m+"'}", approve, pr))
	}
	for _, m := range []string{"-bad", "has space", "semi;colon", strings.Repeat("a", 101)} {
		expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, model: '"+m+"'}", approve, pr), want{3, "not a valid model name"})
	}
	for _, e := range Efforts {
		mustParse(t, tmpl("- {id: code, type: agent, profile: claude, effort: "+e+"}", approve, pr))
	}
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, effort: huge}", approve, pr), want{3, "effort must be one of"})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, skills: [Bad_Name]}", approve, pr), want{3, "not a valid skill name"})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, skills: [a, a]}", approve, pr), want{3, "listed twice"})
	many := "[s1, s2, s3, s4, s5, s6, s7, s8, s9, s10, s11]"
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, skills: "+many+"}", approve, pr), want{3, "At most 10 skills"})
	// helper names are any lowercase name: whether one exists is checked later (flow.CheckSpec)
	mustParse(t, tmpl("- {id: code, type: agent, profile: claude, subagents: [wizard, db-expert]}", approve, pr))
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, subagents: [Wizard]}", approve, pr), want{3, "'Wizard' is not a valid helper name"})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, subagents: [adviser, adviser]}", approve, pr), want{3, "The helper 'adviser' is listed twice"})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, subagents: [a1, a2, a3, a4, a5, a6, a7, a8, a9, a10, a11]}", approve, pr), want{3, "At most 10 helpers"})
	mustParse(t, tmpl("- {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}", "- {id: review, type: reviewer, profile: claude, model: haiku, skills: [x]}", approve, pr))
	// the new fields do not belong on check, approval, pull_request steps
	for _, f := range []string{"model: opus", "effort: low", "skills: [x]", "subagents: [adviser]"} {
		expectErrors(t, tmpl(code, "- {id: test, type: check, "+f+"}", approve, pr), want{4, "is used only with a 'prompt'; the check step 'test' has none."})
		expectErrors(t, tmpl(code, "- {id: pr0, type: approval, "+f+"}", pr), want{4, "only for plan, agent and reviewer steps"})
	}
	// skill (singular) gets a pointer to skills
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, skill: x}", approve, pr), want{3, `"skill" is not a field. Use skills: [name].`})
	// run: many lines are fine, 32 KB is the limit; a check without run stays valid
	mustParse(t, tmpl(code, "- {id: test, type: check, on_fail: {goto: code, max: 1}}", approve, pr))
	big := strings.Repeat("x", MaxRunBytes+1)
	_, errs := ValidateSpec(Spec{Name: "X", Steps: []Step{{ID: "code", Type: TypeAgent, Profile: "claude"},
		{ID: "t", Type: TypeCheck, Run: big, OnFail: &OnFail{Goto: "code", Max: 1}}, {ID: "a", Type: TypeApproval}, {ID: "pr", Type: TypePullRequest}}})
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "too long") {
		t.Errorf("run limit: %v", errs)
	}
}

func TestNormalizeCopiesNewSlices(t *testing.T) {
	in := Spec{Name: "X", Steps: []Step{{ID: "code", Type: TypeAgent, Profile: "claude", Skills: []string{"a"}, Subagents: []string{"adviser"}}}}
	n := in.Normalize()
	n.Steps[0].Skills[0] = "changed"
	n.Steps[0].Subagents[0] = "changed"
	if in.Steps[0].Skills[0] != "a" || in.Steps[0].Subagents[0] != "adviser" {
		t.Error("Normalize must deep-copy Skills and Subagents")
	}
	var old Spec // a pipeline JSON stored before round 1
	if err := json.Unmarshal([]byte(`{"name":"O","on_node_lost":"","steps":[{"id":"code","type":"agent","name":"","profile":"claude","prompt":"","run":"","slots":1,"needs":[],"secrets":[],"on_fail":null}]}`), &old); err != nil {
		t.Fatal(err)
	}
	if st := old.Normalize().Steps[0]; st.Skills == nil || st.Subagents == nil {
		t.Errorf("old JSON must normalise to non-nil slices: %+v", st)
	}
}

func TestRound2Fields(t *testing.T) {
	full := `name: T
steps:
  - {id: code, type: agent, profile: claude}
  - id: look
    type: check
    name: Look at the site
    run: |
      ./scripts/deploy-staging.sh
    profile: claude
    model: claude-sonnet-5-6
    effort: medium
    prompt: |
      Open https://staging.example.com
    needs: [browser]
    secrets: [TEST_USER, TEST_PASSWORD]
    blocking: false
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`
	sp, errs := Parse(full)
	if len(errs) != 0 {
		t.Fatalf("%+v", errs)
	}
	look := sp.Steps[1]
	if look.IsBlocking() || !look.RunsAgent() || look.Model != "claude-sonnet-5-6" || look.Needs[0] != "browser" {
		t.Errorf("look step: %+v", look)
	}
	if !sp.Steps[0].IsBlocking() || sp.Steps[0].Blocking == nil || !*sp.Steps[0].Blocking {
		t.Errorf("Normalize must put true: %+v", sp.Steps[0].Blocking)
	}
	b, _ := json.Marshal(sp.Steps[0])
	if !strings.Contains(string(b), `"blocking":true`) {
		t.Errorf("JSON must carry blocking: %s", b)
	}
	// blocking: false with on_fail
	expectErrors(t, tmpl(code, "- {id: look, type: check, run: x, blocking: false, on_fail: {goto: code, max: 2}}", approve, pr),
		want{4, "The step 'look' only reports (blocking: false), so 'on_fail' has no effect. Remove one of them."})
	// blocking on another type: an error when it says false, or when the YAML names the key
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, blocking: false}", approve, pr), want{3, "'blocking' is only for check steps; step 'code' is a agent step."})
	expectErrors(t, tmpl("- {id: code, type: agent, profile: claude, blocking: true}", approve, pr), want{3, "'blocking' is only for check steps"})
	expectErrors(t, tmpl(code, "- {id: look, type: check, run: x, blocking: maybe}", approve, pr), want{4, "'blocking' must be true or false."})
	// a Spec from JSON (Normalize wrote true everywhere) is fine, false on a reviewer is not
	in := Spec{Name: "X", Steps: []Step{{ID: "code", Type: TypeAgent, Profile: "claude"}, {ID: "review", Type: TypeReviewer, Profile: "claude"},
		{ID: "a", Type: TypeApproval}, {ID: "pr", Type: TypePullRequest}}}
	if _, errs := ValidateSpec(in); len(errs) != 0 {
		t.Errorf("JSON form: %v", errs)
	}
	f := false
	in.Steps[1].Blocking = &f
	if _, errs := ValidateSpec(in); len(errs) != 1 || !strings.Contains(errs[0].Message, "'blocking' is only for check steps") {
		t.Errorf("false on a reviewer: %v", errs)
	}
	// a check with neither run nor prompt is valid in a saved pipeline
	mustParse(t, tmpl(code, "- {id: test, type: check}", approve, pr))
	// RunsAgent
	for _, c := range []struct {
		st   Step
		want bool
	}{
		{Step{Type: TypePlan}, true}, {Step{Type: TypeAgent}, true}, {Step{Type: TypeReviewer}, true},
		{Step{Type: TypeCheck}, false}, {Step{Type: TypeCheck, Prompt: "  \n"}, false}, {Step{Type: TypeCheck, Prompt: "look"}, true},
		{Step{Type: TypeApproval, Prompt: "x"}, false}, {Step{Type: TypePullRequest}, false},
	} {
		if got := c.st.RunsAgent(); got != c.want {
			t.Errorf("RunsAgent(%+v) = %v", c.st, got)
		}
	}
	// a stored copy from before round 2 has no blocking key: true
	var old Spec
	if err := json.Unmarshal([]byte(`{"name":"O","on_node_lost":"","steps":[{"id":"t","type":"check","name":"Tests","profile":"","prompt":"","run":"x","slots":1,"needs":[],"secrets":[],"on_fail":null}]}`), &old); err != nil {
		t.Fatal(err)
	}
	if !old.Steps[0].IsBlocking() || old.Normalize().Steps[0].Blocking == nil {
		t.Error("a missing blocking means true")
	}
}
