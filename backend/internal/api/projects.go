package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/crypt"
	"agent-farm/internal/flow"
	"agent-farm/internal/github"
	"agent-farm/internal/gitlab"
	"agent-farm/internal/httpx"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/texts"
)

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// maxFactsInstructionsChars is the longest project text for the facts request.
const maxFactsInstructionsChars = 4000

// taskRefOf names the task an id points to, or nil.
func taskRefOf(id *int64, titles map[int64]string) *dto.TaskRef {
	if id == nil {
		return nil
	}
	if t, ok := titles[*id]; ok {
		return &dto.TaskRef{ID: *id, Title: t}
	}
	return nil
}

type fieldErrs map[string]string

// errBadFields leaves a transaction because fieldErrs holds what is wrong.
var errBadFields = errors.New("invalid fields")

func (f fieldErrs) send(w http.ResponseWriter) bool {
	if len(f) == 0 {
		return false
	}
	msg := "Check the highlighted fields."
	for _, v := range f {
		msg = v
		break
	}
	httpx.Err(w, dto.ErrInvalid, msg, f)
	return true
}

// NormalizeRepoURL checks a repository address (spec 6.3) and returns the
// cleaned URL, the provider and a display name.
func NormalizeRepoURL(raw string) (clean, provider, name string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", "", errors.New("Enter the repository address, for example https://github.com/acme/payments")
	}
	if strings.HasPrefix(raw, "git@") || strings.HasPrefix(raw, "ssh://") || strings.HasPrefix(raw, "git+ssh://") ||
		(!strings.Contains(raw, "://") && strings.Contains(raw, ":") && strings.Contains(raw, "@")) {
		return "", "", "", errors.New("Use the https address. SSH keys are not used by the farm.")
	}
	u, perr := url.Parse(raw)
	if perr != nil || u.Scheme == "" {
		return "", "", "", errors.New("That is not an address. Use https://host/owner/repo or file:///absolute/path")
	}
	if u.User != nil {
		return "", "", "", errors.New("Remove the user name and password from the address and put the access token in the token field instead.")
	}
	switch u.Scheme {
	case "https", "http":
		if u.Host == "" || strings.Trim(u.Path, "/") == "" {
			return "", "", "", errors.New("The address needs a host and a path, for example https://github.com/acme/payments")
		}
		u.RawQuery, u.Fragment = "", ""
		u.Path = strings.TrimRight(u.Path, "/")
		provider = dto.ProviderGit
		if h := strings.ToLower(u.Hostname()); h == "github.com" || h == "www.github.com" {
			provider = dto.ProviderGitHub
		}
	case "file":
		if u.Host != "" || !strings.HasPrefix(u.Path, "/") || u.Path == "/" {
			return "", "", "", errors.New("A local repository needs an absolute path, for example file:///home/me/project")
		}
		u.RawQuery, u.Fragment = "", ""
		u.Path = strings.TrimRight(u.Path, "/")
		provider = dto.ProviderLocal
	case "git":
		return "", "", "", errors.New("The git:// protocol is not supported. Use the https address.")
	default:
		return "", "", "", errors.New("Use an https:// address (or file:// for a repository on the worker's own disk).")
	}
	name = strings.TrimSuffix(path.Base(u.Path), ".git")
	return u.String(), provider, name, nil
}

func (a *App) repoDTO(r store.Repository) dto.Repository {
	return dto.Repository{ID: r.ID, Name: r.Name, URL: r.URL, Provider: r.Provider, BaseBranch: r.BaseBranch, HasToken: len(r.TokenEnc) > 0, GitAccountID: r.GitAccountID}
}

// linkAccount loads the account a repository is linked to and checks that the
// repository address has the account's scheme, host and port (spec 5.10).
// A nil id or 0 means no account. The message is meant for a field error.
func (a *App) linkAccount(ctx context.Context, q store.Q, id *int64, repoURL string) (*store.GitAccount, string) {
	if id == nil || *id == 0 {
		return nil, ""
	}
	acc, err := q.GitAccountByID(ctx, *id)
	if err != nil {
		return nil, "That git account does not exist."
	}
	if !sameOrigin(repoURL, acc.BaseURL) {
		return nil, "This repository is not on " + acc.BaseURL + ", the address of the git account " + acc.Name + "."
	}
	return &acc, ""
}

