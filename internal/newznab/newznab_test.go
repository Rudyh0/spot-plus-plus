package newznab

import (
	"context"
	"database/sql"
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

func setup(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"), "", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	st := store.New(d)
	a := auth.New(d)
	full, _ := a.Create(ctx, "arr", "", auth.RoleAPI, "", map[string]bool{auth.PermAdult: true})
	key, _ := a.NewAPIKey(ctx, full.ID)
	plain, _ := a.Create(ctx, "arr2", "", auth.RoleAPI, "", nil)
	key2, _ := a.NewAPIKey(ctx, plain.ID)
	now := time.Now().Unix()
	hs := []*spotnet.Header{
		{MessageID: "a1@spot.net", Title: "Spangas S05E03 NL", Poster: "P", Category: 0, Z: "z1", Subcats: spotnet.ParseSubcatString("|a9|c2|z1|"), Size: 1 << 30, Stamp: now - 3600, Verified: true, Filename: "Spangas.S05E03.720p.HDTV.x264"},
		{MessageID: "a2@spot.net", Title: "Blender 2024 2160p", Poster: "P", Category: 0, Z: "z0", Subcats: spotnet.ParseSubcatString("|a15|z0|"), Size: 20 << 30, Stamp: now - 7200, Verified: true},
		{MessageID: "a3@spot.net", Title: "Blender erotisch", Poster: "P", Category: 0, Z: "z3", Subcats: spotnet.ParseSubcatString("|a9|z3|"), Size: 1 << 30, Stamp: now - 7200, Verified: true},
	}
	err = d.Tx(ctx, func(tx *sql.Tx) error {
		_, err := st.InsertHeaders(ctx, tx, hs, store.ImportOptions{ImportAdult: true})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	h := New()
	h.Auth, h.Store, h.Log = a, st, log
	h.BaseURL = func(*http.Request) string { return "http://spotpp.local:8384" }
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, key, key2
}

func fetch(t *testing.T, u string) string {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// parsedItem reads items as a namespace-aware client does.
type parsedItem struct {
	Title string `xml:"title"`
	Link  string `xml:"link"`
	Attrs []attr `xml:"http://www.newznab.com/DTD/2010/feeds/attributes/ attr"`
}

func items(t *testing.T, body string) []parsedItem {
	t.Helper()
	var r struct {
		Channel struct {
			Items []parsedItem `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return r.Channel.Items
}

func TestNewznab(t *testing.T) {
	srv, key, key2 := setup(t)
	caps := fetch(t, srv.URL+"/?t=caps")
	var c xmlCaps
	if err := xml.Unmarshal([]byte(caps), &c); err != nil || c.Limits.Max != 100 || len(c.Categories.Category) == 0 {
		t.Fatalf("caps: %v %s", err, caps)
	}
	if b := fetch(t, srv.URL+"/?t=search&q=x"); !strings.Contains(b, `code="100"`) {
		t.Fatalf("no key: %s", b)
	}
	if b := fetch(t, srv.URL+"/?t=search&q=x&apikey=spp_wrong"); !strings.Contains(b, `code="100"`) {
		t.Fatalf("wrong key: %s", b)
	}
	if b := fetch(t, srv.URL+"/?t=nope&apikey="+key); !strings.Contains(b, `code="202"`) {
		t.Fatalf("no function: %s", b)
	}
	// Strict search over title and release name.
	it := items(t, fetch(t, srv.URL+"/?t=search&q=spangas&apikey="+key))
	if len(it) != 1 || it[0].Title != "Spangas.S05E03.720p.HDTV.x264" {
		t.Fatalf("search: %+v", it)
	}
	// TV search with season and episode, category 5000.
	it = items(t, fetch(t, srv.URL+"/?t=tvsearch&q=spangas&season=5&ep=3&apikey="+key))
	if len(it) != 1 {
		t.Fatalf("tvsearch: %+v", it)
	}
	attrs := map[string]string{}
	for _, a := range it[0].Attrs {
		attrs[a.Name] = a.Value
	}
	if attrs["season"] != "S05" || attrs["episode"] != "E03" || attrs["subs"] != "Dutch" || attrs["category"] == "" {
		t.Fatalf("attrs %v", attrs)
	}
	if it = items(t, fetch(t, srv.URL+"/?t=tvsearch&q=spangas&season=4&apikey="+key)); len(it) != 0 {
		t.Fatal("wrong season matched")
	}
	// Erotica only when asked for and allowed.
	if it = items(t, fetch(t, srv.URL+"/?t=search&q=blender&apikey="+key)); len(it) != 1 {
		t.Fatalf("adult in general search: %d", len(it))
	}
	if it = items(t, fetch(t, srv.URL+"/?t=search&q=blender&cat=2000,6000&apikey="+key)); len(it) != 2 {
		t.Fatalf("adult with cat: %d", len(it))
	}
	if it = items(t, fetch(t, srv.URL+"/?t=search&q=blender&cat=6000&apikey="+key2)); len(it) != 0 {
		t.Fatalf("adult without permission: %d", len(it))
	}
	// Details by guid; JSON output.
	if it = items(t, fetch(t, srv.URL+"/?t=details&id=a2&apikey="+key)); len(it) != 1 || !strings.Contains(it[0].Link, "t=get&id=a2") {
		t.Fatalf("details: %+v", it)
	}
	if b := fetch(t, srv.URL+"/?t=details&id=a3&apikey="+key2); !strings.Contains(b, `code="300"`) {
		t.Fatalf("adult details without permission: %s", b)
	}
	if b := fetch(t, srv.URL+"/?t=search&q=blender&o=json&apikey="+key); !strings.Contains(b, `"channel"`) {
		t.Fatalf("json: %s", b)
	}
	if b := fetch(t, srv.URL+"/?t=search&cat=abc&apikey="+key); !strings.Contains(b, `code="201"`) {
		t.Fatalf("bad cat: %s", b)
	}
}
