package db

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBigMigration(t *testing.T) {
	if os.Getenv("SPOTPP_BIG") == "" {
		t.Skip("set SPOTPP_BIG=1")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "spotpp.db")
	c := openAtVersion1(t, path)
	start := time.Now()
	if _, err := c.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300000)
		INSERT INTO spots(id, message_id, title, tag, poster, category, subcat_z, stamp, added_at, description, website, image, nzb, report_count, newznab_cat, full_state)
		SELECT i, 'm' || i || '@spot.net', 'Film titel ' || i, 'tag', 'poster' || (i % 3000), i % 4, 'z' || (i % 4), 1000000 + i, 2000000 + i,
		  '<p>' || hex(randomblob(1500)) || '</p>', 'https://example.com/' || i, '{"segments":["i' || i || '@spot.net"],"w":1,"h":1}',
		  '["n' || i || '@spot.net"]', i % 5, 2040, 1 FROM n`); err != nil {
		t.Fatal(err)
	}
	t.Logf("filled in %s", time.Since(start).Round(time.Second))
	q := `SELECT count(*) FROM spots WHERE report_count < 3 AND adult = 0`
	var cnt int64
	start = time.Now()
	_ = c.QueryRow(q).Scan(&cnt)
	t.Logf("v1 count with filter: %d in %s", cnt, time.Since(start).Round(time.Millisecond))
	c.Close()
	st, _ := os.Stat(path)
	t.Logf("v1 size %d MB", st.Size()>>20)

	start = time.Now()
	d, err := Open(path, "", quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	t.Logf("migration took %s", time.Since(start).Round(time.Second))
	start = time.Now()
	_ = d.R.QueryRow(q).Scan(&cnt)
	t.Logf("v2 count with filter: %d in %s", cnt, time.Since(start).Round(time.Millisecond))
	var pages, psize int64
	_ = d.R.QueryRow(`PRAGMA page_count`).Scan(&pages)
	_ = d.R.QueryRow(`PRAGMA page_size`).Scan(&psize)
	t.Logf("v2 file pages %d MB (old pages are free until VACUUM)", pages*psize>>20)
	ftsCheck(t, d, "big")
}