// providerFor is the repository provider once the account is known: a GitLab
// account makes it gitlab, and without one gitlab falls back to plain git.
func providerFor(prov string, acc *store.GitAccount) string {
	if acc != nil && acc.Provider == dto.ProviderGitLab {
		return dto.ProviderGitLab
	}
	if prov == dto.ProviderGitLab {
		return dto.ProviderGit
	}
	return prov
}

func (a *App) projectDTO(ctx context.Context, q store.Q, p store.Project) (dto.Project, error) {
	wids, err := q.ProjectWorkerIDs(ctx, p.ID)
	if err != nil {
		return dto.Project{}, err
	}
	repos, err := q.ListRepositories(ctx, p.ID)
	if err != nil {
		return dto.Project{}, err
	}
	secs, err := q.ListSecrets(ctx, p.ID)
	if err != nil {
		return dto.Project{}, err
	}
	active, err := q.ProjectActiveTasks(ctx, p.ID)
	if err != nil {
		return dto.Project{}, err
	}
	skills, err := q.ListSkills(ctx, p.ID)
	if err != nil {
		return dto.Project{}, err
	}
	open, err := q.OpenProposalCount(ctx, p.ID)
	if err != nil {
		return dto.Project{}, err
	}
	var taskIDs []int64
	for _, sk := range skills {
		if sk.SourceTaskID != nil {
			taskIDs = append(taskIDs, *sk.SourceTaskID)
		}
	}
	titles, err := q.TaskTitles(ctx, taskIDs)
	if err != nil {
		return dto.Project{}, err
	}
	out := dto.Project{ID: p.ID, Name: p.Name, Color: p.Color, Instructions: p.Instructions, SetupScript: p.SetupScript,
		SetupSecrets: append([]string{}, p.SetupSecrets...), Skills: []dto.SkillInfo{}, AllWorkers: p.AllWorkers, WorkerIDs: wids, DefaultPipelineID: p.DefaultPipelineID,
		MaxTasks: p.MaxTasks, TimeLimitS: p.TimeLimitS, OnNodeLost: p.OnNodeLost,
		Repositories: make([]dto.Repository, len(repos)), Secrets: make([]dto.SecretInfo, len(secs)), ActiveTasks: active,
		SuggestFacts: p.SuggestFacts, FactsInstructions: p.FactsInstructions, FactsInstructionsDefault: texts.Default(texts.KeyFacts), OpenProposals: open}
	for i, r := range repos {
		out.Repositories[i] = a.repoDTO(r)
	}
	for i, s := range secs {
		out.Secrets[i] = dto.SecretInfo{Name: s.Name, UpdatedAt: utc(s.UpdatedAt)}
	}
	for _, sk := range skills {
		out.Skills = append(out.Skills, dto.SkillInfo{Name: sk.Name, Description: sk.Description, UpdatedAt: utc(sk.UpdatedAt),
			Offer: sk.Offer, SourcePath: sk.SourcePath, SourceTask: taskRefOf(sk.SourceTaskID, titles)})
	}
	return out, nil
}

