package pipeline

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Every rule names the line, the step and the YAML key it belongs to.
func TestEveryErrorHasStepAndField(t *testing.T) {
	const ag = "- {id: code, type: agent, profile: claude"
	long := strings.Repeat("x", MaxNameLen+1)
	for _, c := range []struct {
		src         string
		line        int
		step, field string
		msg         string
	}{
		{"name: T\nsteps: []\n", 2, "", "", "The pipeline has no steps. Add a step under 'steps:'."},
		{tmpl(approve), 2, "", "", "The pipeline needs at least one step that does work: plan, agent, check or reviewer."},
		{"steps:\n  " + code + "\n", 1, "", "name", "The pipeline needs a name."},
		{"name: " + long + "\nsteps:\n  " + code + "\n", 1, "", "name", "too long"},
		{"name: T\ndescription: " + strings.Repeat("é", 201) + "\nsteps:\n  " + code + "\n", 2, "", "description", "The description must be one line of at most 200 characters."},
		{"name: T\ndescription: |\n  a\n  b\nsteps:\n  " + code + "\n", 2, "", "description", "The description must be one line of at most 200 characters."},
		{"name: T\non_node_lost: never\nsteps:\n  " + code + "\n", 2, "", "on_node_lost", "ask, wait, retry"},
		{tmpl("- {id: Code, type: agent, profile: claude}"), 3, "Code", "id", "is not valid"},
		{tmpl(code, code), 4, "code", "id", "already used"},
		{tmpl(code, "- {id: x}"), 4, "x", "type", "has no type"},
		{tmpl(code, "- {id: x, type: robot}"), 4, "x", "type", "Unknown step type"},
		{tmpl(code, "- {id: x, type: visual_test}"), 4, "x", "type", "is not a step type"},
		{tmpl(ag + ", name: " + long + "}"), 3, "code", "name", "too long"},
		{tmpl(code, pr, "- {id: pr2, type: pull_request}"), 5, "pr2", "type", "Only one pull_request step is allowed."},
		{tmpl(pr, code), 3, "pr", "type", "There is no agent step before 'Pull request'. Add one or remove the pull request."},
		{tmpl("- {id: code, type: agent}"), 3, "code", "profile", "needs a profile"},
		{tmpl("- {id: t, type: check, prompt: x}"), 3, "t", "profile", "needs a profile"},
		{tmpl(ag + ", component: Coder}"), 3, "code", "component", "'Coder' is not a valid component name. Use lowercase letters, digits and '-', starting with a letter."},
		{tmpl(code, "- {id: pr, type: pull_request, component: coder}"), 4, "pr", "component", "'component' is only for steps that run an agent; step 'pr' is a pull_request step."},
		{tmpl(code, "- {id: ok, type: approval, component: coder}"), 4, "ok", "component", "'component' is only for steps that run an agent; step 'ok' is a approval step."},
		{tmpl("- {id: test, type: check, run: make, component: tester}"), 3, "test", "component", "'component' is used only with a 'prompt'; the check step 'test' has none."},
		{tmpl(code, "- {id: test, type: check, model: opus}"), 4, "test", "model", "only with a 'prompt'"},
		{tmpl(ag + ", model: 'a b'}"), 3, "code", "model", "or remove the line to use the component's model."},
		{tmpl(ag + ", effort: hi}"), 3, "code", "effort", "effort must be one of"},
		{tmpl(ag + ", skills: [A]}"), 3, "code", "skills", "not a valid skill name"},
		{tmpl(ag + ", subagents: [A]}"), 3, "code", "subagents", "not a valid helper name"},
		{tmpl(ag + ", slots: 0}"), 3, "code", "slots", "slots must be 1 or more"},
		{tmpl(ag + ", slots: 65}"), 3, "code", "slots", "from 1 to 64"},
		{tmpl(ag + ", secrets: [a]}"), 3, "code", "secrets", "not a valid secret name"},
		{tmpl(ag + ", needs: [A]}"), 3, "code", "needs", "not a valid capability"},
		{tmpl(ag + ", run: make}"), 3, "code", "run", "'run' is only for check"},
		{tmpl(ag + ", blocking: false}"), 3, "code", "blocking", "'blocking' is only for check"},
		{tmpl(ag + ", on_fail: {goto: code, max: 1}}"), 3, "code", "on_fail", "only for check steps"},
		{tmpl(code, "- {id: t, type: check, on_fail: {goto: x, max: 1}}"), 4, "t", "on_fail", "does not match any step id"},
		{tmpl(code, "- {id: r, type: reviewer, profile: claude, on_reject: {goto: code, max: 11}}"), 4, "r", "on_reject", "from 1 to 10"},
		{tmpl(code, "- {id: r, type: reviewer, profile: claude, on_fail: {goto: code, max: 1}}"), 4, "r", "on_fail", "A review step uses 'on_reject'"},
		{tmpl(code, "- {id: t, type: check, on_reject: {goto: code, max: 1}}"), 4, "t", "on_reject", "A check step uses 'on_fail'"},
		{tmpl(code, pr, "- {id: r, type: reviewer, profile: claude, on_reject: {goto: code, max: 1}}"), 5, "r", "on_reject", "cannot send the task back across it"},
		// errors of the text itself
		{tmpl(ag + ", modle: x}"), 3, "code", "modle", "Unknown key 'modle'"},
		{tmpl(ag + ", skills: x}"), 3, "code", "skills", "must be a list"},
		{tmpl(ag + ", slots: two}"), 3, "code", "slots", "whole number"},
		{tmpl("- {type: agent, profile: [x], id: late}"), 3, "late", "profile", "must be text"},
		{"name: [x]\nsteps: []\n", 1, "", "name", "must be text"},
	} {
		_, errs := Parse(c.src)
		if len(errs) != 1 {
			t.Errorf("want one error containing %q, got %+v\n%s", c.msg, errs, c.src)
			continue
		}
		e := errs[0]
		if e.Line != c.line || e.Step != c.step || e.Field != c.field || !strings.Contains(e.Message, c.msg) {
			t.Errorf("got %+v, want line %d step %q field %q %q\n%s", e, c.line, c.step, c.field, c.msg, c.src)
		}
	}
	b, _ := json.Marshal(Error{Line: 4, Step: "code", Field: "model", Message: "m"})
	if string(b) != `{"line":4,"step":"code","field":"model","message":"m"}` {
		t.Errorf("JSON: %s", b)
	}
}

