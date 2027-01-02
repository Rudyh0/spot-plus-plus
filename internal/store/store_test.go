package store

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/search"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"), "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return New(d)
}

var seq int

func hdr(title, poster, tag string, cat int, z string, subcats string, size int64, age time.Duration) *spotnet.Header {
	seq++
	return &spotnet.Header{
		MessageID: "spot" + strings.Repeat("x", seq%5) + string(rune('a'+seq%26)) + time.Now().Format("150405.000000000") + "@spot.net",
		ArticleNr: int64(1000 + seq), Title: title, Poster: poster, Tag: tag, Category: cat, Z: z,
		Subcats: spotnet.ParseSubcatString(subcats), Size: size, Stamp: time.Now().Add(-age).Unix(), Verified: true, SpotterID: "abc",
	}
}

func seed(t *testing.T, s *Store, hs ...*spotnet.Header) {
	t.Helper()
	ctx := context.Background()
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		n, err := s.InsertHeaders(ctx, tx, hs, ImportOptions{ImportAdult: true})
		if err == nil && n != len(hs) {
			t.Errorf("inserted %d of %d", n, len(hs))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func titles(r *ListResult) []string {
	var out []string
	for _, s := range r.Spots {
		out = append(out, s.Title)
	}
	return out
}

func TestStrictSearch(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	spangas := hdr("Spangas Seizoen 5 NL Gesproken", "Teemong", "", 0, "z1", "|a9|d11|z1|", 4<<30, time.Hour)
	other := hdr("Sponge Bob NL", "Spangasfan", "spangas", 0, "z1", "|a9|z1|", 1<<30, 2*time.Hour)
	movie := hdr("Blender 2160p NL subs", "Retro", "", 0, "z0", "|a9|z0|", 20<<30, 3*time.Hour)
	adult := hdr("Spangas parodie", "X", "", 0, "z3", "|a9|z3|", 1<<30, 4*time.Hour)
	seed(t, s, spangas, other, movie, adult)

	// Title only (default): never a spot without "spangas" in the title.
	r, err := s.List(ctx, ListParams{Query: "Spangas", Count: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(r); len(got) != 1 || got[0] != spangas.Title || r.Total != 1 {
		t.Fatalf("title search: %v total %d", got, r.Total)
	}
	// With poster and tag enabled the other spot matches, with a snippet.
	r, _ = s.List(ctx, ListParams{Query: "spangas", Fields: []string{search.FieldTitle, search.FieldPoster, search.FieldTag}})
	if len(r.Spots) != 2 {
		t.Fatalf("poster/tag search: %v", titles(r))
	}
	for _, sp := range r.Spots {
		if sp.Title == other.Title && (sp.Snippet == nil || sp.Snippet.Field != search.FieldPoster) {
			t.Fatalf("snippet: %+v", sp.Snippet)
		}
	}
	// Erotica: hidden by default, included when the caller allows it.
	r, _ = s.List(ctx, ListParams{Query: "spangas", Adult: AdultInclude})
	if len(r.Spots) != 2 {
		t.Fatalf("adult include: %v", titles(r))
	}
	// Substring for 4+ characters, word start for short terms.
	r, _ = s.List(ctx, ListParams{Query: "pangas"})
	if len(r.Spots) != 1 {
		t.Fatalf("substring: %v", titles(r))
	}
	r, _ = s.List(ctx, ListParams{Query: "pan"})
	if len(r.Spots) != 0 {
		t.Fatalf("short term matched inside a word: %v", titles(r))
	}
	r, _ = s.List(ctx, ListParams{Query: "nl"})
	if len(r.Spots) != 3 {
		t.Fatalf("short term: %v", titles(r))
	}
	// AND, NOT, phrase, size.
	r, _ = s.List(ctx, ListParams{Query: "nl -spangas"})
	if len(r.Spots) != 2 {
		t.Fatalf("not: %v", titles(r))
	}
	r, _ = s.List(ctx, ListParams{Query: `"nl gesproken"`})
	if len(r.Spots) != 1 {
		t.Fatalf("phrase: %v", titles(r))
	}
	r, _ = s.List(ctx, ListParams{Query: `nl >10gb`})
	if len(r.Spots) != 1 || r.Spots[0].Title != movie.Title {
		t.Fatalf("size: %v", titles(r))
	}
	// Category filters and subcategories.
	r, _ = s.List(ctx, ListParams{Types: []string{"0z0"}})
	if len(r.Spots) != 1 {
		t.Fatalf("type: %v", titles(r))
	}
	r, _ = s.List(ctx, ListParams{Subcats: []string{"d11"}})
	if len(r.Spots) != 1 {
		t.Fatalf("subcat: %v", titles(r))
	}
	// Spelling suggestion only when there are no results, and only one that works.
	r, _ = s.List(ctx, ListParams{Query: "Blendr"})
	if len(r.Spots) != 0 || r.Suggestion != "blender" {
		t.Fatalf("suggestion %q results %d", r.Suggestion, len(r.Spots))
	}
	r, _ = s.List(ctx, ListParams{Query: "Spangas"})
	if r.Suggestion != "" {
		t.Fatal("suggestion with results")
	}
	// Bad input never reaches FTS raw.
	if _, err := s.List(ctx, ListParams{Query: `"" ) OR * NEAR(`}); err != nil && err != ErrBadQuery {
		t.Fatalf("bad query: %v", err)
	}
	// Sorting.
	r, _ = s.List(ctx, ListParams{Sort: "size"})
	if r.Spots[0].Title != movie.Title {
		t.Fatalf("size sort: %v", titles(r))
	}
}

func TestDescriptionCommentsAndModeration(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	a := hdr("Een film", "P", "", 0, "z0", "|a9|z0|", 1, time.Hour)
	b := hdr("Andere film", "P", "", 0, "z0", "|a9|z0|", 1, time.Hour)
	seed(t, s, a, b)
	id, _ := s.IDByMessageID(ctx, a.MessageID)
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		return s.SetFull(ctx, tx, id, &spotnet.Full{Title: "Een film (2024)", Description: "Met [b]Nederlandse[/b] ondertitels.\nIMDb tt1234567", Website: "https://www.imdb.com/title/tt1234567/"})
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Get(ctx, id, 0, 0)
	if err != nil || d.IMDb != "1234567" || d.FullState != 1 || !strings.Contains(d.Description, "<b>Nederlandse</b>") {
		t.Fatalf("detail %+v %v", d, err)
	}
	r, _ := s.List(ctx, ListParams{Query: "ondertitels"})
	if len(r.Spots) != 0 {
		t.Fatal("description searched by default")
	}
	r, _ = s.List(ctx, ListParams{Query: "ondertitels", Fields: []string{search.FieldTitle, search.FieldDescription}})
	if len(r.Spots) != 1 || r.Spots[0].Snippet == nil || r.Spots[0].Snippet.Field != search.FieldDescription {
		t.Fatalf("description search: %v", titles(r))
	}
	r, _ = s.List(ctx, ListParams{IMDb: "tt1234567"})
	if len(r.Spots) != 1 {
		t.Fatal("imdb filter")
	}

	// Comments: header, body, counts, search.
	ref := spotnet.CommentRef{MessageID: "c1." + b.MessageID, SpotMsgID: b.MessageID, Rating: 8, Stamp: time.Now().Unix()}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		touched, _, err := s.InsertComments(ctx, tx, []spotnet.CommentRef{ref}, []int64{5})
		if err != nil {
			return err
		}
		ids, _, _ := s.PendingComments(ctx, 0, 10)
		_ = ids
		return s.RefreshCommentCounts(ctx, tx, touched)
	})
	if err != nil {
		t.Fatal(err)
	}
	ids, _, _ := s.PendingComments(ctx, 0, 10)
	if len(ids) != 1 {
		t.Fatalf("pending comments %v", ids)
	}
	_ = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		m, err := s.SetCommentBody(ctx, tx, ids[0], spotnet.Comment{Poster: "Kees", Body: "Prima kwaliteit, bedankt!", Rating: -1})
		if err != nil {
			return err
		}
		return s.RefreshCommentCounts(ctx, tx, map[string]bool{m: true})
	})
	bid, _ := s.IDByMessageID(ctx, b.MessageID)
	bd, _ := s.Get(ctx, bid, 0, 0)
	if bd.CommentCount != 1 || bd.Rating != 8 {
		t.Fatalf("counts %d %.1f", bd.CommentCount, bd.Rating)
	}
	r, _ = s.List(ctx, ListParams{Query: "kwaliteit", Fields: []string{search.FieldComments}})
	if len(r.Spots) != 1 || r.Spots[0].Snippet == nil || r.Spots[0].Snippet.Field != search.FieldComments {
		t.Fatalf("comment search %v", titles(r))
	}

	// Moderation removes the spot and keeps it out on a later import.
	_ = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		_, err := s.ApplyModeration(ctx, tx, []ModerationCmd{{Target: b.MessageID, Stamp: time.Now().Unix()}})
		return err
	})
	if _, err := s.IDByMessageID(ctx, b.MessageID); err != ErrNotFound {
		t.Fatal("disposed spot still there")
	}
	_ = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		n, err := s.InsertHeaders(ctx, tx, []*spotnet.Header{b}, ImportOptions{ImportAdult: true})
		if n != 0 {
			t.Error("disposed spot re-imported")
		}
		return err
	})
	if err := s.DB.IntegrityCheck(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestStatsServeLastCountsWhileRefreshing(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	seed(t, s, hdr("Een", "p", "t", 0, "z0", "a9", 1, time.Hour), hdr("Twee", "p", "t", 0, "z0", "a9", 1, time.Hour))
	st, err := s.Stats(ctx) // the first call waits for the counts
	if err != nil || st.Spots != 2 {
		t.Fatalf("first counts: %+v %v", st, err)
	}
	seed(t, s, hdr("Drie", "p", "t", 0, "z0", "a9", 1, time.Hour))
	s.InvalidateStats()
	if st, _ := s.Stats(ctx); st.Spots != 2 {
		t.Fatalf("outdated counts should be returned at once, got %d", st.Spots)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if st, _ := s.Stats(ctx); st.Spots == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("counts were not refreshed in the background")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestNewCountsUsesDateIndex(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	since := time.Now().Add(-30 * time.Minute).Unix()
	// Both added now; only the recently posted one counts as new.
	seed(t, s, hdr("Recent", "p", "t", 0, "z0", "a9", 1, time.Hour), hdr("Oud", "p", "t", 0, "z0", "a9", 1, 72*time.Hour))
	_, total, err := s.NewCounts(ctx, since)
	if err != nil || total != 1 {
		t.Fatalf("new: %d %v", total, err)
	}
	var plan string
	rows, err := s.DB.R.QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT category, subcat_z, count(*) FROM spots INDEXED BY spots_stamp WHERE stamp > ? AND added_at > ? GROUP BY category, subcat_z`, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a, b, c int
		var d string
		_ = rows.Scan(&a, &b, &c, &d)
		plan += d + "; "
	}
	rows.Close()
	if !strings.Contains(plan, "spots_stamp") {
		t.Fatalf("plan: %s", plan)
	}
}

func TestOfferable(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mk := func(title string, age time.Duration) int64 {
		seed(t, s, hdr(title, "P", "", 0, "z0", "a9", 1, age))
		id, err := s.LatestSpotID(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	full := func(id int64) {
		if _, err := s.DB.W.Exec(`UPDATE spots SET full_state = 1 WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.W.Exec(`INSERT INTO spot_texts(id, nzb) VALUES (?, '["x@y"]') ON CONFLICT(id) DO UPDATE SET nzb = excluded.nzb`, id); err != nil {
			t.Fatal(err)
		}
	}
	since := s.Now().Add(-24 * time.Hour).Unix()
	a, old, b, c := mk("Film A", time.Hour), mk("Film oud", 100*24*time.Hour), mk("Film B", time.Hour), mk("Film C", time.Hour)
	full(a)
	full(c)
	// B still waits for its details: C comes after it, so it waits too. The
	// old spot (from filling in history) does not hold anything up.
	got, upto, more, err := s.Offerable(ctx, "z0", 0, since, 10)
	if err != nil || len(got) != 1 || got[0].ID != a || upto != b-1 || more {
		t.Fatalf("with a pending spot: %v upto %d (old %d, b %d) %v %v", got, upto, old, b, more, err)
	}
	full(b)
	got, upto, _, _ = s.Offerable(ctx, "z0", upto, since, 10)
	if len(got) != 2 || upto != c {
		t.Fatalf("after the details came: %d spots, upto %d", len(got), upto)
	}
	if got, _, _, _ := s.Offerable(ctx, "z1", 0, since, 10); len(got) != 0 {
		t.Fatal("film listed as a series")
	}
	if got, upto, more, _ := s.Offerable(ctx, "z0", 0, since, 1); len(got) != 1 || upto != a || !more {
		t.Fatalf("limit: %d %d %v", len(got), upto, more)
	}
	// SQLite uses the ID of a removed newest spot again: the next spot must
	// still be offered.
	if _, err := s.DB.W.Exec(`DELETE FROM spots WHERE id = ?`, c); err != nil {
		t.Fatal(err)
	}
	_, upto, _, _ = s.Offerable(ctx, "z0", c, since, 10)
	d := mk("Film D", time.Hour)
	full(d)
	if got, _, _, _ := s.Offerable(ctx, "z0", upto, since, 10); d != c || len(got) != 1 || got[0].ID != d {
		t.Fatalf("reused ID %d (removed %d): %d spots from %d", d, c, len(got), upto)
	}
	var plan string
	rows, _ := s.DB.R.Query(`EXPLAIN QUERY PLAN SELECT s.id FROM spots s JOIN spot_texts t ON t.id = s.id WHERE s.id > 5 AND s.id <= 9 AND +s.category = 0 AND +s.subcat_z = 'z0' AND s.adult = 0 AND s.full_state = 1 AND +s.stamp >= 1 AND t.nzb <> '' ORDER BY s.id LIMIT 5`)
	for rows.Next() {
		var x, y, z int
		var d string
		_ = rows.Scan(&x, &y, &z, &d)
		plan += d + "\n"
	}
	rows.Close()
	if strings.Contains(plan, "TEMP B-TREE") || strings.Contains(plan, "SCAN") {
		t.Fatalf("plan:\n%s", plan)
	}
}
