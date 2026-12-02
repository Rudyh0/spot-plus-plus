package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
)

// bulk inserts n spots spread over many posters and a few categories.
func bulk(t *testing.T, s *Store, n int) {
	t.Helper()
	ctx := context.Background()
	for start := 0; start < n; start += 5000 {
		var hs []*spotnet.Header
		for i := start; i < start+5000 && i < n; i++ {
			z := []string{"z0", "z1", "z2", "z3"}[i%4]
			h := hdr(fmt.Sprintf("Titel %d", i), fmt.Sprintf("poster%d", i%3000), "tag", i%4, z, "a9", 1, time.Duration(i)*time.Minute)
			h.MessageID = fmt.Sprintf("bulk%d@spot.net", i)
			hs = append(hs, h)
		}
		if err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
			_, err := s.InsertHeaders(ctx, tx, hs, ImportOptions{ImportAdult: true})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func explain(t *testing.T, s *Store, q string, args []any) string {
	t.Helper()
	rows, err := s.DB.R.Query("EXPLAIN QUERY PLAN "+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a, b, c int
		var d string
		_ = rows.Scan(&a, &b, &c, &d)
		out = append(out, d)
	}
	return strings.Join(out, " | ")
}

func TestPlansWithoutStatistics(t *testing.T) {
	s := newStore(t)
	bulk(t, s, 30000)
	cases := map[string]ListParams{
		"poster":   {Poster: "poster17", Limit: 6, Sort: "date", Adult: AdultExclude},
		"latest":   {Limit: 9, Sort: "date", UserID: 1, NewSince: 1, SpamThreshold: 5, Adult: AdultExclude},
		"category": {Limit: 50, Sort: "date", Types: []string{"0z1"}, UserID: 1, Adult: AdultExclude},
		"subcat":   {Limit: 50, Sort: "date", Types: []string{"0z1"}, Subcats: []string{"a9"}, UserID: 1, Adult: AdultExclude, Count: true},
		"search":   {Query: "titel 17", Limit: 50, UserID: 1, Adult: AdultExclude, Count: true},
		"browse":   {Limit: 50, UserID: 1, Adult: AdultExclude, Count: true},
	}
	for name, p := range cases {
		var q string
		var args []any
		queryHook = func(sq string, a []any) { q, args = sq, a }
		start := time.Now()
		if _, err := s.List(context.Background(), p); err != nil {
			t.Fatal(name, err)
		}
		queryHook = nil
		t.Logf("%-9s %6s  %s", name, time.Since(start).Round(time.Millisecond), explain(t, s, q, args))
	}
}
