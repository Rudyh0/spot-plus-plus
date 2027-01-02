// Package newznab implements the Newznab API that Prowlarr, Sonarr, Radarr
// and other Arr applications use. It works without the web frontend.
package newznab

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/downloads"
	"github.com/rudyh0/spot-plus-plus/internal/search"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
	"github.com/rudyh0/spot-plus-plus/internal/store"
	"github.com/rudyh0/spot-plus-plus/internal/version"
)

// Limits.
const (
	DefaultLimit = 100
	MaxLimit     = 100
)

// Newznab error codes.
const (
	ErrCredentials  = 100
	ErrPrivileges   = 102
	ErrMissingParam = 200
	ErrBadParam     = 201
	ErrNoFunction   = 202
	ErrNoItem       = 300
	ErrRateLimit    = 500
	ErrUnknown      = 900
)

// Handler serves /api.
type Handler struct {
	Auth      *auth.Service
	Store     *store.Store
	Downloads *downloads.Service
	Log       *slog.Logger
	// BaseURL returns the public base URL (scheme://host[/prefix]) for links.
	BaseURL func(r *http.Request) string
	// Spam threshold for hiding reported spots.
	SpamThreshold func() int
	// Record counts a request per user agent (statistics on the overview).
	Record func(userAgent string)
	// OnRequest is called after an authenticated request (recent requests).
	OnRequest func(userID int64, userAgent, function, query string, results int, ms int64)

	// SignKey signs the NZB links given to Radarr and Sonarr.
	SignKey func(ctx context.Context) ([]byte, error)
	// OnSigned is called when the NZB of a signed link was sent.
	OnSigned func(spotID int64)

	Limit *auth.Bucket
}

// New returns a handler with a per-key rate limit (5 per second, burst 30).
func New() *Handler { return &Handler{Limit: auth.NewBucket(5, 30)} }

type params struct {
	r   *http.Request
	q   url.Values
	out string // xml | json
}

func (p params) get(k string) string { return strings.TrimSpace(p.q.Get(k)) }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	_ = r.ParseForm()
	p := params{r: r, q: r.Form, out: "xml"}
	if strings.EqualFold(p.get("o"), "json") {
		p.out = "json"
	}
	t := strings.ToLower(p.get("t"))
	// Requests are only counted with a valid API key, so strangers cannot
	// fill the statistics.
	if t == "caps" {
		if key := p.get("apikey"); key != "" && h.Record != nil {
			if _, err := h.Auth.UserByAPIKey(r.Context(), key); err == nil {
				h.Record(r.UserAgent())
			}
		}
		h.caps(w, p)
		return
	}
	if t == "" {
		h.fail(w, p, ErrMissingParam, "Missing parameter (t)")
		return
	}
	key := p.get("apikey")
	if key == "" && t == "get" && p.get("sig") != "" {
		h.getSigned(w, p)
		return
	}
	if key == "" {
		h.fail(w, p, ErrCredentials, "Incorrect user credentials")
		return
	}
	if !h.Limit.Allow(string(auth.HashToken(key))) {
		h.fail(w, p, ErrRateLimit, "Request limit reached")
		return
	}
	u, err := h.Auth.UserByAPIKey(r.Context(), key)
	if err != nil {
		h.fail(w, p, ErrCredentials, "Incorrect user credentials")
		return
	}
	if h.Record != nil {
		h.Record(r.UserAgent())
	}
	h.serve(w, p, u, t, key)
}

// ServeAs answers a request for an already authenticated user (the "test a
// request" panel); links contain no API key.
func (h *Handler) ServeAs(w http.ResponseWriter, r *http.Request, u *auth.User) {
	_ = r.ParseForm()
	p := params{r: r, q: r.Form, out: "xml"}
	if strings.EqualFold(p.get("o"), "json") {
		p.out = "json"
	}
	t := strings.ToLower(p.get("t"))
	if t == "caps" {
		h.caps(w, p)
		return
	}
	h.serve(w, p, u, t, "")
}

