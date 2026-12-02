package db

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// The writer never checkpoints itself; the background checkpointer does, and
// the WAL file shrinks back after it.
func TestCheckpointsOffTheWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	d, err := Open(path, "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var auto int
	if err := d.W.QueryRow(`PRAGMA wal_autocheckpoint`).Scan(&auto); err != nil || auto != 0 {
		t.Fatalf("writer wal_autocheckpoint = %d (%v), want 0", auto, err)
	}
	ctx := context.Background()
	big := strings.Repeat("x", 4000)
	for i := 0; i < 3000; i++ {
		if _, err := d.W.Exec(`INSERT INTO settings(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, fmt.Sprintf("k%d", i%500), big); err != nil {
			t.Fatal(err)
		}
	}
	logFrames, copied, err := d.Checkpoint(ctx)
	if err != nil || logFrames == 0 || copied != logFrames {
		t.Fatalf("checkpoint: %d of %d frames (%v)", copied, logFrames, err)
	}
	// The next write starts the WAL over and the size limit truncates it.
	if _, err := d.W.Exec(`INSERT INTO settings(key, value) VALUES ('x', 'y') ON CONFLICT(key) DO UPDATE SET value = excluded.value`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Checkpoint(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() > 64<<20 {
		t.Fatalf("WAL still %d bytes", st.Size())
	}
}

func TestLaterCoalescesAndCloseWaits(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "t.db"), "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	tx, err := d.W.Begin() // the writer is busy
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	d.Later("k", `INSERT INTO settings(key, value) VALUES ('a', '1')`)
	d.Later("k", `INSERT INTO settings(key, value) VALUES ('b', '1')`) // skipped: same key in flight
	if time.Since(start) > 100*time.Millisecond {
		t.Fatal("Later waited for the writer")
	}
	_ = tx.Rollback()
	d.Wait()
	var n int
	_ = d.R.QueryRow(`SELECT count(*) FROM settings WHERE key IN ('a', 'b')`).Scan(&n)
	if n != 1 {
		t.Fatalf("rows written: %d, want 1", n)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}

// A backup reads on a connection of its own, so it does not wait for (or
// hold) the writer.
func TestBackupNextToWriter(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "t.db"), "", quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	tx, err := d.W.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO settings(key, value) VALUES ('busy', '1')`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dst := filepath.Join(t.TempDir(), "b.db")
	if err := d.Backup(ctx, dst); err != nil {
		t.Fatalf("backup while the writer is busy: %v", err)
	}
	if st, err := os.Stat(dst); err != nil || st.Size() == 0 {
		t.Fatalf("backup file: %v", err)
	}
}

// moveFile copies when the destination is on another file system (a NAS
// share) and leaves no partial file behind.
func TestMoveFileAcrossFileSystems(t *testing.T) {
	shm, err := os.MkdirTemp("/dev/shm", "spotpp-test")
	if err != nil {
		t.Skip("no /dev/shm")
	}
	defer os.RemoveAll(shm)
	src := filepath.Join(shm, "a.db")
	if err := os.WriteFile(src, []byte(strings.Repeat("data", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "b.db")
	if err := moveFile(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dst); err != nil || len(b) != 4000 {
		t.Fatalf("copy: %d bytes, %v", len(b), err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("source not removed")
	}
	if _, err := os.Stat(dst + ".partial"); !os.IsNotExist(err) {
		t.Fatal("partial file left")
	}
}
