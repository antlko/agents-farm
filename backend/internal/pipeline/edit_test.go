package pipeline

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// parseWant parses src and returns its Spec for a test to change.
func parseWant(t *testing.T, src string) Spec {
	t.Helper()
	sp, errs := Parse(src)
	if len(errs) != 0 {
		t.Fatalf("source does not parse: %v\n%s", errs, src)
	}
	return sp.Normalize()
}

func apply(t *testing.T, src string, mod func(w *Spec)) string {
	t.Helper()
	w := parseWant(t, src)
	mod(&w)
	out, spec, errs := ApplySpec(src, w)
	if len(errs) != 0 {
		t.Fatalf("ApplySpec: %v\n%s", errs, src)
	}
	if spec == nil || specKey(*spec) != specKey(w.Normalize()) {
		t.Fatalf("ApplySpec must return the spec of the new text: %+v", spec)
	}
	got, perrs := Parse(out)
	if len(perrs) != 0 || specKey(*got) != specKey(w.Normalize()) {
		t.Fatalf("result does not parse to the wanted spec: %v\n%s", perrs, out)
	}
	return out
}

const commented = `# the Default pipeline
name: Demo # beside the name
on_node_lost: ask
steps:
  # the author
  - id: code # beside code
    type: agent
    profile: claude

    # which model
    model: opus
    prompt: |
      Do the work.
      # this line is part of the prompt
  - {id: test, type: check, run: make test, on_fail: {goto: code, max: 3}} # keep me

  # a stray note

  # review it
  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}} # r
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}

# the end
`

func TestApplySpecNoChangeIsIdentity(t *testing.T) {
	w := parseWant(t, commented)
	out, _, errs := ApplySpec(commented, w)
	if len(errs) != 0 || out != commented {
		t.Fatalf("a spec that equals the YAML must return it as it is: %v", errs)
	}
}

func TestApplySpecOneFieldOneLine(t *testing.T) {
	// the reviewer is a flow step: one key is added inside the braces, every other line is identical
	out := apply(t, commented, func(w *Spec) { w.Steps[2].Model = "claude-opus-5-6" })
	want := strings.Replace(commented, "profile: claude, on_reject: {goto: code, max: 2}} # r",
		"profile: claude, model: claude-opus-5-6, on_reject: {goto: code, max: 2}} # r", 1)
	if out != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	// the same inside the flow on_reject
	out = apply(t, commented, func(w *Spec) { w.Steps[2].OnFail.Max = 4 })
	want = strings.Replace(commented, "{goto: code, max: 2}} # r", "{goto: code, max: 4}} # r", 1)
	if out != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	// a block step: the comment above and the other steps stay as they are
	out = apply(t, commented, func(w *Spec) { w.Steps[0].Effort = "high" })
	if !strings.Contains(out, "  # the author\n  - id: code # beside code\n") || !strings.Contains(out, "    effort: high\n") ||
		!strings.Contains(out, "      # this line is part of the prompt\n") || !strings.Contains(out, "    # which model\n    model: opus\n") {
		t.Errorf("block step:\n%s", out)
	}
	for _, line := range []string{
		"  - {id: test, type: check, run: make test, on_fail: {goto: code, max: 3}} # keep me",
		"  # a stray note", "  # review it", "  - {id: approve, type: approval}", "# the end", "# the Default pipeline",
	} {
		if !strings.Contains(out, line+"\n") {
			t.Errorf("line lost: %q", line)
		}
	}
}

func TestApplySpecNameAndNodeLost(t *testing.T) {
	out := apply(t, commented, func(w *Spec) { w.Name = "Démô 2"; w.OnNodeLost = "wait" })
	want := strings.Replace(commented, "name: Demo # beside the name\non_node_lost: ask\n", "name: Démô 2 # beside the name\non_node_lost: wait\n", 1)
	if out != want {
		t.Errorf("got\n%s", out)
	}
	// clearing on_node_lost removes its line; setting it again adds it below the name
	out = apply(t, commented, func(w *Spec) { w.OnNodeLost = "" })
	if strings.Contains(out, "on_node_lost") || !strings.Contains(out, "name: Demo # beside the name\nsteps:\n") {
		t.Errorf("clear:\n%s", out)
	}
	out2 := apply(t, out, func(w *Spec) { w.OnNodeLost = "retry" })
	if !strings.Contains(out2, "name: Demo # beside the name\non_node_lost: retry\nsteps:\n") {
		t.Errorf("add:\n%s", out2)
	}
	// quotes and a name that needs them
	out = apply(t, "name: 'It''s'\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n",
		func(w *Spec) { w.Name = "Look: here" })
	if !strings.HasPrefix(out, "name: ") || strings.Count(out, "\n") != 5 {
		t.Errorf("quoted name:\n%s", out)
	}
}

