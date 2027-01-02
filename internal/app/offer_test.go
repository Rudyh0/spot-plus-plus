package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
)

// fakeArr answers release/push the way Radarr and Sonarr do: it judges the
// release and, when it wants it, fetches the NZB before it answers.
type fakeArr struct {
	mu     sync.Mutex
	app    string
	down   bool
	nofile bool // approve without fetching the NZB (wrong address)
	got    []map[string]any
	nzbs   []string
	links  []string
}

func (f *fakeArr) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("X-Api-Key") != f.app+"-key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.down {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v3/indexer":
		_, _ = w.Write([]byte(`[{"id":3,"name":"Andere"},{"id":7,"name":"Spot++ (Prowlarr)"}]`))
	case "POST /api/v3/release/push":
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		f.got = append(f.got, m)
		title := m["title"].(string)
		link := m["downloadUrl"].(string)
		f.links = append(f.links, link)
		id := `"mapped` + map[string]string{"radarr": "Movie", "sonarr": "Series"}[f.app] + `Id"`
		switch {
		case strings.Contains(title, "Onleesbaar"):
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`[{"propertyName":"Title","errorMessage":"Unable to parse","attemptedValue":"x","severity":"error"}]`))
		case strings.Contains(title, "Onbekend"):
			_, _ = w.Write([]byte(`[{` + id + `:null,"approved":false,"rejected":true,"rejections":["Unknown Movie"]}]`))
		case strings.Contains(title, "720p"):
			_, _ = w.Write([]byte(`[{` + id + `:5,"approved":false,"rejected":true,"rejections":["WEBDL-720p is not wanted in profile"]}]`))
		case strings.Contains(title, "Wacht"):
			_, _ = w.Write([]byte(`[{` + id + `:5,"approved":false,"temporarilyRejected":true,"rejected":false,"rejections":["Waiting for better quality release"]}]`))
		default:
			if !f.nofile {
				resp, err := http.Get(link)
				if err == nil {
					b, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					f.nzbs = append(f.nzbs, resp.Status+" "+string(b[:min(len(b), 60)]))
				}
			}
			_, _ = w.Write([]byte(`[{` + id + `:5,"approved":true,"rejected":false,"rejections":[]}]`))
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeArr) titles() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, m := range f.got {
		out = append(out, m["title"].(string))
	}
	return out
}

