package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/compose"
	"agent-farm/internal/crypt"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/flow"
	"agent-farm/internal/httpx"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// serviceRoutes: services of a project and of a worker, the names a project switches
// on, and the presets (protocol revision 9, docs/ARCHITECTURE.md "Services").
func (a *App) serviceRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/projects/{id}/services", a.listProjectServices),
		a.sessionRoute("POST /api/projects/{id}/services", a.saveService(ownerProject, false)),
		a.sessionRoute("PUT /api/projects/{id}/services/{sid}", a.saveService(ownerProject, true)),
		a.sessionRoute("DELETE /api/projects/{id}/services/{sid}", a.deleteService(ownerProject)),
		a.sessionRoute("PUT /api/projects/{id}/worker-services", a.putWorkerServices),
		a.sessionRoute("GET /api/workers/{id}/services", a.listWorkerServices),
		a.sessionRoute("POST /api/workers/{id}/services", a.saveService(ownerWorker, false)),
		a.sessionRoute("PUT /api/workers/{id}/services/{sid}", a.saveService(ownerWorker, true)),
		a.sessionRoute("DELETE /api/workers/{id}/services/{sid}", a.deleteService(ownerWorker)),
		a.sessionRoute("GET /api/service-presets", a.servicePresets),
	}
}

type serviceOwner int

const (
	ownerProject serviceOwner = iota
	ownerWorker
)

const (
	maxServiceKeyChars = 64
	maxServiceBody     = 512 << 10
)

var (
	externalKinds = []string{dto.ServiceKindPostgres, dto.ServiceKindMySQL, dto.ServiceKindRedis, dto.ServiceKindHTTP, dto.ServiceKindSSH, dto.ServiceKindOther}
	startedKinds  = []string{dto.ServiceKindPostgres, dto.ServiceKindMySQL, dto.ServiceKindRedis, dto.ServiceKindCompose}
)

func (a *App) servicePresets(w http.ResponseWriter, _ *http.Request) {
	out := []dto.ServicePreset{}
	for _, p := range compose.Presets() {
		out = append(out, dto.ServicePreset{ID: p.ID, Title: p.Title, Name: p.Name, Compose: p.Compose})
	}
	httpx.JSON(w, http.StatusOK, out)
}

func notFoundService(w http.ResponseWriter) {
	httpx.Err(w, dto.ErrNotFound, "That service does not exist (it may have been deleted).", nil)
}

// ---- answers ----

// serviceDTO is a service as the dashboard sees it. A secret's value is never in it:
// HasValue says one is saved.
func serviceDTO(s store.Service, savedSecrets map[string]bool, used []dto.ProjectRef) dto.Service {
	fields := make([]dto.ServiceField, 0)
	for _, f := range s.Fields() {
		if f.Secret {
			fields = append(fields, dto.ServiceField{Key: f.Key, Env: f.Env, Secret: true, Value: "", HasValue: savedSecrets[f.Key]})
			continue
		}
		fields = append(fields, dto.ServiceField{Key: f.Key, Env: f.Env, Value: f.Value, HasValue: f.Value != ""})
	}
	if used == nil {
		used = []dto.ProjectRef{}
	}
	return dto.Service{ID: s.ID, Name: s.Name, Type: s.Type, Kind: s.Kind, Note: s.Note, Fields: fields, Compose: s.Compose,
		UsedBy: used, UpdatedAt: utc(s.UpdatedAt)}
}

// savedSecretKeys says which services have a saved value for which secret field.
func savedSecretKeys(ctx context.Context, q store.Q, rows []store.Service) (map[int64]map[string]bool, error) {
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	secs, err := q.ServiceSecretsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[int64]map[string]bool{}
	for _, s := range secs {
		if out[s.ServiceID] == nil {
			out[s.ServiceID] = map[string]bool{}
		}
		out[s.ServiceID][s.Key] = true
	}
	return out, nil
}

// projectsUsing lists, by service name, the projects that switched the name on and may
// use the worker.
func projectsUsing(ctx context.Context, q store.Q, workerID int64) (map[string][]dto.ProjectRef, error) {
	on, err := q.AllProjectWorkerServices(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := q.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]dto.ProjectRef{}
	for _, p := range projects {
		if !slices.ContainsFunc(on, func(o store.ProjectWorkerService) bool { return o.ProjectID == p.ID }) {
			continue
		}
		if !p.AllWorkers {
			ids, err := q.ProjectWorkerIDs(ctx, p.ID)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(ids, workerID) {
				continue
			}
		}
		for _, o := range on {
			if o.ProjectID == p.ID {
				out[o.Name] = append(out[o.Name], dto.ProjectRef{ID: p.ID, Name: p.Name, Color: p.Color})
			}
		}
	}
	return out, nil
}