func TestApplySpecFlowToBlockKeepsComment(t *testing.T) {
	out := apply(t, commented, func(w *Spec) { w.Steps[1].Run = "echo one\necho two\n" })
	// the line comment `# keep me` is moved above the step, not lost
	want := `  # keep me
  - id: test
    type: check
    run: |
      echo one
      echo two
    on_fail: {goto: code, max: 3}
`
	if !strings.Contains(out, want) {
		t.Errorf("flow to block:\n%s", out)
	}
	if !strings.Contains(out, "\n  # a stray note\n\n  # review it\n  - {id: review") {
		t.Errorf("neighbours changed:\n%s", out)
	}
}

func TestApplySpecLiteralText(t *testing.T) {
	src := "name: X\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - id: test\n    type: check\n    run: |\n      make lint\n      make test\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"
	out := apply(t, src, func(w *Spec) { w.Steps[1].Run = "make lint\nmake test\nmake e2e\n" })
	if !strings.Contains(out, "    run: |\n      make lint\n      make test\n      make e2e\n  - {id: approve") {
		t.Errorf("literal:\n%s", out)
	}
	// text with a colon and a hash stays one value
	out = apply(t, src, func(w *Spec) { w.Steps[1].Run = "echo 'a: b # c'" })
	if !strings.Contains(out, "a: b # c") {
		t.Errorf("colon:\n%s", out)
	}
}

func TestApplySpecAddRemoveMoveRename(t *testing.T) {
	// remove: the block with its comment and blank lines goes
	out := apply(t, commented, func(w *Spec) {
		w.Steps = append(w.Steps[:1], w.Steps[2:]...)
		w.Steps[1].OnFail = nil
		w.Steps[1].Type = TypeAgent
	})
	if strings.Contains(out, "keep me") || !strings.Contains(out, "      # this line is part of the prompt\n  # a stray note\n\n  # review it\n") {
		t.Errorf("remove:\n%s", out)
	}
	// add after a flow neighbour: written in flow style, not default fields
	out = apply(t, commented, func(w *Spec) {
		w.Steps = append(w.Steps[:2], append([]Step{{ID: "lint", Type: TypeCheck, Name: "Tests", Slots: 2, Run: "make lint", Needs: []string{"docker"}}}, w.Steps[2:]...)...)
	})
	if !strings.Contains(out, "(keep me)") && !strings.Contains(out, "  - {id: lint, type: check, run: make lint, slots: 2, needs: [docker]}\n") {
		t.Errorf("add:\n%s", out)
	}
	// move the reviewer up: its comment lines travel with it
	out = apply(t, commented, func(w *Spec) {
		w.Steps[1], w.Steps[2] = w.Steps[2], w.Steps[1]
		w.Steps[1].OnFail = &OnFail{Goto: "code", Max: 2}
	})
	if i, j := strings.Index(out, "id: review"), strings.Index(out, "id: test"); i < 0 || j < 0 || i > j {
		t.Errorf("move:\n%s", out)
	}
	// rename an id: the step keeps its position and comments, and the reference follows
	out = apply(t, commented, func(w *Spec) {
		w.Steps[0].ID = "author"
		w.Steps[1].OnFail.Goto = "author"
		w.Steps[2].OnFail.Goto = "author"
	})
	if !strings.Contains(out, "  - id: author # beside code\n") || strings.Contains(out, "goto: code") {
		t.Errorf("rename:\n%s", out)
	}
}

func TestApplySpecCRLFAndNoFinalNewline(t *testing.T) {
	src := strings.ReplaceAll(commented, "\n", "\r\n")
	out := apply(t, src, func(w *Spec) { w.Steps[2].Model = "opus" })
	if strings.Count(out, "\r\n") != strings.Count(out, "\n") || !strings.Contains(out, "model: opus, on_reject") {
		t.Errorf("CRLF must stay CRLF: %q", out)
	}
	bare := strings.TrimRight(valid, "\n")
	out = apply(t, bare, func(w *Spec) { w.Steps[1].Slots = 2 })
	if strings.HasSuffix(out, "\n") {
		t.Errorf("no final newline must stay: %q", out)
	}
}

