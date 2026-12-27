package api

import (
	"errors"
	"net/http"
	"strconv"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/httpx"
	"agent-farm/internal/store"
)

// artifactRoutes: GET /api/tasks/{id}/artifacts/{artifact_id} (spec 5.8).
// The upload route is a worker route in internal/nodeapi.
func (a *App) artifactRoutes() []Route {
	return []Route{a.sessionRoute("GET /api/tasks/{id}/artifacts/{artifact_id}", a.downloadArtifact)}
}

// downloadArtifact serves a screenshot. The type comes from the database (it
// was decided from the file's first bytes at upload), and the response says
// not to sniff it and to show it inline, never as a page of its own.
func (a *App) downloadArtifact(w http.ResponseWriter, r *http.Request) {
	tid, ok1 := pathID(w, r, "id")
	aid, ok2 := pathID(w, r, "artifact_id")
	if !ok1 || !ok2 {
		return
	}
	art, err := a.St.Q().ArtifactByID(r.Context(), aid)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpx.Err(w, dto.ErrNotFound, "That screenshot does not exist.", nil)
			return
		}
		httpx.FromError(w, err)
		return
	}
	if art.TaskID != tid {
		// another task's screenshot is not reachable through this task
		httpx.Err(w, dto.ErrNotFound, "That screenshot does not exist.", nil)
		return
	}
	body, err := a.Files.Read(art.Path)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if len(body) == 0 {
		httpx.Err(w, dto.ErrNotFound, "That screenshot is no longer on the server.", nil)
		return
	}
	h := w.Header()
	h.Set("Content-Type", art.ContentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", "inline")
	h.Set("Cache-Control", "private")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}
