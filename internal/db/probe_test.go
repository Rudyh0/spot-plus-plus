package db

import (
	"database/sql"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func TestProbe(t *testing.T) {
	d, _ := sql.Open("sqlite3", ":memory:")
	var v string
	if err := d.QueryRow("select sqlite_version()").Scan(&v); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`create virtual table t using fts5(a, tokenize="trigram remove_diacritics 1")`); err != nil {
		t.Fatal(err)
	}
	t.Log(v)
}
