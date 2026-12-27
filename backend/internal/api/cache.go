package api

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/httpx"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// cacheRoutes: what a project takes on the workers and the request to clear it
// (protocol revision 8). The farm only stores the request; the worker does it when its
// next heartbeat has been answered, and says so in its next report.
func (a *App) cacheRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/projects/{id}/cache", a.getCache),
		a.sessionRoute("POST /api/projects/{id}/cache/clear", a.clearCache),
	}
}

// projectHold is what one worker keeps for one project, from its latest report.
type projectHold struct {
	view        dispatch.WorkerView
	reported    bool
	reportedAt  *time.Time
	mirrors     []string // the names of the project's mirrors that the worker has
	steps       []int64  // the step ids of the project that the worker keeps
	mirrorBytes int64
	stepBytes   int64
}

func (h projectHold) bytes() int64 { return h.mirrorBytes + h.stepBytes }

// holds lists the workers that serve the project, in the order of the workers.
func (a *App) holds(ctx context.Context, p store.Project) ([]projectHold, error) {
	q := a.St.Q()
	allowed, err := q.ProjectWorkerIDs(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	views, err := dispatch.Views(ctx, q, a.F.Now(), a.Cfg.Lease)
	if err != nil {
		return nil, err
	}
	reps, err := q.CacheReports(ctx)
	if err != nil {
		return nil, err
	}
	byWorker := map[int64]store.CacheReportRec{}
	for _, r := range reps {
		byWorker[r.WorkerID] = r
	}
	urls, err := q.ProjectRepositoryURLs(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	mine := map[string]bool{}
	for _, u := range urls {
		mine[protocol.MirrorName(u)] = true
	}
	var out []projectHold
	for _, v := range views {
		if v.W.RevokedAt != nil || (!p.AllWorkers && !slices.Contains(allowed, v.W.ID)) {
			continue
		}
		h := projectHold{view: v}
		if rec, ok := byWorker[v.W.ID]; ok && v.Info.Revision >= protocol.RevisionCache {
			rep := rec.Parse()
			t := rec.ReportedAt.UTC()
			h.reported, h.reportedAt = true, &t
			for _, m := range rep.Mirrors {
				if mine[m.Name] {
					h.mirrors = append(h.mirrors, m.Name)
					h.mirrorBytes += m.Bytes
				}
			}
			ids := make([]int64, 0, len(rep.Steps))
			size := map[int64]int64{}
			for _, s := range rep.Steps {
				ids = append(ids, s.StepID)
				size[s.StepID] = s.Bytes
			}
			if h.steps, err = q.StepsOfProject(ctx, p.ID, ids); err != nil {
				return nil, err
			}
			for _, id := range h.steps {
				h.stepBytes += size[id]
			}
		}
		out = append(out, h)
	}
	return out, nil
}

func (a *App) cacheView(ctx context.Context, p store.Project) (dto.ProjectCache, error) {
	hs, err := a.holds(ctx, p)
	if err != nil {
		return dto.ProjectCache{}, err
	}
	open, err := a.St.Q().ProjectCacheClears(ctx, p.ID)
	if err != nil {
		return dto.ProjectCache{}, err
	}
	pending := map[int64]bool{}
	for _, c := range open {
		pending[c.WorkerID] = true
	}
	out := dto.ProjectCache{Workers: []dto.CacheWorker{}}
	for _, h := range hs {
		w := dto.CacheWorker{WorkerID: h.view.W.ID, Name: h.view.W.Name, Online: h.view.Live, Bytes: h.bytes(),
			MirrorBytes: h.mirrorBytes, StepBytes: h.stepBytes, Pending: pending[h.view.W.ID], ReportedAt: h.reportedAt}
		// a worker that has said hello and is older than revision 8 cannot report
		w.UpdateRequired = !h.view.Info.HelloAt.IsZero() && h.view.Info.Revision < protocol.RevisionCache
		if w.Bytes == 0 && !w.Pending && !w.UpdateRequired {
			continue
		}
		out.Workers = append(out.Workers, w)
	}
	sort.SliceStable(out.Workers, func(i, j int) bool { return out.Workers[i].Bytes > out.Workers[j].Bytes })
	return out, nil
}

func (a *App) getCache(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectParam(w, r)
	if !ok {
		return
	}
	v, err := a.cacheView(r.Context(), p)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

// clearCache stores a clear for one worker, or for every worker that holds something of
// the project. It clears the project's own mirrors and kept step folders only (a mirror
// that another project with the same repository uses goes too: they share it).
func (a *App) clearCache(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectParam(w, r)
	if !ok {
		return
	}
	var in dto.CacheClear
	if !readOptional(w, r, &in, 4<<10) {
		return
	}
	ctx := r.Context()
	hs, err := a.holds(ctx, p)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	now := a.F.Now()
	found := in.WorkerID == nil
	for _, h := range hs {
		if in.WorkerID != nil && *in.WorkerID != h.view.W.ID {
			continue
		}
		found = true
		if h.bytes() == 0 { // nothing to clear (or a worker that cannot report)
			continue
		}
		created, err := a.St.Q().AddCacheClear(ctx, h.view.W.ID, p.ID, h.mirrors, h.steps, now)
		if err != nil {
			httpx.FromError(w, err)
			return
		}
		if created {
			a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: h.view.W.ID})
		}
	}
	if !found {
		httpx.Err(w, dto.ErrNotFound, "This project does not use that worker.", nil)
		return
	}
	a.refreshProject(p.ID)
	v, err := a.cacheView(ctx, p)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}
