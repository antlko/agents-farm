package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/crypt"
	"agent-farm/internal/httpx"
	"agent-farm/internal/store"
)

const githubBase = "https://github.com"

// gitAccountRoutes: /api/git-accounts routes (S2, spec 5.10).
func (a *App) gitAccountRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/git-accounts", a.listGitAccounts),
		a.sessionRoute("POST /api/git-accounts", a.createGitAccount),
		a.sessionRoute("PATCH /api/git-accounts/{id}", a.patchGitAccount),
		a.sessionRoute("DELETE /api/git-accounts/{id}", a.deleteGitAccount),
		a.sessionRoute("GET /api/git-accounts/{id}/repositories", a.gitAccountRepos),
	}
}

func accountDTO(g store.GitAccount, repos int) dto.GitAccount {
	return dto.GitAccount{ID: g.ID, Provider: g.Provider, BaseURL: g.BaseURL, Name: g.Name, Username: g.Username,
		CheckedAt: utcp(g.CheckedAt), CheckError: g.CheckError, Repositories: repos}
}

// normalizeAccountBase checks the address of a provider (spec 5.10). GitHub is
// always https://github.com. GitLab takes https://, or http:// only for a
// private or tailnet host, no user info or query, and an optional subpath.
func normalizeAccountBase(provider, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	switch provider {
	case dto.ProviderGitHub:
		if raw != "" && strings.TrimRight(raw, "/") != githubBase {
			return "", errors.New("GitHub accounts always use https://github.com.")
		}
		return githubBase, nil
	case dto.ProviderGitLab:
	default:
		return "", errors.New("Choose GitHub or GitLab.")
	}
	if raw == "" {
		return "", errors.New("Enter the address of the GitLab server, for example https://gitlab.com")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("Use an address like https://gitlab.example.com")
	}
	if u.User != nil {
		return "", errors.New("Remove the user name and password from the address.")
	}
	if u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", errors.New("Remove the query or fragment from the address.")
	}
	if u.Scheme == "http" && !privateHost(u.Hostname()) {
		return "", errors.New("Use https:// for a public server. http:// is allowed only for a private or tailnet host.")
	}
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

// checkToken asks the provider who the token belongs to.
func (a *App) checkToken(ctx context.Context, provider, base, token string) (string, error) {
	if provider == dto.ProviderGitLab {
		return a.GL.User(ctx, base, token)
	}
	return a.GH.User(ctx, token)
}

func (a *App) listGitAccounts(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), a.St.Q()
	accs, err := q.ListGitAccounts(ctx)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	counts, err := q.GitAccountRepoCounts(ctx)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := make([]dto.GitAccount, len(accs))
	for i, g := range accs {
		out[i] = accountDTO(g, counts[g.ID])
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (a *App) createGitAccount(w http.ResponseWriter, r *http.Request) {
	var req dto.GitAccountCreate
	if !httpx.Read(w, r, &req, 16<<10) {
		return
	}
	ctx := r.Context()
	f := fieldErrs{}
	name, token := strings.TrimSpace(req.Name), strings.TrimSpace(req.Token)
	base, err := normalizeAccountBase(req.Provider, req.BaseURL)
	if err != nil {
		if req.Provider == dto.ProviderGitHub || req.Provider == dto.ProviderGitLab {
			f["base_url"] = err.Error()
		} else {
			f["provider"] = err.Error()
		}
	}
	if name == "" || len([]rune(name)) > 60 {
		f["name"] = "Use a name of 1 to 60 characters."
	}
	if token == "" || len(token) > 4096 {
		f["token"] = "Paste the access token."
	}
	if f.send(w) {
		return
	}
	user, err := a.checkToken(ctx, req.Provider, base, token)
	if err != nil {
		httpx.Err(w, dto.ErrInvalid, err.Error(), map[string]string{"token": err.Error()})
		return
	}
	now := a.F.Now()
	acc, err := a.St.CreateGitAccount(ctx, store.GitAccount{Provider: req.Provider, BaseURL: base, Name: name, Username: user, CheckedAt: &now},
		token, func(id int64, tok string) []byte { return a.Box.Seal(tok, crypt.GitAccountAAD(id)) }, now)
	if errors.Is(err, store.ErrDuplicate) {
		httpx.Err(w, dto.ErrInvalid, "A git account with this name already exists.", map[string]string{"name": "A git account with this name already exists."})
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, accountDTO(acc, 0))
}

func (a *App) accountOf(w http.ResponseWriter, r *http.Request) (store.GitAccount, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return store.GitAccount{}, false
	}
	acc, err := a.St.Q().GitAccountByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		httpx.Err(w, dto.ErrNotFound, "That git account does not exist (it may have been removed).", nil)
		return acc, false
	}
	if err != nil {
		httpx.FromError(w, err)
		return acc, false
	}
	return acc, true
}

