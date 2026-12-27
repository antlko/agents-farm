// Package gitlab talks to a GitLab server (gitlab.com or self-hosted) with a
// personal access token: it lists the projects a token can see and opens
// merge requests. The token is sent only to the account's own host, redirects
// are never followed, and no error text contains the token.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client holds the HTTP client; the server address is given per call.
type Client struct {
	HTTP *http.Client
}

// New returns a client with a 15 s timeout that does not follow redirects.
func New() *Client {
	return &Client{HTTP: &http.Client{Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// ErrBadToken is returned when the server rejects the token.
var ErrBadToken = errors.New("GitLab rejected the access token. Create a new token with the api scope and replace it on the Git accounts page.")

const maxBody = 8 << 20

func (c *Client) do(ctx context.Context, base, token, method, path string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	base = strings.TrimRight(base, "/")
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return 0, nil, errors.New("The GitLab address is not valid")
	}
	req.Header.Set("PRIVATE-TOKEN", token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "agent-farm")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("cannot reach %s", req.URL.Host)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return resp.StatusCode, b, nil
}

func statusErr(status int) error {
	switch {
	case status == http.StatusUnauthorized:
		return ErrBadToken
	case status == http.StatusForbidden:
		return errors.New("GitLab refused the request. The token needs the api scope.")
	case status >= 300 && status < 400:
		return errors.New("The GitLab address redirects to another place. Use the address GitLab really lives at.")
	case status == http.StatusNotFound:
		return errors.New("GitLab did not find this. Check the address of the server.")
	}
	return fmt.Errorf("GitLab answered %d", status)
}

// User returns the user name the token belongs to (GET /api/v4/user).
func (c *Client) User(ctx context.Context, base, token string) (string, error) {
	status, body, err := c.do(ctx, base, token, http.MethodGet, "/api/v4/user", nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", statusErr(status)
	}
	var u struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(body, &u); err != nil || u.Username == "" {
		return "", errors.New("That address did not answer like GitLab")
	}
	return u.Username, nil
}

// Repo is one project a token can see. CanPush is nil when GitLab sent no
// access level.
type Repo struct {
	FullName      string
	Owner         string
	URL           string
	DefaultBranch string
	Private       bool
	CanPush       *bool
}

// developer is the lowest access level that may push (30 = Developer).
const developer = 30

type project struct {
	PathWithNamespace string `json:"path_with_namespace"`
	WebURL            string `json:"web_url"`
	DefaultBranch     string `json:"default_branch"`
	Visibility        string `json:"visibility"`
	Archived          bool   `json:"archived"`
	Namespace         struct {
		FullPath string `json:"full_path"`
	} `json:"namespace"`
	Permissions *struct {
		ProjectAccess *struct {
			AccessLevel int `json:"access_level"`
		} `json:"project_access"`
		GroupAccess *struct {
			AccessLevel int `json:"access_level"`
		} `json:"group_access"`
	} `json:"permissions"`
}

func (p project) canPush() *bool {
	if p.Permissions == nil {
		return nil
	}
	level, known := 0, false
	for _, a := range []*struct {
		AccessLevel int `json:"access_level"`
	}{p.Permissions.ProjectAccess, p.Permissions.GroupAccess} {
		if a != nil {
			known = true
			level = max(level, a.AccessLevel)
		}
	}
	if !known {
		return nil
	}
	v := level >= developer
	return &v
}

// ListRepos pages GET /api/v4/projects?membership=true&archived=false (100 per
// page) until limit projects are read; truncated is true when there were more.
func (c *Client) ListRepos(ctx context.Context, base, token string, limit int) (repos []Repo, truncated bool, err error) {
	for page := 1; ; page++ {
		q := url.Values{"membership": {"true"}, "archived": {"false"}, "per_page": {"100"}, "page": {fmt.Sprint(page)},
			"order_by": {"path"}, "sort": {"asc"}}
		status, body, err := c.do(ctx, base, token, http.MethodGet, "/api/v4/projects?"+q.Encode(), nil)
		if err != nil {
			return nil, false, err
		}
		if status != http.StatusOK {
			return nil, false, statusErr(status)
		}
		var list []project
		if err := json.Unmarshal(body, &list); err != nil {
			return nil, false, errors.New("GitLab sent a project list that could not be read")
		}
		for _, p := range list {
			if p.Archived || p.PathWithNamespace == "" || p.WebURL == "" {
				continue
			}
			if len(repos) >= limit {
				return repos, true, nil
			}
			owner := p.Namespace.FullPath
			if owner == "" {
				owner = p.PathWithNamespace[:max(strings.LastIndex(p.PathWithNamespace, "/"), 0)]
			}
			repos = append(repos, Repo{FullName: p.PathWithNamespace, Owner: owner, URL: p.WebURL, DefaultBranch: p.DefaultBranch,
				Private: p.Visibility != "public", CanPush: p.canPush()})
		}
		if len(list) < 100 {
			return repos, false, nil
		}
	}
}

// CanPush reads one project's access level; nil when GitLab does not say.
// projectPath is "group/sub/name".
func (c *Client) CanPush(ctx context.Context, base, token, projectPath string) (*bool, error) {
	status, body, err := c.do(ctx, base, token, http.MethodGet, "/api/v4/projects/"+url.PathEscape(projectPath), nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, statusErr(status)
	}
	var p project
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, nil
	}
	return p.canPush(), nil
}

// ProjectPath returns "group/sub/name" for a repository URL on the server at
// base (which may have a subpath, like https://host/gitlab).
func ProjectPath(base, repoURL string) (string, bool) {
	b, err1 := url.Parse(base)
	r, err2 := url.Parse(repoURL)
	if err1 != nil || err2 != nil {
		return "", false
	}
	prefix := strings.TrimRight(b.Path, "/")
	p := r.Path
	if prefix != "" {
		if !strings.HasPrefix(p, prefix+"/") {
			return "", false
		}
		p = p[len(prefix):]
	}
	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	if p == "" || !strings.Contains(p, "/") {
		return "", false
	}
	return p, true
}

// MR is a merge request to open.
type MR struct {
	Project     string // group/sub/name
	Source      string
	Target      string
	Title       string
	Description string
}

// OpenMR creates the merge request, or returns the open one for the same
// source branch, and returns its web URL.
func (c *Client) OpenMR(ctx context.Context, base, token string, m MR) (string, error) {
	path := "/api/v4/projects/" + url.PathEscape(m.Project) + "/merge_requests"
	status, body, err := c.do(ctx, base, token, http.MethodPost, path, map[string]any{
		"source_branch": m.Source, "target_branch": m.Target, "title": m.Title, "description": m.Description})
	if err != nil {
		return "", err
	}
	if status == http.StatusCreated {
		var out struct {
			WebURL string `json:"web_url"`
		}
		if err := json.Unmarshal(body, &out); err != nil || out.WebURL == "" {
			return "", errors.New("GitLab created the merge request but sent no address")
		}
		return out.WebURL, nil
	}
	if status == http.StatusConflict || (status == http.StatusUnprocessableEntity && strings.Contains(strings.ToLower(string(body)), "already exists")) {
		return c.findOpen(ctx, base, token, m)
	}
	switch status {
	case http.StatusForbidden:
		return "", fmt.Errorf("GitLab refused the merge request. The token needs the api scope and Developer access to %s", m.Project)
	case http.StatusNotFound:
		return "", fmt.Errorf("GitLab cannot find %s, or the token has no access to it", m.Project)
	}
	return "", statusErr(status)
}

func (c *Client) findOpen(ctx context.Context, base, token string, m MR) (string, error) {
	q := url.Values{"source_branch": {m.Source}, "state": {"opened"}}
	path := "/api/v4/projects/" + url.PathEscape(m.Project) + "/merge_requests?" + q.Encode()
	status, body, err := c.do(ctx, base, token, http.MethodGet, path, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", statusErr(status)
	}
	var list []struct {
		WebURL string `json:"web_url"`
	}
	if err := json.Unmarshal(body, &list); err != nil || len(list) == 0 || list[0].WebURL == "" {
		return "", errors.New("GitLab says a merge request exists for this branch, but it could not be found")
	}
	return list[0].WebURL, nil
}