func (a *App) listProjects(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), a.St.Q()
	ps, err := q.ListProjects(ctx)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := make([]dto.Project, len(ps))
	for i, p := range ps {
		if out[i], err = a.projectDTO(ctx, q, p); err != nil {
			httpx.FromError(w, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (a *App) getProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	a.respondProject(w, r, id, http.StatusOK)
}

func (a *App) respondProject(w http.ResponseWriter, r *http.Request, id int64, status int) {
	q := a.St.Q()
	p, err := q.ProjectByID(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	d, err := a.projectDTO(r.Context(), q, p)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, status, d)
}

// validateProject checks the scalar fields shared by create and patch.
func (a *App) validateProject(ctx context.Context, q store.Q, p store.Project, f fieldErrs) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len([]rune(p.Name)) > 60 {
		f["name"] = "Use a name of 1 to 60 characters."
	}
	if !colorRe.MatchString(p.Color) {
		f["color"] = "Use a color like #4C66F0."
	}
	if p.MaxTasks < 1 || p.MaxTasks > 50 {
		f["max_tasks"] = "Use a number from 1 to 50."
	}
	if p.TimeLimitS < dto.MinTimeLimitS || p.TimeLimitS > dto.MaxTimeLimitS {
		f["time_limit_s"] = "Use a time limit between 1 minute and 72 hours."
	}
	if !slices.Contains(pipeline.NodeLostPolicies, p.OnNodeLost) {
		f["on_node_lost"] = "Choose ask, wait or retry."
	}
	if len(p.Instructions) > 20000 {
		f["instructions"] = "The instructions are too long (at most 20000 characters)."
	}
	if len(p.SetupScript) > 32<<10 {
		f["setup_script"] = "The setup script is too long (at most 32 KB)."
	}
	if utf8.RuneCountInString(p.FactsInstructions) > maxFactsInstructionsChars {
		f["facts_instructions"] = "The text is too long (at most 4000 characters)."
	} else if strings.IndexFunc(p.FactsInstructions, hiddenRune) >= 0 {
		f["facts_instructions"] = "The text has characters that cannot be shown. Remove them."
	}
	seen := map[string]bool{}
	for _, n := range p.SetupSecrets {
		switch {
		case !pipeline.SecretNamePattern.MatchString(n):
			f["setup_secrets"] = "Secret names use capital letters, digits and underscores, like STRIPE_TEST_KEY."
		case protocol.ReservedSecretName(n):
			f["setup_secrets"] = protocol.ReservedSecretMessage(n)
		case seen[n]:
			f["setup_secrets"] = "The secret " + n + " is listed twice."
		}
		seen[n] = true
	}
	if p.DefaultPipelineID != nil {
		if _, err := q.PipelineByID(ctx, *p.DefaultPipelineID); err != nil {
			f["default_pipeline_id"] = "That pipeline does not exist."
		}
	}
}

func (a *App) validateWorkerIDs(ctx context.Context, q store.Q, ids []int64, f fieldErrs) {
	for _, id := range ids {
		if w, err := q.WorkerByID(ctx, id); err != nil || w.RevokedAt != nil {
			f["worker_ids"] = "One of the selected workers does not exist."
			return
		}
	}
}

func (a *App) createProject(w http.ResponseWriter, r *http.Request) {
	var req dto.CreateProjectRequest
	if !httpx.Read(w, r, &req, 1<<20) {
		return
	}
	ctx := r.Context()
	p := store.Project{Name: strings.TrimSpace(req.Name), Color: firstNonEmpty(req.Color, dto.DefaultProjectColor), Instructions: req.Instructions,
		SetupScript: strings.TrimSpace(req.SetupScript), SetupSecrets: req.SetupSecrets, AllWorkers: req.AllWorkers,
		DefaultPipelineID: req.DefaultPipelineID, MaxTasks: orInt(req.MaxTasks, dto.DefaultMaxTasks), TimeLimitS: orInt(req.TimeLimitS, dto.DefaultTimeLimitS),
		OnNodeLost: firstNonEmpty(req.OnNodeLost, dto.DefaultOnNodeLost)}
	f := fieldErrs{}
	q := a.St.Q()
	if p.DefaultPipelineID != nil && *p.DefaultPipelineID == 0 {
		p.DefaultPipelineID = nil // None: the task form asks for a pipeline
	}
	if p.SetupSecrets == nil {
		p.SetupSecrets = []string{}
	}
	a.validateProject(ctx, q, p, f)
	a.validateWorkerIDs(ctx, q, req.WorkerIDs, f)
	type repoIn struct {
		url, provider, name, branch, token string
		acc                                *int64
	}
	var repos []repoIn
	seen := map[string]bool{}
	for _, ri := range req.Repositories {
		clean, prov, name, err := NormalizeRepoURL(ri.URL)
		if err != nil {
			f["repositories"] = err.Error()
			break
		}
		if seen[clean] {
			f["repositories"] = "The same repository is listed twice."
			break
		}
		seen[clean] = true
		if strings.TrimSpace(ri.Token) != "" && prov != dto.ProviderLocal && tokenOverPlainHTTP(clean) {
			f["repositories"] = msgTokenOverHTTP
			break
		}
		acc, msg := a.linkAccount(ctx, q, ri.GitAccountID, clean)
		if msg != "" {
			f["repositories"] = msg
			break
		}
		var accID *int64
		if acc != nil {
			accID = &acc.ID
		}
		repos = append(repos, repoIn{clean, providerFor(prov, acc), name, firstNonEmpty(strings.TrimSpace(ri.BaseBranch), "main"), ri.Token, accID})
	}
	secrets := map[string]string{}
	for _, s := range req.Secrets {
		if !pipeline.SecretNamePattern.MatchString(s.Name) {
			f["secrets"] = "Secret names use capital letters, digits and underscores, like STRIPE_TEST_KEY."
			break
		}
		if protocol.ReservedSecretName(s.Name) {
			f["secrets"] = protocol.ReservedSecretMessage(s.Name)
			break
		}
		if len(s.Value) < dto.MinSecretLen {
			f["secrets"] = "A secret value needs at least 4 characters."
			break
		}
		secrets[s.Name] = s.Value
	}
	if f.send(w) {
		return
	}
	var created store.Project
	err := a.St.Tx(ctx, func(q store.Q) error {
		now := a.F.Now()
		var err error
		if created, err = q.CreateProject(ctx, p, now); err != nil {
			return err
		}
		if err := q.SetProjectWorkers(ctx, created.ID, req.WorkerIDs); err != nil {
			return err
		}
		for _, ri := range repos {
			rep := store.Repository{ProjectID: created.ID, Name: ri.name, URL: ri.url, Provider: ri.provider, BaseBranch: ri.branch, GitAccountID: ri.acc}
			if ri.token != "" && ri.provider != dto.ProviderLocal {
				rep.TokenEnc = a.Box.Seal(ri.token, crypt.RepoAAD(created.ID, ri.url))
			}
			if _, err := q.CreateRepository(ctx, rep, now); err != nil {
				return err
			}
		}
		for name, val := range secrets {
			if err := q.UpsertSecret(ctx, created.ID, name, a.Box.Seal(val, crypt.SecretAAD(created.ID, name)), now); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, store.ErrDuplicate) {
		httpx.Err(w, dto.ErrInvalid, "A project with this name already exists.", map[string]string{"name": "A project with this name already exists."})
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: created.ID})
	a.respondProject(w, r, created.ID, http.StatusCreated)
}

func orInt(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

func (a *App) patchProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req dto.ProjectPatch
	if !httpx.Read(w, r, &req, 1<<20) {
		return
	}
	ctx := r.Context()
	// the project is read, changed and written in one transaction under the flow
	// lock, like an approval of a suggestion that edits the same row: neither
	// can overwrite the other
	var bad fieldErrs
	err := a.St.FlowTx(ctx, func(q store.Q) error {
		p, err := q.ProjectByID(ctx, id)
		if err != nil {
			return err
		}
		set := func(dst *string, v *string) {
			if v != nil {
				*dst = *v
			}
		}
		set(&p.Name, req.Name)
		set(&p.Color, req.Color)
		oldInstructions := p.Instructions
		oldFacts := p.FactsInstructions
		set(&p.Instructions, req.Instructions)
		set(&p.SetupScript, req.SetupScript)
		if req.SetupSecrets != nil {
			p.SetupSecrets = req.SetupSecrets
		}
		if p.SetupSecrets == nil {
			p.SetupSecrets = []string{}
		}
		set(&p.OnNodeLost, req.OnNodeLost)
		if req.SuggestFacts != nil {
			p.SuggestFacts = *req.SuggestFacts
		}
		if req.FactsInstructions != nil {
			// the built-in text, or nothing, is stored as "": the project follows the built-in text
			t := strings.TrimSpace(*req.FactsInstructions)
			if t == texts.Default(texts.KeyFacts) {
				t = ""
			}
			p.FactsInstructions = t
		}
		p.Name = strings.TrimSpace(p.Name)
		if req.AllWorkers != nil {
			p.AllWorkers = *req.AllWorkers
		}
		if req.DefaultPipelineID != nil {
			if *req.DefaultPipelineID == 0 {
				p.DefaultPipelineID = nil // None
			} else {
				p.DefaultPipelineID = req.DefaultPipelineID
			}
		}
		if req.MaxTasks != nil {
			p.MaxTasks = *req.MaxTasks
		}
		if req.TimeLimitS != nil {
			p.TimeLimitS = *req.TimeLimitS
		}
		f := fieldErrs{}
		a.validateProject(ctx, q, p, f)
		if p.Instructions == oldInstructions {
			delete(f, "instructions") // an old, long text (the migration appends to it) must not block other changes
		}
		if p.FactsInstructions == oldFacts {
			delete(f, "facts_instructions") // nor an old text with a character that counts as hidden since round 3
		}
		a.validateWorkerIDs(ctx, q, req.WorkerIDs, f)
		if len(f) > 0 {
			bad = f
			return errBadFields
		}
		if err := q.UpdateProject(ctx, p); err != nil {
			return err
		}
		if req.WorkerIDs != nil {
			return q.SetProjectWorkers(ctx, id, req.WorkerIDs)
		}
		return nil
	})
	if bad != nil {
		bad.send(w)
		return
	}
	if errors.Is(err, store.ErrDuplicate) {
		httpx.Err(w, dto.ErrInvalid, "A project with this name already exists.", map[string]string{"name": "A project with this name already exists."})
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: id})
	a.respondProject(w, r, id, http.StatusOK)
}

func (a *App) archiveProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	err := a.St.FlowTx(ctx, func(q store.Q) error {
		if _, err := q.ProjectByID(ctx, id); err != nil {
			return err
		}
		n, err := q.ProjectActiveTasks(ctx, id)
		if err != nil {
			return err
		}
		if n > 0 {
			return &flow.Error{Code: dto.ErrHasActiveTasks, Msg: "This project still has tasks in progress. Cancel them or wait until they finish."}
		}
		return q.ArchiveProject(ctx, id, a.F.Now())
	})
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: id})
	w.WriteHeader(http.StatusNoContent)
}

