package api_test

import (
	"fmt"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/crypt"
	"agent-farm/internal/pipeline"
)

func svcPath(owner string, id int64, rest string) string {
	return fmt.Sprintf("/api/%s/%d/services%s", owner, id, rest)
}

func extInput(name string, fields ...dto.ServiceField) dto.ServiceInput {
	return dto.ServiceInput{Name: name, Type: dto.ServiceExternal, Kind: dto.ServiceKindPostgres, Note: "Test copy.", Fields: fields}
}

func fieldErrors(r resp) map[string]string {
	var b dto.ErrorBody
	r.JSON(&b)
	return b.Fields
}

const redisText = "services:\n  redis:\n    image: redis:8\n    x-farm-env:\n      REDIS_URL: redis://redis:6379/0\n"

func TestServiceSecretsAreNeverInAnAnswer(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	const pw = "pa55-word-never-shown"
	var created dto.Service
	e.call("POST", svcPath("projects", proj.ID, ""), extInput("crm-db",
		dto.ServiceField{Key: "Host", Env: "CRM_DB_HOST", Value: "10.0.0.5"},
		dto.ServiceField{Key: "Password", Env: "CRM_DB_PASSWORD", Secret: true, Value: pw}), 201, &created)
	if created.ID == 0 || created.Fields[1].Value != "" || !created.Fields[1].HasValue || created.Fields[0].Value != "10.0.0.5" || created.UsedBy == nil {
		t.Fatalf("%+v", created)
	}
	for _, r := range []resp{
		e.browser("GET", svcPath("projects", proj.ID, ""), nil),
		e.browser("GET", fmt.Sprintf("/api/projects/%d", proj.ID), nil),
		e.browser("GET", fmt.Sprintf("/api/projects/%d/secret-log", proj.ID), nil),
	} {
		if strings.Contains(string(r.Body), pw) {
			t.Fatalf("a secret is in %s", r.Request.URL.Path)
		}
	}
	var ps dto.ProjectServices
	e.call("GET", svcPath("projects", proj.ID, ""), nil, 200, &ps)
	if len(ps.Own) != 1 || ps.Own[0].Fields[1].Value != "" || !ps.Own[0].Fields[1].HasValue || ps.FromWorkers == nil || ps.Problems == nil {
		t.Fatalf("%+v", ps)
	}
	// stored sealed, never in the fields column
	var inFields, inSecrets int
	e.k.Must(e.k.Pool.QueryRow(e.k.Ctx, `SELECT count(*) FROM services WHERE position($1::bytea in convert_to(fields::text,'UTF8')) > 0`, pw).Scan(&inFields))
	e.k.Must(e.k.Pool.QueryRow(e.k.Ctx, `SELECT count(*) FROM service_secrets WHERE position($1::bytea in value_enc) > 0`, pw).Scan(&inSecrets))
	if inFields != 0 || inSecrets != 0 {
		t.Fatalf("plaintext in the database: %d %d", inFields, inSecrets)
	}
	// an empty value keeps the saved secret; a new one replaces it
	in := extInput("crm-db", dto.ServiceField{Key: "Host", Env: "CRM_DB_HOST", Value: "10.0.0.6"},
		dto.ServiceField{Key: "Password", Env: "CRM_DB_PASSWORD", Secret: true})
	var up dto.Service
	e.call("PUT", svcPath("projects", proj.ID, fmt.Sprintf("/%d", created.ID)), in, 200, &up)
	if !up.Fields[1].HasValue || up.Fields[0].Value != "10.0.0.6" {
		t.Fatalf("%+v", up)
	}
	secs, _ := e.k.St.Q().ServiceSecrets(e.k.Ctx, created.ID)
	if len(secs) != 1 {
		t.Fatalf("secrets %d", len(secs))
	}
	open, err := e.k.Box.Open(secs[0].ValueEnc, crypt.ServiceAAD(created.ID, "Password"))
	if err != nil || open != pw {
		t.Fatalf("kept value %q %v", open, err)
	}
	// a secret that becomes visible needs its value: the saved one is never revealed
	in.Fields[1].Secret = false
	r := e.mustStatus(e.browser("PUT", svcPath("projects", proj.ID, fmt.Sprintf("/%d", created.ID)), in), 400)
	if fieldErrors(r)["fields.1.value"] == "" {
		t.Fatalf("%s", r.Body)
	}
	// a field that is removed takes its secret with it
	e.call("PUT", svcPath("projects", proj.ID, fmt.Sprintf("/%d", created.ID)),
		extInput("crm-db", dto.ServiceField{Key: "Host", Env: "CRM_DB_HOST", Value: "x"}), 200, nil)
	if secs, _ = e.k.St.Q().ServiceSecrets(e.k.Ctx, created.ID); len(secs) != 0 {
		t.Fatalf("a removed field kept its secret: %d", len(secs))
	}
	// delete removes the secrets
	e.mustStatus(e.browser("DELETE", svcPath("projects", proj.ID, fmt.Sprintf("/%d", created.ID)), nil), 204)
	e.mustStatus(e.browser("DELETE", svcPath("projects", proj.ID, fmt.Sprintf("/%d", created.ID)), nil), 404)
}

