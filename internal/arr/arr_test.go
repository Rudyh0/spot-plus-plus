package arr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type fake struct {
	mu       sync.Mutex
	app      string
	posted   []map[string]any
	monitors []map[string]any
	library  []map[string]any
	episodes []map[string]any
}

func (f *fake) server(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Api-Key") != "key" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	js := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("GET /api/v3/system/status", auth(func(w http.ResponseWriter, _ *http.Request) {
		js(w, map[string]any{"appName": f.app, "version": "5.1.0"})
	}))
	mux.HandleFunc("GET /api/v3/qualityprofile", auth(func(w http.ResponseWriter, _ *http.Request) {
		js(w, []map[string]any{{"id": 4, "name": "HD-1080p"}, {"id": 5, "name": "Ultra-HD"}})
	}))
	mux.HandleFunc("GET /api/v3/rootfolder", auth(func(w http.ResponseWriter, _ *http.Request) {
		js(w, []map[string]any{{"path": "/media/films"}})
	}))
	mux.HandleFunc("GET /api/v3/downloadclient", auth(func(w http.ResponseWriter, _ *http.Request) {
		js(w, []map[string]any{
			{"enable": false, "implementation": "Sabnzbd", "fields": []map[string]any{{"name": "movieCategory", "value": "oud"}, {"name": "tvCategory", "value": "oud"}}},
			{"enable": true, "implementation": "Sabnzbd", "fields": []map[string]any{{"name": "movieCategory", "value": "radarr"}, {"name": "tvCategory", "value": "tv-sonarr"}}},
		})
	}))
	mux.HandleFunc("GET /api/v3/movie/lookup/imdb", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("imdbId") != "tt0133093" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		js(w, map[string]any{"title": "The Matrix", "tmdbId": 603, "year": 1999})
	}))
	mux.HandleFunc("GET /api/v3/movie", auth(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		out := []map[string]any{}
		for _, m := range f.library {
			if json.Number(r.URL.Query().Get("tmdbId")).String() == jsonNum(m["tmdbId"]) {
				out = append(out, m)
			}
		}
		js(w, out)
	}))
	post := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		f.mu.Lock()
		f.posted = append(f.posted, body)
		body["id"] = 7
		f.library = append(f.library, body)
		f.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		js(w, body)
	}
	mux.HandleFunc("POST /api/v3/movie", auth(post))
	mux.HandleFunc("POST /api/v3/series", auth(post))
	mux.HandleFunc("GET /api/v3/series/lookup", auth(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("term") {
		case "tvdb:81189":
			js(w, []map[string]any{{"title": "Breaking Bad", "tvdbId": 81189, "imdbId": "tt0903747"}})
		case "imdb:tt0903747":
			js(w, []map[string]any{{"title": "Breaking Bad", "tvdbId": 81189, "imdbId": "tt0903747"}})
		case "imdb:tt1111111":
			js(w, []map[string]any{{"title": "Iets anders", "tvdbId": 5, "imdbId": "tt2222222"}})
		default:
			js(w, []map[string]any{})
		}
	}))
	mux.HandleFunc("GET /api/v3/series", auth(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		out := []map[string]any{}
		for _, m := range f.library {
			if jsonNum(m["tvdbId"]) == r.URL.Query().Get("tvdbId") {
				out = append(out, m)
			}
		}
		js(w, out)
	}))
	mux.HandleFunc("GET /api/v3/episode", auth(func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		js(w, f.episodes)
	}))
	mux.HandleFunc("PUT /api/v3/episode/monitor", auth(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.monitors = append(f.monitors, body)
		f.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func jsonNum(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestRadarr(t *testing.T) {
	f := &fake{app: "Radarr"}
	srv := f.server(t)
	ctx := context.Background()
	c := New(Radarr, Config{URL: srv.URL + "/", APIKey: "key", QualityProfile: 4, RootFolder: "/media/films", Monitor: "movie"})

	info, err := c.Test(ctx, "sabnzbd")
	if err != nil || info.Version != "5.1.0" || len(info.Profiles) != 2 || info.RootFolders[0] != "/media/films" || info.Category != "radarr" {
		t.Fatalf("test: %+v %v", info, err)
	}
	if _, err := New(Sonarr, Config{URL: srv.URL, APIKey: "key"}).Test(ctx, "sabnzbd"); err == nil {
		t.Fatal("a Radarr address was accepted as Sonarr")
	}
	if _, err := New(Radarr, Config{URL: srv.URL, APIKey: "fout"}).Test(ctx, "sabnzbd"); err != ErrAuth {
		t.Fatalf("wrong key: %v", err)
	}

	if r := c.Ensure(ctx, Spot{Title: "Zonder ID"}, nil); r.State != StateNoID {
		t.Fatalf("no id: %+v", r)
	}
	if r := c.Ensure(ctx, Spot{IMDb: "9999999"}, nil); r.State != StateNoID {
		t.Fatalf("unknown id: %+v", r)
	}
	r := c.Ensure(ctx, Spot{IMDb: "0133093"}, nil)
	if r.State != StateAdded || r.Title != "The Matrix" || r.App != Radarr {
		t.Fatalf("add: %+v", r)
	}
	p := f.posted[0]
	opts := p["addOptions"].(map[string]any)
	if p["qualityProfileId"].(float64) != 4 || p["rootFolderPath"] != "/media/films" || p["monitored"] != true || opts["searchForMovie"] != false {
		t.Fatalf("posted: %v", p)
	}
	if r := c.Ensure(ctx, Spot{IMDb: "0133093"}, nil); r.State != StateExists || len(f.posted) != 1 {
		t.Fatalf("second time: %+v (%d posts)", r, len(f.posted))
	}
}

func TestSonarr(t *testing.T) {
	f := &fake{app: "Sonarr", episodes: []map[string]any{{"id": 70, "seasonNumber": 1, "episodeNumber": 2}, {"id": 71, "seasonNumber": 1, "episodeNumber": 3}, {"id": 80, "seasonNumber": 2, "episodeNumber": 1}}}
	srv := f.server(t)
	ctx := context.Background()
	c := New(Sonarr, Config{URL: srv.URL, APIKey: "key", QualityProfile: 5, RootFolder: "/media/series", Monitor: "future"})
	info, err := c.Test(ctx, "sabnzbd")
	if err != nil || info.Category != "tv-sonarr" {
		t.Fatalf("test: %+v %v", info, err)
	}

	// Only an IMDb ID that Sonarr confirms counts.
	if r := c.Ensure(ctx, Spot{IMDb: "1111111", Season: 1, Episode: 2}, nil); r.State != StateNoID {
		t.Fatalf("other series accepted: %+v", r)
	}
	var wg sync.WaitGroup
	bg := func(fn func(context.Context)) {
		wg.Add(1)
		go func() { defer wg.Done(); fn(ctx) }()
	}
	r := c.Ensure(ctx, Spot{TVDB: 81189, Season: 1, Episode: 2}, bg)
	if r.State != StateAdded || r.Title != "Breaking Bad" {
		t.Fatalf("add: %+v", r)
	}
	wg.Wait()
	p := f.posted[0]
	opts := p["addOptions"].(map[string]any)
	if opts["monitor"] != "future" || opts["searchForMissingEpisodes"] != false || p["seasonFolder"] != true || p["rootFolderPath"] != "/media/series" {
		t.Fatalf("posted: %v", p)
	}
	if len(f.monitors) != 1 || jsonNum(f.monitors[0]["episodeIds"]) != "[70]" {
		t.Fatalf("monitored: %v", f.monitors)
	}

	// Already there, found by IMDb: the whole season 2 is monitored.
	r = c.Ensure(ctx, Spot{IMDb: "0903747", Season: 2, Episode: -1}, bg)
	wg.Wait()
	if r.State != StateExists || len(f.posted) != 1 || jsonNum(f.monitors[1]["episodeIds"]) != "[80]" {
		t.Fatalf("existing: %+v %v", r, f.monitors)
	}
}

func TestMonitorWaitsForEpisodes(t *testing.T) {
	f := &fake{app: "Sonarr"}
	srv := f.server(t)
	c := New(Sonarr, Config{URL: srv.URL, APIKey: "key"})
	go func() {
		time.Sleep(30 * time.Millisecond)
		f.mu.Lock()
		f.episodes = []map[string]any{{"id": 9, "seasonNumber": 3, "episodeNumber": 4}}
		f.mu.Unlock()
	}()
	if err := c.MonitorEpisodes(context.Background(), 7, 3, 4, 10*time.Millisecond, 20); err != nil {
		t.Fatal(err)
	}
	if len(f.monitors) != 1 {
		t.Fatal("not monitored")
	}
}