func (h *Handler) serve(w http.ResponseWriter, p params, u *auth.User, t, key string) {
	if !u.Can(auth.PermAPI) {
		h.fail(w, p, ErrPrivileges, "Insufficient privileges")
		return
	}
	start := time.Now()
	rec := &countingWriter{ResponseWriter: w}
	w = rec
	defer func() {
		if h.OnRequest != nil && key != "" {
			q := p.get("q")
			for _, k := range []string{"imdbid", "tvdbid", "tvmazeid", "season", "ep", "artist", "album", "author", "title", "cat", "id"} {
				if v := p.get(k); v != "" {
					q += " " + k + "=" + v
				}
			}
			h.OnRequest(u.ID, p.r.UserAgent(), t, strings.TrimSpace(q), rec.items, time.Since(start).Milliseconds())
		}
	}()
	switch t {
	case "search", "tvsearch", "tv-search", "movie", "movie-search", "music", "audio", "music-search", "book", "book-search":
		h.search(w, p, u, t, key)
	case "details":
		h.details(w, p, u, key)
	case "get", "getnzb":
		h.get(w, p, u)
	default:
		h.fail(w, p, ErrNoFunction, "No such function")
	}
}

// --- caps ------------------------------------------------------------------

type xmlCaps struct {
	XMLName    xml.Name      `xml:"caps"`
	Server     xmlServer     `xml:"server"`
	Limits     xmlLimits     `xml:"limits"`
	Searching  xmlSearching  `xml:"searching"`
	Categories xmlCategories `xml:"categories"`
}
type xmlServer struct {
	Version   string `xml:"version,attr"`
	Title     string `xml:"title,attr"`
	Strapline string `xml:"strapline,attr"`
}
type xmlLimits struct {
	Max     int `xml:"max,attr"`
	Default int `xml:"default,attr"`
}
type xmlSearch struct {
	Available       string `xml:"available,attr"`
	SupportedParams string `xml:"supportedParams,attr"`
}
type xmlSearching struct {
	Search      xmlSearch `xml:"search"`
	TVSearch    xmlSearch `xml:"tv-search"`
	MovieSearch xmlSearch `xml:"movie-search"`
	AudioSearch xmlSearch `xml:"audio-search"`
	BookSearch  xmlSearch `xml:"book-search"`
}
type xmlCategories struct {
	Category []xmlCategory `xml:"category"`
}
type xmlCategory struct {
	ID     int         `xml:"id,attr"`
	Name   string      `xml:"name,attr"`
	Subcat []xmlSubcat `xml:"subcat"`
}
type xmlSubcat struct {
	ID   int    `xml:"id,attr"`
	Name string `xml:"name,attr"`
}

// Caps returns the capabilities document.
func Caps() xmlCaps {
	c := xmlCaps{
		Server: xmlServer{Version: version.Version, Title: "Spot++", Strapline: "Spotnet indexer"},
		Limits: xmlLimits{Max: MaxLimit, Default: DefaultLimit},
		Searching: xmlSearching{
			Search:      xmlSearch{"yes", "q"},
			TVSearch:    xmlSearch{"yes", "q,season,ep,tvdbid,tvmazeid,imdbid"},
			MovieSearch: xmlSearch{"yes", "q,imdbid"},
			AudioSearch: xmlSearch{"yes", "q,artist,album"},
			BookSearch:  xmlSearch{"yes", "q,author,title"},
		},
	}
	idx := map[int]int{}
	for _, nc := range spotnet.NewznabCategories {
		if nc.Parent == 0 {
			idx[nc.ID] = len(c.Categories.Category)
			c.Categories.Category = append(c.Categories.Category, xmlCategory{ID: nc.ID, Name: nc.Name})
		}
	}
	for _, nc := range spotnet.NewznabCategories {
		if nc.Parent != 0 {
			i := idx[nc.Parent]
			c.Categories.Category[i].Subcat = append(c.Categories.Category[i].Subcat, xmlSubcat{ID: nc.ID, Name: nc.Name})
		}
	}
	return c
}

