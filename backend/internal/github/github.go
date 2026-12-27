// Package github opens pull requests on github.com and lists branches through
// git smart-HTTP (spec 6.3, 7.2). Nothing here talks to a real server in
// tests: the API base URL is configurable.
package github

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Client talks to the GitHub REST API.
type Client struct {
	API  string // https://api.github.com
	HTTP *http.Client
}

// New returns a client with a 15 s timeout.
func New(api string) *Client {
	return &Client{API: strings.TrimRight(api, "/"), HTTP: &http.Client{Timeout: 15 * time.Second,
		// The token goes only to the API host; a redirect would send it elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// ParseRepo extracts owner and name from https://github.com/owner/name[.git].
func ParseRepo(raw string) (owner, name string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Host != "github.com" && u.Host != "www.github.com") {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], strings.TrimSuffix(parts[1], ".git"), true
}

// PR is a pull request to open.
type PR struct {
	Owner, Repo string
	Head, Base  string
	Title, Body string
}

type apiError struct {
	Message string `json:"message"`
	Errors  []struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	} `json:"errors"`
}

func (c *Client) do(ctx context.Context, token, method, path string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.API+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "agent-farm")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("cannot reach GitHub: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, b, nil
}

// friendly turns a GitHub error response into advice the user can act on.
func friendly(status int, body []byte, p PR) error {
	var e apiError
	_ = json.Unmarshal(body, &e)
	detail := e.Message
	for _, x := range e.Errors {
		if x.Message != "" {
			detail += " (" + x.Message + ")"
		}
	}
	switch status {
	case http.StatusUnauthorized:
		return errors.New("GitHub rejected the access token. Create a new fine-grained token and set it in the project settings")
	case http.StatusForbidden:
		return fmt.Errorf("GitHub refused the request: %s. The token needs 'Pull requests: write' on %s/%s", detail, p.Owner, p.Repo)
	case http.StatusNotFound:
		return fmt.Errorf("GitHub cannot find %s/%s, or the token has no access to it", p.Owner, p.Repo)
	}
	return fmt.Errorf("GitHub answered %d: %s", status, detail)
}

// OpenPR creates the pull request, or returns the open one for the same
// branch, and returns its web URL.
func (c *Client) OpenPR(ctx context.Context, token string, p PR) (string, error) {
	path := fmt.Sprintf("/repos/%s/%s/pulls", url.PathEscape(p.Owner), url.PathEscape(p.Repo))
	status, body, err := c.do(ctx, token, http.MethodPost, path, map[string]any{
		"title": p.Title, "head": p.Head, "base": p.Base, "body": p.Body, "maybe_notify": false})
	if err != nil {
		return "", err
	}
	if status == http.StatusCreated {
		var out struct {
			HTMLURL string `json:"html_url"`
		}
		if err := json.Unmarshal(body, &out); err != nil || out.HTMLURL == "" {
			return "", errors.New("GitHub created the pull request but sent no address")
		}
		return out.HTMLURL, nil
	}
	if status == http.StatusUnprocessableEntity && strings.Contains(strings.ToLower(string(body)), "already exists") {
		return c.findOpen(ctx, token, p)
	}
	return "", friendly(status, body, p)
}

func (c *Client) findOpen(ctx context.Context, token string, p PR) (string, error) {
	q := url.Values{"head": {p.Owner + ":" + p.Head}, "state": {"open"}}
	path := fmt.Sprintf("/repos/%s/%s/pulls?%s", url.PathEscape(p.Owner), url.PathEscape(p.Repo), q.Encode())
	status, body, err := c.do(ctx, token, http.MethodGet, path, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", friendly(status, body, p)
	}
	var list []struct {
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(body, &list); err != nil || len(list) == 0 {
		return "", errors.New("GitHub says a pull request exists for this branch, but it could not be found")
	}
	return list[0].HTMLURL, nil
}

// Refs is the result of a smart-HTTP ref listing.
type Refs struct {
	Branches      []string
	DefaultBranch string
}

// ListRefs asks <repoURL>/info/refs?service=git-upload-pack (protocol v0)
// for the branches. user/token are used for basic auth when token != "".
func ListRefs(ctx context.Context, hc *http.Client, repoURL, user, token string) (Refs, error) {
	u := strings.TrimRight(repoURL, "/") + "/info/refs?service=git-upload-pack"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Refs{}, err
	}
	req.Header.Set("User-Agent", "git/agent-farm")
	req.Header.Set("Accept", "application/x-git-upload-pack-advertisement")
	if token != "" {
		req.SetBasicAuth(user, token)
	}
	// Follow redirects only on the same host and never from https to http, so
	// a repository address cannot bounce the server (and the token) elsewhere.
	hc2 := *hc
	hc2.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		first := via[0].URL
		if next.URL.Host != first.Host || (first.Scheme == "https" && next.URL.Scheme != "https") {
			return http.ErrUseLastResponse
		}
		if len(via) >= 5 {
			return http.ErrUseLastResponse
		}
		return nil
	}
	resp, err := hc2.Do(req)
	if err != nil {
		return Refs{}, fmt.Errorf("cannot reach %s: %w", req.URL.Host, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		if token == "" {
			return Refs{}, errors.New("The repository needs an access token. Add one and check again.")
		}
		return Refs{}, errors.New("The server rejected the access token. Check that it is valid and can read this repository.")
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return Refs{}, errors.New("That address redirects to another place. Use the address the repository really lives at.")
	case resp.StatusCode == http.StatusNotFound:
		return Refs{}, errors.New("No git repository was found at this address. Check the address, or add an access token if the repository is private.")
	case resp.StatusCode != http.StatusOK:
		return Refs{}, fmt.Errorf("The server answered %d for this address.", resp.StatusCode)
	}
	return parseRefs(io.LimitReader(resp.Body, 8<<20))
}

// parseRefs reads pkt-lines of a v0 advertisement.
func parseRefs(r io.Reader) (Refs, error) {
	br := bufio.NewReader(r)
	var out Refs
	first := true
	seen := false
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return Refs{}, err
		}
		n, err := strconv.ParseUint(string(hdr[:]), 16, 32)
		if err != nil {
			return Refs{}, errors.New("That address did not answer like a git server.")
		}
		if n == 0 {
			continue // flush
		}
		if n < 4 {
			return Refs{}, errors.New("That address did not answer like a git server.")
		}
		payload := make([]byte, n-4)
		if _, err := io.ReadFull(br, payload); err != nil {
			return Refs{}, errors.New("The git server's answer was cut short.")
		}
		line := strings.TrimRight(string(payload), "\n")
		if strings.HasPrefix(line, "# service=") {
			seen = true
			continue
		}
		if i := strings.IndexByte(line, 0); i >= 0 {
			if first {
				for _, c := range strings.Fields(line[i+1:]) {
					if v, ok := strings.CutPrefix(c, "symref=HEAD:refs/heads/"); ok {
						out.DefaultBranch = v
					}
				}
			}
			line = line[:i]
		}
		first = false
		if _, ref, ok := strings.Cut(line, " "); ok {
			if b, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
				out.Branches = append(out.Branches, b)
			}
		}
	}
	if !seen {
		return Refs{}, errors.New("That address did not answer like a git server.")
	}
	sort.Strings(out.Branches)
	if out.Branches == nil {
		out.Branches = []string{}
	}
	if out.DefaultBranch == "" {
		for _, c := range []string{"main", "master"} {
			for _, b := range out.Branches {
				if b == c {
					out.DefaultBranch = c
					return out, nil
				}
			}
		}
		if len(out.Branches) > 0 {
			out.DefaultBranch = out.Branches[0]
		}
	}
	return out, nil
}
