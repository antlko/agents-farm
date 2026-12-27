package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"agent-farm/internal/agents"
	"agent-farm/internal/farmfiles"
)

// Reading a folder of a repository: only GET requests to
// the account's own server, without redirects.

const perPage = 100

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// ReadFiles reads the farm files below folder ("" = the top) of a branch of a
// project ("group/sub/name"). The commit is the one the branch points to now;
// everything is read at that commit. See farmfiles.ReadRepository for files, errs
// and err.
func (c *Client) ReadFiles(ctx context.Context, base, token, project, branch, folder string) (commit string, files []farmfiles.File, errs []agents.FileError, err error) {
	return farmfiles.ReadRepository(ctx, &repoFiles{c, strings.TrimRight(base, "/"), token, project}, branch, folder)
}

type repoFiles struct {
	c                    *Client
	base, token, project string
}

// get asks for one address of the project's repository. whole is false when the
// answer is longer than max. An answer that breaks off is an error.
func (r *repoFiles) get(ctx context.Context, path string, max int64) (resp *http.Response, body []byte, whole bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base+"/api/v4/projects/"+url.PathEscape(r.project)+"/repository"+path, nil)
	if err != nil {
		return nil, nil, false, &farmfiles.SourceError{Field: "url", Message: "This is not the address of a repository."}
	}
	req.Header.Set("PRIVATE-TOKEN", r.token)
	req.Header.Set("User-Agent", "agent-farm")
	resp, err = r.c.HTTP.Do(req)
	if err != nil {
		return nil, nil, false, &farmfiles.SourceError{Message: "GitLab at " + req.URL.Host + " could not be reached. Try again."}
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, nil, false, &farmfiles.SourceError{Message: "An answer from GitLab was cut short. Try again."}
	}
	return resp, body, int64(len(body)) <= max, nil
}

// refused turns a status that is not 200 into words for the user.
func (r *repoFiles) refused(status int, what string) error {
	switch {
	case status == http.StatusUnauthorized:
		return &farmfiles.SourceError{Field: "git_account_id", Message: ErrBadToken.Error()}
	case status == http.StatusForbidden || status == http.StatusTooManyRequests:
		return &farmfiles.SourceError{Field: "git_account_id", Message: "GitLab refused to give the files of " + r.project +
			". The token needs the scope read_api or api and Reporter access to this project, or GitLab is limiting requests."}
	case status >= 300 && status < 400:
		return &farmfiles.SourceError{Field: "url", Message: "GitLab answered with another address: " + r.project + " was moved or renamed. Use its new address."}
	}
	return &farmfiles.SourceError{Message: fmt.Sprintf("GitLab answered %d for %s. Nothing was compared. Try again.", status, what)}
}

func (r *repoFiles) Resolve(ctx context.Context, branch string) (string, error) {
	resp, body, whole, err := r.get(ctx, "/commits/"+url.PathEscape(branch), maxBody)
	if err != nil {
		return "", err
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		// "404 Commit Not Found" or "404 Project Not Found"
		if strings.Contains(strings.ToLower(string(body)), "commit") {
			return "", &farmfiles.SourceError{Field: "branch", Message: "There is no branch " + branch + " in " + r.project + "."}
		}
		return "", &farmfiles.SourceError{Field: "url", Message: "GitLab cannot find " + r.project + ", or the token has no access to it."}
	default:
		return "", r.refused(resp.StatusCode, "the branch "+branch)
	}
	var out struct {
		ID string `json:"id"`
	}
	if !whole || json.Unmarshal(body, &out) != nil || !shaPattern.MatchString(out.ID) {
		return "", &farmfiles.SourceError{Message: "GitLab did not say which commit the branch " + branch + " points to."}
	}
	return out.ID, nil
}

// List follows the pages of a folder until GitLab says that there is no next one.
func (r *repoFiles) List(ctx context.Context, commit, folder string) ([]farmfiles.Entry, bool, error) {
	incomplete := func(why string) error {
		return &farmfiles.SourceError{Message: "GitLab's list of " + folder + " could not be read to its end: " + why + ". Nothing was compared."}
	}
	out := []farmfiles.Entry{}
	for page := 1; ; {
		q := url.Values{"path": {folder}, "ref": {commit}, "per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page)}}
		resp, body, whole, err := r.get(ctx, "/tree?"+q.Encode(), maxBody)
		if err != nil {
			return nil, false, err
		}
		if resp.StatusCode == http.StatusNotFound && page == 1 {
			return nil, false, nil
		}
		if resp.StatusCode != http.StatusOK {
			return nil, false, r.refused(resp.StatusCode, folder)
		}
		var list []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Type string `json:"type"` // tree, blob, commit
			Mode string `json:"mode"`
		}
		if !whole || json.Unmarshal(body, &list) != nil {
			return nil, false, incomplete("the answer is not a list")
		}
		for _, x := range list {
			e := farmfiles.Entry{Name: x.Name, Type: x.Type, ID: x.ID, Size: -1}
			switch {
			case x.Type == "tree":
				e.Type = farmfiles.EntryFolder
			case x.Type == "commit" || x.Mode == "160000":
				e.Type = farmfiles.EntrySubmodule
			case x.Mode == "120000":
				e.Type = farmfiles.EntryLink
			case x.Type == "blob":
				e.Type = farmfiles.EntryFile
			}
			out = append(out, e)
		}
		if len(out) > farmfiles.MaxEntries {
			return out, true, nil // too many; the caller refuses the folder
		}
		next, said := resp.Header[http.CanonicalHeaderKey("X-Next-Page")]
		if !said {
			return nil, false, incomplete("the server does not say whether there are more pages")
		}
		if strings.TrimSpace(next[0]) == "" {
			return out, true, nil
		}
		n, err := strconv.Atoi(strings.TrimSpace(next[0]))
		if err != nil || n <= page || len(list) == 0 {
			return nil, false, incomplete("the number of the next page is wrong")
		}
		page = n
	}
}

func (r *repoFiles) Read(ctx context.Context, commit, path string, _ farmfiles.Entry, max int) ([]byte, error) {
	resp, body, whole, err := r.get(ctx, "/files/"+url.PathEscape(path)+"/raw?ref="+url.QueryEscape(commit), int64(max))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, r.refused(resp.StatusCode, path)
	}
	if !whole {
		return nil, farmfiles.ErrTooLarge
	}
	return body, nil
}
