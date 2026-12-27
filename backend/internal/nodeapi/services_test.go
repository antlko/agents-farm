package nodeapi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-farm/internal/crypt"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

func putService(e *env, project, worker *int64, name string, fields ...store.ServiceFieldRec) store.Service {
	e.k.T.Helper()
	s := store.Service{ProjectID: project, WorkerID: worker, Name: name, Type: store.ServiceExternal, Kind: "postgres"}
	var recs []store.ServiceFieldRec
	for _, f := range fields {
		recs = append(recs, f)
	}
	s.SetFields(recs)
	s, err := e.k.St.Q().CreateService(e.k.Ctx, s, e.k.Clock.Now())
	e.k.Must(err)
	for _, f := range fields {
		if f.Secret {
			e.k.Must(e.k.St.Q().PutServiceSecret(e.k.Ctx, s.ID, f.Key, e.k.Box.Seal(f.Value, crypt.ServiceAAD(s.ID, f.Key))))
		}
	}
	return s
}

func TestSecretsCallHandsOverOnlyThisProjectsAndThisWorkersServiceSecrets(t *testing.T) {
	e := setup(t)
	p, r := e.k.Project("shop", nil)
	other, _ := e.k.Project("other", nil)
	beta := e.k.Worker("beta", 2, nil)
	pw := func(env, v string) store.ServiceFieldRec {
		return store.ServiceFieldRec{Key: "Password", Env: env, Secret: true, Value: v}
	}
	host := store.ServiceFieldRec{Key: "Host", Env: "CRM_DB_HOST", Value: "10.0.0.5"}
	putService(e, &p.ID, nil, "pay", pw("PAY_PASSWORD", "own-project-pass"))
	putService(e, &other.ID, nil, "secret-of-other", pw("OTHER_PASSWORD", "other-project-pass"))
	putService(e, nil, &e.w.ID, "crm-db", host, pw("CRM_DB_PASSWORD", "office-worker-pass"))
	putService(e, nil, &beta.ID, "crm-db", host, pw("CRM_DB_PASSWORD", "beta-worker-pass"))
	putService(e, nil, &e.w.ID, "not-switched", pw("UNUSED_PASSWORD", "not-switched-pass"))
	e.k.Must(e.k.St.Q().SetProjectWorkerServices(e.k.Ctx, p.ID, []string{"crm-db"}))
	e.k.Task(p, r, e.k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"), nil)

	a := e.k.MustClaim(e.w)
	if strings.Join(a.Secrets, ",") != "PAY_PASSWORD,CRM_DB_PASSWORD" && strings.Join(a.Secrets, ",") != "CRM_DB_PASSWORD,PAY_PASSWORD" {
		t.Fatalf("assignment secrets %v", a.Secrets)
	}
	if b, _ := json.Marshal(a); strings.Contains(string(b), "-pass") {
		t.Fatalf("a secret value is in the assignment: %s", b)
	}
	resp, body := e.do("POST", stepPath(a, "/secrets", ""), nil, nil)
	var sr protocol.SecretsResponse
	_ = json.Unmarshal(body, &sr)
	if resp.StatusCode != 200 || len(sr.Secrets) != 2 || sr.Secrets["PAY_PASSWORD"] != "own-project-pass" || sr.Secrets["CRM_DB_PASSWORD"] != "office-worker-pass" {
		t.Fatalf("secrets: %d %s", resp.StatusCode, body)
	}
	for _, leak := range []string{"other-project-pass", "beta-worker-pass", "not-switched-pass"} {
		if strings.Contains(string(body), leak) {
			t.Fatalf("handed over %s", leak)
		}
	}
	// every read is logged under the variable name
	rows, _ := e.k.St.Q().ListSecretLog(e.k.Ctx, p.ID, 10)
	got := map[string]bool{}
	for _, row := range rows {
		got[row.SecretName] = true
	}
	if len(rows) != 2 || !got["PAY_PASSWORD"] || !got["CRM_DB_PASSWORD"] {
		t.Fatalf("log %+v", rows)
	}
	if other, _ := e.k.St.Q().ListSecretLog(e.k.Ctx, other.ID, 10); len(other) != 0 {
		t.Fatalf("the other project was logged: %+v", other)
	}
	// the sealed value is bound to its service and field: another service's id does not open it
	secs, _ := e.k.St.Q().ServiceSecrets(e.k.Ctx, 1)
	if len(secs) == 1 {
		if _, err := e.k.Box.Open(secs[0].ValueEnc, crypt.ServiceAAD(999, secs[0].Key)); err == nil {
			t.Fatal("a sealed secret opened with the wrong service")
		}
	}
}

func TestSecretsCallHandsOverTheSecretsServicesReference(t *testing.T) {
	e := setup(t)
	p, r := e.k.Project("shop", nil)
	other, _ := e.k.Project("other", nil)
	seal := func(project int64, name, v string) {
		e.k.Must(e.k.St.Q().UpsertSecret(e.k.Ctx, project, name, e.k.Box.Seal(v, crypt.SecretAAD(project, name)), e.k.Clock.Now()))
	}
	seal(p.ID, "DB_PASSWORD", "own-db-pass")
	seal(p.ID, "UNUSED_KEY", "unused-pass")
	seal(other.ID, "DB_PASSWORD", "other-db-pass")
	_, err := e.k.St.Q().CreateService(e.k.Ctx, store.Service{ProjectID: &p.ID, Name: "postgres", Type: store.ServiceStarted, Kind: "compose",
		Compose: "services:\n  postgres:\n    image: postgres:17\n    environment:\n      POSTGRES_PASSWORD: ${DB_PASSWORD}\n"}, e.k.Clock.Now())
	e.k.Must(err)
	e.k.Task(p, r, e.k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"), nil)
	a := e.k.MustClaim(e.w)
	if len(a.Secrets) != 0 || strings.Join(a.ServiceSecrets, ",") != "DB_PASSWORD" {
		t.Fatalf("secrets %v service secrets %v", a.Secrets, a.ServiceSecrets)
	}
	resp, body := e.do("POST", stepPath(a, "/secrets", ""), nil, nil)
	var sr protocol.SecretsResponse
	_ = json.Unmarshal(body, &sr)
	if resp.StatusCode != 200 || len(sr.Secrets) != 1 || sr.Secrets["DB_PASSWORD"] != "own-db-pass" {
		t.Fatalf("secrets: %d %s", resp.StatusCode, body)
	}
	for _, leak := range []string{"other-db-pass", "unused-pass"} {
		if strings.Contains(string(body), leak) {
			t.Fatalf("handed over %s", leak)
		}
	}
	rows, _ := e.k.St.Q().ListSecretLog(e.k.Ctx, p.ID, 10)
	if len(rows) != 1 || rows[0].SecretName != "DB_PASSWORD" {
		t.Fatalf("log %+v", rows)
	}
	if rows, _ := e.k.St.Q().ListSecretLog(e.k.Ctx, other.ID, 10); len(rows) != 0 {
		t.Fatalf("the other project was logged: %+v", rows)
	}
}
