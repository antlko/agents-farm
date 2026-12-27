package api

import (
	"net/http"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/catalog"
	"agent-farm/internal/httpx"
)

// modelRoutes: the model catalogue (round 2, spec 4.5): GET /api/models.
func (a *App) modelRoutes() []Route {
	return []Route{a.sessionRoute("GET /api/models", a.listModels)}
}

// listModels answers with the catalogue in display order, then the aliases
// (`opus` and so on) as rows with alias_of set. The picker offers an alias only
// when the current value already is one.
func (a *App) listModels(w http.ResponseWriter, r *http.Request) {
	all := catalog.All()
	out := make([]dto.ModelInfo, 0, len(all)+4)
	for _, m := range all {
		out = append(out, dto.ModelInfo{ID: m.ID, Label: m.Label, Harness: m.Harness, Efforts: m.Efforts, DefaultEffort: m.DefaultEffort, Older: m.Older})
	}
	for _, al := range catalog.Aliases() {
		target, ok := catalog.Find(al.Name)
		if !ok {
			continue
		}
		t := target.ID
		out = append(out, dto.ModelInfo{ID: al.Name, Label: catalog.Label(al.Name), Harness: target.Harness, Efforts: target.Efforts,
			DefaultEffort: target.DefaultEffort, Older: false, AliasOf: &t})
	}
	httpx.JSON(w, http.StatusOK, out)
}