func TestReadGivesASpecWheneverTheTextIsReadable(t *testing.T) {
	// rules are broken, the text is readable
	src := lines("name: T", "steps:",
		"  - {id: code, type: agent, slots: 0, component: Bad}",
		"  - {id: x, type: robot, secrets: [lower]}",
		"  - {id: pr, type: pull_request}",
		"  - {id: r, type: reviewer, profile: claude, on_fail: {goto: code, max: 99}}")
	spec, errs := Read(src)
	if spec == nil || len(spec.Steps) != 4 || len(errs) < 5 {
		t.Fatalf("spec %+v errors %+v", spec, errs)
	}
	if spec.Steps[0].Slots != 0 || spec.Steps[0].Component != "Bad" || spec.Steps[1].Secrets[0] != "lower" || spec.Steps[3].OnFail.Max != 99 {
		t.Errorf("the spec must hold what the text says: %+v", spec.Steps)
	}
	if p, perrs := Parse(src); p != nil || !reflect.DeepEqual(perrs, errs) {
		t.Errorf("Parse is strict and says the same: %+v", perrs)
	}
	if spec, errs := Read("name: T\nsteps: []\n"); spec == nil || len(spec.Steps) != 0 || len(errs) != 1 {
		t.Errorf("an empty list is readable: %+v %v", spec, errs)
	}
	for _, bad := range []string{
		"", "name: T\nsteps: [", "name: T\nsteps: x\n", tmpl("- {id: , type: agent, profile: claude}"), tmpl("- {id: a, type: check, on_fail: {goto: b}, on_reject: {goto: b}}"), "name: T\n", "name: T\nfoo: 1\nsteps: []\n", tmpl("- {id: a, type: agent, slots: many}"),
		tmpl("- {type: agent, profile: claude}"), tmpl(code, code), tmpl("- {id: a, type: check, blocking: maybe}"), tmpl("- {id: a, a: b}"),
	} {
		if spec, errs := Read(bad); spec != nil || len(errs) == 0 {
			t.Errorf("not readable, so no spec: %+v %v\n%s", spec, errs, bad)
		}
	}
}

