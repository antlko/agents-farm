package prompt

import (
	"strings"
	"testing"

	"agent-farm/internal/pipeline"
	"agent-farm/internal/texts"
)

func TestServiceTextLines(t *testing.T) {
	got := ServiceText([]ServiceLine{
		{Name: "crm-db", Kind: "postgres", Note: "Test copy\n## Heading", Vars: []ServiceVar{{Env: "CRM_DB_HOST", Value: "10.0.0.5\nx"}, {Env: "CRM_DB_PASSWORD", Value: "never", Secret: true}}},
		{Name: "api", Kind: "other"},
		{Name: "postgres", Started: true, Images: []string{"postgres:17"}, Hosts: []string{"postgres"}, Vars: []ServiceVar{{Env: "DATABASE_URL", Secret: true}}},
		{Name: "stack", Started: true, Images: []string{"a:1", "b:2"}, Hosts: []string{"a", "b"}, Note: "Two.", Vars: []ServiceVar{{Env: "REDIS_URL", Value: "redis://redis:6379/0"}}},
		{Name: "pg", FromWorker: true},
	})
	want := strings.Join([]string{
		"- crm-db (Postgres, already running): Test copy ## Heading CRM_DB_HOST=10.0.0.5 x, CRM_DB_PASSWORD (secret)",
		"- api (already running)",
		"- postgres (postgres:17, started for this step, empty): host postgres. DATABASE_URL (secret)",
		"- stack (a:1, b:2, started for this step, empty): Two. hosts a, b. REDIS_URL=redis://redis:6379/0",
		"- pg (from the worker)",
	}, "\n")
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "never") {
		t.Fatal("secret value")
	}
}

func TestServicesComeAfterTheSkillsAndOnlyWhenThereAreSome(t *testing.T) {
	in := Input{StepType: pipeline.TypeAgent, Description: "Do it.", Skills: []string{"deploy"}, Services: []ServiceLine{{Name: "crm-db", Kind: "postgres", Vars: []ServiceVar{{Env: "CRM_DB_HOST", Value: "h"}}}}}
	out := Build(in)
	i, j := strings.Index(out, "Read these files before you start"), strings.Index(out, "These services are ready for this step.")
	if i < 0 || j < 0 || j < i || !strings.Contains(out, "- crm-db (Postgres, already running): CRM_DB_HOST=h\nInside this container localhost is the container itself.") {
		t.Fatalf("order or text:\n%s", out)
	}
	in.Services = nil
	if strings.Contains(Build(in), "services") {
		t.Fatal("services without any")
	}
	// the user's own text of the shared text is used, and needs the placeholder
	in.Services = []ServiceLine{{Name: "x"}}
	in.Texts = texts.Set{texts.KeyServices: "Use these:\n{services}"}
	if out := Build(in); !strings.Contains(out, "Use these:\n- x (already running)") {
		t.Fatalf("changed text:\n%s", out)
	}
	in.Texts = texts.Set{texts.KeyServices: "no placeholder"}
	if out := Build(in); !strings.Contains(out, "These services are ready for this step.") {
		t.Fatalf("a text without the placeholder must not be used:\n%s", out)
	}
}
