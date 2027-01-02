package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/events"
	"github.com/rudyh0/spot-plus-plus/internal/retrieve"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

func eventFor(typ string, userID int64, data any) events.Event {
	return events.Event{Type: typ, UserID: userID, Data: data}
}

// RetrieveSummary is what every user may see of a retrieve.
type RetrieveSummary struct {
	Kind       string  `json:"kind"`
	Status     string  `json:"status"`
	Percent    float64 `json:"percent"`
	Spots      int64   `json:"spots"`
	Comments   int64   `json:"comments"`
	StartedAt  int64   `json:"started_at"`
	FinishedAt int64   `json:"finished_at"`
	ErrorCode  string  `json:"error_code"`
	Trigger    string  `json:"trigger"`
	Conns      int     `json:"conns"` // configured connections for this kind
}

func (a *API) summary(p *retrieve.Progress) *RetrieveSummary {
	if p == nil {
		return nil
	}
	app := a.Settings.Get()
	conns := app.ConnMaint
	if p.Kind == retrieve.KindInitial {
		conns = app.ConnInitial
	}
	return &RetrieveSummary{Kind: p.Kind, Status: p.Status, Percent: p.Percent, Spots: p.Spots, Comments: p.Comments, StartedAt: p.StartedAt, FinishedAt: p.FinishedAt, ErrorCode: p.ErrorCode, Trigger: p.Trigger, Conns: conns}
}

// PublishProgress sends retrieve progress: everything to administrators, a
// summary to everyone.
func (a *API) PublishProgress(p retrieve.Progress) {
	a.Hub.Publish(events.Event{Type: EventRetrieveAdmin, AdminOnly: true, Data: p}, p.Kind)
	a.Hub.Publish(events.Event{Type: EventRetrieve, Data: a.summary(&p)}, p.Kind)
}

func (a *API) retrieveStatus(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	out := map[string]any{"next_run": a.Retrieve.NextRun(), "every": a.Settings.Get().RetrieveEvery}
	for _, k := range []string{retrieve.KindInitial, retrieve.KindUpdate, retrieve.KindBackfill, retrieve.KindNew, retrieve.KindComments} {
		p, err := a.Retrieve.Last(r.Context(), k)
		if err != nil {
			return err
		}
		if u.Can(auth.PermAdmin) {
			out[k] = p
		} else {
			out[k] = a.summary(p)
		}
	}
	// The last successful update, for "last retrieve at".
	var last sql.NullInt64
	var added sql.NullString
	_ = a.DB.R.QueryRowContext(r.Context(), `SELECT finished_at, progress FROM jobs WHERE kind IN ('update', 'initial') AND status = 'completed' ORDER BY finished_at DESC LIMIT 1`).Scan(&last, &added)
	out["last_success"] = last.Int64
	if added.Valid {
		var p retrieve.Progress
		if json.Unmarshal([]byte(added.String), &p) == nil {
			out["last_success_spots"] = p.Spots
			out["last_success_comments"] = p.Comments
		}
	}
	out["backfill_state"] = a.Retrieve.Backfill(r.Context())
	writeJSON(w, http.StatusOK, out)
	return nil
}

func retrieveErr(err error) error {
	switch {
	case errors.Is(err, retrieve.ErrBusy):
		return apiErr(http.StatusConflict, "retrieve_busy")
	case errors.Is(err, retrieve.ErrNotReady):
		return apiErr(http.StatusConflict, "setup_incomplete")
	case errors.Is(err, retrieve.ErrCommentsOff):
		return apiErr(http.StatusConflict, "comments_off")
	}
	return err
}

func (a *API) retrieveRun(w http.ResponseWriter, r *http.Request) error {
	id, err := a.Retrieve.Enqueue(retrieve.KindUpdate, "manual", userFrom(r).ID)
	if err != nil {
		return retrieveErr(err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"job_id": id})
	return nil
}

// retrieveComments fetches the comments placed since the last time. Usenet
// has no way to ask for the comments of one spot, so this brings those of
// every spot. "kind" is the job to wait for; empty when they are up to date.
func (a *API) retrieveComments(w http.ResponseWriter, r *http.Request) error {
	kind, err := a.Retrieve.RefreshComments(r.Context(), userFrom(r).ID)
	if err != nil {
		return retrieveErr(err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"kind": kind})
	return nil
}

