package db

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// openAtVersion1 creates a database with only the first migration, as an
// installation of the first version has it.
func openAtVersion1(t *testing.T, path string) *sql.DB {
	t.Helper()
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	c, err := sql.Open("sqlite3", "file:"+path+"?_journal_mode=WAL&"+commonDSN)
	if err != nil {
		t.Fatal(err)
	}
	c.SetMaxOpenConns(1)
	if _, err := c.Exec(all[0].sql); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(`PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}
	return c
}

func ftsCheck(t *testing.T, d *DB, when string) {
	t.Helper()
	for _, tbl := range []string{"spots_words", "spots_tri"} {
		if _, err := d.W.Exec(fmt.Sprintf(`INSERT INTO %s(%s) VALUES('integrity-check')`, tbl, tbl)); err != nil {
			t.Fatalf("%s: %s integrity: %v", when, tbl, err)
		}
	}
}

func one(t *testing.T, c interface {
	QueryRow(string, ...any) *sql.Row
}, q string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := c.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

func TestMigrateSlimSpots(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spotpp.db")
	c := openAtVersion1(t, path)
	if _, err := c.Exec(`INSERT INTO users(id, username, display_name, role, password_hash, perms, created_at, pw_changed_at) VALUES (1, 'rudy', 'Rudy', 'admin', 'x', '{}', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	const n = 300
	for i := 1; i <= n; i++ {
		desc, img, nzb, site := "", "", "", ""
		if i%3 != 0 { // two in three spots have their full text
			desc = fmt.Sprintf("<p>Omschrijving %d met het woord kaasschaaf%d en %s</p>", i, i%7, strings.Repeat("vulling ", 300))
			nzb = `["nzb` + fmt.Sprint(i) + `@spot.net"]`
			site = "https://example.com/" + fmt.Sprint(i)
		}
		if i%2 == 0 {
			img = `{"segments":["img@spot.net"],"w":100,"h":100}`
		}
		if _, err := c.Exec(`INSERT INTO spots(id, message_id, title, tag, poster, category, subcat_z, stamp, added_at, description, website, image, nzb, report_count, newznab_cat, full_state)
			VALUES (?, ?, ?, 'tag', ?, 0, 'z0', ?, ?, ?, ?, ?, ?, ?, 2040, ?)`,
			i, fmt.Sprintf("m%d@spot.net", i), fmt.Sprintf("Film nummer %d", i), fmt.Sprintf("poster%d", i%10), 1000+i, 2000+i, desc, site, img, nzb, i%4, map[bool]int{true: 1, false: 0}[desc != ""]); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Exec(`INSERT INTO spot_subcats(code, spot_id) VALUES ('a9', ?)`, i); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO favorites(user_id, spot_id, created_at) VALUES (1, 5, 1), (1, 6, 1)`,
		`INSERT INTO views(user_id, spot_id, viewed_at) VALUES (1, 7, 1)`,
	} {
		if _, err := c.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	c.Close()

	d, err := Open(path, filepath.Join(dir, "backups"), quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if v, _ := d.Version(); v != 2 {
		t.Fatalf("version %d", v)
	}
	if one(t, d.W, `PRAGMA foreign_keys`) != 1 {
		t.Fatal("foreign keys still off after migrating")
	}
	if got := one(t, d.R, `SELECT count(*) FROM spots`); got != n {
		t.Fatalf("spots: %d", got)
	}
	if got := one(t, d.R, `SELECT count(*) FROM spot_texts WHERE description <> ''`); got != 200 {
		t.Fatalf("texts: %d", got)
	}
	if got := one(t, d.R, `SELECT count(*) FROM spots WHERE has_image = 1`); got != n/2 {
		t.Fatalf("has_image: %d", got)
	}
	if one(t, d.R, `SELECT count(*) FROM favorites`) != 2 || one(t, d.R, `SELECT count(*) FROM views`) != 1 || one(t, d.R, `SELECT count(*) FROM spot_subcats`) != n {
		t.Fatal("rows that refer to spots were lost")
	}
	if one(t, d.R, `SELECT report_count FROM spots WHERE id = 7`) != 3 || one(t, d.R, `SELECT newznab_cat FROM spots WHERE id = 7`) != 2040 {
		t.Fatal("columns not copied")
	}
	ftsCheck(t, d, "after migration")

	match := func(col, term string) int64 {
		return one(t, d.R, `SELECT count(*) FROM spots_words WHERE spots_words MATCH ?`, col+`:"`+term+`"`)
	}
	if got := match("description", "kaasschaaf3"); got == 0 {
		t.Fatal("description search finds nothing after migration")
	}
	if got := match("title", "nummer"); got != n {
		t.Fatalf("title search: %d", got)
	}

	// The triggers keep both indexes in step.
	steps := []string{
		`UPDATE spots SET title = 'Nieuwe titel' WHERE id = 1`,
		`INSERT INTO spots(id, message_id, title, poster, category, subcat_z, stamp, added_at) VALUES (1001, 'new@spot.net', 'Losse spot', 'p', 0, 'z0', 1, 1)`,
		`INSERT INTO spot_texts(id, description) VALUES (1001, '<p>pindakaas</p>')`,
		`INSERT INTO spot_texts(id, description) VALUES (2, '<p>hagelslag</p>') ON CONFLICT(id) DO UPDATE SET description = excluded.description`,
		`DELETE FROM spots WHERE id = 4`,
	}
	for _, q := range steps {
		if _, err := d.W.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		ftsCheck(t, d, q)
	}
	if match("description", "pindakaas") != 1 || match("description", "hagelslag") != 1 || match("title", "nieuwe") != 1 {
		t.Fatal("changes not searchable")
	}
	if one(t, d.R, `SELECT count(*) FROM spot_texts WHERE id = 4`) != 0 {
		t.Fatal("texts of a deleted spot remain")
	}
	if _, err := d.W.Exec(`DELETE FROM spots WHERE id = 5`); err != nil {
		t.Fatal(err)
	}
	if one(t, d.R, `SELECT count(*) FROM favorites WHERE spot_id = 5`) != 0 {
		t.Fatal("foreign key cascade does not work after migrating")
	}
	ftsCheck(t, d, "after cascade")
	// A full rebuild from the view gives the same index.
	if _, err := d.W.Exec(`INSERT INTO spots_words(spots_words) VALUES('rebuild')`); err != nil {
		t.Fatal(err)
	}
	ftsCheck(t, d, "after rebuild")
	if match("description", "hagelslag") != 1 {
		t.Fatal("rebuild lost descriptions")
	}
}