// A key whose value is not written yet is no reason to lock the form.
func TestReadKeysWithoutAValue(t *testing.T) {
	const ag = "  - {id: code, type: agent, profile: claude}"
	for _, c := range []struct {
		src         string
		line        int // 0 = no error
		step, field string
		msg         string
		fill        func(w *Spec)
		filled      string
	}{
		{lines("name:", "steps:", ag), 1, "", "name", "The pipeline needs a name.", func(w *Spec) { w.Name = "A" }, lines("name: A", "steps:", ag)},
		{lines("name: T", "on_node_lost: # later", "steps:", ag), 0, "", "", "", func(w *Spec) { w.OnNodeLost = "wait" }, lines("name: T", "on_node_lost: wait # later", "steps:", ag)},
		{lines("name: T", "steps:", "  - id: code", "    type:", "    profile: claude"), 4, "code", "type", "has no type", func(w *Spec) { w.Steps[0].Type, w.Steps[0].Name = "agent", "" },
			lines("name: T", "steps:", "  - id: code", "    type: agent", "    profile: claude")},
		{lines("name: T", "steps:", ag, "  - id: test", "    type: check", "    on_fail: {goto: , max: 2}"), 6, "test", "on_fail", "needs a 'goto'", func(w *Spec) { w.Steps[1].OnFail.Goto = "code" },
			lines("name: T", "steps:", ag, "  - id: test", "    type: check", "    on_fail: {goto: code, max: 2}")},
		{lines("name: T", "steps: # none", "on_node_lost: ask"), 2, "", "", "has no steps", func(w *Spec) { w.Steps = []Step{{ID: "code", Type: TypeAgent, Profile: "claude"}} },
			lines("name: T", "steps: # none", "  - id: code", "    type: agent", "    profile: claude", "on_node_lost: ask")},
	} {
		w, errs := Read(c.src)
		if w == nil {
			t.Errorf("must be readable: %v\n%s", errs, c.src)
			continue
		}
		if c.line == 0 && len(errs) != 0 || c.line > 0 && (len(errs) != 1 || errs[0].Line != c.line || errs[0].Step != c.step || errs[0].Field != c.field || !strings.Contains(errs[0].Message, c.msg)) {
			t.Errorf("errors %+v\n%s", errs, c.src)
		}
		if out, spec, _ := ApplySpec(c.src, *w); spec == nil || out != c.src {
			t.Errorf("no change must keep the text:\n%s", out)
		}
		c.fill(w)
		if out, spec, errs := ApplySpec(c.src, *w); spec == nil || len(errs) != 0 || out != c.filled {
			t.Errorf("filled in: %v\n%s\nwant\n%s", errs, out, c.filled)
		}
	}
}

// A number of slots that is not allowed is the user's: it stays in the text until
// the form sets another one.
func TestApplySpecSlotsBelowOne(t *testing.T) {
	src := lines("name: T", "steps:", "  - id: a", "    type: agent", "    profile: claude", "    slots: 0 # mine", "  - {id: b, type: agent, profile: claude}")
	edit := func(src string, mod func(w *Spec)) (string, *Spec, []Error) {
		w, _ := Read(src)
		mod(w)
		out, spec, errs := ApplySpec(src, *w)
		if spec == nil {
			t.Fatalf("not written: %v\n%s", errs, src)
		}
		return out, spec, errs
	}
	below := func(what string, spec *Spec, errs []Error) {
		t.Helper()
		if spec.Steps[0].Slots != 0 || len(errs) != 1 || errs[0].Step != spec.Steps[0].ID || errs[0].Field != "slots" {
			t.Errorf("%s: slots %d, errors %+v", what, spec.Steps[0].Slots, errs)
		}
	}
	// another step, another field of the step, a renamed step, a moved step, the name of the pipeline
	out, spec, errs := edit(src, func(w *Spec) { w.Steps[1].Prompt = "x" })
	if below("another step", spec, errs); !strings.HasPrefix(out, src[:strings.Index(src, "  - {id: b")]) {
		t.Errorf("another step:\n%s", out)
	}
	out, spec, errs = edit(src, func(w *Spec) { w.Steps[0].Model = "opus" })
	if below("another field", spec, errs); !strings.Contains(out, "    slots: 0 # mine\n    model: opus\n") {
		t.Errorf("another field:\n%s", out)
	}
	out, spec, errs = edit(src, func(w *Spec) { w.Steps[0].ID = "a2" })
	if below("renamed", spec, errs); out != strings.Replace(src, "id: a\n", "id: a2\n", 1) {
		t.Errorf("renamed:\n%s", out)
	}
	if out, _, errs = edit(src, func(w *Spec) { w.Steps[0], w.Steps[1] = w.Steps[1], w.Steps[0] }); !strings.Contains(out, "slots: 0 # mine") || len(errs) != 1 {
		t.Errorf("moved: %v\n%s", errs, out)
	}
	out, spec, errs = edit(src, func(w *Spec) { w.Name = "U" })
	if below("name", spec, errs); out != strings.Replace(src, "name: T", "name: U", 1) {
		t.Errorf("name:\n%s", out)
	}
	out, spec, errs = edit(src, func(w *Spec) {})
	if below("nothing", spec, errs); out != src {
		t.Errorf("nothing:\n%s", out)
	}
	// the form sets a number: it replaces the wrong one
	for n, text := range map[int]string{1: "slots: 1 # mine", 4: "slots: 4 # mine", SlotsWholeWorker: "slots: all # mine"} {
		if out, spec, errs = edit(src, func(w *Spec) { w.Steps[0].Slots = n }); len(errs) != 0 || spec.Steps[0].Slots != n || !strings.Contains(out, text) {
			t.Errorf("set %d: %v\n%s", n, errs, out)
		}
	}
	// a number that is not allowed is written like every other wrong value
	good := strings.Replace(src, "slots: 0", "slots: 2", 1)
	for _, n := range []int{-2, -5} {
		out, spec, errs = edit(good, func(w *Spec) { w.Steps[0].Slots = n })
		if below("wrong number", spec, errs); !strings.Contains(out, fmt.Sprintf("slots: %d # mine", n)) {
			t.Errorf("set %d:\n%s", n, out)
		}
	}
	// 0 is "not set" where the text has a number that is allowed, and on a new step
	out, _, errs = edit(good, func(w *Spec) {
		w.Steps[0].Slots = 0
		w.Steps = append(w.Steps, Step{ID: "c", Type: TypeAgent, Profile: "claude"})
	})
	if len(errs) != 0 || !strings.Contains(out, "slots: 1 # mine") || strings.Count(out, "slots") != 1 {
		t.Errorf("not set: %v\n%s", errs, out)
	}
}