func (a *API) retrieveCancel(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Kind string `json:"kind"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if !a.Retrieve.Cancel(req.Kind) {
		return apiErr(http.StatusConflict, "not_running")
	}
	return ok(w)
}

// retrieveInitial starts (or resumes) the first retrieve. With "restart"
// it forgets the checkpoints so it starts again from the chosen date.
func (a *API) retrieveInitial(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Restart bool `json:"restart"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	app := a.Settings.Get()
	if app.NNTP.Host == "" {
		return apiErr(http.StatusConflict, "no_server")
	}
	if req.Restart {
		if app.SetupComplete {
			return apiErr(http.StatusConflict, "setup_done")
		}
		if _, err := a.DB.W.ExecContext(r.Context(), `DELETE FROM checkpoints`); err != nil {
			return err
		}
		_, _ = a.Settings.Update(r.Context(), func(s *setApp) error { s.RetrieveFrom = 0; return nil })
	}
	enqueue := a.Retrieve.Enqueue
	if req.Restart {
		enqueue = a.Retrieve.EnqueueFresh
	}
	id, err := enqueue(retrieve.KindInitial, "setup", userFrom(r).ID)
	if err != nil {
		return retrieveErr(err)
	}
	a.Auth.Audit(r.Context(), userFrom(r).ID, "retrieve.initial", "")
	writeJSON(w, http.StatusOK, map[string]any{"job_id": id})
	return nil
}

func (a *API) retrieveBackfill(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Action string `json:"action"` // start | reset
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Action == "reset" {
		if err := a.Retrieve.ResetBackfill(r.Context()); err != nil {
			return err
		}
	}
	id, err := a.Retrieve.Enqueue(retrieve.KindBackfill, "manual", userFrom(r).ID)
	if err != nil {
		return retrieveErr(err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"job_id": id})
	return nil
}