func TestApplySpecRefusals(t *testing.T) {
	// a text that cannot be read: its errors, no spec, the text untouched
	for _, bad := range []string{"name: X\nsteps: [\n", "name: X\nmodle: y\nsteps: []\n", "name: X\nsteps:\n  - {type: agent, profile: claude}\n",
		"name: X\nsteps:\n  - {id: a, type: agent, profile: claude}\n  - {id: a, type: approval}\n"} {
		out, spec, errs := ApplySpec(bad, Spec{Name: "Y"})
		if len(errs) == 0 || spec != nil || out != bad || IsCannotEdit(errs) {
			t.Errorf("unreadable YAML: %v %+v %q", errs, spec, out)
		}
	}
	// several steps on one line: the answer is cannot_edit, not a rewrite of the document
	one := "name: X\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"
	flowList := "name: X\nsteps: [{id: code, type: agent, profile: claude}, {id: approve, type: approval}, {id: pr, type: pull_request}]\n"
	multiLine := "name: X\nsteps: [\n  {id: code, type: agent, profile: claude}, {id: approve, type: approval},\n  {id: pr, type: pull_request}]\n"
	_ = one
	for _, src := range []string{flowList, multiLine} {
		w := parseWant(t, src)
		w.Steps[0].Model = "opus"
		out, spec, errs := ApplySpec(src, w)
		if !IsCannotEdit(errs) || spec != nil || out != src || errs[0].Message != "This YAML cannot be edited from the form. Edit the text instead." {
			t.Errorf("shared line: %v\n%s", errs, out)
		}
	}
	// a top-level change still works on such a text
	w := parseWant(t, flowList)
	w.Name = "Z"
	if out, _, errs := ApplySpec(flowList, w); len(errs) != 0 || !strings.HasPrefix(out, "name: Z\nsteps: [{") {
		t.Errorf("top-level edit of a flow list: %v %q", errs, out)
	}
}

func TestApplySpecRoundTripsRound2Fields(t *testing.T) {
	out := apply(t, valid, func(w *Spec) {
		st := &w.Steps[1]
		st.Prompt, st.Profile, st.Model, st.Effort = "Open the site\nand look", "claude", "claude-sonnet-5-6", "medium"
		st.Needs = []string{"browser"}
		st.Skills = []string{"style-guide"}
		st.Subagents = []string{"db-expert"}
		f := false
		st.Blocking = &f
		st.OnFail = nil
	})
	if !strings.Contains(out, "blocking: false") || !strings.Contains(out, "needs: [browser]") {
		t.Errorf("fields:\n%s", out)
	}
	// and back: clearing the prompt, model and the rest removes the keys
	out2 := apply(t, out, func(w *Spec) {
		st := &w.Steps[1]
		st.Prompt, st.Profile, st.Model, st.Effort = "", "", "", ""
		st.Needs, st.Skills, st.Subagents = []string{}, []string{}, []string{}
		tr := true
		st.Blocking = &tr
		st.OnFail = &OnFail{Goto: "code", Max: 2}
	})
	for _, gone := range []string{"prompt", "profile: claude\n    model", "effort", "skills", "subagents"} {
		if strings.Contains(out2, gone) {
			t.Errorf("%q should be gone:\n%s", gone, out2)
		}
	}
}

func TestIsCannotEdit(t *testing.T) {
	if IsCannotEdit(nil) || IsCannotEdit([]Error{{Line: 3, Message: CannotEditMessage}}) || !IsCannotEdit([]Error{{Message: CannotEditMessage}}) {
		t.Error("IsCannotEdit")
	}
}

// Every text a form can hold is written, wherever its key stands in the step.
func TestApplySpecAwkwardTexts(t *testing.T) {
	sources := map[string]string{
		"last key":  "name: T\nsteps:\n  - id: code\n    type: agent\n    profile: claude\n    prompt: x # note\n\n  - {id: test, type: check, run: make}\n",
		"block":     "name: T\nsteps:\n  - id: code\n    type: agent\n    profile: claude\n    prompt: |\n      x\n    skills: [a]\n  - id: test\n    type: check\n    run: |\n      make\n",
		"flow":      "name: T\nsteps:\n  - {id: code, type: agent, profile: claude} # one\n  - {id: test, type: check, run: make} # two\n",
		"line ends": "name: T\r\nsteps:\r\n  - id: code\r\n    type: agent\r\n    profile: claude\r\n    prompt: x\r\n  - id: test\r\n    type: check\r\n    run: make\r\n",
	}
	for name, src := range sources {
		for _, s := range awkward {
			out := apply(t, src, func(w *Spec) { w.Steps[0].Prompt, w.Steps[1].Run = s, s })
			// typing on, and back to a plain text
			out = apply(t, out, func(w *Spec) { w.Steps[0].Prompt, w.Steps[1].Run = s+"z\ny", "make test" })
			if !strings.Contains(out, "run: make test") && !strings.Contains(out, "run: \"make test\"") {
				t.Errorf("%s, %q:\n%s", name, s, out)
			}
		}
	}
	out := apply(t, sources["last key"], func(w *Spec) { w.Steps[0].Prompt = "a\n\n" })
	if !strings.Contains(out, `    prompt: "a\n\n" # note`+"\n\n  - {id: test") {
		t.Errorf("in double quotes, the rest as it was:\n%s", out)
	}
	if out = apply(t, out, func(w *Spec) { w.Steps[0].Prompt = "a\n\nb" }); !strings.Contains(out, "      a\n\n      b\n") {
		t.Errorf("a block again when it can be one:\n%s", out)
	}
}

