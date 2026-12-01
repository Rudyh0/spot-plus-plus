package db

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestOpenMigratesAndReopens(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spotpp.db")
	d, err := Open(path, filepath.Join(dir, "backups"), quiet())
	if err != nil {
		t.Fatal(err)
	}
	v, err := d.Version()
	if err != nil || v < 1 {
		t.Fatalf("version = %d, %v", v, err)
	}
	// FTS triggers keep the indexes in sync.
	if _, err := d.W.Exec(`INSERT INTO spots(message_id, title, poster, category, stamp, added_at) VALUES ('a@spot.net', 'Spangas Seizoen één', 'Teemong', 0, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.R.QueryRow(`SELECT count(*) FROM spots_tri WHERE spots_tri MATCH '"pangas"'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("trigram match = %d, %v", n, err)
	}
	if err := d.R.QueryRow(`SELECT count(*) FROM spots_words WHERE spots_words MATCH 'een'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("diacritics-insensitive word match = %d, %v", n, err)
	}
	if _, err := d.W.Exec(`UPDATE spots SET title = 'Iets anders' WHERE message_id = 'a@spot.net'`); err != nil {
		t.Fatal(err)
	}
	if err := d.R.QueryRow(`SELECT count(*) FROM spots_tri WHERE spots_tri MATCH '"pangas"'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("after update = %d, %v", n, err)
	}
	if err := d.IntegrityCheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	d2, err := Open(path, filepath.Join(dir, "backups"), quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	if err := d2.R.QueryRow(`SELECT count(*) FROM spots`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("reopen count = %d, %v", n, err)
	}
	// The reader pool must refuse writes.
	if _, err := d2.R.Exec(`DELETE FROM spots`); err == nil {
		t.Fatal("reader accepted a write")
	}
}

func TestBackup(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(filepath.Join(dir, "spotpp.db"), "", quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	dst := filepath.Join(dir, "b", "copy.db")
	if err := d.Backup(context.Background(), dst); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(dst); err != nil || st.Size() == 0 {
		t.Fatalf("backup missing: %v", err)
	}
}