func (a *API) retrieveHistory(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.DB.R.QueryContext(r.Context(), `SELECT id, kind, status, trigger, progress, error, started_at, finished_at FROM jobs WHERE kind NOT IN ('cleanup', 'new') ORDER BY id DESC LIMIT 50`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type row struct {
		ID         int64   `json:"id"`
		Kind       string  `json:"kind"`
		Status     string  `json:"status"`
		Trigger    string  `json:"trigger"`
		Error      string  `json:"error"`
		ErrorCode  string  `json:"error_code"`
		StartedAt  int64   `json:"started_at"`
		FinishedAt int64   `json:"finished_at"`
		Spots      int64   `json:"spots"`
		Comments   int64   `json:"comments"`
		Percent    float64 `json:"percent"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		var prog string
		if err := rows.Scan(&x.ID, &x.Kind, &x.Status, &x.Trigger, &prog, &x.Error, &x.StartedAt, &x.FinishedAt); err != nil {
			return err
		}
		var p retrieve.Progress
		if json.Unmarshal([]byte(prog), &p) == nil {
			x.Spots, x.Comments, x.ErrorCode, x.Percent = p.Spots, p.Comments, p.ErrorCode, p.Percent
		}
		out = append(out, x)
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out})
	return rows.Err()
}

// --- Overview -------------------------------------------------------------

func (a *API) overview(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	ctx := r.Context()
	st, err := a.Store.Stats(ctx)
	if err != nil {
		return err
	}
	types := st.Types
	if !u.Can(auth.PermAdult) || !prefBool(u, "adult_overview", false) {
		keep := []store.TypeCount{}
		var hidden int64
		for _, t := range types {
			if t.Type == "0z3" {
				hidden += t.Count
				continue
			}
			keep = append(keep, t)
		}
		types = keep
		if !u.Can(auth.PermAdult) {
			st2 := *st
			st2.Spots -= hidden
			st = &st2
		}
	}
	newCounts := map[string]int64{}
	var newTotal int64
	if u.PrevVisit > 0 {
		newCounts, newTotal, err = a.Store.NewCounts(ctx, u.PrevVisit)
		if err != nil {
			return err
		}
		if !u.Can(auth.PermAdult) || !prefBool(u, "adult_overview", false) {
			newTotal -= newCounts["0z3"]
			delete(newCounts, "0z3")
		}
	}
	p := store.ListParams{Limit: 9, Sort: "date", UserID: u.ID, NewSince: u.PrevVisit, SpamThreshold: a.Settings.Get().SpamThreshold}
	adultMode(u, &p, "")
	latest, err := a.Store.List(ctx, p)
	if err != nil {
		return err
	}
	recent, _ := a.Store.Views(ctx, u.ID, 4, 0)
	if recent == nil {
		recent = []store.HistoryItem{}
	}
	active := []*store.Download{}
	if u.Can(auth.PermDownload) {
		all, _ := a.Store.Downloads(ctx, u.ID, 20, 0)
		for _, d := range all {
			if d.Status == "queued" || d.Status == "downloading" || d.Status == "postprocessing" {
				active = append(active, d)
			}
		}
	}
	app := a.Settings.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"stats": st, "types": types, "new": newCounts, "new_total": newTotal, "prev_visit": u.PrevVisit,
		"latest": latest.Spots, "recent": filterAdult(u, recent), "downloads": active,
		"client": app.Client.Type, "api_today": a.ArrLog.Today(), "api_clients": a.ArrLog.ClientsToday(),
	})
	return nil
}

// --- Events -----------------------------------------------------------------

func (a *API) events(w http.ResponseWriter, r *http.Request) error {
	fl, okf := w.(http.Flusher)
	if !okf {
		return errBadRequest
	}
	u := userFrom(r)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	sub := a.Hub.Subscribe(u.ID, u.Can(auth.PermAdmin))
	defer a.Hub.Unsubscribe(sub)
	if r.URL.Query().Get("downloads") == "1" {
		stop := a.Downloads.Watch()
		defer stop()
	}
	_, _ = w.Write([]byte("retry: 3000\n\n"))
	fl.Flush()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case b := <-sub.C:
			if _, err := w.Write(b); err != nil {
				return nil
			}
			fl.Flush()
		case <-ping.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return nil
			}
			fl.Flush()
		}
	}
}

// --- Arr ----------------------------------------------------------------------

// offers shows what Radarr and Sonarr decided about the new spots offered
// to them since the last start.
func (a *API) offers(w http.ResponseWriter, _ *http.Request) error {
	st, recent := a.Offer.Overview()
	writeJSON(w, http.StatusOK, map[string]any{"apps": st, "recent": recent})
	return nil
}

// PublishOffers tells administrators that there are new answers.
func (a *API) PublishOffers() {
	a.Hub.Publish(events.Event{Type: EventOffers, AdminOnly: true, Data: map[string]any{}}, "")
}

// ArrLog keeps recent Newznab requests in memory (since the last start).
type ArrLog struct {
	mu      sync.Mutex
	entries map[int64][]ArrEntry
	day     string
	count   int
	clients map[string]bool
}

// ArrEntry is one request.
type ArrEntry struct {
	At       int64  `json:"at"`
	Client   string `json:"client"`
	Function string `json:"function"`
	Query    string `json:"query"`
	Results  int    `json:"results"`
	Ms       int64  `json:"ms"`
}

func clientName(ua string) string {
	l := strings.ToLower(ua)
	for _, n := range []string{"Prowlarr", "Sonarr", "Radarr", "Lidarr", "Readarr", "Whisparr", "NZBHydra", "Mylar"} {
		if strings.Contains(l, strings.ToLower(n)) {
			return n
		}
	}
	if ua == "" {
		return "?"
	}
	if i := strings.IndexAny(ua, "/ ("); i > 0 {
		return ua[:i]
	}
	return ua
}

// Count records a request for the overview.
func (l *ArrLog) Count(ua string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	day := time.Now().Format("2006-01-02")
	if day != l.day {
		l.day, l.count, l.clients = day, 0, map[string]bool{}
	}
	l.count++
	if len(l.clients) < 50 {
		l.clients[clientName(ua)] = true
	}
}

// Today returns the number of requests today (since the last start).
func (l *ArrLog) Today() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.day != time.Now().Format("2006-01-02") {
		return 0
	}
	return l.count
}

// ClientsToday lists the applications that made requests today.
func (l *ArrLog) ClientsToday() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []string{}
	if l.day != time.Now().Format("2006-01-02") {
		return out
	}
	for c := range l.clients {
		out = append(out, c)
	}
	return out
}

// Add records a request of a user.
func (l *ArrLog) Add(userID int64, e ArrEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.entries == nil {
		l.entries = map[int64][]ArrEntry{}
	}
	list := append([]ArrEntry{e}, l.entries[userID]...)
	if len(list) > 30 {
		list = list[:30]
	}
	l.entries[userID] = list
}

// For returns a user's recent requests.
func (l *ArrLog) For(userID int64) []ArrEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]ArrEntry{}, l.entries[userID]...)
}

func (a *API) arrLog(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{"entries": a.ArrLog.For(userFrom(r).ID)})
	return nil
}

// arrTest runs a Newznab request as the user would get it, without
// needing the key in the browser (the key is only stored hashed).
func (a *API) arrTest(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Params map[string]string `json:"params"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	q := url.Values{}
	for k, v := range req.Params {
		if k == "apikey" || len(v) > 300 {
			continue
		}
		q.Set(k, v)
	}
	if q.Get("t") == "" {
		return errBadRequest
	}
	if q.Get("t") == "get" {
		return apiErr(http.StatusBadRequest, "test_get")
	}
	rr := httptest.NewRecorder()
	inner := httptest.NewRequest(http.MethodGet, "/api?"+q.Encode(), nil).WithContext(context.WithValue(r.Context(), keyUser, userFrom(r)))
	inner.Host = r.Host
	inner.RemoteAddr = r.RemoteAddr
	start := time.Now()
	a.Newznab.ServeAs(rr, inner, userFrom(r))
	body := rr.Body.String()
	writeJSON(w, http.StatusOK, map[string]any{"body": body, "ms": time.Since(start).Milliseconds(), "items": bytes.Count(rr.Body.Bytes(), []byte("<item>"))})
	return nil
}

var _ = fmt.Sprint
