package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/farmfiles"
	"agent-farm/internal/flow"
	"agent-farm/internal/github"
	"agent-farm/internal/gitlab"
	"agent-farm/internal/httpx"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/store"
)

// farmFileRoutes: the farm as files: download,
// compare, apply. The server stores no upload: the browser sends the files of a
// comparison back when it applies them, and they are checked again then.
func (a *App) farmFileRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/farm-files", a.downloadFarmFiles),
		a.sessionRoute("POST /api/farm-files/check", a.checkFarmZIP),
		a.sessionRoute("POST /api/farm-files/check-repository", a.checkFarmRepository),
		a.sessionRoute("POST /api/farm-files/apply", a.applyFarmFiles),
	}
}

// farmState loads what the farm files describe.
func farmState(ctx context.Context, q store.Q) (farmfiles.State, error) {
	var st farmfiles.State
	ps, err := q.ListPipelines(ctx)
	if err != nil {
		return st, err
	}
	projects, err := q.ListProjects(ctx)
	if err != nil {
		return st, err
	}
	defaultOf := map[int64][]string{}
	for _, p := range projects {
		if p.DefaultPipelineID != nil {
			defaultOf[*p.DefaultPipelineID] = append(defaultOf[*p.DefaultPipelineID], p.Name)
		}
	}
	for _, p := range ps {
		st.Pipelines = append(st.Pipelines, farmfiles.Pipeline{Name: p.Name, YAML: p.YAML, DefaultOf: defaultOf[p.ID]})
	}
	if _, st.Agents, err = resolveAgents(ctx, q, nil); err != nil {
		return st, err
	}
	if st.ChangedIn, err = q.AgentProjects(ctx); err != nil {
		return st, err
	}
	changed, err := q.SharedTexts(ctx)
	st.Texts = changed
	return st, err
}

func (a *App) downloadFarmFiles(w http.ResponseWriter, r *http.Request) {
	st, err := farmState(r.Context(), a.St.Q())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	b, err := farmfiles.Zip(farmfiles.Write(st))
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="farm-files-`+a.F.Now().UTC().Format("2006-01-02")+`.zip"`)
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// sendPlan compares the farm with files and answers with the result. errs are the
// problems found while the files were unpacked or fetched.
func (a *App) sendPlan(w http.ResponseWriter, r *http.Request, source dto.FarmFilesSource, files []farmfiles.File, errs []agents.FileError) {
	now, err := farmState(r.Context(), a.St.Q())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	next, notes, more := farmfiles.ReadFiles(r.Context(), files, now)
	if r.Context().Err() != nil {
		return // the browser is gone
	}
	plan := dto.FarmFilesPlan{Source: source, Errors: append(append([]agents.FileError{}, errs...), more...), Notes: notes,
		Items: []farmfiles.Item{}, Files: []farmfiles.File{}}
	if len(plan.Errors) == 0 {
		plan.Items, plan.Files, plan.State = farmfiles.Compare(now, next), farmfiles.Kept(files), now.Hash()
	}
	httpx.JSON(w, http.StatusOK, plan)
}

func (a *App) checkFarmZIP(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, dto.MaxFarmFilesZIP))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpx.Err(w, dto.ErrTooLarge, fmt.Sprintf("The ZIP is too large (at most %d MB).", dto.MaxFarmFilesZIP>>20), nil)
			return
		}
		httpx.Err(w, dto.ErrInvalid, "The upload was cut short. Try again.", nil)
		return
	}
	if len(b) == 0 {
		httpx.Err(w, dto.ErrInvalid, "Choose a ZIP file.", nil)
		return
	}
	files, errs := farmfiles.ReadZip(b)
	if files == nil {
		httpx.Err(w, dto.ErrInvalid, errs[0].Message, nil)
		return
	}
	a.sendPlan(w, r, dto.FarmFilesSource{Kind: dto.FarmFilesZIP}, files, errs)
}

var branchPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)

// repoNamePart is one part of a repository's path on GitHub or GitLab.
var repoNamePart = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,255}$`)