// ---- repositories ----

func (a *App) addRepository(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req dto.RepositoryInput
	if !httpx.Read(w, r, &req, 64<<10) {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	if _, err := q.ProjectByID(ctx, id); err != nil {
		httpx.FromError(w, err)
		return
	}
	clean, prov, name, err := NormalizeRepoURL(req.URL)
	if err != nil {
		httpx.Err(w, dto.ErrInvalid, err.Error(), map[string]string{"url": err.Error()})
		return
	}
	acc, msg := a.linkAccount(ctx, q, req.GitAccountID, clean)
	if msg != "" {
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"git_account_id": msg})
		return
	}
	if req.Token != "" && prov != dto.ProviderLocal && tokenOverPlainHTTP(clean) {
		httpx.Err(w, dto.ErrInvalid, msgTokenOverHTTP, map[string]string{"token": msgTokenOverHTTP})
		return
	}
	rep := store.Repository{ProjectID: id, Name: name, URL: clean, Provider: providerFor(prov, acc), BaseBranch: firstNonEmpty(strings.TrimSpace(req.BaseBranch), "main")}
	if acc != nil {
		rep.GitAccountID = &acc.ID
	}
	if req.Token != "" && prov != dto.ProviderLocal {
		rep.TokenEnc = a.Box.Seal(req.Token, crypt.RepoAAD(id, clean))
	}
	created, err := q.CreateRepository(ctx, rep, a.F.Now())
	if errors.Is(err, store.ErrDuplicate) {
		httpx.Err(w, dto.ErrInvalid, "This repository is already in the project.", map[string]string{"url": "This repository is already in the project."})
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: id})
	httpx.JSON(w, http.StatusCreated, a.repoDTO(created))
}

