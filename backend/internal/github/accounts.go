package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Repo is one repository a token can see. CanPush is nil when GitHub sent no
// permissions object.
type Repo struct {
	FullName      string
	Owner         string
	URL           string
	DefaultBranch string
	Private       bool
	CanPush       *bool
}

// ErrBadToken is returned when GitHub rejects the token.
var ErrBadToken = errors.New("GitHub rejected the access token. Create a new token and replace it on the Git accounts page.")

func accountErr(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return ErrBadToken
	case http.StatusForbidden:
		return errors.New("GitHub refused the request. The token may be missing a permission, or GitHub is limiting requests. Try again later or use another token.")
	}
	return fmt.Errorf("GitHub answered %d", status)
}

// User returns the login the token belongs to (GET /user).
func (c *Client) User(ctx context.Context, token string) (string, error) {
	status, body, err := c.do(ctx, token, http.MethodGet, "/user", nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", accountErr(status)
	}
	var u struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal(body, &u); err != nil || u.Login == "" {
		return "", errors.New("GitHub did not say who the token belongs to")
	}
	return u.Login, nil
}

// ListRepos pages GET /user/repos (100 per page) until limit repositories are
// read; truncated is true when there were more. Archived repositories are
// left out, since nothing can be pushed to them.
func (c *Client) ListRepos(ctx context.Context, token string, limit int) (repos []Repo, truncated bool, err error) {
	for page := 1; ; page++ {
		q := url.Values{"per_page": {"100"}, "page": {fmt.Sprint(page)}, "sort": {"full_name"},
			"affiliation": {"owner,collaborator,organization_member"}}
		status, body, err := c.do(ctx, token, http.MethodGet, "/user/repos?"+q.Encode(), nil)
		if err != nil {
			return nil, false, err
		}
		if status != http.StatusOK {
			return nil, false, accountErr(status)
		}
		var list []struct {
			FullName      string `json:"full_name"`
			HTMLURL       string `json:"html_url"`
			DefaultBranch string `json:"default_branch"`
			Private       bool   `json:"private"`
			Archived      bool   `json:"archived"`
			Owner         struct {
				Login string `json:"login"`
			} `json:"owner"`
			Permissions *struct {
				Push bool `json:"push"`
			} `json:"permissions"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			return nil, false, errors.New("GitHub sent a repository list that could not be read")
		}
		for _, r := range list {
			if r.Archived || r.FullName == "" || r.HTMLURL == "" {
				continue
			}
			if len(repos) >= limit {
				return repos, true, nil
			}
			owner := r.Owner.Login
			if owner == "" {
				owner, _, _ = strings.Cut(r.FullName, "/")
			}
			x := Repo{FullName: r.FullName, Owner: owner, URL: r.HTMLURL, DefaultBranch: r.DefaultBranch, Private: r.Private}
			if r.Permissions != nil {
				p := r.Permissions.Push
				x.CanPush = &p
			}
			repos = append(repos, x)
		}
		if len(list) < 100 {
			return repos, false, nil
		}
	}
}

// CanPush asks for one repository's permissions (GET /repos/{owner}/{name}).
// It returns nil when GitHub does not say.
func (c *Client) CanPush(ctx context.Context, token, owner, name string) (*bool, error) {
	status, body, err := c.do(ctx, token, http.MethodGet, fmt.Sprintf("/repos/%s/%s", url.PathEscape(owner), url.PathEscape(name)), nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, accountErr(status)
	}
	var r struct {
		Permissions *struct {
			Push bool `json:"push"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.Permissions == nil {
		return nil, nil
	}
	p := r.Permissions.Push
	return &p, nil
}

// PushAdvert asks for the git-receive-pack advertisement of a repository. It
// pushes nothing. true = the server offered to receive a push, false = it
// refused the credentials, nil = it could not tell. A redirect is followed
// only to the same scheme and host (gitlab.com answers 301 to the .git
// address), so the token never leaves for another place.
func PushAdvert(ctx context.Context, hc *http.Client, repoURL, user, token string) *bool {
	u := strings.TrimRight(repoURL, "/") + "/info/refs?service=git-receive-pack"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "git/agent-farm")
	req.Header.Set("Accept", "application/x-git-receive-pack-advertisement")
	if token != "" {
		req.SetBasicAuth(user, token)
	}
	c := *hc
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || r.URL.Scheme != req.URL.Scheme || r.URL.Host != req.URL.Host {
			return http.ErrUseLastResponse
		}
		return nil
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	t, f := true, false
	switch {
	case resp.StatusCode == http.StatusOK && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/x-git-receive-pack-advertisement"):
		return &t
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return &f
	}
	return nil
}
