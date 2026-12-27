package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"agent-farm/internal/agents"
	"agent-farm/internal/farmfiles"
)

// Reading a folder of a repository. Only GET requests to
// the API host: an address in an answer is never used, and redirects are refused,
// so the token cannot leave for another place. GitHub's ZIP download is not used
// because it answers with a redirect to another host.

// maxListing is the size limit of one answer. A folder of 1000 entries, the most
// GitHub returns, has about 1 MB.
const maxListing = 8 << 20

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// ReadFiles reads the farm files below folder ("" = the top) of a branch. The
// commit is the one the branch points to now; everything is read at that commit.
// See farmfiles.ReadRepository for files, errs and err.
func (c *Client) ReadFiles(ctx context.Context, token, owner, name, branch, folder string) (commit string, files []farmfiles.File, errs []agents.FileError, err error) {
	return farmfiles.ReadRepository(ctx, &repoFiles{c, token, owner, name}, branch, folder)
}

type repoFiles struct {
	c           *Client
	token       string
	owner, name string
}

func (r *repoFiles) full() string { return r.owner + "/" + r.name }

// get asks for one address of the repository. whole is false when the answer is
// longer than max; the body is cut there. An answer that breaks off is an error.
func (r *repoFiles) get(ctx context.Context, path string, max int64) (status int, body []byte, whole bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.c.API+"/repos/"+url.PathEscape(r.owner)+"/"+url.PathEscape(r.name)+path, nil)
	if err != nil {
		return 0, nil, false, &farmfiles.SourceError{Field: "url", Message: "This is not the address of a repository."}
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "agent-farm")
	resp, err := r.c.HTTP.Do(req)
	if err != nil {
		return 0, nil, false, &farmfiles.SourceError{Message: "GitHub could not be reached. Try again."}
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return 0, nil, false, &farmfiles.SourceError{Message: "An answer from GitHub was cut short. Try again."}
	}
	if int64(len(body)) > max {
		return resp.StatusCode, body[:max], false, nil
	}
	return resp.StatusCode, body, true, nil
}

// refused turns a status that is not 200 into words for the user.
func (r *repoFiles) refused(status int, what string) error {
	switch {
	case status == http.StatusUnauthorized:
		return &farmfiles.SourceError{Field: "git_account_id", Message: ErrBadToken.Error()}
	case status == http.StatusForbidden || status == http.StatusTooManyRequests:
		return &farmfiles.SourceError{Field: "git_account_id", Message: "GitHub refused to give the files of " + r.full() +
			". The token needs to read 'Contents' of this repository, or GitHub is limiting requests. Try again later or use another token."}
	case status >= 300 && status < 400:
		return &farmfiles.SourceError{Field: "url", Message: "GitHub answered with another address: " + r.full() + " was moved or renamed. Use its new address."}
	}
	return &farmfiles.SourceError{Message: fmt.Sprintf("GitHub answered %d for %s. Nothing was compared. Try again.", status, what)}
}

func (r *repoFiles) Resolve(ctx context.Context, branch string) (string, error) {
	// the answer also holds the changes of the commit, so it can be long; the id is
	// at its start
	status, body, _, err := r.get(ctx, "/commits/"+url.PathEscape(branch), maxListing)
	if err != nil {
		return "", err
	}
	if status == http.StatusNotFound && bytes.Contains(body, []byte("No commit found")) {
		status = http.StatusUnprocessableEntity
	}
	switch status {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", &farmfiles.SourceError{Field: "url", Message: "GitHub cannot find " + r.full() + ", or the token has no access to it."}
	case http.StatusUnprocessableEntity:
		return "", &farmfiles.SourceError{Field: "branch", Message: "There is no branch " + branch + " in " + r.full() + "."}
	case http.StatusConflict:
		return "", &farmfiles.SourceError{Field: "url", Message: "The repository " + r.full() + " is empty."}
	default:
		return "", r.refused(status, "the branch "+branch)
	}
	sha := topString(body, "sha")
	if !shaPattern.MatchString(sha) {
		return "", &farmfiles.SourceError{Message: "GitHub did not say which commit the branch " + branch + " points to."}
	}
	return sha, nil
}

// topString returns a text value of a JSON object whose end may be missing.
func topString(body []byte, key string) string {
	d := json.NewDecoder(bytes.NewReader(body))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return ""
	}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return ""
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return ""
		}
		if k == key {
			var s string
			_ = json.Unmarshal(v, &s)
			return s
		}
	}
	return ""
}

// escapePath escapes every part of a path.
func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func (r *repoFiles) List(ctx context.Context, commit, folder string) ([]farmfiles.Entry, bool, error) {
	status, body, whole, err := r.get(ctx, "/contents/"+escapePath(folder)+"?ref="+url.QueryEscape(commit), maxListing)
	if err != nil {
		return nil, false, err
	}
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	if status != http.StatusOK {
		return nil, false, r.refused(status, folder)
	}
	unreadable := &farmfiles.SourceError{Message: "GitHub sent a list of " + folder + " that could not be read. Nothing was compared."}
	if !whole {
		return nil, false, unreadable
	}
	if t := bytes.TrimSpace(body); len(t) > 0 && t[0] == '{' {
		return nil, false, &farmfiles.SourceError{Field: "folder", Message: folder + " is a file or a link in this repository, not a folder."}
	}
	// GitHub returns at most 1000 entries and does not say when there are more. That
	// is over the limit of the farm anyway.
	var list []struct {
		Name   string `json:"name"`
		Type   string `json:"type"`
		SHA    string `json:"sha"`
		Size   int64  `json:"size"`
		GitURL string `json:"git_url"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, false, unreadable
	}
	out := make([]farmfiles.Entry, len(list))
	for i, x := range list {
		out[i] = farmfiles.Entry{Name: x.Name, Type: x.Type, ID: x.SHA, Size: x.Size}
		switch {
		case x.Type == "dir":
			out[i].Type = farmfiles.EntryFolder
		case x.Type == "symlink":
			out[i].Type = farmfiles.EntryLink
		case x.Type == "submodule" || (x.Type == "file" && strings.Contains(x.GitURL, "/git/trees/")):
			// in the list of a folder GitHub calls a submodule a file
			out[i].Type = farmfiles.EntrySubmodule
		case x.Type == "file":
			out[i].Type = farmfiles.EntryFile
		}
	}
	return out, true, nil
}

func (r *repoFiles) Read(ctx context.Context, _, path string, e farmfiles.Entry, max int) ([]byte, error) {
	unreadable := &farmfiles.SourceError{Message: "GitHub did not send the content of " + path + ". Nothing was compared. Try again."}
	if !shaPattern.MatchString(e.ID) {
		return nil, unreadable
	}
	// base64 with line breaks, and a few short fields
	status, body, whole, err := r.get(ctx, "/git/blobs/"+e.ID, int64(max)*2+8<<10)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, r.refused(status, path)
	}
	if !whole {
		return nil, farmfiles.ErrTooLarge
	}
	var blob struct {
		Content  *string `json:"content"`
		Encoding string  `json:"encoding"`
	}
	if json.Unmarshal(body, &blob) != nil || blob.Content == nil || blob.Encoding != "base64" {
		return nil, unreadable
	}
	b, err := base64.StdEncoding.DecodeString(*blob.Content) // ignores line breaks
	if err != nil {
		return nil, unreadable
	}
	if len(b) > max {
		return nil, farmfiles.ErrTooLarge
	}
	return b, nil
}
