package farmfiles

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"agent-farm/internal/agents"
)

// RepositoryTimeout is how long reading a repository may take in all.
const RepositoryTimeout = 60 * time.Second

// parallelReads is how many files are asked for at the same time.
const parallelReads = 6

// Entry.Type values.
const (
	EntryFile      = "file"
	EntryFolder    = "folder"
	EntryLink      = "link"
	EntrySubmodule = "submodule"
)

// Entry is a line of a folder's listing. ID is what the server calls the content
// ("" when it is found by its path); Size is -1 when the listing does not say.
type Entry struct {
	Name string
	Type string
	ID   string
	Size int64
}

// Repository is a repository on a git server. Packages github and gitlab
// implement it; every path is relative to the top of the repository.
type Repository interface {
	// Resolve returns the commit a branch points to.
	Resolve(ctx context.Context, branch string) (commit string, err error)
	// List lists a folder at a commit. found is false only when the server says
	// clearly that the folder does not exist. A list that may be incomplete is an
	// error, unless it is longer than MaxEntries.
	List(ctx context.Context, commit, folder string) (entries []Entry, found bool, err error)
	// Read returns a file of at most max bytes, or ErrTooLarge.
	Read(ctx context.Context, commit, path string, e Entry, max int) ([]byte, error)
}

// ErrTooLarge is returned by Repository.Read.
var ErrTooLarge = errors.New("the file is too large")

// SourceError says why files could not be read from a repository, in words for
// the user. Field is the JSON name of what to change in the request, or "".
type SourceError struct{ Field, Message string }

func (e *SourceError) Error() string { return e.Message }

// ReadRepository reads the three folders below folder ("" = the top) of a branch.
// The files are as from ReadZip. An error means that it is not known what the
// repository holds: there is nothing to compare then, because what was not seen
// would look like something that was removed.
func ReadRepository(ctx context.Context, repo Repository, branch, folder string) (commit string, files []File, errs []agents.FileError, err error) {
	limited, cancel := context.WithTimeout(ctx, RepositoryTimeout)
	defer cancel()
	commit, files, errs, err = readRepository(limited, repo, branch, folder)
	if err != nil {
		if errors.Is(limited.Err(), context.DeadlineExceeded) {
			err = &SourceError{Message: "Reading the repository took too long (more than 60 seconds). Try again."}
		}
		return "", nil, nil, err
	}
	return commit, files, errs, nil
}

func readRepository(ctx context.Context, repo Repository, branch, folder string) (string, []File, []agents.FileError, error) {
	commit, err := repo.Resolve(ctx, branch)
	if err != nil {
		return "", nil, nil, err
	}
	prefix := ""
	if folder != "" {
		prefix = folder + "/"
	}
	type job struct {
		at    int // index in files
		e     Entry
		limit int
	}
	var p problems
	files := []File{}
	var jobs []job
	count, any := 0, false
	for _, f := range folders {
		entries, found, err := repo.List(ctx, commit, prefix+f)
		if err != nil {
			return "", nil, nil, err
		}
		// git has no empty folders: an empty list is how older servers say that
		// there is no such folder
		if !found || len(entries) == 0 {
			continue
		}
		any = true
		if len(entries) > MaxEntries {
			return "", nil, nil, &SourceError{Field: "folder", Message: "The folder " + prefix + f + " has too many files (at most 500)."}
		}
		if count += len(entries); count > MaxEntries {
			return "", nil, nil, &SourceError{Field: "folder", Message: msgManyEntries}
		}
		kept := len(files)
		for _, e := range entries {
			path := f + "/" + e.Name
			msg := pathProblem(path)
			switch {
			case msg != "":
			case e.Type == EntryLink:
				msg = msgLink
			case e.Type == EntrySubmodule:
				msg = "This is a submodule. Put the files themselves into the repository."
			case e.Type != EntryFile && e.Type != EntryFolder:
				msg = "This is not a regular file."
			}
			if msg != "" {
				p.add(path, 0, "", msg)
				continue
			}
			_, limit, ok := wanted(path)
			if ok && e.Type == EntryFolder {
				msg = "This is a folder, not a file."
			} else if ok && e.Size > int64(limit+lineBreak) {
				msg = tooLarge(limit)
			}
			if msg != "" {
				p.add(path, 0, "", msg)
				continue
			}
			files = append(files, File{Path: path})
			if ok {
				jobs = append(jobs, job{len(files) - 1, e, limit})
			}
		}
		if len(files) == kept {
			files = append(files, File{Path: f + "/"}) // the folder is there
		}
	}
	if !any {
		where := "This repository"
		if folder != "" {
			where = "The folder " + folder
		}
		return "", nil, nil, &SourceError{Field: "folder", Message: where + " has no pipelines, agents or texts folder on this branch."}
	}

	// the first failure stops the others: what it would leave is not the repository
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		total int
		large = map[int]string{}
		slots = make(chan struct{}, parallelReads)
	)
	for _, j := range jobs {
		slots <- struct{}{}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			body, err := repo.Read(ctx, commit, prefix+files[j.at].Path, j.e, j.limit+lineBreak)
			mu.Lock()
			defer mu.Unlock()
			switch total += len(body); {
			case errors.Is(err, ErrTooLarge) || (err == nil && len(body) > j.limit+lineBreak):
				large[j.at] = tooLarge(j.limit)
			case err != nil:
				stop(err)
			case total > MaxTotalBytes:
				stop(&SourceError{Field: "folder", Message: msgTotal})
			default:
				files[j.at].Body = string(body)
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return "", nil, nil, context.Cause(ctx)
	}
	for _, j := range jobs {
		if msg := large[j.at]; msg != "" {
			p.add(files[j.at].Path, 0, "", msg)
		}
	}
	good := files[:0]
	for i, f := range files {
		if large[i] == "" {
			good = append(good, f)
		}
	}
	return commit, slices.Clip(good), p.done(), nil
}
