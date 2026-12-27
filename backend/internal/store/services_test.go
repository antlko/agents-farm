package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"agent-farm/internal/crypt"
	"agent-farm/internal/db/dbtest"
	"agent-farm/internal/store"

	"github.com/jackc/pgx/v5/pgxpool"
)

type svcFix struct {
	pool *pgxpool.Pool
	ctx  context.Context
	q    store.Q
	p    store.Project
	w    store.Worker
	now  time.Time
}

func newSvcFix(t *testing.T) svcFix {
	t.Helper()
	ctx := context.Background()
	pool, _ := dbtest.New(t)
	q := store.New(pool).Q()
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	p, err := q.CreateProject(ctx, store.Project{Name: "shop", Color: "#4C66F0", AllWorkers: true, MaxTasks: 3, TimeLimitS: 7200, OnNodeLost: "ask"}, now)
	if err != nil {
		t.Fatal(err)
	}
	w, err := q.CreateWorker(ctx, "mac-mini", []byte("hash-1"), now)
	if err != nil {
		t.Fatal(err)
	}
	return svcFix{pool, ctx, q, p, w, now}
}

func ptrI(n int64) *int64 { return &n }

func TestServicesCrudAndOwners(t *testing.T) {
	f := newSvcFix(t)
	ext := store.Service{ProjectID: &f.p.ID, Name: "crm-db", Type: store.ServiceExternal, Kind: "postgres", Note: "test copy"}
	ext.SetFields([]store.ServiceFieldRec{{Key: "Host", Env: "CRM_DB_HOST", Value: "10.0.0.5"}, {Key: "Password", Env: "CRM_DB_PASSWORD", Secret: true, Value: "must-not-be-stored"}})
	got, err := f.q.CreateService(f.ctx, ext, f.now)
	if err != nil || got.ID == 0 {
		t.Fatalf("create: %+v %v", got, err)
	}
	fields := got.Fields()
	if len(fields) != 2 || fields[0].Value != "10.0.0.5" || fields[1].Value != "" || !fields[1].Secret {
		t.Fatalf("a secret's value must not be stored: %+v", fields)
	}
	if _, err := f.q.CreateService(f.ctx, ext, f.now); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("same name, same project: %v", err)
	}
	// the same name on a worker is fine; a service with a compose text and no fields too
	st := store.Service{WorkerID: &f.w.ID, Name: "crm-db", Type: store.ServiceStarted, Kind: "postgres", Compose: "services:\n  postgres:\n    image: postgres:17\n"}
	wsvc, err := f.q.CreateService(f.ctx, st, f.now)
	if err != nil || len(wsvc.Fields()) != 0 {
		t.Fatalf("worker service: %+v %v", wsvc, err)
	}
	if _, err := f.q.CreateService(f.ctx, store.Service{Name: "orphan", Type: store.ServiceExternal}, f.now); err == nil {
		t.Error("a service needs an owner")
	}
	if _, err := f.q.CreateService(f.ctx, store.Service{ProjectID: &f.p.ID, WorkerID: &f.w.ID, Name: "both", Type: store.ServiceExternal}, f.now); err == nil {
		t.Error("a service has one owner")
	}
	if l, _ := f.q.ServicesOfProject(f.ctx, f.p.ID); len(l) != 1 || l[0].Name != "crm-db" {
		t.Errorf("project list: %+v", l)
	}
	if l, _ := f.q.ServicesOfWorker(f.ctx, f.w.ID); len(l) != 1 || l[0].Type != store.ServiceStarted {
		t.Errorf("worker list: %+v", l)
	}
	if l, _ := f.q.AllServices(f.ctx); len(l) != 2 {
		t.Errorf("all: %d", len(l))
	}
	// update keeps owner and type
	got.Name, got.Note, got.Type = "crm-main", "new note", store.ServiceStarted
	up, err := f.q.UpdateService(f.ctx, got, f.now.Add(time.Hour))
	if err != nil || up.Name != "crm-main" || up.Note != "new note" || up.Type != store.ServiceExternal || up.ProjectID == nil || !up.UpdatedAt.Equal(f.now.Add(time.Hour)) {
		t.Fatalf("update: %+v %v", up, err)
	}
	if _, err := f.q.UpdateService(f.ctx, store.Service{ID: 99999, Name: "x"}, f.now); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("update of a missing service: %v", err)
	}
	if byID, err := f.q.ServiceByID(f.ctx, wsvc.ID); err != nil || byID.WorkerID == nil || *byID.WorkerID != f.w.ID {
		t.Errorf("by id: %+v %v", byID, err)
	}
	if _, err := f.q.ServiceByID(f.ctx, 99999); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	// deleting a worker's services leaves the project's
	if err := f.q.DeleteServicesOfWorker(f.ctx, f.w.ID); err != nil {
		t.Fatal(err)
	}
	if l, _ := f.q.AllServices(f.ctx); len(l) != 1 {
		t.Errorf("after DeleteServicesOfWorker: %d", len(l))
	}
	if ok, err := f.q.DeleteService(f.ctx, got.ID); !ok || err != nil {
		t.Errorf("delete: %v %v", ok, err)
	}
	if ok, _ := f.q.DeleteService(f.ctx, got.ID); ok {
		t.Error("second delete says it deleted")
	}
}

