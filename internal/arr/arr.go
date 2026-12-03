// Package arr adds films to Radarr and series to Sonarr when a spot is sent
// to the download client, so the arr app knows them and imports the
// download it finds in its category. Spot++ only adds what it recognizes
// with certainty: a film by its IMDb ID, a series by its TVDB ID (or an IMDb
// ID that Sonarr confirms). The arr app never searches on its own here: the
// download comes from Spot++.
package arr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Apps.
const (
	Radarr = "radarr"
	Sonarr = "sonarr"
)

// Results of Ensure.
const (
	StateAdded  = "added"  // newly added to the library
	StateExists = "exists" // already in the library
	StateNoID   = "no_id"  // the spot has no ID and no name to recognize it by
	// StateNoMatch: no ID, and searching by name gave no single exact match.
	StateNoMatch = "no_match"
	StateFailed  = "failed" // the arr app could not be reached or refused
)

// Errors.
var (
	ErrAuth = errors.New("the API key was refused")
	ErrDown = errors.New("not reachable")
)

// Config is what Spot++ needs to talk to one arr app.
type Config struct {
	URL            string
	APIKey         string
	QualityProfile int
	RootFolder     string
	// Monitor: Radarr "movie" or "none"; Sonarr "future", "all" or "none".
	Monitor string
}

// Client talks to Radarr or Sonarr (API v3).
type Client struct {
	App  string
	Cfg  Config
	HTTP *http.Client
}

// New returns a client with a sensible timeout.
func New(app string, cfg Config) *Client {
	return &Client{App: app, Cfg: cfg, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Client) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	base := strings.TrimRight(strings.TrimSpace(c.Cfg.URL), "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid address %q", c.Cfg.URL)
	}
	full := base + "/api/v3" + path
	if len(q) > 0 {
		full += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, full, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-Api-Key", c.Cfg.APIKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDown, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrAuth
	case resp.StatusCode >= 300:
		return &APIError{Status: resp.StatusCode, Body: string(raw)}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("unexpected answer from %s: %w", c.App, err)
		}
	}
	return nil
}

// APIError is an error answer of the arr app.
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string {
	msg := e.Body
	// Radarr and Sonarr answer validation errors as [{"errorMessage": ...}].
	var list []struct {
		ErrorMessage string `json:"errorMessage"`
	}
	if json.Unmarshal([]byte(e.Body), &list) == nil && len(list) > 0 && list[0].ErrorMessage != "" {
		msg = list[0].ErrorMessage
	}
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, strings.TrimSpace(msg))
}

// alreadyAdded recognizes the answer to adding something that is there.
func alreadyAdded(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusBadRequest && strings.Contains(strings.ToLower(ae.Body), "already")
}

// Option is a quality profile.
type Option struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Info is what the settings page needs: the version, the choices, and the
// category the arr app expects in the download client.
type Info struct {
	Version     string   `json:"version"`
	Profiles    []Option `json:"profiles"`
	RootFolders []string `json:"root_folders"`
	Category    string   `json:"category"`
}

// Test reads the app's version, quality profiles, root folders and the
// category of its download client of type clientType (sabnzbd or nzbget).
func (c *Client) Test(ctx context.Context, clientType string) (Info, error) {
	var info Info
	var st struct {
		Version string `json:"version"`
		AppName string `json:"appName"`
	}
	if err := c.do(ctx, http.MethodGet, "/system/status", nil, nil, &st); err != nil {
		return info, err
	}
	if st.AppName != "" && !strings.EqualFold(st.AppName, c.App) {
		return info, fmt.Errorf("this address is %s, not %s", st.AppName, c.App)
	}
	info.Version = st.Version
	info.Profiles = []Option{}
	if err := c.do(ctx, http.MethodGet, "/qualityprofile", nil, nil, &info.Profiles); err != nil {
		return info, err
	}
	var roots []struct {
		Path string `json:"path"`
	}
	if err := c.do(ctx, http.MethodGet, "/rootfolder", nil, nil, &roots); err != nil {
		return info, err
	}
	info.RootFolders = []string{}
	for _, r := range roots {
		info.RootFolders = append(info.RootFolders, r.Path)
	}
	info.Category, _ = c.category(ctx, clientType)
	return info, nil
}