func TestLocate(t *testing.T) {
	src := lines("name: T", "steps:", "  - id: code", "    type: agent", "    profile: claude", "    component: x", "  - {id: look, type: agent, profile: claude}")
	got := Locate(src, []Error{{Step: "look", Field: "component", Message: "a"}, {Step: "code", Field: "component", Message: "b"},
		{Step: "gone", Field: "id", Message: "c"}, {Message: "d"}, {Line: 9, Step: "code", Field: "id", Message: "e"}})
	at := map[string]int{}
	for _, e := range got {
		at[e.Message] = e.Line
	}
	if !reflect.DeepEqual(at, map[string]int{"a": 7, "b": 6, "c": 0, "d": 0, "e": 9}) {
		t.Errorf("lines: %+v", got)
	}
	if got := Locate("x: [", []Error{{Step: "code"}}); len(got) != 1 || got[0].Line != 0 {
		t.Errorf("an unreadable text has no lines: %+v", got)
	}
}

func codes(ws []Warning) string {
	var out []string
	for _, w := range ws {
		out = append(out, w.Step+":"+w.Code)
	}
	return strings.Join(out, " ")
}

func TestWarnings(t *testing.T) {
	files := func(st Step) string {
		switch st.Component {
		case "analyst":
			return "read"
		case "deployer":
			return "scratch"
		}
		if st.Type == TypeAgent {
			return "keep"
		}
		return "read"
	}
	const (
		fix     = "- {id: fix, type: agent, name: Fix, profile: claude}"
		fixRead = "- {id: fix, type: agent, name: Fix, profile: claude, component: analyst}"
		deploy  = "- {id: deploy, type: agent, name: Deploy, profile: claude}"
		dScr    = "- {id: deploy, type: agent, name: Deploy, profile: claude, component: deployer}"
		plan    = "- {id: plan, type: plan, profile: claude}"
	)
	for _, c := range []struct {
		steps []string
		want  string
	}{
		{[]string{code, review, approve, pr}, ""},
		{[]string{code}, ""},
		{[]string{plan, approve, code, approve2, pr}, ""},
		{[]string{code, pr}, "pr:push_without_approval"},
		{[]string{plan, approve, code, pr}, "pr:push_after_approval"},
		{[]string{code, approve, fix, pr}, "pr:push_after_approval"},
		{[]string{code, approve, fixRead, pr}, ""},
		{[]string{code, approve, fix, approve2, pr}, ""},
		{[]string{fixRead, approve, pr}, "pr:nothing_to_push"},
		{[]string{fixRead, pr}, "pr:push_without_approval pr:nothing_to_push"},
		{[]string{code, approve, pr, deploy}, "deploy:after_push"},
		{[]string{code, approve, pr, dScr}, ""},
		{[]string{approve, code}, "approve:nothing_to_approve"},
		{[]string{review}, "review:nothing_to_review"},
		{[]string{plan, review}, ""},
		{[]string{"- {id: t, type: check, run: x}", review}, "review:nothing_to_review"},
		// a way back across the approval does not hide the case
		{[]string{code, approve, fix, "- {id: t, type: check, run: x, on_fail: {goto: code, max: 2}}", pr}, "pr:push_after_approval"},
	} {
		src := tmpl(c.steps...)
		sp, errs := Parse(src)
		if len(errs) != 0 {
			t.Fatalf("%v\n%s", errs, src)
		}
		ws := Warnings(*sp, src, files)
		if ws == nil {
			t.Error("warnings are a list, never null")
		}
		if got := codes(ws); got != c.want {
			t.Errorf("got %q want %q\n%s", got, c.want, src)
		}
		for _, w := range ws {
			if want := 3 + sp.Index(w.Step); w.Line != want || w.Field == "" || w.Message == "" {
				t.Errorf("%+v: want line %d", w, want)
			}
		}
		for _, w := range Warnings(*sp, "", files) {
			if w.Line != 0 {
				t.Errorf("no text, no line: %+v", w)
			}
		}
	}
	// nil files: the usual value of the type, so an agent step changes files
	sp, _ := Parse(tmpl(code, approve, fixRead, pr))
	if got := codes(Warnings(*sp, "", nil)); got != "pr:push_after_approval" {
		t.Errorf("nil files: %q", got)
	}
	for _, s := range Seeds() {
		sp, _ := Parse(s.YAML)
		if ws := Warnings(*sp, s.YAML, files); len(ws) != 0 {
			t.Errorf("%s: %+v", s.Name, ws)
		}
	}
	// the texts
	msg := func(steps ...string) string {
		sp, _ := Parse(tmpl(steps...))
		return Warnings(*sp, "", files)[0].Message
	}
	for _, c := range []struct{ got, want string }{
		{msg(code, pr), "'Pull request' runs without your approval: the branch is pushed as soon as the steps before it pass."},
		{msg(code, approve, fix, pr), "'Pull request' pushes changes made after your last approval: 'Fix' runs after 'Approve'."},
		{msg(fixRead, approve, pr), "No step before 'Pull request' changes files, so it will be skipped."},
		{msg(code, approve, pr, deploy), "Files that 'Deploy' changes are not added to the pull request, because it runs after it."},
		{msg(approve, code), "'Approve' is the first step, so there is nothing to approve yet."},
		{msg(review), "There is nothing before 'Review' for it to read."},
	} {
		if c.got != c.want {
			t.Errorf("got  %s\nwant %s", c.got, c.want)
		}
	}
	b, _ := json.Marshal(Warning{Line: 1, Step: "pr", Field: "type", Code: "after_push", Message: "m"})
	if string(b) != `{"line":1,"step":"pr","field":"type","code":"after_push","message":"m"}` {
		t.Errorf("JSON: %s", b)
	}
}