func (a *App) repoOf(w http.ResponseWriter, r *http.Request) (store.Repository, bool) {
	pid, ok1 := pathID(w, r, "id")
	rid, ok2 := pathID(w, r, "rid")
	if !ok1 || !ok2 {
		return store.Repository{}, false
	}
	rep, err := a.St.Q().RepositoryByID(r.Context(), rid)
	if err != nil || rep.ProjectID != pid {
		httpx.Err(w, dto.ErrNotFound, "That repository does not exist in this project.", nil)
		return store.Repository{}, false
	}
	return rep, true
}

func (a *App) patchRepository(w http.ResponseWriter, r *http.Request) {
	rep, ok := a.repoOf(w, r)
	if !ok {
		return
	}
	var req dto.RepositoryPatch
	if !httpx.Read(w, r, &req, 64<<10) {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	oldURL := rep.URL
	var token *string
	if req.Token != nil {
		token = req.Token
	} else if len(rep.TokenEnc) > 0 {
		t, err := a.Box.Open(rep.TokenEnc, crypt.RepoAAD(rep.ProjectID, oldURL))
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		token = &t
	}
	if req.URL != nil {
		clean, _, name, err := NormalizeRepoURL(*req.URL)
		if err != nil {
			httpx.Err(w, dto.ErrInvalid, err.Error(), map[string]string{"url": err.Error()})
			return
		}
		rep.URL, rep.Name = clean, name
	}
	if req.BaseBranch != nil {
		rep.BaseBranch = firstNonEmpty(strings.TrimSpace(*req.BaseBranch), "main")
	}
	// A saved token or account link was granted for one origin (scheme, host,
	// port). When the address moves to another origin they are dropped, unless
	// this request supplies new ones: a saved credential must never follow a
	// repository to a different server.
	moved := rep.URL != oldURL && !sameOrigin(oldURL, rep.URL)
	if moved {
		if req.Token == nil {
			token = nil
		}
		if req.GitAccountID == nil {
			rep.GitAccountID = nil
		}
	}
	if req.GitAccountID != nil {
		rep.GitAccountID = nil
		if *req.GitAccountID != 0 {
			rep.GitAccountID = req.GitAccountID
		}
	}
	acc, msg := a.linkAccount(ctx, q, rep.GitAccountID, rep.URL)
	if msg != "" {
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"git_account_id": msg})
		return
	}
	if acc == nil {
		rep.GitAccountID = nil
	}
	_, prov, _, _ := NormalizeRepoURL(rep.URL)
	rep.Provider = providerFor(prov, acc)
	rep.TokenEnc = nil
	if token != nil && *token != "" && rep.Provider != dto.ProviderLocal && tokenOverPlainHTTP(rep.URL) {
		httpx.Err(w, dto.ErrInvalid, msgTokenOverHTTP, map[string]string{"token": msgTokenOverHTTP})
		return
	}
	if token != nil && *token != "" && rep.Provider != dto.ProviderLocal {
		// the AAD binds the token to the url, so it is re-sealed when either changes
		rep.TokenEnc = a.Box.Seal(*token, crypt.RepoAAD(rep.ProjectID, rep.URL))
	}
	if err := q.UpdateRepository(ctx, rep); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			httpx.Err(w, dto.ErrInvalid, "This repository is already in the project.", map[string]string{"url": "This repository is already in the project."})
			return
		}
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: rep.ProjectID})
	httpx.JSON(w, http.StatusOK, a.repoDTO(rep))
}

