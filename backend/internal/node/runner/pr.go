package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"agent-farm/internal/node/gitx"
	"agent-farm/internal/protocol"
)

func jsonValid(b []byte) bool { return json.Valid(b) }

// executePR commits the cumulative patch and pushes it to farm/<branch>
// (spec 7.2). It uses host git in a fresh clone that no agent has touched.
func (s *Step) executePR(ctx context.Context) finish {
	a := s.a
	s.log.Line(fmt.Sprintf("[farm] Step %q of task %d (attempt %d): pushing the branch.", a.Step.Name, a.TaskID, a.Attempt))
	if a.Push == nil {
		return s.fail(protocol.ReasonPushFailed, "The server sent no push settings for this step.")
	}
	if err := gitx.CheckBranch(a.Push.Branch); err != nil {
		return s.fail(protocol.ReasonPushFailed, err.Error())
	}
	if err := s.fetchSecrets(ctx); err != nil {
		if ctx.Err() != nil {
			return finish{interrupted: true}
		}
		return s.fail(protocol.ReasonPushFailed, "Could not get the repository credential from the server: "+err.Error())
	}
	if err := s.repoURLAllowed(); err != nil {
		return s.fail(protocol.ReasonPushFailed, err.Error())
	}
	if a.Repo.BaseSHA == nil || !isSHA(*a.Repo.BaseSHA) {
		return s.fail(protocol.ReasonCloneFailed, "The server did not say which commit to start from.")
	}
	sha := *a.Repo.BaseSHA
	s.baseSHA = sha
	release := s.r.Git.Hold(s.r.Paths.CacheGitDir(), a.Repo.URL)
	defer release() // a clear of the cache waits until the clone is made
	cache, err := s.r.Git.EnsureCache(ctx, s.r.Paths.CacheGitDir(), a.Repo.URL, s.gitCred)
	if err != nil {
		return s.fail(protocol.ReasonCloneFailed, s.log.Mask(err.Error()))
	}
	repo := filepath.Join(s.dir, "repo")
	_ = ForceRemoveAll(repo)
	if err := s.r.Git.Clone(ctx, cache, repo, sha, false); err != nil {
		return s.fail(protocol.ReasonCloneFailed, s.log.Mask(err.Error()))
	}
	release()
	if err := s.r.Client.Started(ctx, a.StepID, a.Attempt, sha); err != nil {
		if ctx.Err() != nil {
			return finish{interrupted: true}
		}
		if isStale(err) {
			return finish{silent: true}
		}
		return s.fail(protocol.ReasonSetupFailed, "The server did not accept the start of this step: "+err.Error())
	}
	s.setPhase(protocol.PhaseUpload)
	patch, err := s.r.Client.GetPatch(ctx, a.StepID, a.Attempt)
	if err != nil {
		if ctx.Err() != nil {
			return finish{interrupted: true}
		}
		return s.fail(protocol.ReasonPatchFailed, "Could not download the changes: "+err.Error())
	}
	if len(patch) == 0 {
		return s.fail(protocol.ReasonPatchFailed, "There are no changes to push.")
	}
	if why := s.patchSecretProblem(patch); why != "" {
		s.log.Line("[farm] " + why)
		return s.fail(protocol.ReasonPatchFailed, why)
	}
	pf := filepath.Join(s.dir, "incoming.diff")
	if err := os.WriteFile(pf, patch, 0o600); err != nil {
		return s.fail(protocol.ReasonPatchFailed, err.Error())
	}
	if err := s.r.Git.Apply(ctx, repo, pf); err != nil {
		return s.fail(protocol.ReasonPatchFailed, "The changes no longer apply to the repository: "+s.log.Mask(err.Error()))
	}
	head, err := s.r.Git.CommitAll(ctx, repo, a.Push.Message, gitx.Identity{Name: a.Push.AuthorName, Email: a.Push.AuthorEmail})
	if err != nil {
		return s.fail(protocol.ReasonPatchFailed, s.log.Mask(err.Error()))
	}
	s.log.Line("[farm] Committed " + head[:12] + ". Pushing " + a.Push.Branch)
	if err := s.r.Git.Push(ctx, repo, a.Repo.URL, a.Push.Branch, s.gitCred); err != nil {
		if ctx.Err() != nil {
			return finish{interrupted: true}
		}
		return s.fail(protocol.ReasonPushFailed, s.log.Mask(err.Error()))
	}
	s.log.Line("[farm] Pushed " + a.Push.Branch)
	return finish{res: protocol.ResultRequest{Outcome: protocol.OutcomePassed,
		Push: &protocol.PushResult{Branch: a.Push.Branch, HeadSHA: head}}}
}
