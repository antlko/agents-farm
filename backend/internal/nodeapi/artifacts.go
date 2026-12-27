package nodeapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/httpx"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

var artifactName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)

// sniffImage decides the type from the first bytes only (spec 5.8): the
// client's name and headers are never believed. It returns the content type
// and the file extension used on disk.
func sniffImage(b []byte) (contentType, ext string) {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", "png"
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return "image/jpeg", "jpg"
	}
	return "", ""
}

// putArtifact is PUT /api/steps/{id}/artifacts/{name}?attempt=N: a screenshot
// of an agent step. The worker must hold the attempt, as for the patch.
func (a *API) putArtifact(w http.ResponseWriter, r *http.Request, wk store.Worker) {
	id, at, ok := stepArgs(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	lower := strings.ToLower(name)
	if !artifactName.MatchString(name) || !(strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg")) {
		httpx.Err(w, dto.ErrInvalid, "A screenshot name uses letters, digits, dot, dash and underscore (at most 80 characters) and ends in .png, .jpg or .jpeg.", nil)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, protocol.MaxArtifactBytes+1))
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if len(body) > protocol.MaxArtifactBytes {
		httpx.Err(w, dto.ErrTooLarge, "A screenshot is at most 5 MB.", nil)
		return
	}
	ctype, ext := sniffImage(body)
	if ctype == "" {
		httpx.Err(w, dto.ErrInvalid, "The file is not a PNG or JPEG image.", nil)
		return
	}
	if (ext == "png") != strings.HasSuffix(lower, ".png") {
		httpx.Err(w, dto.ErrInvalid, "The file name says "+name[strings.LastIndex(name, "."):]+" but the content is "+ctype+".", nil)
		return
	}
	task, step, _, err := a.F.CheckHeld(r.Context(), a.St.Q(), wk.ID, id, at)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if step.Type != pipeline.TypeAgent && !a.runsPromptCheck(task, step) && !a.asksForBrowser(task, step) {
		httpx.Err(w, dto.ErrInvalid, "Only an agent step, a test with a prompt, or a step with the Browser tool can upload screenshots.", nil)
		return
	}
	sumRaw := sha256.Sum256(body)
	sum := hex.EncodeToString(sumRaw[:])
	rel := files.ArtifactPath(task.ID, step.ID, at, sum, ext)
	var tooMany, tooBig bool
	var oldPath string
	err = a.St.Tx(r.Context(), func(q store.Q) error {
		// the run row lock serialises uploads of one attempt, so the limits hold
		if _, err := q.RunForUpdate(r.Context(), id, at); err != nil {
			return err
		}
		count, total, err := q.ArtifactStats(r.Context(), id, at, name)
		if err != nil {
			return err
		}
		if count >= protocol.MaxArtifacts {
			tooMany = true
			return nil
		}
		if total+int64(len(body)) > protocol.MaxArtifactsTotal {
			tooBig = true
			return nil
		}
		if _, _, err := a.Files.Write(rel, bytes.NewReader(body), protocol.MaxArtifactBytes); err != nil {
			return err
		}
		_, oldPath, err = q.UpsertArtifact(r.Context(), store.Artifact{TaskID: task.ID, StepID: step.ID, Attempt: at, Name: name,
			ContentType: ctype, Size: int64(len(body)), SHA256: sum, Path: rel}, a.F.Now())
		if err != nil {
			_ = a.Files.Remove(rel)
			return err
		}
		if oldPath != "" {
			// two names with the same bytes share one file: keep it while another row uses it
			all, err := q.ArtifactsOfTask(r.Context(), task.ID)
			if err != nil {
				return err
			}
			for _, x := range all {
				if x.Path == oldPath {
					oldPath = ""
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	switch {
	case tooMany:
		httpx.Err(w, dto.ErrTooLarge, "A step can upload at most 10 screenshots.", nil)
		return
	case tooBig:
		httpx.Err(w, dto.ErrTooLarge, "The screenshots of one step are at most 20 MB together.", nil)
		return
	}
	if oldPath != "" {
		_ = a.Files.Remove(oldPath) // the file this one replaced
	}
	w.WriteHeader(http.StatusNoContent)
}

// runsPromptCheck is true for a check step whose spec has a prompt: a tester,
// which takes screenshots like an agent step does.
func (a *API) runsPromptCheck(task store.Task, step store.Step) bool {
	if step.Type != pipeline.TypeCheck {
		return false
	}
	spec, err := flow.SpecOf(task)
	return err == nil && step.Position < len(spec.Steps) && spec.Steps[step.Position].RunsAgent()
}

// asksForBrowser is true for a step that runs an agent and has the Browser tool ticked:
// a reviewer or a planner with a browser takes screenshots like an agent step does.
func (a *API) asksForBrowser(task store.Task, step store.Step) bool {
	spec, err := flow.SpecOf(task)
	if err != nil || step.Position >= len(spec.Steps) {
		return false
	}
	sp := spec.Steps[step.Position]
	return sp.RunsAgent() && slices.Contains(sp.Needs, protocol.NeedBrowser)
}