func TestServiceSecretsAreSealedPerServiceAndKey(t *testing.T) {
	f := newSvcFix(t)
	box, err := crypt.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := f.q.CreateService(f.ctx, store.Service{ProjectID: &f.p.ID, Name: "a", Type: store.ServiceExternal}, f.now)
	b, _ := f.q.CreateService(f.ctx, store.Service{WorkerID: &f.w.ID, Name: "a", Type: store.ServiceExternal}, f.now)
	for _, k := range []string{"Password", "Token"} {
		if err := f.q.PutServiceSecret(f.ctx, a.ID, k, box.Seal("value-"+k, crypt.ServiceAAD(a.ID, k))); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.q.PutServiceSecret(f.ctx, b.ID, "Password", box.Seal("other", crypt.ServiceAAD(b.ID, "Password"))); err != nil {
		t.Fatal(err)
	}
	// replace
	if err := f.q.PutServiceSecret(f.ctx, a.ID, "Password", box.Seal("new", crypt.ServiceAAD(a.ID, "Password"))); err != nil {
		t.Fatal(err)
	}
	secs, err := f.q.ServiceSecrets(f.ctx, a.ID)
	if err != nil || len(secs) != 2 {
		t.Fatalf("secrets: %+v %v", secs, err)
	}
	if v, err := box.Open(secs[0].ValueEnc, crypt.ServiceAAD(a.ID, "Password")); err != nil || v != "new" {
		t.Errorf("open: %q %v", v, err)
	}
	if _, err := box.Open(secs[0].ValueEnc, crypt.ServiceAAD(b.ID, "Password")); err == nil {
		t.Error("a secret opened with another service's AAD")
	}
	if _, err := box.Open(secs[0].ValueEnc, crypt.ServiceAAD(a.ID, "Token")); err == nil {
		t.Error("a secret opened with another key's AAD")
	}
	if all, _ := f.q.ServiceSecretsOf(f.ctx, []int64{a.ID, b.ID}); len(all) != 3 {
		t.Errorf("ServiceSecretsOf: %d", len(all))
	}
	if err := f.q.DeleteServiceSecretsExcept(f.ctx, a.ID, []string{"Password"}); err != nil {
		t.Fatal(err)
	}
	if secs, _ := f.q.ServiceSecrets(f.ctx, a.ID); len(secs) != 1 || secs[0].Key != "Password" {
		t.Errorf("after Except: %+v", secs)
	}
	if err := f.q.DeleteServiceSecretsExcept(f.ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if secs, _ := f.q.ServiceSecrets(f.ctx, a.ID); len(secs) != 0 {
		t.Errorf("after Except nil: %+v", secs)
	}
	if secs, _ := f.q.ServiceSecrets(f.ctx, b.ID); len(secs) != 1 {
		t.Error("another service lost its secret")
	}
	if _, err := f.q.DeleteService(f.ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if secs, _ := f.q.ServiceSecrets(f.ctx, b.ID); len(secs) != 0 {
		t.Error("secrets stay after the service is deleted")
	}
}

func TestProjectWorkerServices(t *testing.T) {
	f := newSvcFix(t)
	p2, err := f.q.CreateProject(f.ctx, store.Project{Name: "blog", Color: "#4C66F0", AllWorkers: true, MaxTasks: 3, TimeLimitS: 7200, OnNodeLost: "ask"}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	names := func() map[int64]string {
		all, err := f.q.AllProjectWorkerServices(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		m := map[int64]string{}
		for _, r := range all {
			m[r.ProjectID] += r.Name + ","
		}
		return m
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.q.SetProjectWorkerServices(f.ctx, f.p.ID, []string{"crm-db", "cache"}))
	must(f.q.SetProjectWorkerServices(f.ctx, p2.ID, []string{"crm-db"}))
	if m := names(); m[f.p.ID] != "cache,crm-db," || m[p2.ID] != "crm-db," {
		t.Fatalf("set: %v", m)
	}
	must(f.q.SetProjectWorkerServices(f.ctx, f.p.ID, []string{"cache", "cache"}))
	if m := names(); m[f.p.ID] != "cache," || m[p2.ID] != "crm-db," {
		t.Fatalf("replace: %v", m)
	}
	must(f.q.SetProjectWorkerServices(f.ctx, f.p.ID, []string{"crm-db", "cache"}))
	must(f.q.RenameProjectWorkerService(f.ctx, "crm-db", "cache"))
	if m := names(); m[f.p.ID] != "cache," || m[p2.ID] != "cache," {
		t.Fatalf("rename (one project already had the new name): %v", m)
	}
	must(f.q.SetProjectWorkerServices(f.ctx, f.p.ID, nil))
	if m := names(); m[f.p.ID] != "" {
		t.Fatalf("clear: %v", m)
	}
	// deleting the project removes its names
	if _, err := f.pool.Exec(f.ctx, `DELETE FROM projects WHERE id=$1`, p2.ID); err != nil {
		t.Fatal(err)
	}
	if m := names(); len(m) != 0 {
		t.Fatalf("after project delete: %v", m)
	}
}