func eventually(t *testing.T, what string, fn func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if fn() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func TestOfferNewSpots(t *testing.T) {
	ctx := context.Background()
	news, host, port := startNews(t)
	a, err := New(ctx, Options{DataDir: t.TempDir(), SecretPath: "/none", Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Shutdown(ctx)
	ts := httptest.NewServer(a.Handler)
	defer ts.Close()
	c := newClient(t, ts.URL)
	var login struct {
		CSRF string `json:"csrf"`
	}
	c.do("POST", "/api/v1/setup/admin", map[string]any{"token": a.SetupToken(), "username": "rudy", "password": "een heel lang wachtwoord"}, &login)
	c.csrf = login.CSRF
	c.do("PUT", "/api/v1/admin/settings", map[string]any{"nntp": map[string]any{"host": host, "port": port}, "conn_initial": 3, "conn_maint": 2, "backfill": false, "new_every": 0}, nil)
	c.do("POST", "/api/v1/retrieve/initial", map[string]any{}, nil)
	kind := func(k string) map[string]any {
		var rs map[string]any
		c.do("GET", "/api/v1/retrieve", nil, &rs)
		m, _ := rs[k].(map[string]any)
		return m
	}
	eventually(t, "first retrieve", func() bool { return a.Settings.Get().SetupComplete })

	radarr, sonarr := &fakeArr{app: "radarr"}, &fakeArr{app: "sonarr"}
	rs, ss := httptest.NewServer(radarr), httptest.NewServer(sonarr)
	defer rs.Close()
	defer ss.Close()
	link := func(u, mon string, push bool) map[string]any {
		return map[string]any{"enabled": true, "url": u, "quality_profile": 1, "root_folder": "/x", "monitor": mon, "push": push}
	}
	// Without an address of Spot++ the apps could not fetch the NZB.
	var e errResp
	if st := c.do("PUT", "/api/v1/admin/settings", map[string]any{"radarr": link(rs.URL, "movie", true)}, &e); st != 400 || e.Error.Code != "push_no_address" {
		t.Fatalf("push without address: %d %+v", st, e)
	}
	if st := c.do("PUT", "/api/v1/admin/settings", map[string]any{"radarr": link(rs.URL, "movie", true), "sonarr": link(ss.URL, "future", true), "internal_url": ts.URL + "/"}, nil); st != 200 {
		t.Fatalf("switch on: %d", st)
	}
	c.do("PUT", "/api/v1/admin/secrets", map[string]any{"name": "radarr.apikey", "value": "radarr-key"}, nil)
	c.do("PUT", "/api/v1/admin/secrets", map[string]any{"name": "sonarr.apikey", "value": "sonarr-key"}, nil)
	cursor := func(app string) int {
		var n int
		_ = a.DB.R.QueryRow(`SELECT article FROM checkpoints WHERE name = ?`, "offer:"+app).Scan(&n)
		return n
	}
	eventually(t, "cursors", func() bool { return cursor("radarr") > 0 && cursor("sonarr") > 0 })

	signer, _ := spotnet.NewSigner()
	nzb := []byte(`<?xml version="1.0"?><nzb><file subject="x"><segments><segment bytes="1" number="1">a@b</segment></segments></file></nzb>`)
	n := 0
	add := func(title, site string, age time.Duration, subcats ...string) spotnet.BuiltArticle {
		n++
		id := "offer" + strconv.Itoa(n) + "@spot.net"
		news.Add("alt.binaries.ftd", id, []string{"Subject: x", "Message-ID: <" + id + ">"}, spotnet.BuildBinary(spotnet.CompressNZB(nzb)))
		b, err := spotnet.BuildSpot(signer, spotnet.SpotSpec{Title: title, Poster: "Teemong", Description: "x", Website: site, Category: 0, Subcats: subcats, Size: 2 << 30, Stamp: time.Now().Add(-age), NZBSegments: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		news.Add("free.pt", b.MessageID, b.Header, b.Body)
		return b
	}
	check := func() {
		t.Helper()
		if _, err := a.Retrieve.Enqueue("new", "schedule", 0); err != nil {
			t.Fatal(err)
		}
		eventually(t, "check for new spots", func() bool { s := kind("new")["status"]; return s == "completed" || s == "failed" })
		if kind("new")["status"] != "completed" {
			t.Fatalf("check failed: %v", kind("new"))
		}
	}

	// Nothing that was already there is offered.
	check()
	time.Sleep(200 * time.Millisecond)
	if g := append(radarr.titles(), sonarr.titles()...); len(g) != 0 {
		t.Fatalf("existing spots offered: %v", g)
	}

	add("Goede Film 2026 720p WEB-DL", "", time.Minute, "a9", "z0")
	film := add("Goede Film 2026 2160p WEB-DL", "https://www.imdb.com/title/tt1234567/", time.Minute, "a15", "z0")
	add("Onbekend 2026 1080p WEB-DL", "", time.Minute, "a9", "z0")
	add("Onleesbaar", "", time.Minute, "z0")
	add("Oude Film 2026 1080p WEB-DL", "", 50*time.Hour, "a9", "z0")
	add("Stoute Film 2026 1080p WEB-DL", "", time.Minute, "a9", "d75", "z0")
	add("Erotiek 2026 1080p", "", time.Minute, "a9", "d75", "z3")
	add("Spangas S06E01 1080p WEB-DL", "https://thetvdb.com/?tab=series&id=81234", time.Minute, "a9", "z1")
	check()
	eventually(t, "offers", func() bool { return len(radarr.titles()) >= 4 && len(sonarr.titles()) >= 1 })
	time.Sleep(200 * time.Millisecond)
	got := radarr.titles()
	if len(got) != 4 || !strings.Contains(got[0], "2160p") || !strings.Contains(got[1], "Onbekend") || !strings.Contains(got[2], "720p") {
		t.Fatalf("offered to Radarr (best resolution first): %v", got)
	}
	m := radarr.got[0]
	if m["protocol"] != "usenet" || m["indexerId"] != float64(7) || m["imdbId"] != float64(1234567) || m["size"] != float64(2<<30) {
		t.Fatalf("payload: %v", m)
	}
	if g := sonarr.titles(); len(g) != 1 || !strings.Contains(g[0], "S06E01") {
		t.Fatalf("offered to Sonarr: %v", g)
	}
	if len(radarr.nzbs) != 1 || !strings.HasPrefix(radarr.nzbs[0], "200 OK <?xml") {
		t.Fatalf("NZB through the link: %v", radarr.nzbs)
	}

	// What the administrator sees.
	var ov struct {
		Apps   map[string]map[string]any `json:"apps"`
		Recent []map[string]any          `json:"recent"`
	}
	eventually(t, "overview", func() bool {
		c.do("GET", "/api/v1/admin/offers", nil, &ov)
		return ov.Apps["radarr"]["offered"] == float64(4) && ov.Apps["sonarr"]["offered"] == float64(1)
	})
	if ov.Apps["radarr"]["approved"] != float64(1) || ov.Apps["radarr"]["active"] != true || len(ov.Recent) != 3 {
		t.Fatalf("overview: %+v", ov)
	}
	var byID struct {
		ID int64 `json:"id"`
	}
	c.do("GET", "/api/v1/spot-by-msgid?m="+url.QueryEscape(film.MessageID), nil, &byID)
	var det struct {
		Offer map[string]any `json:"offer"`
	}
	c.do("GET", "/api/v1/spots/"+strconv.FormatInt(byID.ID, 10), nil, &det)
	if det.Offer["state"] != "approved" || det.Offer["app"] != "radarr" {
		t.Fatalf("on the spot page: %v", det.Offer)
	}

	// The link works for this one spot only.
	good, _ := url.Parse(radarr.links[0])
	if good.Query().Get("apikey") != "" {
		t.Fatal("link contains an API key")
	}
	status := func(change map[string]string) int {
		u := *good
		q := u.Query()
		for k, v := range change {
			q.Set(k, v)
		}
		u.RawQuery = q.Encode()
		resp, err := http.Get(u.String())
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	other, _ := url.Parse(radarr.links[1])
	if status(nil) != 200 || status(map[string]string{"id": other.Query().Get("id")}) != 403 || status(map[string]string{"exp": "99999999999"}) != 403 || status(map[string]string{"sig": "00"}) != 403 {
		t.Fatal("signed link")
	}

	// Radarr is down: nothing gets lost, it is offered later and once.
	radarr.mu.Lock()
	radarr.down = true
	radarr.mu.Unlock()
	add("Later Film 2026 1080p WEB-DL", "", time.Minute, "a9", "z0")
	add("Wacht Film 2026 1080p WEB-DL", "", time.Minute, "a9", "z0")
	check()
	eventually(t, "error state", func() bool {
		c.do("GET", "/api/v1/admin/offers", nil, &ov)
		return ov.Apps["radarr"]["error_code"] != ""
	})
	radarr.mu.Lock()
	radarr.down, radarr.nofile = false, true
	radarr.mu.Unlock()
	a.Offer.Kick()
	eventually(t, "offered after the outage", func() bool { return len(radarr.titles()) == 6 })
	eventually(t, "states", func() bool {
		c.do("GET", "/api/v1/admin/offers", nil, &ov)
		s := map[string]bool{}
		for _, r := range ov.Recent {
			s[r["state"].(string)] = true
		}
		return ov.Apps["radarr"]["error_code"] == "" && s["not_fetched"] && s["waiting"] && s["rejected"]
	})
	check()
	time.Sleep(200 * time.Millisecond)
	if len(radarr.titles()) != 6 {
		t.Fatalf("offered twice: %v", radarr.titles())
	}
	// The NZB is taken after the wait: now it counts as approved.
	resp, err := http.Get(radarr.links[5])
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	c.do("GET", "/api/v1/admin/offers", nil, &ov)
	for _, r := range ov.Recent {
		if r["state"] == "waiting" {
			t.Fatalf("still waiting: %v", r)
		}
	}

	// Switched off, spots come in, switched on again: those are not offered.
	c.do("PUT", "/api/v1/admin/settings", map[string]any{"radarr": link(rs.URL, "movie", false)}, nil)
	eventually(t, "cursor removed", func() bool { return cursor("radarr") == 0 })
	add("Gemiste Film 2026 1080p WEB-DL", "", time.Minute, "a9", "z0")
	check()
	c.do("PUT", "/api/v1/admin/settings", map[string]any{"radarr": link(rs.URL, "movie", true)}, nil)
	eventually(t, "cursor set", func() bool { return cursor("radarr") > 0 })
	check()
	time.Sleep(200 * time.Millisecond)
	if len(radarr.titles()) != 6 {
		t.Fatalf("offered what came in while off: %v", radarr.titles())
	}

	// New comments on request, without a whole retrieve.
	user, _ := spotnet.NewSigner()
	cm, err := spotnet.BuildComment(user, nil, spotnet.CommentPost{SpotMsgID: film.MessageID, SpotTitle: "x", Nickname: "Kees", Body: "Top!", Stamp: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	news.Add("free.usenet", cm.MessageID, cm.Header, cm.Body)
	_, _ = a.DB.W.Exec(`UPDATE checkpoints SET updated_at = updated_at - 60 WHERE name = 'comments'`)
	var ref struct {
		Kind string `json:"kind"`
	}
	if st := c.do("POST", "/api/v1/retrieve/comments", map[string]any{}, &ref); st != 200 || ref.Kind != "comments" {
		t.Fatalf("refresh comments: %d %+v", st, ref)
	}
	var cl struct {
		Comments  []map[string]any `json:"comments"`
		FetchedAt int64            `json:"fetched_at"`
		Fetching  string           `json:"fetching"`
	}
	eventually(t, "comment", func() bool {
		c.do("GET", "/api/v1/spots/"+strconv.FormatInt(byID.ID, 10)+"/comments", nil, &cl)
		return cl.Fetching == "" && len(cl.Comments) == 1
	})
	if cl.Comments[0]["body"] != "Top!" || time.Now().Unix()-cl.FetchedAt > 30 {
		t.Fatalf("comments: %+v", cl)
	}
	// Right after that there is nothing to fetch.
	c.do("POST", "/api/v1/retrieve/comments", map[string]any{}, &ref)
	if ref.Kind != "" {
		t.Fatalf("fetched again at once: %q", ref.Kind)
	}
	c.do("PUT", "/api/v1/admin/settings", map[string]any{"fetch_comments": false}, nil)
	if st := c.do("POST", "/api/v1/retrieve/comments", map[string]any{}, &e); st != 409 || e.Error.Code != "comments_off" {
		t.Fatalf("comments off: %d %+v", st, e)
	}
	// The quick checks do not crowd out the history.
	var hist struct {
		Jobs []map[string]any `json:"jobs"`
	}
	c.do("GET", "/api/v1/retrieve/history", nil, &hist)
	for _, j := range hist.Jobs {
		if j["kind"] == "new" {
			t.Fatal("quick check in the history")
		}
	}
}