func (h *Handler) caps(w http.ResponseWriter, p params) {
	c := Caps()
	if p.out == "json" {
		writeJSON(w, c)
		return
	}
	writeXML(w, c)
}

// --- errors ------------------------------------------------------------------

type xmlError struct {
	XMLName     xml.Name `xml:"error"`
	Code        int      `xml:"code,attr"`
	Description string   `xml:"description,attr"`
}

func (h *Handler) fail(w http.ResponseWriter, p params, code int, desc string) {
	// Newznab clients expect errors with HTTP 200.
	if p.out == "json" {
		writeJSON(w, map[string]any{"error": map[string]any{"code": code, "description": desc}})
		return
	}
	writeXML(w, xmlError{Code: code, Description: desc})
}

func writeXML(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	b, err := xml.MarshalIndent(v, "", "  ")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(b)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

// --- search ------------------------------------------------------------------

func parseCats(v string) ([]int, bool) {
	if v == "" {
		return nil, true
	}
	var out []int
	for _, s := range strings.Split(v, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

func wantsAdult(cats []int) bool {
	for _, c := range cats {
		if c >= 6000 && c < 7000 {
			return true
		}
	}
	return false
}

func (h *Handler) search(w http.ResponseWriter, p params, u *auth.User, t, key string) {
	cats, ok := parseCats(p.get("cat"))
	if !ok {
		h.fail(w, p, ErrBadParam, "Incorrect parameter (cat)")
		return
	}
	limit := DefaultLimit
	if v := p.get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			h.fail(w, p, ErrBadParam, "Incorrect parameter (limit)")
			return
		}
		if n > 0 && n < MaxLimit {
			limit = n
		}
	}
	offset := 0
	if v := p.get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			h.fail(w, p, ErrBadParam, "Incorrect parameter (offset)")
			return
		}
		offset = n
	}
	lp := store.ListParams{Fields: []string{search.FieldTitle, search.FieldRelease}, NewznabCats: cats, Limit: limit, Offset: offset, Count: true, Sort: "date"}
	if h.SpamThreshold != nil {
		lp.SpamThreshold = h.SpamThreshold()
	}
	if wantsAdult(cats) && u.Can(auth.PermAdult) {
		lp.Adult = store.AdultInclude
	}
	if v := p.get("maxage"); v != "" {
		if d, err := strconv.Atoi(v); err == nil && d > 0 {
			lp.Since = time.Now().Add(-time.Duration(d) * 24 * time.Hour).Unix()
		}
	}
	terms := []string{p.get("q")}
	switch t {
	case "tvsearch", "tv-search":
		if v := p.get("tvdbid"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				lp.TVDB = n
			}
		}
		if v := p.get("tvmazeid"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				lp.TVMaze = n
			}
		}
		if v := p.get("imdbid"); v != "" {
			lp.IMDb = strings.TrimPrefix(strings.ToLower(v), "tt")
		}
		if v := p.get("season"); v != "" {
			if n, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(v), "s")); err == nil && n >= 0 && n < 1000 {
				lp.Season = &n
			}
		}
		if v := p.get("ep"); v != "" {
			if n, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(v), "e")); err == nil && n >= 0 {
				lp.Episode = &n
			}
		}
		if len(cats) == 0 {
			lp.NewznabCats = []int{5000}
		}
		// An ID search does not need the name as well: spots often carry
		// a Dutch title.
		if lp.TVDB > 0 || lp.TVMaze > 0 || lp.IMDb != "" {
			terms = nil
		}
	case "movie", "movie-search":
		if v := p.get("imdbid"); v != "" {
			lp.IMDb = strings.TrimPrefix(strings.ToLower(v), "tt")
			terms = nil
		}
		if len(cats) == 0 {
			lp.NewznabCats = []int{2000}
		}
	case "music", "audio", "music-search":
		terms = append(terms, p.get("artist"), p.get("album"))
		if len(cats) == 0 {
			lp.NewznabCats = []int{3000}
		}
	case "book", "book-search":
		terms = append(terms, p.get("author"), p.get("title"))
		if len(cats) == 0 {
			lp.NewznabCats = []int{7000, 3030}
		}
	}
	var q []string
	for _, s := range terms {
		if s = strings.TrimSpace(s); s != "" {
			// Newznab queries are plain words: no exclusions or filters.
			q = append(q, strings.NewReplacer("-", " ", `"`, " ", ":", " ").Replace(s))
		}
	}
	lp.Query = strings.Join(q, " ")
	res, err := h.Store.List(p.r.Context(), lp)
	if err != nil {
		if errors.Is(err, store.ErrBadQuery) {
			h.fail(w, p, ErrBadParam, "Incorrect parameter (q)")
			return
		}
		h.Log.Error("newznab search failed", "err", err)
		h.fail(w, p, ErrUnknown, "Unknown error")
		return
	}
	h.writeItems(w, p, res.Spots, offset, res.Total, key)
}