// category returns the category of the arr app's enabled download client of
// the given type: movieCategory in Radarr, tvCategory in Sonarr.
func (c *Client) category(ctx context.Context, clientType string) (string, error) {
	var clients []struct {
		Enable         bool   `json:"enable"`
		Implementation string `json:"implementation"`
		Fields         []struct {
			Name  string `json:"name"`
			Value any    `json:"value"`
		} `json:"fields"`
	}
	if err := c.do(ctx, http.MethodGet, "/downloadclient", nil, nil, &clients); err != nil {
		return "", err
	}
	field := "movieCategory"
	if c.App == Sonarr {
		field = "tvCategory"
	}
	for _, dc := range clients {
		if !dc.Enable || !strings.EqualFold(dc.Implementation, clientType) {
			continue
		}
		for _, f := range dc.Fields {
			if f.Name == field {
				if s, ok := f.Value.(string); ok {
					return s, nil
				}
			}
		}
	}
	return "", nil
}

// Spot is what Ensure needs to know about a spot.
type Spot struct {
	Title   string
	IMDb    string // digits only
	TVDB    int
	Season  int // -1 = unknown
	Episode int // -1 = unknown
	// Without an ID the film or series is looked up by name: Names are the
	// names taken from the spot title and release name, Year the year in
	// them (0 = unknown).
	Names []string
	Year  int
	// Pick is the film (TMDB ID) or series (TVDB ID) the user chose when
	// the name gave no single match.
	Pick int
}

// Candidate is a film or series Radarr or Sonarr suggests for a name, for
// the user to choose from.
type Candidate struct {
	ID        int    `json:"id"` // TMDB ID (Radarr) or TVDB ID (Sonarr)
	Title     string `json:"title"`
	Year      int    `json:"year,omitempty"`
	Overview  string `json:"overview,omitempty"`
	Link      string `json:"link,omitempty"`
	Poster    string `json:"poster,omitempty"` // remote URL of the cover (TMDB or TVDB)
	InLibrary bool   `json:"in_library,omitempty"`
	// Exact: the name matches exactly (but the year does not, or more than
	// one film or series has it).
	Exact bool `json:"exact,omitempty"`
}

// Result tells what Ensure did.
type Result struct {
	App   string `json:"app"`
	State string `json:"state"`
	Title string `json:"title,omitempty"`
	Error string `json:"error,omitempty"`
	// ByTitle: found by name and year, not by an IMDb or TVDB link.
	ByTitle bool `json:"by_title,omitempty"`
	// Candidates: with StateNoMatch, what Radarr or Sonarr suggests.
	Candidates []Candidate `json:"candidates,omitempty"`
}

// Ensure makes sure the film or series is in the library. For a series it
// also monitors the season or episode being downloaded, so Sonarr imports
// it; that part runs in the background and waits for Sonarr to load the
// episode list.
func (c *Client) Ensure(ctx context.Context, s Spot, background func(func(context.Context))) Result {
	var res Result
	var err error
	if c.App == Radarr {
		res, err = c.ensureMovie(ctx, s)
	} else {
		res, err = c.ensureSeries(ctx, s, background)
	}
	res.App = c.App
	if err != nil {
		res.State, res.Error = StateFailed, err.Error()
	}
	return res
}