func TestServiceInputIsChecked(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	post := func(in dto.ServiceInput) map[string]string {
		t.Helper()
		return fieldErrors(e.mustStatus(e.browser("POST", svcPath("projects", proj.ID, ""), in), 400))
	}
	ok := dto.ServiceField{Key: "Host", Env: "CRM_DB_HOST", Value: "h"}
	cases := []struct {
		name  string
		in    dto.ServiceInput
		field string
	}{
		{"a bad name", extInput("Bad Name", ok), "name"},
		{"no type", dto.ServiceInput{Name: "x"}, "type"},
		{"a long note", func() dto.ServiceInput { i := extInput("x", ok); i.Note = strings.Repeat("n", 501); return i }(), "note"},
		{"an unknown kind", func() dto.ServiceInput { i := extInput("x", ok); i.Kind = "oracle"; return i }(), "kind"},
		{"a lower-case variable", extInput("x", dto.ServiceField{Key: "Host", Env: "host", Value: "h"}), "fields.0.env"},
		{"a reserved variable", extInput("x", dto.ServiceField{Key: "Url", Env: "ANTHROPIC_BASE_URL", Value: "h"}), "fields.0.env"},
		{"a reserved variable of the worker", extInput("x", dto.ServiceField{Key: "Url", Env: "DOCKER_HOST", Value: "h"}), "fields.0.env"},
		{"a variable twice", extInput("x", ok, dto.ServiceField{Key: "Other", Env: "CRM_DB_HOST", Value: "h"}), "fields.1.env"},
		{"a field name twice", extInput("x", ok, dto.ServiceField{Key: "Host", Env: "OTHER", Value: "h"}), "fields.1.key"},
		{"a short secret", extInput("x", dto.ServiceField{Key: "P", Env: "PW", Secret: true, Value: "abc"}), "fields.0.value"},
		{"no secret value", extInput("x", dto.ServiceField{Key: "P", Env: "PW", Secret: true}), "fields.0.value"},
		{"a visible value on two lines", extInput("x", dto.ServiceField{Key: "P", Env: "PW", Value: "a\nb"}), "fields.0.value"},
		{"a huge value", extInput("x", dto.ServiceField{Key: "P", Env: "PW", Value: strings.Repeat("v", dto.MaxServiceValueBytes+1)}), "fields.0.value"},
		{"compose in an existing one", func() dto.ServiceInput { i := extInput("x", ok); i.Compose = redisText; return i }(), "compose"},
		{"fields in a started one", dto.ServiceInput{Name: "x", Type: dto.ServiceStarted, Compose: redisText, Fields: []dto.ServiceField{ok}}, "fields"},
		{"no compose", dto.ServiceInput{Name: "x", Type: dto.ServiceStarted}, "compose"},
	}
	for _, c := range cases {
		if got := post(c.in); got[c.field] == "" {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	many := make([]dto.ServiceField, dto.MaxServiceFields+1)
	for i := range many {
		many[i] = dto.ServiceField{Key: fmt.Sprint("k", i), Env: fmt.Sprint("V", i), Value: "v"}
	}
	if got := post(extInput("x", many...)); got["fields"] == "" {
		t.Errorf("21 fields: %v", got)
	}
	// compose problems carry their line
	got := post(dto.ServiceInput{Name: "x", Type: dto.ServiceStarted, Kind: "compose",
		Compose: "services:\n  db:\n    image: postgres:17\n    volumes:\n      - /data:/data\n    ports:\n      - 5432:5432\n"})
	if !strings.Contains(got["compose"], "Line 4: volumes are not available here") || !strings.Contains(got["compose"], "Line 6:") || !strings.Contains(got["compose"], "reaches this service as db") {
		t.Errorf("compose: %q", got["compose"])
	}
	// a preset text is accepted
	var pre []dto.ServicePreset
	e.call("GET", "/api/service-presets", nil, 200, &pre)
	if len(pre) != 3 || pre[0].ID != "postgres" || pre[0].Name != "postgres" {
		t.Fatalf("presets %+v", pre)
	}
	for _, p := range pre {
		e.call("POST", svcPath("projects", proj.ID, ""), dto.ServiceInput{Name: p.Name, Type: dto.ServiceStarted, Kind: p.ID, Compose: p.Compose}, 201, nil)
	}
	// a name is unique in its owner, and 20 at most
	if got := post(dto.ServiceInput{Name: "redis", Type: dto.ServiceStarted, Compose: redisText}); got["name"] == "" {
		t.Errorf("duplicate: %v", got)
	}
	for i := range dto.MaxServicesPerOwner - 3 {
		e.call("POST", svcPath("projects", proj.ID, ""), extInput(fmt.Sprint("s", i)), 201, nil)
	}
	if got := post(extInput("one-too-many")); !strings.Contains(got["name"], "At most 20") {
		t.Errorf("limit: %v", got)
	}
	// an unknown project
	e.mustStatus(e.browser("GET", svcPath("projects", 999, ""), nil), 404)
	e.mustStatus(e.browser("POST", svcPath("workers", 999, ""), extInput("x")), 404)
	// no session
	if r := e.req(newBrowser(), "GET", svcPath("projects", proj.ID, ""), nil, nil); r.StatusCode != 401 {
		t.Errorf("without a session: %d", r.StatusCode)
	}
}

func TestAServiceBelongsToItsOwnerAndItsTypeCannotChange(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	a, b := s1Project(e, "alpha"), s1Project(e, "beta")
	w := e.newWorker("vm")
	var s dto.Service
	e.call("POST", svcPath("projects", a.ID, ""), extInput("crm-db"), 201, &s)
	path := func(owner string, id int64) string { return svcPath(owner, id, fmt.Sprintf("/%d", s.ID)) }
	// another project, or a worker, cannot reach it
	e.mustStatus(e.browser("PUT", path("projects", b.ID), extInput("crm-db")), 404)
	e.mustStatus(e.browser("DELETE", path("projects", b.ID), nil), 404)
	e.mustStatus(e.browser("PUT", path("workers", w.id), extInput("crm-db")), 404)
	e.mustStatus(e.browser("DELETE", path("workers", w.id), nil), 404)
	// the type cannot change
	in := extInput("crm-db")
	in.Type = dto.ServiceStarted
	in.Compose = redisText
	if got := fieldErrors(e.mustStatus(e.browser("PUT", path("projects", a.ID), in), 400)); got["type"] == "" {
		t.Errorf("type: %v", got)
	}
	// the other project does not list it
	var ps dto.ProjectServices
	e.call("GET", svcPath("projects", b.ID, ""), nil, 200, &ps)
	if len(ps.Own) != 0 {
		t.Fatalf("%+v", ps)
	}
}

func TestWorkerServicesTheSwitchAndTheProblems(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	other := s1Project(e, "other")
	w1, w2 := e.newWorker("alpha"), e.newWorker("beta")
	var s1, s2 dto.Service
	e.call("POST", svcPath("workers", w1.id, ""), extInput("crm-db", dto.ServiceField{Key: "Host", Env: "CRM_DB_HOST", Value: "1"}), 201, &s1)
	// the same name on the second worker has its own values
	e.call("POST", svcPath("workers", w2.id, ""), extInput("crm-db", dto.ServiceField{Key: "Host", Env: "CRM_DB_HOST", Value: "2"}), 201, &s2)
	e.call("POST", svcPath("workers", w2.id, ""), dto.ServiceInput{Name: "redis", Type: dto.ServiceStarted, Kind: "redis", Compose: redisText}, 201, nil)

	var list []dto.Service
	e.call("GET", svcPath("workers", w1.id, ""), nil, 200, &list)
	if len(list) != 1 || len(list[0].UsedBy) != 0 || list[0].UsedBy == nil {
		t.Fatalf("%+v", list)
	}
	var ps dto.ProjectServices
	e.call("GET", svcPath("projects", proj.ID, ""), nil, 200, &ps)
	if len(ps.FromWorkers) != 2 || ps.FromWorkers[0].Name != "crm-db" || len(ps.FromWorkers[0].Workers) != 2 || ps.FromWorkers[0].On || ps.FromWorkers[1].Name != "redis" || len(ps.FromWorkers[1].Workers) != 1 || len(ps.Problems) != 0 {
		t.Fatalf("%+v", ps)
	}
	// switching on a name no worker has is refused
	if got := fieldErrors(e.mustStatus(e.browser("PUT", fmt.Sprintf("/api/projects/%d/worker-services", proj.ID), dto.WorkerServiceNames{Names: []string{"nothing"}}), 400)); got["names"] == "" {
		t.Errorf("names: %v", got)
	}
	e.call("PUT", fmt.Sprintf("/api/projects/%d/worker-services", proj.ID), dto.WorkerServiceNames{Names: []string{"crm-db", "redis", "crm-db"}}, 200, &ps)
	if !ps.FromWorkers[0].On || !ps.FromWorkers[1].On {
		t.Fatalf("%+v", ps)
	}
	// redis is on the second worker only: the first one cannot run the project's steps
	if len(ps.Problems) != 1 || ps.Problems[0] != "alpha has no service redis. Add it on the worker's page or switch it off in the project." {
		t.Fatalf("problems %v", ps.Problems)
	}
	// "used by" lists the projects that switched the name on
	e.call("GET", svcPath("workers", w1.id, ""), nil, 200, &list)
	if len(list[0].UsedBy) != 1 || list[0].UsedBy[0].ID != proj.ID {
		t.Fatalf("used_by %+v", list[0].UsedBy)
	}
	// a project that does not use the worker is not listed as using it
	e.call("PATCH", fmt.Sprintf("/api/projects/%d", other.ID), dto.ProjectPatch{AllWorkers: ptr(false), WorkerIDs: []int64{w2.id}}, 200, nil)
	e.call("PUT", fmt.Sprintf("/api/projects/%d/worker-services", other.ID), dto.WorkerServiceNames{Names: []string{"crm-db"}}, 200, nil)
	e.call("GET", svcPath("workers", w1.id, ""), nil, 200, &list)
	if len(list[0].UsedBy) != 1 || list[0].UsedBy[0].ID != proj.ID {
		t.Fatalf("a project that does not use the worker is listed: %+v", list[0].UsedBy)
	}
	switched := func(p dto.Project) map[string]bool {
		var x dto.ProjectServices
		e.call("GET", svcPath("projects", p.ID, ""), nil, 200, &x)
		on := map[string]bool{}
		for _, c := range x.FromWorkers {
			if c.On {
				on[c.Name] = true
			}
		}
		return on
	}
	// renaming one of two holders of a name leaves the switch where it is
	e.call("PUT", svcPath("workers", w1.id, fmt.Sprintf("/%d", s1.ID)), extInput("crm-main", dto.ServiceField{Key: "Host", Env: "CRM_DB_HOST", Value: "1"}), 200, nil)
	if on := switched(proj); !on["crm-db"] || on["crm-main"] {
		t.Fatalf("another worker still has the old name: %v", on)
	}
	// renaming the only holder moves the switch with it
	e.call("PUT", svcPath("workers", w2.id, fmt.Sprintf("/%d", s2.ID)), extInput("crm-eu", dto.ServiceField{Key: "Host", Env: "CRM_DB_HOST", Value: "2"}), 200, nil)
	if on := switched(proj); on["crm-db"] || !on["crm-eu"] || !on["redis"] {
		t.Fatalf("the switch did not follow the rename: %v", on)
	}
	// removing the worker removes its services and their secrets
	var n int
	e.mustStatus(e.browser("DELETE", fmt.Sprintf("/api/workers/%d", w1.id), nil), 204)
	e.k.Must(e.k.Pool.QueryRow(e.k.Ctx, `SELECT count(*) FROM services WHERE worker_id=$1`, w1.id).Scan(&n))
	if n != 0 {
		t.Fatalf("services of a removed worker: %d", n)
	}
	e.mustStatus(e.browser("GET", svcPath("workers", w1.id, ""), nil), 404)
}

func TestTheProjectServiceAndAWorkerServiceWithOneNameAreAProblem(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	w := e.newWorker("alpha")
	e.call("POST", svcPath("workers", w.id, ""), extInput("crm-db"), 201, nil)
	e.call("POST", svcPath("projects", proj.ID, ""), extInput("crm-db"), 201, nil)
	var ps dto.ProjectServices
	e.call("PUT", fmt.Sprintf("/api/projects/%d/worker-services", proj.ID), dto.WorkerServiceNames{Names: []string{"crm-db"}}, 200, &ps)
	if len(ps.Problems) != 1 || !strings.Contains(ps.Problems[0], "crm-db is a service of this project and of a worker") {
		t.Fatalf("%v", ps.Problems)
	}
}

func TestPromptPreviewShowsOwnServicesAndNamesWorkerOnes(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	w := e.newWorker("alpha")
	e.call("POST", svcPath("projects", proj.ID, ""), extInput("crm-db", dto.ServiceField{Key: "Host", Env: "CRM_DB_HOST", Value: "10.0.0.5"},
		dto.ServiceField{Key: "P", Env: "CRM_DB_PASSWORD", Secret: true, Value: "never-shown-1"}), 201, nil)
	e.call("POST", svcPath("workers", w.id, ""), dto.ServiceInput{Name: "redis", Type: dto.ServiceStarted, Kind: "redis", Compose: redisText}, 201, nil)
	e.call("PUT", fmt.Sprintf("/api/projects/%d/worker-services", proj.ID), dto.WorkerServiceNames{Names: []string{"redis"}}, 200, nil)
	var pv dto.PromptPreview
	e.call("POST", "/api/prompts/preview", previewOf(proj.ID, pipeline.Step{ID: "code", Type: "agent", Name: "Code", Profile: "claude"}), 200, &pv)
	all := ""
	for _, p := range pv.Parts {
		all += p.Text
	}
	for _, want := range []string{"- crm-db (Postgres, already running): Test copy. CRM_DB_HOST=10.0.0.5, CRM_DB_PASSWORD (secret)", "- redis (from the worker)", "Inside this container localhost is the container itself."} {
		if !strings.Contains(all, want) {
			t.Errorf("preview lacks %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "never-shown-1") {
		t.Fatal("secret in the preview")
	}
}

func TestProjectServicesNameTheSecretsTheProjectLacks(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	proj := s1Project(e, "shop")
	text := "services:\n  postgres:\n    image: postgres:17\n    environment:\n      POSTGRES_PASSWORD: ${DB_PASSWORD}\n    x-farm-env:\n      DATABASE_URL: postgres://u:${DB_PASSWORD}@postgres/${DB_NAME}\n"
	// saving is not blocked by a missing secret
	e.call("POST", svcPath("projects", proj.ID, ""), dto.ServiceInput{Name: "postgres", Type: dto.ServiceStarted, Kind: "compose", Compose: text}, 201, nil)
	var ps dto.ProjectServices
	e.call("GET", svcPath("projects", proj.ID, ""), nil, 200, &ps)
	if len(ps.Problems) != 2 || !strings.Contains(ps.Problems[0], "DB_NAME") && !strings.Contains(ps.Problems[1], "DB_NAME") {
		t.Fatalf("problems %v", ps.Problems)
	}
	e.mustStatus(e.browser("PUT", "/api/projects/"+itoa(proj.ID)+"/secrets/DB_PASSWORD", dto.SecretValue{Value: "value-1234"}), 204)
	e.call("GET", svcPath("projects", proj.ID, ""), nil, 200, &ps)
	if len(ps.Problems) != 1 || !strings.Contains(ps.Problems[0], "DB_NAME") || strings.Contains(ps.Problems[0], "DB_PASSWORD") {
		t.Fatalf("problems %v", ps.Problems)
	}
	// a reserved name cannot be referenced
	bad := strings.ReplaceAll(text, "${DB_NAME}", "${PATH}")
	e.mustStatus(e.browser("POST", svcPath("projects", proj.ID, ""), dto.ServiceInput{Name: "pg2", Type: dto.ServiceStarted, Kind: "compose", Compose: bad}), 400)
}