func (h *Handler) details(w http.ResponseWriter, p params, u *auth.User, key string) {
	id := p.get("id")
	if id == "" {
		h.fail(w, p, ErrMissingParam, "Missing parameter (id)")
		return
	}
	sp, err := h.lookup(p.r.Context(), id, u)
	if err != nil {
		h.fail(w, p, ErrNoItem, "No such item")
		return
	}
	h.writeItems(w, p, []*store.Spot{&sp.Spot}, 0, 1, key)
}

func (h *Handler) lookup(ctx context.Context, guid string, u *auth.User) (*store.Detail, error) {
	id, err := h.Store.IDByMessageID(ctx, guidToMsgID(guid))
	if err != nil {
		return nil, err
	}
	d, err := h.Store.Get(ctx, id, 0, 0)
	if err != nil {
		return nil, err
	}
	if d.Adult && !u.Can(auth.PermAdult) {
		return nil, store.ErrNotFound
	}
	return d, nil
}

func (h *Handler) get(w http.ResponseWriter, p params, u *auth.User) {
	id := p.get("id")
	if id == "" {
		h.fail(w, p, ErrMissingParam, "Missing parameter (id)")
		return
	}
	d, err := h.lookup(p.r.Context(), id, u)
	if err != nil {
		h.fail(w, p, ErrNoItem, "No such item")
		return
	}
	ctx, cancel := context.WithTimeout(p.r.Context(), 60*time.Second)
	defer cancel()
	nzb, err := h.Downloads.NZB(ctx, d)
	if err != nil {
		if errors.Is(err, downloads.ErrNoNZB) {
			h.fail(w, p, ErrNoItem, "No such item")
			return
		}
		h.Log.Warn("newznab get failed", "err", err)
		h.fail(w, p, ErrUnknown, "The NZB could not be fetched from Usenet")
		return
	}
	writeNZB(w, d, nzb)
}

// linkDays is how long a signed link works: long enough for a delay profile.
const linkDays = 14

func signature(key []byte, guid, exp string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("nzb\n" + guid + "\n" + exp))
	return hex.EncodeToString(m.Sum(nil))
}

// SignedURL returns a link to the NZB of one spot that works without an API
// key, for an app that is offered the spot. The link stays the same for a
// spot, and gives access to nothing else.
func (h *Handler) SignedURL(ctx context.Context, base string, s *store.Spot) (string, error) {
	key, err := h.SignKey(ctx)
	if err != nil {
		return "", err
	}
	g := msgIDToGUID(s.MessageID)
	exp := strconv.FormatInt(min(s.Stamp, time.Now().Unix())+linkDays*86400, 10)
	q := url.Values{"t": {"get"}, "id": {g}, "exp": {exp}, "sig": {signature(key, g, exp)}}
	return strings.TrimRight(base, "/") + "/api?" + q.Encode(), nil
}