func (a *App) workerServiceList(ctx context.Context, q store.Q, workerID int64) ([]dto.Service, error) {
	rows, err := q.ServicesOfWorker(ctx, workerID)
	if err != nil {
		return nil, err
	}
	saved, err := savedSecretKeys(ctx, q, rows)
	if err != nil {
		return nil, err
	}
	used, err := projectsUsing(ctx, q, workerID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.Service, len(rows))
	for i, r := range rows {
		out[i] = serviceDTO(r, saved[r.ID], used[r.Name])
	}
	return out, nil
}

func (a *App) listWorkerServices(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q := a.St.Q()
	if !a.workerExists(r.Context(), q, id) {
		httpx.Err(w, dto.ErrNotFound, "That worker does not exist (it may have been removed).", nil)
		return
	}
	out, err := a.workerServiceList(r.Context(), q, id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (a *App) workerExists(ctx context.Context, q store.Q, id int64) bool {
	wk, err := q.WorkerByID(ctx, id)
	return err == nil && wk.RevokedAt == nil
}

// projectWorkers are the live workers a project may use, by name.
func projectWorkers(ctx context.Context, q store.Q, p store.Project) ([]store.Worker, error) {
	all, err := q.ListWorkers(ctx)
	if err != nil {
		return nil, err
	}
	if p.AllWorkers {
		return all, nil
	}
	ids, err := q.ProjectWorkerIDs(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	var out []store.Worker
	for _, w := range all {
		if slices.Contains(ids, w.ID) {
			out = append(out, w)
		}
	}
	return out, nil
}

func (a *App) projectServices(ctx context.Context, q store.Q, p store.Project) (dto.ProjectServices, error) {
	res := dto.ProjectServices{Own: []dto.Service{}, FromWorkers: []dto.WorkerServiceChoice{}, Problems: []string{}}
	own, err := q.ServicesOfProject(ctx, p.ID)
	if err != nil {
		return res, err
	}
	saved, err := savedSecretKeys(ctx, q, own)
	if err != nil {
		return res, err
	}
	for _, r := range own {
		res.Own = append(res.Own, serviceDTO(r, saved[r.ID], nil))
	}
	workers, err := projectWorkers(ctx, q, p)
	if err != nil {
		return res, err
	}
	all, err := q.AllServices(ctx)
	if err != nil {
		return res, err
	}
	on, err := q.AllProjectWorkerServices(ctx)
	if err != nil {
		return res, err
	}
	chosen := map[string]bool{}
	for _, o := range on {
		if o.ProjectID == p.ID {
			chosen[o.Name] = true
		}
	}
	byName := map[string]*dto.WorkerServiceChoice{}
	for _, wk := range workers {
		for _, s := range all {
			if s.WorkerID == nil || *s.WorkerID != wk.ID {
				continue
			}
			c := byName[s.Name]
			if c == nil {
				c = &dto.WorkerServiceChoice{Name: s.Name, Type: s.Type, Kind: s.Kind, Note: s.Note, Workers: []dto.WorkerRef{}, On: chosen[s.Name]}
				byName[s.Name] = c
			}
			c.Workers = append(c.Workers, dto.WorkerRef{ID: wk.ID, Name: wk.Name})
		}
	}
	// a name that is switched on but that no worker of the project has any more can still be switched off
	for n := range chosen {
		if byName[n] == nil {
			byName[n] = &dto.WorkerServiceChoice{Name: n, Workers: []dto.WorkerRef{}, On: true}
		}
	}
	for _, c := range byName {
		res.FromWorkers = append(res.FromWorkers, *c)
	}
	sort.Slice(res.FromWorkers, func(i, j int) bool { return res.FromWorkers[i].Name < res.FromWorkers[j].Name })
	svcs, err := dispatch.LoadServices(ctx, q)
	if err != nil {
		return res, err
	}
	for _, pr := range svcs.OwnProblems(p.ID) {
		res.Problems = append(res.Problems, pr)
	}
	for _, wk := range workers {
		for _, pr := range svcs.Problems(p.ID, wk.ID, nil) {
			if !slices.Contains(res.Problems, pr) {
				res.Problems = append(res.Problems, pr)
			}
		}
	}
	return res, nil
}

func (a *App) listProjectServices(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q := a.St.Q()
	p, err := q.ProjectByID(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	res, err := a.projectServices(r.Context(), q, p)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

// ---- input ----

// checkedService is a service input that passed, ready to store.
type checkedService struct {
	name, kind, note, text string
	fields                 []store.ServiceFieldRec
	secrets                map[string]string // new or replaced secret values by field key
	keep                   []string          // keys of every secret field, new or kept
}

func invalidFields(f map[string]string) error {
	return &flow.Error{Code: dto.ErrInvalid, Msg: "Some fields need a change.", Fields: f}
}

// checkService validates an input. curType is "" when creating, else the type of the
// saved service (it cannot change); saved are the keys of its saved secrets.
func checkService(in dto.ServiceInput, curType string, saved map[string]bool) (checkedService, map[string]string) {
	f := map[string]string{}
	c := checkedService{name: strings.TrimSpace(in.Name), note: strings.TrimSpace(in.Note), secrets: map[string]string{}}
	typ := in.Type
	switch {
	case curType != "" && (typ == "" || typ == curType):
		typ = curType
	case curType != "":
		f["type"] = "The type cannot change. Add a new service instead."
		return c, f
	case typ != dto.ServiceExternal && typ != dto.ServiceStarted:
		f["type"] = "Choose an existing service or one that is started for each step."
		return c, f
	}
	if !compose.NamePattern.MatchString(c.name) {
		f["name"] = "Use lower-case letters, digits and dashes, starting with a letter (at most 32 characters)."
	}
	if utf8.RuneCountInString(c.note) > dto.MaxServiceNoteChars {
		f["note"] = fmt.Sprintf("At most %d characters.", dto.MaxServiceNoteChars)
	}
	if typ == dto.ServiceStarted {
		c.kind = in.Kind
		if c.kind == "" {
			c.kind = dto.ServiceKindCompose
		}
		if !slices.Contains(startedKinds, c.kind) {
			f["kind"] = "Choose Postgres, MySQL, Redis or your own Compose text."
		}
		if len(in.Fields) > 0 {
			f["fields"] = "A service that is started for each step has no fields. Write its settings in the Compose text."
		}
		c.text = in.Compose
		switch {
		case strings.TrimSpace(c.text) == "":
			f["compose"] = "Write the Compose text, or choose a preset."
		case len(c.text) > dto.MaxServiceCompose:
			f["compose"] = fmt.Sprintf("The text is too long (at most %d KB).", dto.MaxServiceCompose>>10)
		default:
			if _, probs := compose.Parse(c.text); len(probs) > 0 {
				lines := make([]string, len(probs))
				for i, p := range probs {
					lines[i] = p.String()
				}
				f["compose"] = strings.Join(lines, "\n")
			}
		}
		return c, f
	}
	c.kind = in.Kind
	if c.kind == "" {
		c.kind = dto.ServiceKindOther
	}
	if !slices.Contains(externalKinds, c.kind) {
		f["kind"] = "Choose Postgres, MySQL, Redis, HTTP, SSH or Other."
	}
	if strings.TrimSpace(in.Compose) != "" {
		f["compose"] = "An existing service has no Compose text."
	}
	if len(in.Fields) > dto.MaxServiceFields {
		f["fields"] = fmt.Sprintf("At most %d fields.", dto.MaxServiceFields)
		return c, f
	}
	keys, envs := map[string]bool{}, map[string]bool{}
	for i, x := range in.Fields {
		at := func(what string) string { return fmt.Sprintf("fields.%d.%s", i, what) }
		key := strings.TrimSpace(x.Key)
		switch {
		case key == "":
			f[at("key")] = "Give the field a name, for example Host."
		case utf8.RuneCountInString(key) > maxServiceKeyChars || strings.ContainsAny(key, "\r\n"):
			f[at("key")] = fmt.Sprintf("One line, at most %d characters.", maxServiceKeyChars)
		case keys[key]:
			f[at("key")] = "Two fields have this name."
		}
		keys[key] = true
		switch {
		case !pipeline.SecretNamePattern.MatchString(x.Env):
			f[at("env")] = "Use capital letters, digits and underscores, like CRM_DB_HOST."
		case protocol.ReservedServiceEnv(x.Env):
			f[at("env")] = protocol.ReservedServiceEnvMessage(x.Env)
		case envs[x.Env]:
			f[at("env")] = "This variable is used twice."
		}
		envs[x.Env] = true
		switch {
		case len(x.Value) > dto.MaxServiceValueBytes:
			f[at("value")] = fmt.Sprintf("At most %d KB.", dto.MaxServiceValueBytes>>10)
		case x.Secret && x.Value == "":
			if !saved[key] {
				f[at("value")] = "Type a value."
			}
		case x.Secret && len(x.Value) < dto.MinServiceSecretLen:
			f[at("value")] = "At least 4 characters."
		case !x.Secret && x.Value == "":
			f[at("value")] = "Type a value. A saved secret is never shown, so a field that stops being secret needs its value again."
		case !x.Secret && strings.ContainsAny(x.Value, "\r\n"):
			f[at("value")] = "One line. Make the field secret to keep line breaks."
		}
		c.fields = append(c.fields, store.ServiceFieldRec{Key: key, Env: x.Env, Secret: x.Secret, Value: x.Value})
		if x.Secret {
			c.keep = append(c.keep, key)
			if x.Value != "" {
				c.secrets[key] = x.Value
			}
		}
	}
	return c, f
}

// ---- save and delete ----

// serviceOf loads a service and checks it belongs to the owner of the path.
func serviceOf(ctx context.Context, q store.Q, owner serviceOwner, ownerID, sid int64) (store.Service, error) {
	s, err := q.ServiceByID(ctx, sid)
	if err != nil {
		return s, err
	}
	var mine *int64 = s.WorkerID
	if owner == ownerProject {
		mine = s.ProjectID
	}
	if mine == nil || *mine != ownerID {
		return s, store.ErrNotFound
	}
	return s, nil
}

// ownerExists answers 404 text for a missing owner.
func (a *App) ownerExists(ctx context.Context, q store.Q, owner serviceOwner, id int64) error {
	if owner == ownerProject {
		_, err := q.ProjectByID(ctx, id)
		return err
	}
	if !a.workerExists(ctx, q, id) {
		return store.ErrNotFound
	}
	return nil
}

func (a *App) publishServiceChange(owner serviceOwner, id int64, projects []int64) {
	if owner == ownerProject {
		a.Hub.Publish(dto.EventProject, dto.HintProject{ID: id})
	} else {
		a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: id})
	}
	for _, p := range projects {
		if owner == ownerWorker || p != id {
			a.Hub.Publish(dto.EventProject, dto.HintProject{ID: p})
		}
	}
}

// switchedProjects are the projects that switched one of the names on.
func switchedProjects(ctx context.Context, q store.Q, names ...string) ([]int64, error) {
	on, err := q.AllProjectWorkerServices(ctx)
	if err != nil {
		return nil, err
	}
	var out []int64
	for _, o := range on {
		if slices.Contains(names, o.Name) && !slices.Contains(out, o.ProjectID) {
			out = append(out, o.ProjectID)
		}
	}
	return out, nil
}

func (a *App) saveService(owner serviceOwner, update bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		var sid int64
		if update {
			if sid, ok = pathID(w, r, "sid"); !ok {
				return
			}
		}
		var in dto.ServiceInput
		if !httpx.Read(w, r, &in, maxServiceBody) {
			return
		}
		ctx := r.Context()
		var out dto.Service
		var oldName string
		var users []int64
		err := a.St.Tx(ctx, func(q store.Q) error {
			if err := a.ownerExists(ctx, q, owner, id); err != nil {
				return err
			}
			var cur store.Service
			saved := map[string]bool{}
			if update {
				var err error
				if cur, err = serviceOf(ctx, q, owner, id, sid); err != nil {
					return err
				}
				oldName = cur.Name
				secs, err := q.ServiceSecrets(ctx, cur.ID)
				if err != nil {
					return err
				}
				for _, s := range secs {
					saved[s.Key] = true
				}
			}
			curType := ""
			if update {
				curType = cur.Type
			}
			c, f := checkService(in, curType, saved)
			if !update && len(f) == 0 {
				var n int
				if owner == ownerProject {
					rows, err := q.ServicesOfProject(ctx, id)
					if err != nil {
						return err
					}
					n = len(rows)
				} else {
					rows, err := q.ServicesOfWorker(ctx, id)
					if err != nil {
						return err
					}
					n = len(rows)
				}
				if n >= dto.MaxServicesPerOwner {
					f["name"] = fmt.Sprintf("At most %d services here. Delete one first.", dto.MaxServicesPerOwner)
				}
			}
			if len(f) > 0 {
				return invalidFields(f)
			}
			row := store.Service{ID: cur.ID, Name: c.name, Type: curType, Kind: c.kind, Note: c.note, Compose: c.text}
			if !update {
				row.Type = in.Type
				if owner == ownerProject {
					row.ProjectID = &id
				} else {
					row.WorkerID = &id
				}
			}
			row.SetFields(c.fields)
			now := a.F.Now()
			var err error
			if update {
				row, err = q.UpdateService(ctx, row, now)
			} else {
				row, err = q.CreateService(ctx, row, now)
			}
			if errors.Is(err, store.ErrDuplicate) {
				return invalidFields(map[string]string{"name": "There is a service with this name already."})
			}
			if err != nil {
				return err
			}
			for key, val := range c.secrets {
				if err := q.PutServiceSecret(ctx, row.ID, key, a.Box.Seal(val, crypt.ServiceAAD(row.ID, key))); err != nil {
					return err
				}
			}
			if err := q.DeleteServiceSecretsExcept(ctx, row.ID, c.keep); err != nil {
				return err
			}
			// a renamed worker service takes the switches of the projects with it, unless
			// another worker still has the old name
			if update && owner == ownerWorker && oldName != row.Name {
				others, err := q.AllServices(ctx)
				if err != nil {
					return err
				}
				if !slices.ContainsFunc(others, func(s store.Service) bool { return s.WorkerID != nil && s.ID != row.ID && s.Name == oldName }) {
					if err := q.RenameProjectWorkerService(ctx, oldName, row.Name); err != nil {
						return err
					}
				}
			}
			if owner == ownerWorker {
				if users, err = switchedProjects(ctx, q, oldName, row.Name); err != nil {
					return err
				}
			}
			keys := map[string]bool{}
			for _, k := range c.keep {
				keys[k] = true
			}
			var used []dto.ProjectRef
			if owner == ownerWorker {
				m, err := projectsUsing(ctx, q, id)
				if err != nil {
					return err
				}
				used = m[row.Name]
			}
			out = serviceDTO(row, keys, used)
			return nil
		})
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		a.publishServiceChange(owner, id, users)
		status := http.StatusCreated
		if update {
			status = http.StatusOK
		}
		httpx.JSON(w, status, out)
	}
}

func (a *App) deleteService(owner serviceOwner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		sid, ok := pathID(w, r, "sid")
		if !ok {
			return
		}
		ctx := r.Context()
		var users []int64
		err := a.St.Tx(ctx, func(q store.Q) error {
			s, err := serviceOf(ctx, q, owner, id, sid)
			if err != nil {
				return err
			}
			if owner == ownerWorker {
				if users, err = switchedProjects(ctx, q, s.Name); err != nil {
					return err
				}
			}
			_, err = q.DeleteService(ctx, s.ID)
			return err
		})
		if errors.Is(err, store.ErrNotFound) {
			notFoundService(w)
			return
		}
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		a.publishServiceChange(owner, id, users)
		w.WriteHeader(http.StatusNoContent)
	}
}

// putWorkerServices replaces the worker service names a project switches on.
func (a *App) putWorkerServices(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in dto.WorkerServiceNames
	if !httpx.Read(w, r, &in, 64<<10) {
		return
	}
	ctx := r.Context()
	var res dto.ProjectServices
	err := a.St.Tx(ctx, func(q store.Q) error {
		p, err := q.ProjectByID(ctx, id)
		if err != nil {
			return err
		}
		all, err := q.AllServices(ctx)
		if err != nil {
			return err
		}
		on, err := q.AllProjectWorkerServices(ctx)
		if err != nil {
			return err
		}
		var names []string
		for _, n := range in.Names {
			n = strings.TrimSpace(n)
			if !compose.NamePattern.MatchString(n) {
				return invalidFields(map[string]string{"names": "The name " + n + " is not a service name."})
			}
			if slices.Contains(names, n) {
				continue
			}
			already := slices.ContainsFunc(on, func(o store.ProjectWorkerService) bool { return o.ProjectID == id && o.Name == n })
			if !already && !slices.ContainsFunc(all, func(s store.Service) bool { return s.WorkerID != nil && s.Name == n }) {
				return invalidFields(map[string]string{"names": "No worker has a service called " + n + "."})
			}
			names = append(names, n)
		}
		if err := q.SetProjectWorkerServices(ctx, id, names); err != nil {
			return err
		}
		res, err = a.projectServices(ctx, q, p)
		return err
	})
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: id})
	httpx.JSON(w, http.StatusOK, res)
}

// workerServiceNames are the names of the services a worker has (for the hints after
// they are deleted); a read error gives none.
func (a *App) workerServiceNames(ctx context.Context, workerID int64) []string {
	rows, _ := a.St.Q().ServicesOfWorker(ctx, workerID)
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = r.Name
	}
	return names
}