// ---- property test ----

var propModels = []string{"", "opus", "claude-opus-5-6", "gpt-6.2-sol", "sonnet[1m]"}

// awkward are texts a `|` block cannot always hold: line breaks at the end (Enter
// pressed twice), white space at the start, other line breaks.
var awkward = []string{"a\n\n", "a\n\n\n", "a\nb\n\n", "\n", "\n\n", "\na", "\ta\nb", "\ta\n", "\t\n", "\t", "  a\nb", " \na", "a\n \n", "a\n\tb\n", "a\r\nb", "a\u2028b\nc", "- a\n\n# b\n\n"}

func randomSpec(r *rand.Rand, base Spec) Spec {
	w := base.Normalize()
	pick := func(items ...string) string { return items[r.Intn(len(items))] }
	for i := range w.Steps {
		st := &w.Steps[i]
		switch st.Type {
		case TypeAgent, TypePlan, TypeReviewer:
			if r.Intn(4) == 0 {
				st.Component = pick("", "coder-2", "analyst")
			}
			if r.Intn(12) == 0 {
				st.Component, st.Profile = "Not Valid", ""
			}
			if r.Intn(3) == 0 {
				st.Model = propModels[r.Intn(len(propModels))]
			}
			if r.Intn(4) == 0 {
				st.Effort = pick("", "low", "high", "max")
			}
			if r.Intn(4) == 0 {
				st.Skills = []string{"style-guide", "api"}[:r.Intn(3)]
			}
			if r.Intn(4) == 0 {
				st.Subagents = []string{"researcher", "adviser", "db-expert"}[:r.Intn(4)]
			}
			if r.Intn(4) == 0 {
				st.Machine = pick("", "gpu-box", "pc: big # 1")
			}
			if r.Intn(5) == 0 {
				st.Prompt = pick("", "Be brief.", "Line one\nLine two: with colon\n# not a comment", "Wórk cârefully\nând briéfly", pick(awkward...))
			}
		case TypeCheck:
			if r.Intn(2) == 0 {
				st.Run = pick("", "make test", "set -e\nmake lint\nmake test\n", "echo 'a: b' # c", pick(awkward...))
			}
			if r.Intn(3) == 0 {
				st.Prompt = pick("", "Open the site", "Open:\nthe site\n")
				if strings.TrimSpace(st.Prompt) != "" {
					st.Profile = "claude"
					st.Component = pick("", "tester-2")
				} else {
					st.Component = ""
					st.Profile, st.Model, st.Effort, st.Skills, st.Subagents = "", "", "", []string{}, []string{}
				}
			}
			if r.Intn(4) == 0 {
				f := r.Intn(2) == 0
				st.Blocking = &f
				if !f {
					st.OnFail = nil
				}
			}
		}
		if r.Intn(4) == 0 {
			st.Worker = pick("", "macbook", "Mac Mini: 2")
		}
		if st.Type != TypeApproval && st.Type != TypePullRequest {
			if r.Intn(20) == 0 {
				st.Secrets = []string{"lower case"}
			}
			if r.Intn(20) == 0 {
				st.Slots = 70
			}
			if r.Intn(4) == 0 {
				st.Slots = []int{1, 2, 4, SlotsWholeWorker}[r.Intn(4)]
			}
			if r.Intn(4) == 0 {
				st.Secrets = []string{"A_KEY", "B_KEY"}[:r.Intn(3)]
			}
			if r.Intn(4) == 0 {
				st.Needs = []string{"docker", "browser"}[:r.Intn(3)]
			}
		}
		if r.Intn(5) == 0 {
			st.Name = pick("", "First", "Étape deux", "Tests: all")
			if st.Name == "" {
				st.Name = DefaultName(st.Type)
			}
		}
	}
	if r.Intn(4) == 0 {
		w.Name = pick("Alpha", "Béta", "It's: fine")
	}
	if r.Intn(3) == 0 {
		w.Description = pick("", "One line.", "Whât it dóes: áll # ât once", "- dash first")
	}
	if r.Intn(30) == 0 {
		w.Name = ""
	}
	if r.Intn(4) == 0 {
		w.OnNodeLost = pick("", "ask", "wait", "retry")
	}
	return w
}