// getSigned serves the NZB of a signed link. Errors are plain HTTP errors,
// so the app that follows the link does not take them for an NZB.
func (h *Handler) getSigned(w http.ResponseWriter, p params) {
	ctx, cancel := context.WithTimeout(p.r.Context(), 60*time.Second)
	defer cancel()
	g, exp := p.get("id"), p.get("exp")
	until, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || h.SignKey == nil {
		http.Error(w, "invalid link", http.StatusForbidden)
		return
	}
	key, err := h.SignKey(ctx)
	if err != nil || !hmac.Equal([]byte(signature(key, g, exp)), []byte(p.get("sig"))) || time.Now().Unix() > until {
		http.Error(w, "invalid or expired link", http.StatusForbidden)
		return
	}
	id, err := h.Store.IDByMessageID(ctx, guidToMsgID(g))
	if err != nil {
		http.Error(w, "no such item", http.StatusNotFound)
		return
	}
	d, err := h.Store.Get(ctx, id, 0, 0)
	if err != nil {
		http.Error(w, "no such item", http.StatusNotFound)
		return
	}
	nzb, err := h.Downloads.NZB(ctx, d)
	if errors.Is(err, downloads.ErrNoNZB) {
		http.Error(w, "the NZB is not on Usenet", http.StatusNotFound)
		return
	}
	if err != nil {
		h.Log.Warn("NZB for a signed link failed", "err", err)
		http.Error(w, "the NZB could not be fetched from Usenet", http.StatusBadGateway)
		return
	}
	writeNZB(w, d, nzb)
	if h.OnSigned != nil {
		h.OnSigned(d.ID)
	}
}

func writeNZB(w http.ResponseWriter, d *store.Detail, nzb []byte) {
	w.Header().Set("Content-Type", "application/x-nzb")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.nzb"`, strings.ReplaceAll(downloads.DefaultName(d), `"`, "")))
	_, _ = w.Write(nzb)
}

// The guid is the message-ID without "@spot.net" when it has that domain.
func msgIDToGUID(m string) string { return strings.TrimSuffix(m, "@spot.net") }

func guidToMsgID(g string) string {
	g = strings.Trim(g, "<>")
	if !strings.Contains(g, "@") {
		return g + "@spot.net"
	}
	return g
}

// --- output ------------------------------------------------------------------

type rss struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Atom    string   `xml:"xmlns:atom,attr"`
	NZ      string   `xml:"xmlns:newznab,attr"`
	Channel channel  `xml:"channel"`
}
type channel struct {
	Title       string   `xml:"title"`
	Description string   `xml:"description"`
	Link        string   `xml:"link"`
	Response    response `xml:"newznab:response"`
	Items       []item   `xml:"item"`
}
type response struct {
	Offset int   `xml:"offset,attr"`
	Total  int64 `xml:"total,attr"`
}
type item struct {
	Title     string    `xml:"title"`
	GUID      guid      `xml:"guid"`
	Link      string    `xml:"link"`
	Comments  string    `xml:"comments"`
	PubDate   string    `xml:"pubDate"`
	Category  string    `xml:"category"`
	Desc      string    `xml:"description"`
	Enclosure enclosure `xml:"enclosure"`
	Attrs     []attr    `xml:"newznab:attr"`
}
type guid struct {
	IsPermaLink bool   `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}
type enclosure struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}
type attr struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

func catName(id int) string {
	for _, c := range spotnet.NewznabCategories {
		if c.ID == id {
			return c.Name
		}
	}
	return "Other"
}