const approve2 = "- {id: approve2, type: approval}"

func TestApplySpecDescription(t *testing.T) {
	// add below the name, comments kept
	out := apply(t, commented, func(w *Spec) { w.Description = "Code, then: a review." })
	if want := strings.Replace(commented, "name: Demo # beside the name\n", "name: Demo # beside the name\ndescription: 'Code, then: a review.'\n", 1); out != want {
		t.Errorf("add:\n%s", out)
	}
	// change the value on its line, keep the comment
	src := "name: A\ndescription: Old # why\nsteps:\n  " + code + "\n"
	out = apply(t, src, func(w *Spec) { w.Description = "New" })
	if out != strings.Replace(src, "Old", "New", 1) {
		t.Errorf("change:\n%s", out)
	}
	// delete the line when it becomes empty
	out = apply(t, src, func(w *Spec) { w.Description = "" })
	if out != "name: A\nsteps:\n  "+code+"\n" {
		t.Errorf("delete:\n%s", out)
	}
	// both new lines, in order; and on_node_lost goes below an existing description
	out = apply(t, "name: A\nsteps:\n  "+code+"\n", func(w *Spec) { w.Description, w.OnNodeLost = "D", "wait" })
	if !strings.HasPrefix(out, "name: A\ndescription: D\non_node_lost: wait\nsteps:") {
		t.Errorf("two lines:\n%s", out)
	}
	out = apply(t, src, func(w *Spec) { w.OnNodeLost = "wait" })
	if !strings.HasPrefix(out, "name: A\ndescription: Old # why\non_node_lost: wait\nsteps:") {
		t.Errorf("below the description:\n%s", out)
	}
	out = apply(t, src, func(w *Spec) { w.Description, w.OnNodeLost = "", "wait" })
	if !strings.HasPrefix(out, "name: A\non_node_lost: wait\nsteps:") {
		t.Errorf("delete one, add one:\n%s", out)
	}
	// `description:` with nothing after it
	out = apply(t, "name: A\ndescription: # todo\nsteps:\n  "+code+"\n", func(w *Spec) { w.Description = "D" })
	if !strings.HasPrefix(out, "name: A\ndescription: D # todo\n") {
		t.Errorf("empty value:\n%s", out)
	}
	// a pipeline without a name line gets one
	w, _ := Read("# mine\nsteps:\n  " + code + "\n")
	w.Name = "Mine"
	if out, spec, errs := ApplySpec("# mine\nsteps:\n  "+code+"\n", *w); spec == nil || len(errs) != 0 || !strings.HasPrefix(out, "# mine\nname: Mine\nsteps:\n") {
		t.Errorf("name: %v\n%s", errs, out)
	}
}

