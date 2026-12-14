package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/nntp/nntptest"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
)

type client struct {
	t    *testing.T
	base string
	http *http.Client
	csrf string
}

func newClient(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: base, http: &http.Client{Jar: jar, Timeout: 60 * time.Second}}
}

// do sends a request and decodes the JSON answer into out (if not nil).
func (c *client) do(method, path string, body any, out any) int {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			c.t.Fatalf("%s %s: %v: %s", method, path, err, b)
		}
	}
	return resp.StatusCode
}

type errResp struct {
	Error struct {
		Code   string         `json:"code"`
		Params map[string]any `json:"params"`
	} `json:"error"`
}

func startNews(t *testing.T) (*nntptest.Server, string, int) {
	srv := nntptest.New()
	signer, _ := spotnet.NewSigner()
	now := time.Now()
	add := func(title string, cat int, subcats []string, age time.Duration, nzb []byte) spotnet.BuiltArticle {
		var segs []string
		if nzb != nil {
			id := "nzb" + strconv.Itoa(srv.Count("alt.binaries.ftd")) + "@spot.net"
			srv.Add("alt.binaries.ftd", id, []string{"Subject: x", "Message-ID: <" + id + ">"}, spotnet.BuildBinary(spotnet.CompressNZB(nzb)))
			segs = []string{id}
		}
		a, err := spotnet.BuildSpot(signer, spotnet.SpotSpec{Title: title, Poster: "Teemong", Description: "Met Nederlandse ondertitels.", Category: cat, Subcats: subcats, Size: 2 << 30, Stamp: now.Add(-age), NZBSegments: segs})
		if err != nil {
			t.Fatal(err)
		}
		srv.Add("free.pt", a.MessageID, a.Header, a.Body)
		return a
	}
	nzb := []byte(`<?xml version="1.0"?><nzb><file subject="&quot;spangas.part01.rar&quot; (1/1)"><segments><segment bytes="1000" number="1">a@b</segment></segments></file></nzb>`)
	add("Spangas S05E03 NL", 0, []string{"a9", "b4", "c2", "z1"}, 3*time.Hour, nzb)
	add("Blender 2160p", 0, []string{"a15", "z0"}, 2*time.Hour, nzb)
	add("Erotisch testspot", 0, []string{"a9", "d75", "z3"}, time.Hour, nil)
	add("Spel voor pc", 2, []string{"a0", "b0"}, time.Hour, nil)
	// A film with an IMDb link, for the Radarr link.
	{
		id := "nzbmatrix@spot.net"
		srv.Add("alt.binaries.ftd", id, []string{"Subject: x", "Message-ID: <" + id + ">"}, spotnet.BuildBinary(spotnet.CompressNZB(nzb)))
		m, err := spotnet.BuildSpot(signer, spotnet.SpotSpec{Title: "The Matrix 1999 1080p", Poster: "Teemong", Description: "Film.", Website: "https://www.imdb.com/title/tt0133093/", Category: 0, Subcats: []string{"a9", "z0"}, Size: 2 << 30, Stamp: now.Add(-30 * time.Minute), NZBSegments: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		srv.Add("free.pt", m.MessageID, m.Header, m.Body)
	}
	for _, g := range []string{"free.usenet", "free.willey"} {
		srv.Add(g, "noise-"+g+"@x", []string{"Subject: x", "From: x <x@x>", "Date: " + now.Add(-48*time.Hour).UTC().Format(time.RFC1123Z), "Message-ID: <noise-" + g + "@x>"}, []string{"x"})
	}
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	host, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	return srv, host, p
}

func TestEndToEndAPI(t *testing.T) {
	ctx := context.Background()
	news, host, port := startNews(t)
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := New(ctx, Options{DataDir: dir, SecretPath: dir + "/none", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.Shutdown(ctx)

	// Fake SABnzbd.
	var sabAdds int
	var sabCats []string
	sab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("mode") {
		case "addfile":
			sabAdds++
			sabCats = append(sabCats, r.URL.Query().Get("cat"))
			_, _ = w.Write([]byte(`{"status":true,"nzo_ids":["nzo_1"]}`))
		case "queue":
			_, _ = w.Write([]byte(`{"queue":{"slots":[{"nzo_id":"nzo_1","status":"Downloading","percentage":"10"}]}}`))
		case "history":
			_, _ = w.Write([]byte(`{"history":{"slots":[]}}`))
		case "version":
			_, _ = w.Write([]byte(`{"version":"4.4"}`))
		case "get_cats":
			_, _ = w.Write([]byte(`{"categories":["*","tv"]}`))
		}
	}))
	defer sab.Close()

	ts := httptest.NewServer(a.Handler)
	defer ts.Close()
	c := newClient(t, ts.URL)

	var boot map[string]any
	c.do("GET", "/api/v1/bootstrap", nil, &boot)
	if boot["has_users"] != false || boot["user"] != nil {
		t.Fatalf("bootstrap %v", boot)
	}
	// Without the setup token no administrator can be created.
	var e errResp
	if st := c.do("POST", "/api/v1/setup/admin", map[string]any{"token": "fout", "username": "rudy", "password": "een heel lang wachtwoord"}, &e); st != 403 || e.Error.Code != "setup_token" {
		t.Fatalf("setup without token: %d %v", st, e)
	}
	var login struct {
		CSRF string         `json:"csrf"`
		User map[string]any `json:"user"`
	}
	if st := c.do("POST", "/api/v1/setup/admin", map[string]any{"token": a.SetupToken(), "username": "rudy", "display_name": "Rudy", "password": "een heel lang wachtwoord", "language": "nl"}, &login); st != 200 {
		t.Fatalf("setup admin: %d", st)
	}
	c.csrf = login.CSRF
	if a.SetupToken() != "" {
		t.Fatal("setup token still valid after the first user")
	}
	// CSRF is enforced.
	csrf := c.csrf
	c.csrf = "x"
	if st := c.do("PUT", "/api/v1/me/prefs", map[string]any{"theme": "light"}, &e); st != 403 || e.Error.Code != "csrf" {
		t.Fatalf("csrf: %d", st)
	}
	c.csrf = csrf

	// Server settings, secret, test.
	if st := c.do("PUT", "/api/v1/admin/settings", map[string]any{"nntp": map[string]any{"host": host, "port": port, "tls": false, "username": ""}, "conn_initial": 3, "conn_maint": 2, "range_months": 12, "backfill": false, "client_type": "sabnzbd", "client_url": sab.URL}, nil); st != 200 {
		t.Fatalf("settings: %d", st)
	}
	c.do("PUT", "/api/v1/admin/secrets", map[string]any{"name": "client.apikey", "value": "abc"}, nil)
	var test map[string]any
	c.do("POST", "/api/v1/admin/test/server", map[string]any{"server": map[string]any{"host": host, "port": port}, "password": ""}, &test)
	if test["ok"] != true || test["posting"] != true {
		t.Fatalf("server test %v", test)
	}
	var settingsResp map[string]any
	c.do("GET", "/api/v1/admin/settings", nil, &settingsResp)
	if b, _ := json.Marshal(settingsResp); strings.Contains(string(b), `"abc"`) {
		t.Fatal("secret returned to the browser")
	}
	var sys map[string]any
	c.do("GET", "/api/v1/admin/system", nil, &sys)
	if sys["writable"] != true || sys["fts"] != true || sys["key_source"] != "generated" {
		t.Fatalf("system %v", sys)
	}

	// First retrieve.
	if st := c.do("POST", "/api/v1/retrieve/initial", map[string]any{"restart": false}, nil); st != 200 {
		t.Fatalf("start initial: %d", st)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		var rs map[string]any
		c.do("GET", "/api/v1/retrieve", nil, &rs)
		ini, _ := rs["initial"].(map[string]any)
		if ini != nil && ini["status"] == "completed" {
			break
		}
		if ini != nil && ini["status"] == "failed" {
			t.Fatalf("initial failed: %v", ini["error"])
		}
		if time.Now().After(deadline) {
			t.Fatalf("initial did not finish: %v", rs)
		}
		time.Sleep(100 * time.Millisecond)
	}

	// The overview never sends null for a list (the page used .length on
	// it): with a download client and no downloads, downloads is [].
	var ovRaw json.RawMessage
	if st := c.do("GET", "/api/v1/overview", nil, &ovRaw); st != 200 {
		t.Fatalf("overview: %d", st)
	}
	for _, k := range []string{"latest", "recent", "downloads", "api_clients", "types"} {
		var ov map[string]json.RawMessage
		_ = json.Unmarshal(ovRaw, &ov)
		if v := strings.TrimSpace(string(ov[k])); v == "" || v == "null" {
			t.Fatalf("overview %s is %q", k, v)
		}
	}
	c.do("GET", "/api/v1/bootstrap", nil, &boot)
	if boot["setup_complete"] != true {
		t.Fatal("setup not complete")
	}

	// Strict search: title only by default.
	var list struct {
		Spots []map[string]any `json:"spots"`
		Total int              `json:"total"`
	}
	c.do("GET", "/api/v1/spots?q=spangas", nil, &list)
	if list.Total != 1 {
		t.Fatalf("search: %+v", list)
	}
	id := int64(list.Spots[0]["id"].(float64))
	c.do("GET", "/api/v1/spots?q=ondertitels", nil, &list)
	if list.Total != 0 {
		t.Fatal("description searched by default")
	}
	c.do("GET", "/api/v1/spots?q=ondertitels&fields=title,description", nil, &list)
	if list.Total != 4 { // erotica included: it is a search
		t.Fatalf("description search: %d", list.Total)
	}
	// Erotica: not in the general list, yes in its category and in search.
	c.do("GET", "/api/v1/spots", nil, &list)
	for _, s := range list.Spots {
		if s["adult"] == true {
			t.Fatal("erotica in general list")
		}
	}
	c.do("GET", "/api/v1/spots?types=0z3", nil, &list)
	if list.Total != 1 {
		t.Fatalf("erotica category: %d", list.Total)
	}
	c.do("GET", "/api/v1/spots?q=erotisch", nil, &list)
	if list.Total != 1 {
		t.Fatalf("erotica search: %d", list.Total)
	}
	var facets struct {
		Counts []map[string]any `json:"counts"`
	}
	c.do("GET", "/api/v1/spots/facets?letter=a&types=0z0,0z1", nil, &facets)
	if len(facets.Counts) != 2 {
		t.Fatalf("facets %v", facets)
	}

	// Detail, favorite, files, download.
	var det map[string]any
	if st := c.do("GET", "/api/v1/spots/"+strconv.FormatInt(id, 10), nil, &det); st != 200 {
		t.Fatalf("detail %d", st)
	}
	c.do("PUT", "/api/v1/spots/"+strconv.FormatInt(id, 10)+"/favorite", nil, nil)
	var favs struct {
		Items []map[string]any `json:"items"`
	}
	c.do("GET", "/api/v1/favorites", nil, &favs)
	if len(favs.Items) != 1 {
		t.Fatal("favorite")
	}
	var files struct {
		Files []map[string]any `json:"files"`
	}
	c.do("GET", "/api/v1/spots/"+strconv.FormatInt(id, 10)+"/files?fetch=1", nil, &files)
	if len(files.Files) != 1 || files.Files[0]["name"] != "spangas.part01.rar" {
		t.Fatalf("files %v", files)
	}
	var dl map[string]any
	if st := c.do("POST", "/api/v1/spots/"+strconv.FormatInt(id, 10)+"/download", map[string]any{"name": "Spangas S05E03"}, &dl); st != 200 || sabAdds != 1 {
		t.Fatalf("download: %d %v", st, dl)
	}
	c.do("POST", "/api/v1/spots/"+strconv.FormatInt(id, 10)+"/download", map[string]any{"incognito": true}, &dl)
	var dls struct {
		Downloads []map[string]any `json:"downloads"`
		Incognito []map[string]any `json:"incognito"`
	}
	c.do("GET", "/api/v1/downloads", nil, &dls)
	if len(dls.Downloads) != 1 || len(dls.Incognito) != 1 || sabAdds != 2 {
		t.Fatalf("downloads %+v (incognito must not be recorded)", dls)
	}
	if b, _ := json.Marshal(dls.Incognito); strings.Contains(string(b), "Spangas") {
		t.Fatal("incognito download remembers a title")
	}

	// Radarr: a film is added first and then sent in Radarr's category.
	var radarrAdds []map[string]any
	radarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "radarr-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v3/movie/lookup/imdb" && r.URL.Query().Get("imdbId") == "tt0133093":
			_, _ = w.Write([]byte(`{"title":"The Matrix","tmdbId":603,"year":1999}`))
		case r.Method == "GET" && r.URL.Path == "/api/v3/movie/lookup" && r.URL.Query().Get("term") == "Blender":
			_, _ = w.Write([]byte(`[{"title":"Blender","tmdbId":55,"year":2020,"overview":"Een film."},{"title":"Blender Open Movie","tmdbId":56,"year":2008}]`))
		case r.Method == "GET" && r.URL.Path == "/api/v3/movie/lookup/tmdb" && r.URL.Query().Get("tmdbId") == "55":
			_, _ = w.Write([]byte(`{"title":"Blender","tmdbId":55,"year":2020}`))
		case r.Method == "GET" && r.URL.Path == "/api/v3/movie":
			_, _ = w.Write([]byte(`[]`))
		case r.Method == "POST" && r.URL.Path == "/api/v3/movie":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			radarrAdds = append(radarrAdds, m)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer radarr.Close()
	if st := c.do("PUT", "/api/v1/admin/settings", map[string]any{"radarr": map[string]any{"enabled": true, "url": radarr.URL, "quality_profile": 4, "root_folder": "/films", "category": "radarr-films", "monitor": "movie"}}, nil); st != 200 {
		t.Fatalf("radarr settings: %d", st)
	}
	c.do("PUT", "/api/v1/admin/secrets", map[string]any{"name": "radarr.apikey", "value": "radarr-key"}, nil)
	var matrix struct {
		Spots []map[string]any `json:"spots"`
	}
	c.do("GET", "/api/v1/spots?q=matrix", nil, &matrix)
	if len(matrix.Spots) != 1 {
		t.Fatalf("matrix spot: %v", matrix.Spots)
	}
	mid := strconv.FormatFloat(matrix.Spots[0]["id"].(float64), 'f', 0, 64)
	var mdl struct {
		Arr map[string]any `json:"arr"`
	}
	if st := c.do("POST", "/api/v1/spots/"+mid+"/download", map[string]any{}, &mdl); st != 200 {
		t.Fatalf("film download: %d", st)
	}
	if mdl.Arr["state"] != "added" || mdl.Arr["app"] != "radarr" || len(radarrAdds) != 1 || sabCats[len(sabCats)-1] != "radarr-films" {
		t.Fatalf("radarr: %v, posts %d, category %q", mdl.Arr, len(radarrAdds), sabCats[len(sabCats)-1])
	}
	if radarrAdds[0]["addOptions"].(map[string]any)["searchForMovie"] != false {
		t.Fatal("Radarr was asked to search")
	}
	// A film without IMDb link and without year: nothing is sent yet, the
	// user gets Radarr's suggestions and picks one.
	var blender struct {
		Spots []map[string]any `json:"spots"`
	}
	c.do("GET", "/api/v1/spots?q=blender", nil, &blender)
	bid := strconv.FormatFloat(blender.Spots[0]["id"].(float64), 'f', 0, 64)
	adds := sabAdds
	var choose struct {
		Choose bool           `json:"choose"`
		Names  []string       `json:"names"`
		Arr    map[string]any `json:"arr"`
	}
	if st := c.do("POST", "/api/v1/spots/"+bid+"/download", map[string]any{"arr_choose": true}, &choose); st != 200 || !choose.Choose || sabAdds != adds || len(choose.Arr["candidates"].([]any)) != 2 || choose.Names[0] != "Blender" {
		t.Fatalf("choose: %d %+v (sent %d)", st, choose, sabAdds-adds)
	}
	if st := c.do("POST", "/api/v1/spots/"+bid+"/download", map[string]any{"arr_pick": 55}, &mdl); st != 200 || mdl.Arr["state"] != "added" || sabAdds != adds+1 || sabCats[len(sabCats)-1] != "radarr-films" {
		t.Fatalf("pick: %v, category %q", mdl.Arr, sabCats[len(sabCats)-1])
	}
	var found struct {
		Candidates []map[string]any `json:"candidates"`
	}
	if st := c.do("GET", "/api/v1/arr/search?app=radarr&term=Blender", nil, &found); st != 200 || len(found.Candidates) != 2 || found.Candidates[0]["title"] != "Blender" {
		t.Fatalf("search: %d %v", st, found)
	}
	// Without arr_choose (older callers) the download goes out as before.
	if st := c.do("POST", "/api/v1/spots/"+bid+"/download", map[string]any{}, &mdl); st != 200 || mdl.Arr["state"] != "no_match" || sabAdds != adds+2 {
		t.Fatalf("no choose: %v", mdl.Arr)
	}

	// Switched off for one download: no Radarr, the normal category.
	if st := c.do("POST", "/api/v1/spots/"+mid+"/download", map[string]any{"arr": false}, &mdl); st != 200 || mdl.Arr != nil || len(radarrAdds) != 2 || sabCats[len(sabCats)-1] == "radarr-films" {
		t.Fatalf("arr off: %v, category %q", mdl.Arr, sabCats[len(sabCats)-1])
	}

	// A stored key only goes to the address it was saved for: testing
	// another address does not send it, and changing the address removes it.
	var sentKey string
	thief := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sentKey = r.Header.Get("X-Api-Key")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer thief.Close()
	c.do("POST", "/api/v1/admin/test/arr", map[string]any{"app": "radarr", "url": thief.URL}, nil)
	if sentKey != "" {
		t.Fatalf("stored Radarr key sent to another address: %q", sentKey)
	}
	if st := c.do("PUT", "/api/v1/admin/settings", map[string]any{"radarr": map[string]any{"enabled": true, "url": thief.URL, "quality_profile": 4, "root_folder": "/films", "category": "radarr-films", "monitor": "movie"}}, nil); st != 200 {
		t.Fatalf("radarr address change: %d", st)
	}
	var sec struct {
		Secrets map[string]bool `json:"secrets"`
	}
	c.do("GET", "/api/v1/admin/settings", nil, &sec)
	if sec.Secrets["radarr.apikey"] {
		t.Fatal("Radarr key kept after the address changed")
	}

	// Posting a comment goes to Usenet and shows up right away.
	if st := c.do("POST", "/api/v1/spots/"+strconv.FormatInt(id, 10)+"/comments", map[string]any{"body": "Werkt prima!", "rating": 8}, &e); st != 200 {
		t.Fatalf("comment: %d %v", st, e)
	}
	if len(news.Posted) != 1 || !spotnet.HashcashOK(strings.Trim(news.Posted[0].MessageID, "<>")) {
		t.Fatal("comment not posted with hashcash")
	}
	var cm struct {
		Comments []map[string]any `json:"comments"`
	}
	c.do("GET", "/api/v1/spots/"+strconv.FormatInt(id, 10)+"/comments", nil, &cm)
	if len(cm.Comments) != 1 || cm.Comments[0]["own"] != true {
		t.Fatalf("comments %v", cm)
	}

	// Saved search with new-count.
	var ss map[string]any
	c.do("POST", "/api/v1/searches", map[string]any{"name": "Spangas", "query": "spangas", "params": map[string]any{}}, &ss)
	var searches struct {
		Searches []map[string]any `json:"searches"`
	}
	c.do("GET", "/api/v1/searches", nil, &searches)
	if len(searches.Searches) != 1 || searches.Searches[0]["new_count"].(float64) != 0 {
		t.Fatalf("saved %v", searches)
	}

	// Users: a read-only user via an invitation link.
	var created map[string]any
	c.do("POST", "/api/v1/admin/users", map[string]any{"username": "gast", "display_name": "Gast", "role": "readonly", "perms": map[string]any{}}, &created)
	link, _ := created["link"].(string)
	if !strings.Contains(link, "/link/") {
		t.Fatalf("no link: %v", created)
	}
	token := link[strings.LastIndex(link, "/")+1:]
	g := newClient(t, ts.URL)
	var gl struct {
		CSRF string `json:"csrf"`
	}
	if st := g.do("POST", "/api/v1/auth/link/"+url.PathEscape(token), map[string]any{"password": "gast wachtwoord 1"}, &gl); st != 200 {
		t.Fatalf("link: %d", st)
	}
	g.csrf = gl.CSRF
	if st := g.do("POST", "/api/v1/spots/"+strconv.FormatInt(id, 10)+"/download", map[string]any{}, &e); st != 403 {
		t.Fatalf("readonly download: %d", st)
	}
	if st := g.do("GET", "/api/v1/admin/settings", nil, &e); st != 403 {
		t.Fatalf("readonly admin: %d", st)
	}
	g.do("GET", "/api/v1/spots?types=0z3", nil, &list)
	if list.Total != 0 {
		t.Fatal("readonly user sees erotica without permission")
	}

	// Login limit.
	h := newClient(t, ts.URL)
	for i := 0; i < 5; i++ {
		h.do("POST", "/api/v1/auth/login", map[string]any{"username": "gast", "password": "fout fout fout"}, &e)
	}
	if e.Error.Code != "login_blocked" {
		t.Fatalf("not blocked after 5 failures: %v", e)
	}

	// Newznab with an API key.
	var key struct {
		APIKey string `json:"api_key"`
	}
	c.do("POST", "/api/v1/me/apikey", nil, &key)
	resp, err := http.Get(ts.URL + "/api?t=search&q=blender&apikey=" + key.APIKey)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), "<item>") || !strings.Contains(string(b), "Blender") {
		t.Fatalf("newznab: %s", b)
	}
	var arr map[string]any
	c.do("POST", "/api/v1/arr/test", map[string]any{"params": map[string]any{"t": "caps"}}, &arr)
	if !strings.Contains(arr["body"].(string), "<caps>") {
		t.Fatalf("arr test %v", arr)
	}

	// Live updates arrive over SSE (the last retrieve state is replayed).
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/events", nil)
	ctxEv, cancelEv := context.WithTimeout(ctx, 10*time.Second)
	defer cancelEv()
	evResp, err := c.http.Do(req.WithContext(ctxEv))
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4096)
	got := ""
	for !strings.Contains(got, "event: retrieve") {
		n, err := evResp.Body.Read(buf)
		if err != nil {
			t.Fatalf("events: %v (got %q)", err, got)
		}
		got += string(buf[:n])
	}
	evResp.Body.Close()

	// Logout ends the session.
	c.do("POST", "/api/v1/auth/logout", nil, nil)
	if st := c.do("GET", "/api/v1/me", nil, &e); st != 401 {
		t.Fatalf("after logout: %d", st)
	}
}

func TestBackupKeepsAtMostBackupKeep(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := New(ctx, Options{DataDir: dir, SecretPath: dir + "/none", Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Shutdown(ctx)
	if _, err := a.Settings.Update(ctx, func(s *settings.App) error { s.BackupKeep = 2; return nil }); err != nil {
		t.Fatal(err)
	}
	bdir := filepath.Join(dir, "backups")
	_ = os.MkdirAll(bdir, 0o750)
	for _, n := range []string{"spotpp-2026-01-01-000000.db", "spotpp-2026-01-02-000000.db", "spotpp-before-migration-1.db"} {
		_ = os.WriteFile(filepath.Join(bdir, n), []byte("x"), 0o600)
	}
	path, err := a.backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(bdir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	want := []string{"spotpp-2026-01-02-000000.db", filepath.Base(path), "spotpp-before-migration-1.db"}
	sort.Strings(want)
	sort.Strings(names)
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("backups: %v, want %v", names, want)
	}
}