func (a *App) deleteRepository(w http.ResponseWriter, r *http.Request) {
	rep, ok := a.repoOf(w, r)
	if !ok {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	n, err := q.RepositoryTaskCount(ctx, rep.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if n > 0 {
		httpx.Err(w, dto.ErrHasActiveTasks, "Tasks were created in this repository, so it cannot be removed.", nil)
		return
	}
	if err := q.DeleteRepository(ctx, rep.ID); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: rep.ProjectID})
	w.WriteHeader(http.StatusNoContent)
}

// Messages of Check access (spec 5.11).
const (
	msgCanPush     = "The farm can read and push to this repository."
	msgCannotPush  = "The farm can read this repository but cannot push. Give the token write access to contents."
	msgPushUnknown = "The farm can read this repository. It could not confirm that it can push."
)

// checkCreds picks the credential for Check access. A token in the request
// wins. Otherwise a saved one is used, but only for the saved repository's own
// address, or for an address on the account's origin; anything else returns a
// message and nothing is sent.
func (a *App) checkCreds(ctx context.Context, req dto.RepoCheckRequest, clean, prov string) (user, token string, acc *store.GitAccount, msg string) {
	user = gitUser(prov)
	if strings.TrimSpace(req.Token) != "" {
		return user, strings.TrimSpace(req.Token), nil, ""
	}
	q := a.St.Q()
	accID := req.GitAccountID
	if req.RepositoryID != nil {
		rep, err := q.RepositoryByID(ctx, *req.RepositoryID)
		if err != nil {
			return user, "", nil, "That repository does not exist."
		}
		if rep.URL == clean {
			u, t, ok, err := a.repoCredentials(ctx, rep)
			if err != nil {
				return user, "", nil, "The saved token could not be read. Set the token again."
			}
			if ok {
				if rep.GitAccountID != nil && len(rep.TokenEnc) == 0 {
					if g, err := q.GitAccountByID(ctx, *rep.GitAccountID); err == nil {
						acc = &g
					}
				}
				return u, t, acc, ""
			}
			return user, "", nil, ""
		}
		accID = rep.GitAccountID
		if accID == nil {
			return user, "", nil, "This address is not the saved repository's address, so its saved token was not used. Enter a token to check it."
		}
	}
	if accID == nil || *accID == 0 {
		return user, "", nil, ""
	}
	g, err := q.GitAccountByID(ctx, *accID)
	if err != nil {
		return user, "", nil, "That git account does not exist."
	}
	if !sameOrigin(clean, g.BaseURL) {
		return user, "", nil, "The git account " + g.Name + " is for " + g.BaseURL + ", not for this address, so its token was not used."
	}
	tok, err := a.accountToken(g)
	if err != nil {
		return user, "", nil, "The saved token could not be read. Replace it on the Git accounts page."
	}
	return gitUser(g.Provider), tok, &g, ""
}