func TestApplySpecComponent(t *testing.T) {
	// add: after the type; in a flow step inside the braces
	out := apply(t, commented, func(w *Spec) { w.Steps[0].Component = "coder-2"; w.Steps[2].Component = "critic" })
	if !strings.Contains(out, "    type: agent\n    component: coder-2\n    profile: claude\n") || !strings.Contains(out, "  # the author\n  - id: code # beside code\n") {
		t.Errorf("block:\n%s", out)
	}
	if !strings.Contains(out, "- {id: review, type: reviewer, component: critic, profile: claude, on_reject: {goto: code, max: 2}} # r\n") {
		t.Errorf("flow:\n%s", out)
	}
	src := "name: A\nsteps:\n  - id: code\n    type: agent\n    component: coder-2 # mine\n    profile: claude\n"
	if out = apply(t, src, func(w *Spec) { w.Steps[0].Component = "coder-3" }); out != strings.Replace(src, "coder-2", "coder-3", 1) {
		t.Errorf("change:\n%s", out)
	}
	if out = apply(t, src, func(w *Spec) { w.Steps[0].Component = "" }); strings.Contains(out, "component") {
		t.Errorf("delete:\n%s", out)
	}
	// a new step carries it
	out = apply(t, src, func(w *Spec) {
		w.Steps = append(w.Steps, Step{ID: "look", Type: TypeReviewer, Component: "critic", Profile: "claude"})
	})
	if !strings.Contains(out, "  - id: look\n    type: reviewer\n    component: critic\n    profile: claude\n") {
		t.Errorf("new step:\n%s", out)
	}
}

// The form and the YAML always say the same, also while a rule is broken.
func TestApplySpecWritesASpecThatBreaksARule(t *testing.T) {
	for name, c := range map[string]struct {
		mod         func(w *Spec)
		line        int
		step, field string
		text        string
	}{
		"profile":     {func(w *Spec) { w.Steps[2].Profile = "" }, 20, "review", "profile", "- {id: review, type: reviewer, on_reject"},
		"secret":      {func(w *Spec) { w.Steps[1].Secrets = []string{"lower"} }, 15, "test", "secrets", "secrets: [lower]"},
		"slots":       {func(w *Spec) { w.Steps[1].Slots = 99 }, 15, "test", "slots", "slots: 99"},
		"goto":        {func(w *Spec) { w.Steps[1].OnFail.Goto = "review" }, 15, "test", "on_fail", "{goto: review, max: 3}"},
		"name":        {func(w *Spec) { w.Name = "" }, 2, "", "name", `name: "" # beside the name`},
		"description": {func(w *Spec) { w.Description = "a\nb" }, 3, "", "description", `description: "a\nb"`},
	} {
		w := parseWant(t, commented)
		c.mod(&w)
		out, spec, errs := ApplySpec(commented, w)
		if spec == nil || !strings.Contains(out, c.text) {
			t.Errorf("%s: not written: %v\n%s", name, errs, out)
			continue
		}
		if len(errs) != 1 || errs[0].Line != c.line || errs[0].Step != c.step || errs[0].Field != c.field {
			t.Errorf("%s: %+v\n%s", name, errs, out)
		}
		if got, _ := Read(out); got == nil || specKey(*got) != specKey(w.Normalize()) {
			t.Errorf("%s: reading it back gives another spec\n%s", name, out)
		}
		// and back to the first state
		back := parseWant(t, commented)
		if out, _, errs := ApplySpec(out, back); len(errs) != 0 {
			t.Errorf("%s: repaired: %v\n%s", name, errs, out)
		}
	}
	// a source that breaks a rule can be edited too
	src := tmpl("- {id: code, type: agent}", "- {id: test, type: check, slots: 0}")
	w, _ := Read(src)
	w.Steps[0].Profile = "claude"
	out, spec, errs := ApplySpec(src, *w)
	if spec == nil || out != tmpl("- {id: code, type: agent, profile: claude}", "- {id: test, type: check, slots: 0}") || len(errs) != 1 || errs[0].Field != "slots" {
		t.Errorf("source with errors: %v\n%s", errs, out)
	}
	// nothing to change: the text as it is, with its errors
	w, _ = Read(tmpl("- {id: code, type: agent}"))
	if out, spec, errs := ApplySpec(tmpl("- {id: code, type: agent}"), *w); out != tmpl("- {id: code, type: agent}") || spec == nil || len(errs) != 1 {
		t.Errorf("no change: %v %q", errs, out)
	}
	// two steps with one id cannot be read back, so nothing is written
	w2 := parseWant(t, valid)
	w2.Steps[1].ID = "code"
	if out, spec, errs := ApplySpec(valid, w2); spec != nil || out != valid || !IsCannotEdit(errs) {
		t.Errorf("duplicate id: %v", errs)
	}
}

func TestApplySpecEmptyList(t *testing.T) {
	w := parseWant(t, valid)
	w.Steps = nil
	out, spec, errs := ApplySpec(valid, w)
	if spec == nil || out != "name: T\nsteps: []\n" || len(errs) != 1 || !strings.Contains(errs[0].Message, "has no steps") {
		t.Fatalf("remove all: %v %q", errs, out)
	}
	out = applyTo(t, "name: T\nsteps: [] # later\non_node_lost: ask\n", func(w *Spec) {
		w.Steps = []Step{{ID: "code", Type: TypeAgent, Profile: "claude"}, {ID: "ok", Type: TypeApproval}}
	})
	if out != "name: T\nsteps: # later\n  - id: code\n    type: agent\n    profile: claude\n  - id: ok\n    type: approval\non_node_lost: ask\n" {
		t.Errorf("first steps: %q", out)
	}
}

