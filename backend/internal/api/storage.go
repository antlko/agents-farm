package api

import (
	"context"
	"net/http"
	"slices"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/httpx"
	"agent-farm/internal/protocol"
)

// storageRoutes: what each kind of thing takes on the whole worker and the request to
// clear a kind (protocol revision 13). Like the project cache, the farm only stores the
// request; the worker does it when its next heartbeat has been answered.
func (a *App) storageRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/workers/{id}/storage", a.getStorage),
		a.sessionRoute("POST /api/workers/{id}/storage/clear", a.clearStorage),
	}
}

// storageView is the page of a worker's disk, from its latest report.
func (a *App) storageView(ctx context.Context, id int64) (dto.WorkerStorage, bool, error) {
	q := a.St.Q()
	views, err := dispatch.Views(ctx, q, a.F.Now(), a.Cfg.Lease)
	if err != nil {
		return dto.WorkerStorage{}, false, err
	}
	i := slices.IndexFunc(views, func(v dispatch.WorkerView) bool { return v.W.ID == id && v.W.RevokedAt == nil })
	if i < 0 {
		return dto.WorkerStorage{}, false, nil
	}
	v := views[i]
	out := dto.WorkerStorage{Items: []dto.StorageItem{}, Online: v.Live}
	if !v.Info.HelloAt.IsZero() && v.Info.Revision < protocol.RevisionStorage {
		out.UpdateRequired = true
		return out, true, nil
	}
	reps, err := q.CacheReports(ctx)
	if err != nil {
		return out, true, err
	}
	pending, err := q.WorkerKindClears(ctx, id)
	if err != nil {
		return out, true, err
	}
	for _, r := range reps {
		if r.WorkerID != id {
			continue
		}
		rep := r.Parse()
		if len(rep.Storage) == 0 { // a report from before this revision
			break
		}
		t := r.ReportedAt.UTC()
		out.ReportedAt = &t
		for _, k := range protocol.StorageKinds {
			for _, it := range rep.Storage {
				if it.Kind != k {
					continue
				}
				out.Items = append(out.Items, dto.StorageItem{Kind: k, Bytes: it.Bytes, Count: it.Count, Pending: slices.Contains(pending, k)})
				out.Bytes += it.Bytes
				if k == protocol.StorageContainers || k == protocol.StorageImages || k == protocol.StorageBuildCache {
					out.DockerMeasured = true
				}
			}
		}
	}
	return out, true, nil
}

func (a *App) getStorage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	out, found, err := a.storageView(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if !found {
		httpx.Err(w, dto.ErrNotFound, "That worker does not exist (it may have been removed).", nil)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// clearStorage stores a clear for each kind asked for (one open clear per worker and kind:
// a second click changes nothing). A worker that is offline does it when it is back.
func (a *App) clearStorage(w http.ResponseWriter, r *http.Request) {
	wk, _, ok := a.workerAtRevision(w, r, protocol.RevisionStorage)
	if !ok {
		return
	}
	var in dto.StorageClear
	if !httpx.Read(w, r, &in, 4<<10) {
		return
	}
	if len(in.Kinds) == 0 {
		httpx.Err(w, dto.ErrInvalid, "Choose what to clear.", map[string]string{"kinds": "Choose what to clear."})
		return
	}
	for _, k := range in.Kinds {
		if !protocol.ValidStorageKind(k) {
			httpx.Err(w, dto.ErrInvalid, "That is not something to clear.", map[string]string{"kinds": "That is not something to clear."})
			return
		}
	}
	ctx := r.Context()
	now := a.F.Now()
	changed := false
	for _, k := range protocol.StorageKinds { // in a fixed order, each kind once
		if !slices.Contains(in.Kinds, k) {
			continue
		}
		created, err := a.St.Q().AddKindClear(ctx, wk.ID, k, now)
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		changed = changed || created
	}
	if changed {
		a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: wk.ID})
	}
	out, _, err := a.storageView(ctx, wk.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}