func (c *Client) ensureMovie(ctx context.Context, s Spot) (Result, error) {
	var movie map[string]any
	byTitle := false
	if s.Pick > 0 {
		if err := c.do(ctx, http.MethodGet, "/movie/lookup/tmdb", url.Values{"tmdbId": {strconv.Itoa(s.Pick)}}, nil, &movie); err != nil {
			return Result{}, err
		}
		if num(movie["tmdbId"]) != s.Pick {
			return Result{}, errors.New("film not found in Radarr")
		}
	} else if s.IMDb != "" {
		if err := c.do(ctx, http.MethodGet, "/movie/lookup/imdb", url.Values{"imdbId": {"tt" + s.IMDb}}, nil, &movie); err != nil {
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status != http.StatusNotFound {
				return Result{}, err
			}
			movie = nil
		}
	}
	if num(movie["tmdbId"]) == 0 {
		// No (usable) IMDb link: look the film up by name and year. A film
		// needs its year, as many films share a name.
		if len(s.Names) == 0 {
			return Result{State: StateNoID}, nil
		}
		m, cands, err := c.lookupByName(ctx, "/movie/lookup", s.Names, s.Year, true)
		if err != nil {
			return Result{}, err
		}
		if m == nil {
			return Result{State: StateNoMatch, Title: withYear(s.Names[0], s.Year), Candidates: cands}, nil
		}
		movie, byTitle = m, true
	}
	tmdb := num(movie["tmdbId"])
	title := withYear(str(movie["title"]), num(movie["year"]))
	var existing []map[string]any
	if err := c.do(ctx, http.MethodGet, "/movie", url.Values{"tmdbId": {strconv.Itoa(tmdb)}}, nil, &existing); err != nil {
		return Result{}, err
	}
	if len(existing) > 0 {
		return Result{State: StateExists, Title: title, ByTitle: byTitle}, nil
	}
	movie["qualityProfileId"] = c.Cfg.QualityProfile
	movie["rootFolderPath"] = c.Cfg.RootFolder
	movie["monitored"] = c.Cfg.Monitor != "none"
	if _, ok := movie["minimumAvailability"]; !ok {
		movie["minimumAvailability"] = "released"
	}
	movie["addOptions"] = map[string]any{"searchForMovie": false, "monitor": map[bool]string{true: "movieOnly", false: "none"}[c.Cfg.Monitor != "none"]}
	delete(movie, "id")
	if err := c.do(ctx, http.MethodPost, "/movie", nil, movie, nil); err != nil {
		if alreadyAdded(err) {
			return Result{State: StateExists, Title: title, ByTitle: byTitle}, nil
		}
		return Result{}, err
	}
	return Result{State: StateAdded, Title: title, ByTitle: byTitle}, nil
}

func (c *Client) ensureSeries(ctx context.Context, s Spot, background func(func(context.Context))) (Result, error) {
	var term string
	switch {
	case s.TVDB > 0:
		term = "tvdb:" + strconv.Itoa(s.TVDB)
	case s.IMDb != "":
		term = "imdb:tt" + s.IMDb
	}
	var series map[string]any
	if s.Pick > 0 {
		term = "tvdb:" + strconv.Itoa(s.Pick)
		s.TVDB = s.Pick
	}
	if term != "" {
		var found []map[string]any
		if err := c.do(ctx, http.MethodGet, "/series/lookup", url.Values{"term": {term}}, nil, &found); err != nil {
			return Result{}, err
		}
		// Only a result that carries the same ID counts.
		for _, f := range found {
			if (s.TVDB > 0 && num(f["tvdbId"]) == s.TVDB) || (s.TVDB == 0 && s.IMDb != "" && strings.TrimPrefix(str(f["imdbId"]), "tt") == s.IMDb) {
				series = f
				break
			}
		}
	}
	byTitle := false
	if series == nil && s.Pick > 0 {
		return Result{}, errors.New("series not found in Sonarr")
	}
	if series == nil {
		// No (usable) link: look the series up by name, and by year when
		// the spot has one.
		if len(s.Names) == 0 {
			return Result{State: StateNoID}, nil
		}
		m, cands, err := c.lookupByName(ctx, "/series/lookup", s.Names, s.Year, false)
		if err != nil {
			return Result{}, err
		}
		if m == nil {
			return Result{State: StateNoMatch, Title: withYear(s.Names[0], s.Year), Candidates: cands}, nil
		}
		series, byTitle = m, true
	}
	tvdb := num(series["tvdbId"])
	title := withYear(str(series["title"]), num(series["year"]))
	var existing []map[string]any
	if err := c.do(ctx, http.MethodGet, "/series", url.Values{"tvdbId": {strconv.Itoa(tvdb)}}, nil, &existing); err != nil {
		return Result{}, err
	}
	if len(existing) > 0 {
		id := num(existing[0]["id"])
		c.later(background, id, s)
		return Result{State: StateExists, Title: title, ByTitle: byTitle}, nil
	}
	monitor := c.Cfg.Monitor
	if monitor == "" {
		monitor = "future"
	}
	series["qualityProfileId"] = c.Cfg.QualityProfile
	series["rootFolderPath"] = c.Cfg.RootFolder
	series["seasonFolder"] = true
	series["monitored"] = monitor != "none"
	series["addOptions"] = map[string]any{"monitor": monitor, "searchForMissingEpisodes": false, "searchForCutoffUnmetEpisodes": false}
	if strings.HasPrefix(c.version(ctx), "3.") {
		// Sonarr 3 still needs a language profile.
		var langs []Option
		if err := c.do(ctx, http.MethodGet, "/languageprofile", nil, nil, &langs); err == nil && len(langs) > 0 {
			series["languageProfileId"] = langs[0].ID
		}
	}
	delete(series, "id")
	var added map[string]any
	if err := c.do(ctx, http.MethodPost, "/series", nil, series, &added); err != nil {
		if alreadyAdded(err) {
			return Result{State: StateExists, Title: title, ByTitle: byTitle}, nil
		}
		return Result{}, err
	}
	c.later(background, num(added["id"]), s)
	return Result{State: StateAdded, Title: title, ByTitle: byTitle}, nil
}