// farmRepository returns the parts of a repository address that is on the
// account's server, or false: the token may not go anywhere else.
func farmRepository(acc store.GitAccount, raw string) ([]string, bool) {
	if !sameOrigin(raw, acc.BaseURL) {
		return nil, false
	}
	var parts []string
	if acc.Provider == dto.ProviderGitLab {
		p, ok := gitlab.ProjectPath(acc.BaseURL, raw)
		if !ok {
			return nil, false
		}
		parts = strings.Split(p, "/")
	} else {
		owner, name, ok := github.ParseRepo(raw)
		if !ok {
			return nil, false
		}
		parts = []string{owner, name}
	}
	for _, p := range parts {
		if !repoNamePart.MatchString(p) || p == "." || p == ".." {
			return nil, false
		}
	}
	return parts, true
}

func (a *App) checkFarmRepository(w http.ResponseWriter, r *http.Request) {
	var req dto.FarmFilesRepository
	if !httpx.Read(w, r, &req, 16<<10) {
		return
	}
	ctx := r.Context()
	req.URL, req.Branch = strings.TrimSpace(req.URL), strings.TrimSpace(req.Branch)
	req.Folder = strings.TrimSuffix(strings.TrimSpace(req.Folder), "/")
	f := fieldErrs{}
	acc, err := a.St.Q().GitAccountByID(ctx, req.GitAccountID)
	var parts []string
	switch {
	case errors.Is(err, store.ErrNotFound):
		f["git_account_id"] = "Choose a git account."
	case err != nil:
		httpx.FromError(w, err)
		return
	default:
		var ok bool
		if parts, ok = farmRepository(acc, req.URL); !ok {
			f["url"] = "This is not a repository on " + acc.BaseURL + ", the address of the git account " + acc.Name + ". Choose one from the list."
		}
	}
	if !branchPattern.MatchString(req.Branch) || strings.Contains(req.Branch, "..") {
		f["branch"] = "This is not a branch name."
	}
	if msg := farmfiles.FolderProblem(req.Folder); msg != "" {
		f["folder"] = msg
	}
	if f.send(w) {
		return
	}
	token, err := a.accountToken(acc)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	var commit string
	var files []farmfiles.File
	var errs []agents.FileError
	full := strings.Join(parts, "/")
	if acc.Provider == dto.ProviderGitLab {
		commit, files, errs, err = a.GL.ReadFiles(ctx, acc.BaseURL, token, full, req.Branch, req.Folder)
	} else {
		commit, files, errs, err = a.GH.ReadFiles(ctx, token, parts[0], parts[1], req.Branch, req.Folder)
	}
	var se *farmfiles.SourceError
	if errors.As(err, &se) {
		var fields map[string]string
		if se.Field != "" {
			fields = map[string]string{se.Field: se.Message}
		}
		httpx.Err(w, dto.ErrInvalid, se.Message, fields)
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.sendPlan(w, r, dto.FarmFilesSource{Kind: dto.FarmFilesRepoSource, Name: full, Branch: req.Branch, Commit: commit[:7], Folder: req.Folder}, files, errs)
}

// farmApplyError stops applying: nothing is written, and the answer says why.
type farmApplyError struct {
	status int
	body   dto.ErrorBody
}

func (e *farmApplyError) Error() string { return e.body.Message }

func farmInvalid(message string, fields map[string]string) error {
	return &farmApplyError{http.StatusBadRequest, dto.ErrorBody{Error: dto.ErrInvalid, Message: message, Fields: fields}}
}

func (a *App) applyFarmFiles(w http.ResponseWriter, r *http.Request) {
	var req dto.FarmFilesApply
	if !httpx.Read(w, r, &req, dto.MaxFarmFilesApply) {
		return
	}
	ctx := r.Context()
	applied := 0
	err := a.St.Tx(ctx, func(q store.Q) error {
		// from here on nobody else can change what was compared; a second apply waits
		// here and then sees the farm the first one left
		if err := q.LockFarmFiles(ctx); err != nil {
			return err
		}
		now, err := farmState(ctx, q)
		if err != nil {
			return err
		}
		if now.Hash() != req.State {
			return &farmApplyError{http.StatusConflict, dto.ErrorBody{Error: dto.ErrFarmChanged, Message: "The farm changed after this comparison. Compare again."}}
		}
		next, _, errs := farmfiles.ReadFiles(ctx, req.Files, now)
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(errs) > 0 {
			fields := map[string]string{}
			for _, e := range errs {
				if _, ok := fields[e.File]; !ok && e.File != "" {
					fields[e.File] = agents.FileError{Line: e.Line, Message: e.Message}.Error()
				}
			}
			return farmInvalid(errs[0].Error(), fields)
		}
		changes, bad := farmfiles.Select(now, next, req.Select, func(spec pipeline.Spec, list []agents.Agent) []pipeline.Error {
			return flow.AgentProblems(spec, list, flow.ScopeFarm)
		})
		if len(bad) > 0 {
			ids := make([]string, 0, len(bad))
			for id := range bad {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			msg := bad[ids[0]]
			if _, name, ok := strings.Cut(ids[0], ":"); ok {
				msg = name + ": " + msg
			}
			return farmInvalid(msg, bad)
		}
		if len(changes) == 0 {
			return farmInvalid("Choose at least one change.", map[string]string{"select": "Choose at least one change."})
		}
		applied = len(changes)
		return a.writeFarmFiles(ctx, q, changes)
	})
	var fe *farmApplyError
	if errors.As(err, &fe) {
		httpx.JSON(w, fe.status, fe.body)
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventPipeline, dto.HintPipeline{})
	httpx.JSON(w, http.StatusOK, dto.FarmFilesApplied{Applied: applied})
}

// writeFarmFiles writes checked changes in the transaction that holds the lock.
func (a *App) writeFarmFiles(ctx context.Context, q store.Q, changes []farmfiles.Change) error {
	at := a.F.Now()
	for _, c := range changes {
		var err error
		name := c.Item.Name
		switch c.Item.Kind {
		case farmfiles.KindPipeline:
			err = writeFarmPipeline(ctx, q, c, a)
		case farmfiles.KindAgent:
			err = writeFarmAgent(ctx, q, c, a)
		case farmfiles.KindText:
			if c.Reset {
				_, err = q.DeleteSharedText(ctx, name)
			} else {
				err = q.PutSharedText(ctx, name, c.Text, at)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func writeFarmPipeline(ctx context.Context, q store.Q, c farmfiles.Change, a *App) error {
	name := c.Item.Name
	if c.Item.Action == farmfiles.ActionAdd {
		_, err := q.CreatePipeline(ctx, name, c.YAML, a.F.Now())
		return err
	}
	p, err := q.PipelineByName(ctx, name)
	if err != nil {
		return err
	}
	if c.Reset {
		err := q.DeletePipeline(ctx, p.ID)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23503" { // foreign key: projects.default_pipeline_id
			msg := "A project uses it as its default, so it cannot be removed."
			return farmInvalid(name+": "+msg, map[string]string{c.Item.ID: msg})
		}
		return err
	}
	_, ok, err := q.UpdatePipeline(ctx, p.ID, p.Version, name, c.YAML, a.F.Now())
	if err == nil && !ok {
		return fmt.Errorf("the pipeline %s changed although the table is locked", name)
	}
	return err
}

func writeFarmAgent(ctx context.Context, q store.Q, c farmfiles.Change, a *App) error {
	name := c.Item.Name
	old, err := q.AgentByName(ctx, nil, name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if c.Reset {
		if c.Item.Action == farmfiles.ActionRemove && agents.Below(nil, false, name, old.Kind) == nil {
			_, err = q.DeleteFarmAgent(ctx, name) // added by the farm: also its versions in the projects
			return err
		}
		_, err = q.DeleteAgent(ctx, nil, name) // the built-in one again; the projects keep theirs
		return err
	}
	row := agents.Row(c.Agent, agents.Below(nil, false, name, c.Agent.Kind))
	row.SourceTaskID = old.SourceTaskID
	_, err = q.UpsertAgent(ctx, row, a.F.Now())
	return err
}