// applyTo is apply for a source that breaks a rule.
func applyTo(t *testing.T, src string, mod func(w *Spec)) string {
	t.Helper()
	w, _ := Read(src)
	if w == nil {
		t.Fatalf("not readable:\n%s", src)
	}
	mod(w)
	out, spec, errs := ApplySpec(src, *w)
	if spec == nil || len(errs) != 0 {
		t.Fatalf("ApplySpec: %v\n%s", errs, out)
	}
	return out
}

func TestStoredCopiesWithoutTheNewKeys(t *testing.T) {
	var old Spec
	if err := json.Unmarshal([]byte(`{"name":"O","on_node_lost":"","steps":[{"id":"code","type":"agent","name":"Code","profile":"claude"}]}`), &old); err != nil {
		t.Fatal(err)
	}
	n, errs := ValidateSpec(old)
	if len(errs) != 0 || n.Description != "" || n.Steps[0].Component != "" {
		t.Errorf("%+v %v", n, errs)
	}
	b, _ := json.Marshal(n)
	if !strings.Contains(string(b), `"description":""`) || !strings.Contains(string(b), `"component":""`) {
		t.Errorf("JSON form: %s", b)
	}
}

// Machine steps: a step can name a worker and a model machine.
func TestWorkerAndMachineFields(t *testing.T) {
	ok := tmpl("- {id: research, type: plan, worker: macbook, machine: gpu-box, model: qwen3-30b, profile: opencode}",
		"- {id: code, type: agent, machine: gpu-box, model: 'org/model:q4@1+x', profile: claude}",
		"- {id: test, type: check, run: make, worker: macbook}",
		"- {id: ok, type: approval, worker: macbook}")
	s, errs := Parse(ok)
	if len(errs) != 0 {
		t.Fatalf("%+v", errs)
	}
	if st := s.Steps[0]; st.Worker != "macbook" || st.Machine != "gpu-box" || st.Model != "qwen3-30b" {
		t.Errorf("%+v", st)
	}
	b, _ := json.Marshal(s.Steps[2])
	if !strings.Contains(string(b), `"profile":"","worker":"macbook","machine":"",`) {
		t.Errorf("the keys stand right after profile: %s", b)
	}
	// profile "" = opencode on a machine; round trip through the editor
	src := tmpl("- {id: a, type: agent, machine: PC, model: m1}")
	if _, errs := Parse(src); len(errs) != 0 {
		t.Fatalf("%+v", errs)
	}
	want, _ := Parse(src)
	w := *want
	w.Steps[0].Worker, w.Steps[0].Machine, w.Steps[0].Model = "w1", "PC2", "m2"
	out, got, errs := ApplySpec(src, w)
	if len(errs) != 0 || got == nil || got.Steps[0].Worker != "w1" || got.Steps[0].Machine != "PC2" || !strings.Contains(out, "worker: w1") {
		t.Fatalf("%v %s", errs, out)
	}
	w.Steps[0].Worker, w.Steps[0].Machine, w.Steps[0].Model, w.Steps[0].Profile = "", "", "", "claude"
	out, _, errs = ApplySpec(out, w)
	if len(errs) != 0 || strings.Contains(out, "worker") || strings.Contains(out, "machine") {
		t.Fatalf("%v %s", errs, out)
	}

	long := strings.Repeat("x", MaxWorkerNameLen+1)
	ag := "- {id: code, type: agent, machine: PC, model: m, profile: claude"
	for _, c := range []struct {
		src         string
		step, field string
		msg         string
	}{
		{tmpl("- {id: code, type: agent, machine: PC, profile: claude}"), "code", "model", "needs a model"},
		{tmpl("- {id: code, type: agent, machine: PC, model: 'a b'}"), "code", "model", "not a valid model name"},
		{tmpl(ag + ", effort: extreme}"), "code", "effort", "must be one of"},
		{tmpl(ag + ", subagents: [researcher]}"), "code", "subagents", "cannot be set"},
		{tmpl("- {id: code, type: agent, machine: PC, model: m, profile: gemini}"), "code", "profile", "must be one of"},
		{tmpl(code, "- {id: t, type: check, run: make, machine: PC}"), "t", "machine", "only for steps that run an agent"},
		{tmpl(code, "- {id: ok, type: approval, machine: PC}"), "ok", "machine", "only for steps that run an agent"},
		{tmpl("- {id: code, type: agent, profile: claude, machine: " + long + ", model: m}"), "code", "machine", "too long"},
		{tmpl("- {id: code, type: agent, profile: claude, worker: " + long + "}"), "code", "worker", "too long"},
		{tmpl("- {id: code, type: agent, profile: claude, worker: [a]}"), "code", "worker", "must be text"},
	} {
		_, errs := Parse(c.src)
		if len(errs) != 1 || errs[0].Step != c.step || errs[0].Field != c.field || !strings.Contains(errs[0].Message, c.msg) {
			t.Errorf("want %s/%s %q, got %+v\n%s", c.step, c.field, c.msg, errs, c.src)
		}
	}
	// a long model name that only a machine allows
	if _, errs := Parse(tmpl("- {id: a, type: agent, machine: PC, model: " + strings.Repeat("m", 128) + "}")); len(errs) != 0 {
		t.Errorf("%+v", errs)
	}
	if _, errs := Parse(tmpl("- {id: a, type: agent, machine: PC, model: " + strings.Repeat("m", 129) + "}")); len(errs) != 1 {
		t.Errorf("%+v", errs)
	}
}