// writeAccess decides whether the token can push. The git-receive-pack
// advertisement and the provider's permissions must agree; if they disagree,
// or nothing is certain, the answer is nil (a read-only token never shows as
// writable).
func (a *App) writeAccess(ctx context.Context, clean, user, token string, acc *store.GitAccount) *bool {
	if token == "" {
		f := false
		return &f
	}
	adv := github.PushAdvert(ctx, a.HTTP, clean, user, token)
	var api *bool
	apiCapable := false
	if owner, name, ok := github.ParseRepo(clean); ok && sameOrigin(clean, githubBase) {
		apiCapable = true
		api, _ = a.GH.CanPush(ctx, token, owner, name)
	} else if acc != nil && acc.Provider == dto.ProviderGitLab {
		if path, ok := gitlab.ProjectPath(acc.BaseURL, clean); ok {
			apiCapable = true
			api, _ = a.GL.CanPush(ctx, acc.BaseURL, token, path)
		}
	}
	switch {
	case !apiCapable:
		return adv // a plain git host: only the advertisement can tell
	case adv != nil && api != nil:
		if *adv == *api {
			return adv
		}
		return nil
	case adv != nil && !*adv:
		return adv
	case api != nil && !*api:
		return api
	}
	return nil
}

func (a *App) checkRepository(w http.ResponseWriter, r *http.Request) {
	var req dto.RepoCheckRequest
	if !httpx.Read(w, r, &req, 64<<10) {
		return
	}
	ctx := r.Context()
	resp := dto.RepoCheckResponse{Branches: []string{}}
	clean, prov, _, err := NormalizeRepoURL(req.URL)
	if err != nil {
		resp.Message = err.Error()
		httpx.JSON(w, http.StatusOK, resp)
		return
	}
	resp.Provider = prov
	if prov == dto.ProviderLocal {
		resp.OK, resp.CanRead, resp.Message = true, true, "The worker checks this path when a task starts."
		httpx.JSON(w, http.StatusOK, resp)
		return
	}
	user, token, acc, msg := a.checkCreds(ctx, req, clean, prov)
	if msg != "" {
		resp.Message = msg
		httpx.JSON(w, http.StatusOK, resp)
		return
	}
	if token != "" && acc == nil && tokenOverPlainHTTP(clean) {
		resp.Message = msgTokenOverHTTP
		httpx.JSON(w, http.StatusOK, resp)
		return
	}
	if acc != nil {
		resp.Provider = providerFor(prov, acc)
	}
	refs, err := github.ListRefs(ctx, a.HTTP, clean, user, token)
	if err != nil {
		resp.Message = err.Error()
		httpx.JSON(w, http.StatusOK, resp)
		return
	}
	resp.OK, resp.CanRead, resp.Branches, resp.DefaultBranch = true, true, refs.Branches, refs.DefaultBranch
	resp.CanWrite = a.writeAccess(ctx, clean, user, token, acc)
	switch {
	case resp.CanWrite == nil:
		resp.Message = msgPushUnknown
	case *resp.CanWrite:
		resp.Message = msgCanPush
	default:
		resp.Message = msgCannotPush
	}
	httpx.JSON(w, http.StatusOK, resp)
}

