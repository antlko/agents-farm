package pipeline

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBrowserFieldParsesAndNormalises(t *testing.T) {
	src := func(extra string) string {
		return "name: T\nsteps:\n  - {id: code, type: agent, profile: claude" + extra + "}\n  - {id: pr, type: pull_request}\n"
	}
	sp, errs := Parse(src(""))
	if len(errs) != 0 || !sp.Steps[0].UsesBrowser() || sp.Steps[0].Browser != nil {
		t.Fatalf("absent = on: %v %+v", errs, sp.Steps[0])
	}
	if b, _ := json.Marshal(sp.Normalize().Steps[0]); strings.Contains(string(b), "browser") {
		t.Errorf("an absent field is not written: %s", b)
	}
	sp, errs = Parse(src(", browser: true"))
	if len(errs) != 0 || sp.Normalize().Steps[0].Browser != nil {
		t.Errorf("true is normalised to absent: %v %+v", errs, sp.Normalize().Steps[0].Browser)
	}
	sp, errs = Parse(src(", browser: false"))
	n := sp.Normalize().Steps[0]
	if len(errs) != 0 || sp.Steps[0].UsesBrowser() || n.Browser == nil || *n.Browser {
		t.Fatalf("false = off: %v %+v", errs, n.Browser)
	}
	if b, _ := json.Marshal(n); !strings.Contains(string(b), `"browser":false`) {
		t.Errorf("json: %s", b)
	}
	if _, errs = Parse(src(", browser: maybe")); len(errs) == 0 {
		t.Error("a non-bool must be refused")
	}
}

func TestBrowserFieldValidation(t *testing.T) {
	cases := []struct{ name, step, field string }{
		{"approval", "{id: ok, type: approval, browser: false}", "browser"},
		{"approval true", "{id: ok, type: approval, browser: true}", "browser"},
		{"script check", "{id: t, type: check, run: make, browser: false}", "browser"},
		{"off with needs", "{id: c, type: agent, profile: claude, browser: false, needs: [browser]}", "browser"},
		{"prompt check off", "{id: t, type: check, prompt: look, profile: claude, browser: false}", ""},
		{"reviewer off", "{id: r, type: reviewer, profile: claude, browser: false}", ""},
		{"on with needs", "{id: c, type: agent, profile: claude, browser: true, needs: [browser]}", ""},
	}
	for _, c := range cases {
		_, errs := Parse("name: T\nsteps:\n  - {id: a, type: agent, profile: claude}\n  - " + c.step + "\n")
		if c.field == "" {
			if len(errs) != 0 {
				t.Errorf("%s: %v", c.name, errs)
			}
			continue
		}
		if len(errs) == 0 || errs[0].Field != c.field || errs[0].Step == "" {
			t.Errorf("%s: want an error on the browser field, got %v", c.name, errs)
		}
	}
}

func TestApplySpecWritesBrowser(t *testing.T) {
	out := apply(t, valid, func(w *Spec) { f := false; w.Steps[0].Browser = &f })
	if !strings.Contains(out, "browser: false") {
		t.Fatalf("off:\n%s", out)
	}
	back := apply(t, out, func(w *Spec) { w.Steps[0].Browser = nil })
	if strings.Contains(back, "browser") {
		t.Errorf("on removes the key:\n%s", back)
	}
	tr := true
	if got := apply(t, out, func(w *Spec) { w.Steps[0].Browser = &tr }); strings.Contains(got, "browser") {
		t.Errorf("true removes the key:\n%s", got)
	}
}
