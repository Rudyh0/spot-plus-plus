package api

import (
	"context"
	"database/sql"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/arr"
	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/cache"
	"github.com/rudyh0/spot-plus-plus/internal/downloads"
	"github.com/rudyh0/spot-plus-plus/internal/images"
	"github.com/rudyh0/spot-plus-plus/internal/search"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

type setApp = settings.App

func (a *API) catalog(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "private, max-age=3600")
	writeJSON(w, http.StatusOK, map[string]any{"categories": spotnet.Catalog, "newznab": spotnet.NewznabCategories, "fields": search.AllFields})
	return nil
}

func prefBool(u *auth.User, key string, def bool) bool {
	if b, ok := u.Pref(key, def).(bool); ok {
		return b
	}
	return def
}

// adultMode applies the erotica rule: never without the permission; in
// its own category and in searches always; in general lists only when the
// user switched it on.
func adultMode(u *auth.User, p *store.ListParams, query string) {
	if !u.Can(auth.PermAdult) {
		p.Adult = store.AdultExclude
		return
	}
	onlyAdult := len(p.Types) > 0
	for _, t := range p.Types {
		if t != "0z3" {
			onlyAdult = false
		}
	}
	switch {
	case onlyAdult:
		p.Adult = store.AdultInclude
	case strings.TrimSpace(query) != "":
		p.Adult = store.AdultInclude
	case prefBool(u, "adult_overview", false):
		p.Adult = store.AdultInclude
	default:
		p.Adult = store.AdultExclude
	}
	// Selected types that include erotica among others: include it.
	for _, t := range p.Types {
		if t == "0z3" {
			p.Adult = store.AdultInclude
		}
	}
}

// listParams reads the browse parameters.
func (a *API) listParams(r *http.Request, u *auth.User) store.ListParams {
	q := r.URL.Query()
	p := store.ListParams{
		Query:         q.Get("q"),
		Fields:        qList(r, "fields"),
		Types:         qList(r, "types"),
		Subcats:       qList(r, "subcats"),
		MinSize:       qInt64(r, "min"),
		MaxSize:       qInt64(r, "max"),
		Poster:        strings.TrimSpace(q.Get("poster")),
		Sort:          q.Get("sort"),
		Asc:           q.Get("asc") == "1",
		Limit:         qInt(r, "limit", 50),
		Offset:        qInt(r, "offset", 0),
		UserID:        u.ID,
		NewSince:      u.PrevVisit,
		OnlyVerified:  q.Get("verified") == "1",
		OnlyNew:       q.Get("new") == "1",
		SpamThreshold: a.Settings.Get().SpamThreshold,
	}
	var fields []string
	for _, f := range p.Fields {
		if search.ValidField(f) {
			fields = append(fields, f)
		}
	}
	p.Fields = fields
	if len(p.Fields) == 0 {
		if l, ok := u.Pref("search_fields", nil).([]any); ok {
			for _, x := range l {
				if s, ok := x.(string); ok && search.ValidField(s) {
					p.Fields = append(p.Fields, s)
				}
			}
		}
	}
	if days := qInt(r, "days", 0); days > 0 {
		p.Since = time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	}
	if hours := qInt(r, "hours", 0); hours > 0 {
		p.Since = time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
	}
	if s := qInt64(r, "after"); s > 0 {
		p.MinID = s
	}
	adultMode(u, &p, p.Query)
	return p
}

func (a *API) listSpots(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	p := a.listParams(r, u)
	p.Count = r.URL.Query().Get("count") != "0"
	unseen := r.URL.Query().Get("unseen") == "1"
	start := time.Now()
	var res *store.ListResult
	var err error
	if unseen {
		res, err = a.listUnseen(r.Context(), p, u.ID)
	} else {
		res, err = a.Store.List(r.Context(), p)
	}
	if err != nil {
		if errors.Is(err, store.ErrBadQuery) {
			return apiErr(http.StatusBadRequest, "bad_query")
		}
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"spots": res.Spots, "total": res.Total, "suggestion": res.Suggestion, "terms": res.Terms, "ms": time.Since(start).Milliseconds(), "fields": p.Fields})
	return nil
}