// ---- secrets ----

func (a *App) putSecret(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	name := r.PathValue("name")
	if !pipeline.SecretNamePattern.MatchString(name) {
		httpx.Err(w, dto.ErrInvalid, "Secret names use capital letters, digits and underscores, like STRIPE_TEST_KEY.", map[string]string{"name": "Use a name like STRIPE_TEST_KEY."})
		return
	}
	if protocol.ReservedSecretName(name) {
		httpx.Err(w, dto.ErrInvalid, protocol.ReservedSecretMessage(name), map[string]string{"name": protocol.ReservedSecretMessage(name)})
		return
	}
	var req dto.SecretValue
	if !httpx.Read(w, r, &req, 64<<10) {
		return
	}
	if len(req.Value) < dto.MinSecretLen {
		httpx.Err(w, dto.ErrInvalid, "A secret value needs at least 4 characters.", map[string]string{"value": "At least 4 characters."})
		return
	}
	q := a.St.Q()
	if _, err := q.ProjectByID(r.Context(), id); err != nil {
		httpx.FromError(w, err)
		return
	}
	if err := q.UpsertSecret(r.Context(), id, name, a.Box.Seal(req.Value, crypt.SecretAAD(id, name)), a.F.Now()); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: id})
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) deleteSecret(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	found, err := a.St.Q().DeleteSecret(r.Context(), id, r.PathValue("name"))
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if !found {
		httpx.Err(w, dto.ErrNotFound, "That secret does not exist.", nil)
		return
	}
	a.Hub.Publish(dto.EventProject, dto.HintProject{ID: id})
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) secretLog(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q := a.St.Q()
	if _, err := q.ProjectByID(r.Context(), id); err != nil {
		httpx.FromError(w, err)
		return
	}
	rows, err := q.ListSecretLog(r.Context(), id, 200)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := make([]dto.SecretLogRow, len(rows))
	for i, l := range rows {
		out[i] = dto.SecretLogRow{At: utc(l.At), SecretName: l.SecretName, TaskID: l.TaskID, StepKey: l.StepKey, Attempt: l.Attempt}
		if l.WorkerID != nil && l.WorkerName != nil {
			out[i].Worker = &dto.WorkerRef{ID: *l.WorkerID, Name: *l.WorkerName}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// ---- pull requests (called by the flow's background job) ----

func (a *App) openPR(ctx context.Context, in flow.PRInput) (string, error) {
	if in.Repo.Provider != dto.ProviderGitHub && in.Repo.Provider != dto.ProviderGitLab {
		return "", nil // plain git: the branch is pushed, nothing else to do
	}
	_, tok, ok, err := a.repoCredentials(ctx, in.Repo)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", nil // no token: the branch is pushed, nothing else to do
	}
	if in.Repo.Provider == dto.ProviderGitLab {
		if in.Repo.GitAccountID == nil {
			return "", nil
		}
		acc, err := a.St.Q().GitAccountByID(ctx, *in.Repo.GitAccountID)
		if err != nil {
			return "", err
		}
		path, ok := gitlab.ProjectPath(acc.BaseURL, in.Repo.URL)
		if !ok {
			return "", nil
		}
		return a.GL.OpenMR(ctx, acc.BaseURL, tok, gitlab.MR{Project: path, Source: in.Branch, Target: in.Base, Title: in.Title, Description: in.Body})
	}
	owner, repo, ok := github.ParseRepo(in.Repo.URL)
	if !ok {
		return "", nil
	}
	return a.GH.OpenPR(ctx, tok, github.PR{Owner: owner, Repo: repo, Head: in.Branch, Base: in.Base, Title: in.Title, Body: in.Body})
}