func (a *App) patchGitAccount(w http.ResponseWriter, r *http.Request) {
	acc, ok := a.accountOf(w, r)
	if !ok {
		return
	}
	var req dto.GitAccountPatch
	if !httpx.Read(w, r, &req, 16<<10) {
		return
	}
	if req.Name == nil && req.Token == nil {
		httpx.Err(w, dto.ErrInvalid, "Send a new name or a new token.", nil)
		return
	}
	ctx := r.Context()
	f := fieldErrs{}
	var name, token string
	if req.Name != nil {
		if name = strings.TrimSpace(*req.Name); name == "" || len([]rune(name)) > 60 {
			f["name"] = "Use a name of 1 to 60 characters."
		}
	}
	if req.Token != nil {
		if token = strings.TrimSpace(*req.Token); token == "" || len(token) > 4096 {
			f["token"] = "Paste the access token."
		}
	}
	if f.send(w) {
		return
	}
	now := a.F.Now()
	if req.Token != nil {
		user, err := a.checkToken(ctx, acc.Provider, acc.BaseURL, token)
		if err != nil {
			httpx.Err(w, dto.ErrInvalid, err.Error(), map[string]string{"token": err.Error()})
			return
		}
		if err := a.St.Q().SetGitAccountIdentity(ctx, acc.ID, user, a.Box.Seal(token, crypt.GitAccountAAD(acc.ID)), now); err != nil {
			httpx.FromError(w, err)
			return
		}
	}
	if req.Name != nil {
		if err := a.St.Q().RenameGitAccount(ctx, acc.ID, name); err != nil {
			if errors.Is(err, store.ErrDuplicate) {
				httpx.Err(w, dto.ErrInvalid, "A git account with this name already exists.", map[string]string{"name": "A git account with this name already exists."})
				return
			}
			httpx.FromError(w, err)
			return
		}
	}
	acc, err := a.St.Q().GitAccountByID(ctx, acc.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	counts, err := a.St.Q().GitAccountRepoCounts(ctx)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, accountDTO(acc, counts[acc.ID]))
}

func (a *App) deleteGitAccount(w http.ResponseWriter, r *http.Request) {
	acc, ok := a.accountOf(w, r)
	if !ok {
		return
	}
	usedBy, err := a.St.DeleteGitAccount(r.Context(), acc.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if len(usedBy) > 0 {
		msg := "This account is used by " + strings.Join(usedBy, ", ") + ". Unlink its repositories in the project settings first."
		httpx.JSON(w, http.StatusConflict, dto.ErrorBody{Error: dto.ErrGitAccountInUse, Message: msg})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) gitAccountRepos(w http.ResponseWriter, r *http.Request) {
	acc, ok := a.accountOf(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	token, err := a.accountToken(acc)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	var repos []dto.GitRepo
	var truncated bool
	if acc.Provider == dto.ProviderGitLab {
		list, tr, lerr := a.GL.ListRepos(ctx, acc.BaseURL, token, dto.MaxGitRepos)
		err, truncated = lerr, tr
		for _, x := range list {
			repos = append(repos, dto.GitRepo{FullName: x.FullName, Owner: x.Owner, URL: x.URL, DefaultBranch: x.DefaultBranch, Private: x.Private, CanPush: x.CanPush})
		}
	} else {
		list, tr, lerr := a.GH.ListRepos(ctx, token, dto.MaxGitRepos)
		err, truncated = lerr, tr
		for _, x := range list {
			repos = append(repos, dto.GitRepo{FullName: x.FullName, Owner: x.Owner, URL: x.URL, DefaultBranch: x.DefaultBranch, Private: x.Private, CanPush: x.CanPush})
		}
	}
	// the check outcome is shown on the Git accounts page
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	_ = a.St.Q().SetGitAccountCheck(ctx, acc.ID, a.F.Now(), msg)
	if err != nil {
		httpx.Err(w, dto.ErrInvalid, err.Error(), nil)
		return
	}
	if repos == nil {
		repos = []dto.GitRepo{}
	}
	sort.SliceStable(repos, func(i, j int) bool {
		if oi, oj := strings.ToLower(repos[i].Owner), strings.ToLower(repos[j].Owner); oi != oj {
			return oi < oj
		}
		return strings.ToLower(repos[i].FullName) < strings.ToLower(repos[j].FullName)
	})
	if truncated {
		w.Header().Set(dto.HeaderTruncated, "true")
	}
	httpx.JSON(w, http.StatusOK, repos)
}