// listUnseen filters out opened spots. It is done in SQL via a temporary
// exclusion list of the user's views.
func (a *API) listUnseen(ctx context.Context, p store.ListParams, userID int64) (*store.ListResult, error) {
	p.ExcludeViewedBy = userID
	return a.Store.List(ctx, p)
}

// facets counts subcategory codes of one letter within the current
// results (ignoring the selection of that letter itself).
func (a *API) facets(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	p := a.listParams(r, u)
	letter := r.URL.Query().Get("letter")
	if len(letter) != 1 || letter[0] < 'a' || letter[0] > 'z' {
		return errBadRequest
	}
	var keep []string
	for _, c := range p.Subcats {
		if !strings.HasPrefix(c, letter) {
			keep = append(keep, c)
		}
	}
	p.Subcats = keep
	counts, err := a.Store.Facets(r.Context(), p, letter)
	if err != nil {
		if errors.Is(err, store.ErrBadQuery) {
			return apiErr(http.StatusBadRequest, "bad_query")
		}
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"counts": counts})
	return nil
}

func (a *API) typeCounts(w http.ResponseWriter, r *http.Request) error {
	u := userFrom(r)
	p := a.listParams(r, u)
	p.Types, p.Subcats = nil, nil
	if u.Can(auth.PermAdult) {
		p.Adult = store.AdultInclude // the erotica category itself is always listed
	}
	counts, err := a.Store.TypeCounts(r.Context(), p)
	if err != nil {
		if errors.Is(err, store.ErrBadQuery) {
			return apiErr(http.StatusBadRequest, "bad_query")
		}
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"counts": counts})
	return nil
}

func (a *API) posters(w http.ResponseWriter, r *http.Request) error {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	list, err := a.Store.Posters(r.Context(), q, 8, userFrom(r).Can(auth.PermAdult))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"posters": list})
	return nil
}

func (a *API) loadSpot(r *http.Request) (*store.Detail, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	u := userFrom(r)
	d, err := a.Store.Get(r.Context(), id, u.ID, u.PrevVisit)
	if err != nil {
		return nil, err
	}
	if d.Adult && !u.Can(auth.PermAdult) {
		return nil, errNotFound
	}
	return d, nil
}

func incognito(r *http.Request) bool { return r.Header.Get("X-Incognito") == "1" }

func (a *API) spotDetail(w http.ResponseWriter, r *http.Request) error {
	d, err := a.loadSpot(r)
	if err != nil {
		return err
	}
	u := userFrom(r)
	if !incognito(r) && r.URL.Query().Get("preview") != "1" && prefBool(u, "track_views", true) {
		_ = a.Store.MarkViewed(r.Context(), u.ID, d.ID)
	}
	more, _ := a.Store.List(r.Context(), store.ListParams{Poster: d.Poster, Limit: 6, Sort: "date", Adult: adultFor(u, d)})
	others := []*store.Spot{}
	if more != nil {
		for _, s := range more.Spots {
			if s.ID != d.ID && len(others) < 5 {
				others = append(others, s)
			}
		}
	}
	app := a.Settings.Get()
	// Which app a download of this spot can also go to ("" = none).
	arrApp := ""
	if u.Can(auth.PermDownload) {
		arrApp, _ = a.arrFor(d)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"spot": d, "more_by_poster": others,
		"client": app.Client.Type, "client_category": app.Client.Categories[d.TypeKey],
		"groups": app.Groups, "arr": arrApp, "offer": a.Offer.For(d.ID),
	})
	return nil
}

func adultFor(u *auth.User, d *store.Detail) string {
	if d.Adult && u.Can(auth.PermAdult) {
		return store.AdultInclude
	}
	return store.AdultExclude
}

func (a *API) spotComments(w http.ResponseWriter, r *http.Request) error {
	d, err := a.loadSpot(r)
	if err != nil {
		return err
	}
	list, err := a.Store.Comments(r.Context(), d.MessageID, userFrom(r).ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"comments": list, "fetched_at": a.Retrieve.CommentsAt(r.Context()), "fetching": a.Retrieve.CommentsRunning()})
	return nil
}

