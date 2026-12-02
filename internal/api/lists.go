package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

func (a *API) listDownloads(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	list, err := a.Store.Downloads(r.Context(), u.ID, qInt(r, "limit", 200), qInt(r, "offset", 0))
	if err != nil {
		return err
	}
	app := a.Settings.Get()
	writeJSON(w, http.StatusOK, map[string]any{"downloads": list, "incognito": a.Downloads.Incognito(u.ID), "client": app.Client.Type, "polling": app.ProgressPolling})
	return nil
}

func (a *API) clearDownloads(w http.ResponseWriter, r *http.Request) error {
	// Finished entries only: running downloads stay visible.
	_, err := a.DB.W.ExecContext(r.Context(), `DELETE FROM downloads WHERE user_id = ? AND status NOT IN ('queued', 'downloading', 'postprocessing')`, userFrom(r).ID)
	if err != nil {
		return err
	}
	return ok(w)
}

func (a *API) deleteDownload(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := a.Store.DeleteDownload(r.Context(), userFrom(r).ID, id); err != nil {
		return err
	}
	return ok(w)
}

func (a *API) listHistory(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	list, err := a.Store.Views(r.Context(), u.ID, qInt(r, "limit", 200), qInt(r, "offset", 0))
	if err != nil {
		return err
	}
	list = filterAdult(u, list)
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
	return nil
}

func filterAdult(u *auth.User, list []store.HistoryItem) []store.HistoryItem {
	if u.Can(auth.PermAdult) {
		return list
	}
	out := []store.HistoryItem{}
	for _, it := range list {
		if !it.Adult {
			out = append(out, it)
		}
	}
	return out
}

func (a *API) clearHistory(w http.ResponseWriter, r *http.Request) error {
	if err := a.Store.ClearViews(r.Context(), userFrom(r).ID); err != nil {
		return err
	}
	return ok(w)
}

func (a *API) deleteHistory(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, err = a.DB.W.ExecContext(r.Context(), `DELETE FROM views WHERE user_id = ? AND spot_id = ?`, userFrom(r).ID, id)
	if err != nil {
		return err
	}
	return ok(w)
}

func (a *API) listFavorites(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	list, err := a.Store.Favorites(r.Context(), u.ID, qInt(r, "limit", 500), qInt(r, "offset", 0))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": filterAdult(u, list)})
	return nil
}

// --- Saved searches ---------------------------------------------------------

func (a *API) listSearches(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	list, err := a.Store.SavedSearches(r.Context(), u.ID)
	if err != nil {
		return err
	}
	// Count new results since the search was last opened.
	now := time.Now()
	for _, ss := range list {
		if ss.LastSeen <= 0 {
			continue
		}
		p := ss.ListParamsFor(now)
		p.MinID = ss.LastSeen
		p.Limit, p.Count, p.SpamThreshold = 1, true, a.Settings.Get().SpamThreshold
		adultMode(u, &p, p.Query)
		res, err := a.Store.List(r.Context(), p)
		if err == nil {
			ss.NewCount = res.Total
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"searches": list})
	return nil
}

type searchReq struct {
	Name   string            `json:"name"`
	Query  string            `json:"query"`
	Params store.SavedParams `json:"params"`
}

func (req *searchReq) valid() bool {
	req.Name = strings.TrimSpace(req.Name)
	return req.Name != "" && len(req.Name) <= 120 && len(req.Query) <= 500 && len(req.Params.Types) <= 20 && len(req.Params.Subcats) <= 100
}

func (a *API) createSearch(w http.ResponseWriter, r *http.Request) error {
	var req searchReq
	if err := decode(r, &req); err != nil {
		return err
	}
	if !req.valid() {
		return errBadRequest
	}
	ss := &store.SavedSearch{Name: req.Name, Query: req.Query, Params: req.Params}
	if err := a.Store.SaveSearch(r.Context(), userFrom(r).ID, ss); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, ss)
	return nil
}

func (a *API) updateSearch(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req searchReq
	if err := decode(r, &req); err != nil {
		return err
	}
	if !req.valid() {
		return errBadRequest
	}
	ss := &store.SavedSearch{ID: id, Name: req.Name, Query: req.Query, Params: req.Params}
	if err := a.Store.SaveSearch(r.Context(), userFrom(r).ID, ss); err != nil {
		return err
	}
	return ok(w)
}

func (a *API) deleteSearch(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := a.Store.DeleteSearch(r.Context(), userFrom(r).ID, id); err != nil {
		return err
	}
	return ok(w)
}

func (a *API) orderSearches(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := a.Store.ReorderSearches(r.Context(), userFrom(r).ID, req.IDs); err != nil {
		return err
	}
	return ok(w)
}

func (a *API) searchSeen(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := a.Store.MarkSearchSeen(r.Context(), userFrom(r).ID, id); err != nil {
		return err
	}
	return ok(w)
}

// badges are the counts in the navigation: types for the category tree,
// favorites, new results of saved searches and active downloads.
func (a *API) badges(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	ctx := r.Context()
	out := map[string]any{}
	if u.Can(auth.PermView) {
		st, err := a.Store.Stats(ctx)
		if err != nil {
			return err
		}
		types := map[string]int64{}
		for _, t := range st.Types {
			if t.Type == "0z3" && !u.Can(auth.PermAdult) {
				continue
			}
			types[t.Type] = t.Count
		}
		out["types"] = types
		var favs int64
		_ = a.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM favorites WHERE user_id = ?`, u.ID).Scan(&favs)
		out["favorites"] = favs
	}
	if u.Can(auth.PermDownload) {
		var active int64
		_ = a.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM downloads WHERE user_id = ? AND status IN ('queued', 'downloading', 'postprocessing')`, u.ID).Scan(&active)
		out["downloads_active"] = active
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}