// Subtitle and language codes of the image category.
var (
	subsLang  = map[string]string{"c1": "Dutch", "c2": "Dutch", "c6": "Dutch", "c3": "English", "c4": "English", "c7": "English"}
	audioLang = map[string]string{"c10": "English", "c11": "Dutch", "c12": "German", "c13": "French", "c14": "Spanish", "c15": "Asian"}
)

func langAttrs(s *store.Spot) (subs, lang string) {
	if s.Category != spotnet.CatImage {
		return "", ""
	}
	seenS, seenL := map[string]bool{}, map[string]bool{}
	var ss, ls []string
	for _, c := range s.Subcats {
		if v, ok := subsLang[c]; ok && !seenS[v] {
			seenS[v] = true
			ss = append(ss, v)
		}
		if v, ok := audioLang[c]; ok && !seenL[v] {
			seenL[v] = true
			ls = append(ls, v)
		}
	}
	sort.Strings(ss)
	sort.Strings(ls)
	return strings.Join(ss, ", "), strings.Join(ls, ", ")
}

func (h *Handler) writeItems(w http.ResponseWriter, p params, spots []*store.Spot, offset int, total int64, key string) {
	base := ""
	if h.BaseURL != nil {
		base = h.BaseURL(p.r)
	}
	if cw, ok := w.(*countingWriter); ok {
		cw.items = len(spots)
	}
	ch := channel{Title: "Spot++", Description: "Spot++ Newznab API", Link: base + "/", Response: response{Offset: offset, Total: total}, Items: []item{}}
	for _, s := range spots {
		g := msgIDToGUID(s.MessageID)
		get := base + "/api?t=get&id=" + url.QueryEscape(g) + "&apikey=" + url.QueryEscape(key)
		title := s.Title
		if s.Release != "" {
			title = s.Release
		}
		it := item{
			Title:     title,
			GUID:      guid{Value: g},
			Link:      get,
			Comments:  base + "/spot/" + strconv.FormatInt(s.ID, 10) + "#reacties",
			PubDate:   time.Unix(s.Stamp, 0).UTC().Format(time.RFC1123Z),
			Category:  catName(s.NewznabCat),
			Desc:      s.Title,
			Enclosure: enclosure{URL: get, Length: s.Size, Type: "application/x-nzb"},
		}
		add := func(n, v string) {
			if v != "" {
				it.Attrs = append(it.Attrs, attr{n, v})
			}
		}
		add("category", strconv.Itoa(s.NewznabCat))
		if parent := s.NewznabCat / 1000 * 1000; parent != s.NewznabCat {
			add("category", strconv.Itoa(parent))
		}
		add("size", strconv.FormatInt(s.Size, 10))
		add("guid", g)
		add("poster", s.Poster)
		add("usenetdate", time.Unix(s.Stamp, 0).UTC().Format(time.RFC1123Z))
		add("comments", strconv.Itoa(s.CommentCount))
		if s.IMDb != "" {
			add("imdb", s.IMDb)
			add("imdbid", "tt"+s.IMDb)
		}
		if s.TVDB > 0 {
			add("tvdbid", strconv.Itoa(s.TVDB))
		}
		if s.TVMaze > 0 {
			add("tvmazeid", strconv.Itoa(s.TVMaze))
		}
		if s.Season >= 0 {
			add("season", "S"+pad2(s.Season))
		}
		if s.Episode >= 0 {
			add("episode", "E"+pad2(s.Episode))
		}
		if s.Year > 0 {
			add("year", strconv.Itoa(s.Year))
		}
		add("resolution", s.Resolution)
		subs, lang := langAttrs(s)
		add("subs", subs)
		add("language", lang)
		ch.Items = append(ch.Items, it)
	}
	if p.out == "json" {
		writeJSON(w, map[string]any{"channel": ch})
		return
	}
	writeXML(w, rss{Version: "2.0", Atom: "http://www.w3.org/2005/Atom", NZ: "http://www.newznab.com/DTD/2010/feeds/attributes/", Channel: ch})
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

type countingWriter struct {
	http.ResponseWriter
	items int
}