func (a *API) spotImage(w http.ResponseWriter, r *http.Request) error {
	d, err := a.loadSpot(r)
	if err != nil {
		return err
	}
	kind := cache.KindThumb
	if r.URL.Query().Get("size") == "full" {
		kind = cache.KindFull
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	b, err := a.Images.Get(ctx, d.ID, d.Image, kind)
	if err != nil {
		if errors.Is(err, images.ErrNoImage) {
			w.Header().Set("Cache-Control", "private, max-age=3600")
			w.WriteHeader(http.StatusNotFound)
			return nil
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusBadGateway)
		return nil
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=604800")
	_, _ = w.Write(b)
	return nil
}

// nzbFile is the part of an NZB file needed for the file list.
type nzbFile struct {
	Subject  string `xml:"subject,attr"`
	Segments []struct {
		Bytes int64 `xml:"bytes,attr"`
	} `xml:"segments>segment"`
}

func fileName(subject string) string {
	if i := strings.Index(subject, `"`); i >= 0 {
		if j := strings.Index(subject[i+1:], `"`); j > 0 {
			return subject[i+1 : i+1+j]
		}
	}
	return subject
}

// spotFiles reads the file list from the NZB (fetched once, then cached).
func (a *API) spotFiles(w http.ResponseWriter, r *http.Request) error {
	d, err := a.loadSpot(r)
	if err != nil {
		return err
	}
	if r.URL.Query().Get("fetch") != "1" && !a.Cache.Has(r.Context(), d.ID, cache.KindNZB) {
		writeJSON(w, http.StatusOK, map[string]any{"files": nil, "cached": false})
		return nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	nzb, err := a.Downloads.NZB(ctx, d)
	if err != nil {
		return nzbErr(err)
	}
	var doc struct {
		Files []nzbFile `xml:"file"`
	}
	dec := xml.NewDecoder(strings.NewReader(string(nzb)))
	dec.Strict = false
	if err := dec.Decode(&doc); err != nil {
		return apiErr(http.StatusBadGateway, "nzb_invalid")
	}
	type file struct {
		Name     string `json:"name"`
		Bytes    int64  `json:"bytes"`
		Segments int    `json:"segments"`
	}
	out := []file{}
	for _, f := range doc.Files {
		var b int64
		for _, s := range f.Segments {
			b += s.Bytes
		}
		out = append(out, file{Name: fileName(f.Subject), Bytes: b, Segments: len(f.Segments)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{"files": out, "cached": true})
	return nil
}

func nzbErr(err error) error {
	switch {
	case errors.Is(err, downloads.ErrNoNZB):
		return apiErr(http.StatusNotFound, "nzb_unavailable")
	case errors.Is(err, context.DeadlineExceeded):
		return apiErr(http.StatusGatewayTimeout, "usenet_timeout")
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{Status: http.StatusBadGateway, Code: "usenet_error", Message: err.Error()}
}

func (a *API) spotNZB(w http.ResponseWriter, r *http.Request) error {
	d, err := a.loadSpot(r)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	nzb, err := a.Downloads.NZB(ctx, d)
	if err != nil {
		return nzbErr(err)
	}
	u := userFrom(r)
	if !incognito(r) && r.URL.Query().Get("incognito") != "1" && prefBool(u, "track_downloads", true) {
		a.Downloads.RecordFile(r.Context(), u.ID, d)
	}
	name := downloads.DefaultName(d)
	w.Header().Set("Content-Type", "application/x-nzb")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.nzb"`, strings.NewReplacer(`"`, "", "\n", "", "\r", "").Replace(name)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(nzb)
	return nil
}

func (a *API) favoriteOn(w http.ResponseWriter, r *http.Request) error {
	d, err := a.loadSpot(r)
	if err != nil {
		return err
	}
	if err := a.Store.SetFavorite(r.Context(), userFrom(r).ID, d.ID, true); err != nil {
		return err
	}
	return ok(w)
}

func (a *API) favoriteOff(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := a.Store.SetFavorite(r.Context(), userFrom(r).ID, id, false); err != nil {
		return err
	}
	return ok(w)
}

func (a *API) download(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Name      string `json:"name"`
		Category  string `json:"category"`
		Incognito bool   `json:"incognito"`
		// Arr adds a film to Radarr or a series to Sonarr first; nil = the
		// default (on, except in incognito).
		Arr *bool `json:"arr"`
		// ArrPick is the film (TMDB ID) or series (TVDB ID) the user chose.
		ArrPick int `json:"arr_pick"`
		// ArrChoose: when the name gives no single match, send nothing yet
		// and return the suggestions to choose from.
		ArrChoose bool `json:"arr_choose"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	d, err := a.loadSpot(r)
	if err != nil {
		return err
	}
	u := userFrom(r)
	if req.Incognito && !u.Can(auth.PermIncognito) {
		return errForbidden
	}
	if len(req.Name) > 250 || len(req.Category) > 100 {
		return errBadRequest
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	inc := req.Incognito || !prefBool(u, "track_downloads", true)
	cat := strings.TrimSpace(req.Category)
	var arrRes *arr.Result
	if app, cfg := a.arrFor(d); app != "" {
		want := !req.Incognito
		if req.Arr != nil {
			want = *req.Arr
		}
		if want {
			res := a.ensureArr(ctx, app, cfg, d, req.ArrPick)
			if res.State == arr.StateNoMatch && req.ArrChoose && req.ArrPick == 0 {
				names, _ := mediaNames(d)
				writeJSON(w, http.StatusOK, map[string]any{"download": nil, "choose": true, "arr": res, "names": names})
				return nil
			}
			res.Candidates = nil
			arrRes = &res
			// The app imports what it finds in its own category, once the
			// film or series is in its library.
			if cat == "" && cfg.Category != "" && (res.State == arr.StateAdded || res.State == arr.StateExists) {
				cat = cfg.Category
			}
		}
	}
	dl, err := a.Downloads.Send(ctx, downloads.Request{UserID: u.ID, Spot: d, Name: strings.TrimSpace(req.Name), Category: cat, Incognito: inc})
	if err != nil {
		switch {
		case errors.Is(err, downloads.ErrNoClient):
			return apiErr(http.StatusConflict, "no_client")
		case errors.Is(err, downloads.ErrClientAuth):
			return apiErr(http.StatusBadGateway, "client_auth")
		case errors.Is(err, downloads.ErrClientDown):
			return &Error{Status: http.StatusBadGateway, Code: "client_down", Message: err.Error()}
		}
		return nzbErr(err)
	}
	if !inc {
		_ = a.Store.MarkViewed(r.Context(), u.ID, d.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"download": dl, "incognito": inc, "arr": arrRes})
	return nil
}

// arrFor returns Radarr for a film and Sonarr for a series when that link
// is set up, and nothing for erotica of any kind.
func (a *API) arrFor(d *store.Detail) (string, settings.ArrApp) {
	if d.Adult || spotnet.AnyErotic(d.Category, d.Z, d.Subcats) || d.Category != spotnet.CatImage {
		return "", settings.ArrApp{}
	}
	app := a.Settings.Get()
	switch d.Z {
	case "z0":
		if app.Radarr.Enabled && app.Radarr.URL != "" {
			return arr.Radarr, app.Radarr
		}
	case "z1":
		if app.Sonarr.Enabled && app.Sonarr.URL != "" {
			return arr.Sonarr, app.Sonarr
		}
	}
	return "", settings.ArrApp{}
}

// ensureArr adds the film or series to Radarr or Sonarr. Monitoring the
// downloaded episode in Sonarr finishes in the background.
func (a *API) ensureArr(ctx context.Context, app string, cfg settings.ArrApp, d *store.Detail, pick int) arr.Result {
	name := settings.SecretRadarrKey
	if app == arr.Sonarr {
		name = settings.SecretSonarrKey
	}
	key, err := a.Settings.Secret(ctx, name)
	if err != nil || key == "" {
		return arr.Result{App: app, State: arr.StateFailed, Error: "no API key"}
	}
	c := arr.New(app, arr.Config{URL: cfg.URL, APIKey: key, QualityProfile: cfg.QualityProfile, RootFolder: cfg.RootFolder, Monitor: cfg.Monitor})
	actx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	names, year := mediaNames(d)
	res := c.Ensure(actx, arr.Spot{Title: d.Title, IMDb: d.IMDb, TVDB: d.TVDB, Season: d.Season, Episode: d.Episode, Names: names, Year: year, Pick: pick}, func(fn func(context.Context)) {
		go func() {
			bctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			fn(bctx)
		}()
	})
	if res.State == arr.StateFailed && a.Log != nil {
		a.Log.Warn("adding to "+app+" failed", "error", res.Error)
	}
	return res
}

// Hub types.
const (
	EventRetrieve      = "retrieve"
	EventRetrieveAdmin = "retrieve_admin"
	EventDownload      = "download"
	EventOffers        = "offers"
)

// PublishDownload sends a download update to its user.
func (a *API) PublishDownload(userID int64, d *store.Download) {
	a.Hub.Publish(eventFor(EventDownload, userID, d), "")
}

var _ = sql.ErrNoRows
var _ = strconv.Itoa

// arrClient returns the client for a linked Radarr or Sonarr.
func (a *API) arrClient(ctx context.Context, app string) (*arr.Client, bool) {
	s := a.Settings.Get()
	cfg, name := s.Radarr, settings.SecretRadarrKey
	if app == arr.Sonarr {
		cfg, name = s.Sonarr, settings.SecretSonarrKey
	} else if app != arr.Radarr {
		return nil, false
	}
	key, err := a.Settings.Secret(ctx, name)
	if !cfg.Enabled || cfg.URL == "" || err != nil || key == "" {
		return nil, false
	}
	return arr.New(app, arr.Config{URL: cfg.URL, APIKey: key, QualityProfile: cfg.QualityProfile, RootFolder: cfg.RootFolder, Monitor: cfg.Monitor}), true
}

// arrSearch looks up films or series by a name the user typed, to choose
// the right one for a download.
func (a *API) arrSearch(w http.ResponseWriter, r *http.Request) error {
	term := strings.TrimSpace(r.URL.Query().Get("term"))
	if term == "" || len(term) > 200 {
		return errBadRequest
	}
	c, ok := a.arrClient(r.Context(), r.URL.Query().Get("app"))
	if !ok {
		return errBadRequest
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	cands, err := c.Search(ctx, term)
	if err != nil {
		code := "arr_down"
		if errorsIs(err, arr.ErrAuth) {
			code = "arr_auth"
		}
		return &Error{Status: http.StatusBadGateway, Code: code, Params: map[string]any{"app": map[string]string{arr.Radarr: "Radarr", arr.Sonarr: "Sonarr"}[c.App]}}
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": cands})
	return nil
}

// mediaNames returns the names a film or series can be looked up by when
// the spot has no IMDb or TVDB link: from the spot title and from the
// release name, with the year in them (or the one recognized at import).
func mediaNames(d *store.Detail) ([]string, int) {
	var names []string
	year := 0
	for _, t := range []string{d.Title, d.Release} {
		n, y := spotnet.MediaTitle(t)
		if n == "" {
			continue
		}
		if year == 0 {
			year = y
		}
		dup := false
		for _, o := range names {
			dup = dup || strings.EqualFold(o, n)
		}
		if !dup {
			names = append(names, n)
		}
	}
	if year == 0 {
		year = d.Year
	}
	return names, year
}

// spotByMsgID finds the spot a spotnet:// link in a comment points to.
func (a *API) spotByMsgID(w http.ResponseWriter, r *http.Request) error {
	m := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("m")), "<"), ">")
	if !spotnet.ValidMessageID(m) || len(m) > 250 {
		return errBadRequest
	}
	id, err := a.Store.IDByMessageID(r.Context(), m)
	if err != nil {
		return err
	}
	u := userFrom(r)
	d, err := a.Store.Get(r.Context(), id, u.ID, u.PrevVisit)
	if err != nil {
		return err
	}
	if d.Adult && !u.Can(auth.PermAdult) {
		return errNotFound
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
	return nil
}