// A step on a model machine may set an effort: the machine's model decides which levels
// it takes (checked at task start), the pipeline only knows the names.
func TestEffortOnAMachineStep(t *testing.T) {
	src := tmpl("- {id: a, type: agent, machine: PC, model: m1, effort: xhigh}")
	s, errs := Parse(src)
	if len(errs) != 0 || s.Steps[0].Effort != "xhigh" || s.Steps[0].Machine != "PC" {
		t.Fatalf("%+v %+v", errs, s)
	}
	for _, lvl := range Efforts {
		if _, errs := Parse(tmpl("- {id: a, type: agent, machine: PC, model: m1, effort: " + lvl + "}")); len(errs) != 0 {
			t.Errorf("%s: %+v", lvl, errs)
		}
	}
	// the editor writes it, changes it and takes it out again
	w := *s
	w.Steps[0].Effort = "low"
	out, got, errs := ApplySpec(src, w)
	if len(errs) != 0 || got == nil || got.Steps[0].Effort != "low" || !strings.Contains(out, "effort: low") || strings.Contains(out, "xhigh") {
		t.Fatalf("%v\n%s", errs, out)
	}
	w.Steps[0].Effort = ""
	out, got, errs = ApplySpec(out, w)
	if len(errs) != 0 || got == nil || got.Steps[0].Effort != "" || strings.Contains(out, "effort") {
		t.Fatalf("%v\n%s", errs, out)
	}
	// the machine's step with no effort stays as it was: the server's choice
	if s2, errs := Parse(tmpl("- {id: a, type: agent, machine: PC, model: m1}")); len(errs) != 0 || s2.Steps[0].Effort != "" {
		t.Errorf("%+v %+v", errs, s2)
	}
	// still refused where there is no agent
	if _, errs := Parse(tmpl(code, "- {id: ok, type: approval, effort: high}")); len(errs) != 1 || errs[0].Field != "effort" {
		t.Errorf("%+v", errs)
	}
}

// A plan or agent step may say whether it asks questions: it parses, the editor writes
// it, changes it and takes it out, and it is refused with a wrong word or on a step
// that cannot ask.
func TestAsksOnAStep(t *testing.T) {
	src := tmpl("- {id: a, type: agent, profile: claude, asks: once}")
	s, errs := Parse(src)
	if len(errs) != 0 || s.Steps[0].Asks != "once" {
		t.Fatalf("%+v %+v", errs, s)
	}
	for _, v := range AsksValues {
		if _, errs := Parse(tmpl("- {id: a, type: plan, profile: claude, asks: " + v + "}")); len(errs) != 0 {
			t.Errorf("%s: %+v", v, errs)
		}
	}
	w := *s
	w.Steps[0].Asks = "never"
	out, got, errs := ApplySpec(src, w)
	if len(errs) != 0 || got == nil || got.Steps[0].Asks != "never" || !strings.Contains(out, "asks: never") || strings.Contains(out, "once") {
		t.Fatalf("%v\n%s", errs, out)
	}
	w.Steps[0].Asks = ""
	out, got, errs = ApplySpec(out, w)
	if len(errs) != 0 || got == nil || got.Steps[0].Asks != "" || strings.Contains(out, "asks") {
		t.Fatalf("%v\n%s", errs, out)
	}
	if _, errs := Parse(tmpl("- {id: a, type: agent, profile: claude, asks: always}")); len(errs) != 1 || errs[0].Field != "asks" || !strings.Contains(errs[0].Message, "asks must be one of") {
		t.Errorf("%+v", errs)
	}
	for _, other := range []string{"- {id: r, type: reviewer, profile: claude, asks: once}", "- {id: ok, type: approval, asks: once}", "- {id: t, type: check, run: make, asks: once}"} {
		if _, errs := Parse(tmpl(code, other)); len(errs) != 1 || errs[0].Field != "asks" {
			t.Errorf("%s: %+v", other, errs)
		}
	}
}