func TestApplySpecProperty(t *testing.T) {
	sources := []string{commented, valid, strings.ReplaceAll(commented, "\n", "\r\n"),
		"name: P\ndescription: Old text # note\nsteps:\n  - {id: plan, type: plan, profile: claude}\n  - {id: code, type: agent, profile: claude}\n  - id: test\n    type: check\n    run: make\n  - {id: review, type: reviewer, profile: claude, on_reject: {goto: code, max: 2}}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"}
	r := rand.New(rand.NewSource(7))
	broken := 0
	for n := 0; n < 1200; n++ {
		src := sources[n%len(sources)]
		base := parseWant(t, src)
		w := randomSpec(r, base)
		out, spec, errs := ApplySpec(src, w)
		// a wanted spec that breaks a rule is written too, and its errors are the ones of the rules
		if spec == nil {
			t.Fatalf("case %d: nothing was written: %v\nsrc:\n%s\nwant: %s", n, errs, src, specKey(w))
		}
		if _, verrs := ValidateSpec(w); len(verrs) != len(errs) {
			t.Fatalf("case %d: errors of the text %v, of the spec %v", n, errs, verrs)
		} else if len(verrs) > 0 {
			broken++
		}
		got, perrs := Read(out)
		if got == nil || len(perrs) != len(errs) || specKey(*got) != specKey(w.Normalize()) {
			t.Fatalf("case %d: the result does not read back as the wanted spec: %v\n%s", n, perrs, out)
		}
		for _, e := range errs {
			if e.Line < 1 || e.Field == "" {
				t.Fatalf("case %d: error without a place: %+v\n%s", n, e, out)
			}
		}
		// untouched steps keep their bytes: a step whose spec did not change appears unchanged
		srcLines := splitLines(src)
		for i, r := range Ranges(src) {
			if stepKey(base.Steps[i]) != stepKey(w.Normalize().Steps[i]) {
				continue
			}
			text := strings.Join(srcLines[r.Start-1:r.End], "\n")
			if !strings.Contains(strings.ReplaceAll(out, "\r\n", "\n"), text) {
				t.Fatalf("case %d: step %q changed although the spec did not:\nwant to find\n%s\nin\n%s", n, r.ID, text, out)
			}
		}
		// applying the result again is a no-op
		again, _, errs2 := ApplySpec(out, w)
		if len(errs2) != len(errs) || again != out {
			t.Fatalf("case %d: second apply changed the text: %v", n, errs2)
		}
	}
	if broken < 50 {
		t.Errorf("only %d of the random specs broke a rule", broken)
	}
}

func Example_applySpec() {
	src := "name: A\nsteps:\n  # note\n  - {id: code, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"
	sp, _ := Parse(src)
	w := sp.Normalize()
	w.Steps[0].Model = "opus"
	out, _, _ := ApplySpec(src, w)
	fmt.Print(out)
	// Output:
	// name: A
	// steps:
	//   # note
	//   - {id: code, type: agent, profile: claude, model: opus}
	//   - {id: approve, type: approval}
	//   - {id: pr, type: pull_request}
}

// "Browser" is a checkbox of every step that runs an agent: it survives the form and the YAML both ways.
func TestApplySpecRoundTripsNeedsOfAnAgentStep(t *testing.T) {
	out := apply(t, valid, func(w *Spec) { w.Steps[0].Needs = []string{"browser"} })
	if !strings.Contains(out, "needs: [browser]") {
		t.Fatalf("needs of an agent step:\n%s", out)
	}
	sp, errs := Parse(out)
	if len(errs) != 0 || len(sp.Steps[0].Needs) != 1 || sp.Steps[0].Needs[0] != "browser" || sp.Steps[0].Type != TypeAgent {
		t.Fatalf("parsed back: %v %+v", errs, sp.Steps[0])
	}
	if out2 := apply(t, out, func(w *Spec) { w.Steps[0].Needs = []string{} }); strings.Contains(out2, "needs") {
		t.Errorf("unticked:\n%s", out2)
	}
}