func (c *Client) version(ctx context.Context) string {
	var st struct {
		Version string `json:"version"`
	}
	_ = c.do(ctx, http.MethodGet, "/system/status", nil, nil, &st)
	return st.Version
}

// later monitors the downloaded season or episode once Sonarr has loaded
// the episode list (right after adding, that takes a moment).
func (c *Client) later(background func(func(context.Context)), seriesID int, s Spot) {
	if background == nil || seriesID == 0 || s.Season < 0 {
		return
	}
	background(func(ctx context.Context) {
		_ = c.MonitorEpisodes(ctx, seriesID, s.Season, s.Episode, 2*time.Second, 30)
	})
}

// MonitorEpisodes marks the episode (or the whole season when episode < 0)
// as monitored, trying up to tries times while Sonarr loads the episodes.
func (c *Client) MonitorEpisodes(ctx context.Context, seriesID, season, episode int, wait time.Duration, tries int) error {
	for i := 0; i < tries; i++ {
		var eps []struct {
			ID      int `json:"id"`
			Season  int `json:"seasonNumber"`
			Episode int `json:"episodeNumber"`
		}
		if err := c.do(ctx, http.MethodGet, "/episode", url.Values{"seriesId": {strconv.Itoa(seriesID)}}, nil, &eps); err != nil {
			return err
		}
		var ids []int
		for _, e := range eps {
			if e.Season == season && (episode < 0 || e.Episode == episode) {
				ids = append(ids, e.ID)
			}
		}
		if len(ids) > 0 {
			return c.do(ctx, http.MethodPut, "/episode/monitor", nil, map[string]any{"episodeIds": ids, "monitored": true}, nil)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return errors.New("episode not found in Sonarr")
}

func num(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	}
	return 0
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// lookupByName searches Radarr or Sonarr for a film or series by name and
// returns it only when exactly one result matches exactly: the same name
// (its title, original title or one of its alternative titles, ignoring
// case, accents and punctuation) and the same year. A film or series one
// year off still counts when no other result does: release years and
// first-aired years often differ by a year. A film always needs a year,
// as many films share a name; a series without a year must be the only
// one with that name. Otherwise it returns what was found, for the user
// to choose from: adding the wrong film is worse than asking.
func (c *Client) lookupByName(ctx context.Context, path string, names []string, year int, movie bool) (map[string]any, []Candidate, error) {
	want := map[string]bool{}
	for _, n := range names {
		if k := normName(n); k != "" {
			want[k] = true
		}
	}
	seen := map[int]bool{}
	var all, exact, near, noYear []map[string]any
	for _, n := range names {
		var found []map[string]any
		if err := c.do(ctx, http.MethodGet, path, url.Values{"term": {n}}, nil, &found); err != nil {
			return nil, nil, err
		}
		for _, f := range found {
			id := c.itemID(f)
			if id == 0 || seen[id] {
				continue
			}
			seen[id] = true
			all = append(all, f)
			if !nameMatches(f, want) {
				continue
			}
			y := num(f["year"])
			switch {
			case year == 0:
				noYear = append(noYear, f)
			case y == year:
				exact = append(exact, f)
			case y == year-1 || y == year+1:
				near = append(near, f)
			}
		}
	}
	sets := [][]map[string]any{exact, near}
	if !movie {
		sets = append(sets, noYear)
	}
	for _, set := range sets {
		if len(set) == 1 {
			return set[0], nil, nil
		}
		if len(set) > 1 {
			break // more than one fits: ask
		}
	}
	return nil, c.candidates(all, want, year), nil
}

// Search looks up films (Radarr) or series (Sonarr) by a name the user
// typed.
func (c *Client) Search(ctx context.Context, term string) ([]Candidate, error) {
	path := "/movie/lookup"
	if c.App == Sonarr {
		path = "/series/lookup"
	}
	var found []map[string]any
	if err := c.do(ctx, http.MethodGet, path, url.Values{"term": {term}}, nil, &found); err != nil {
		return nil, err
	}
	return c.candidates(found, map[string]bool{normName(term): true}, 0), nil
}

func (c *Client) itemID(f map[string]any) int {
	if c.App == Radarr {
		return num(f["tmdbId"])
	}
	return num(f["tvdbId"])
}

// candidates turns lookup results into choices: exact names first, then by
// how close the year is, at most ten.
func (c *Client) candidates(found []map[string]any, want map[string]bool, year int) []Candidate {
	out := []Candidate{}
	for _, f := range found {
		id := c.itemID(f)
		if id == 0 {
			continue
		}
		ov := []rune(strings.TrimSpace(str(f["overview"])))
		if len(ov) > 280 {
			ov = append(ov[:277], '…')
		}
		cand := Candidate{ID: id, Title: str(f["title"]), Year: num(f["year"]), Overview: string(ov), InLibrary: num(f["id"]) > 0, Exact: nameMatches(f, want), Poster: posterURL(f)}
		if c.App == Radarr {
			cand.Link = "https://www.themoviedb.org/movie/" + strconv.Itoa(id)
		} else {
			cand.Link = "https://thetvdb.com/dereferrer/series/" + strconv.Itoa(id)
		}
		out = append(out, cand)
	}
	dist := func(c Candidate) int {
		if year == 0 || c.Year == 0 {
			return 0
		}
		d := c.Year - year
		if d < 0 {
			d = -d
		}
		return d
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Exact != out[j].Exact {
			return out[i].Exact
		}
		return dist(out[i]) < dist(out[j])
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

func nameMatches(f map[string]any, want map[string]bool) bool {
	if want[normName(str(f["title"]))] || want[normName(str(f["originalTitle"]))] {
		return true
	}
	alts, _ := f["alternateTitles"].([]any)
	for _, a := range alts {
		if m, ok := a.(map[string]any); ok && want[normName(str(m["title"]))] {
			return true
		}
	}
	return false
}

var (
	reNameApostrophe = regexp.MustCompile(`['’‘` + "`" + `]`)
	reNameOther      = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	accents          = strings.NewReplacer(
		"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "æ", "ae",
		"ç", "c", "è", "e", "é", "e", "ê", "e", "ë", "e",
		"ì", "i", "í", "i", "î", "i", "ï", "i", "ñ", "n",
		"ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "œ", "oe",
		"ù", "u", "ú", "u", "û", "u", "ü", "u", "ý", "y", "ÿ", "y", "ß", "ss")
)

// normName makes names comparable: "Amélie" and "Amelie", "Marvel's
// Agents" and "Marvels Agents", "Fast & Furious" and "Fast and Furious".
func normName(s string) string {
	s = accents.Replace(strings.ToLower(s))
	s = strings.ReplaceAll(s, "&", " and ")
	s = reNameApostrophe.ReplaceAllString(s, "")
	return strings.TrimSpace(reNameOther.ReplaceAllString(s, " "))
}

func withYear(title string, year int) string {
	if year > 0 && title != "" {
		return fmt.Sprintf("%s (%d)", title, year)
	}
	return title
}

// posterURL returns the remote cover of a lookup result, small where the
// image service offers sizes.
func posterURL(f map[string]any) string {
	u := str(f["remotePoster"])
	if u == "" {
		imgs, _ := f["images"].([]any)
		for _, i := range imgs {
			if m, ok := i.(map[string]any); ok && str(m["coverType"]) == "poster" {
				u = str(m["remoteUrl"])
				break
			}
		}
	}
	return strings.Replace(u, "image.tmdb.org/t/p/original/", "image.tmdb.org/t/p/w185/", 1)
}
