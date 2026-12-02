// Package db opens the SQLite database and runs the migrations.
//
// There is one writer connection (SQLite allows one writer at a time; the
// retrieve worker writes in batches) and a pool of read-only connections, so
// searches never wait for an import. WAL mode lets both run at the same time.
package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	sqlite3 "github.com/mattn/go-sqlite3"
)

// writerDriver opens the writer connection without automatic checkpoints:
// SQLite would run them on the writing connection right after a commit, and
// with a large WAL that holds the writer for many seconds. The checkpointer
// does that work on its own connection instead. journal_size_limit lets the
// WAL file shrink again after a checkpoint.
const writerDriver = "sqlite3_spotpp_writer"

// commonDSN holds the connection options of every connection.
const commonDSN = "_foreign_keys=on&_busy_timeout=15000&_synchronous=NORMAL"

const writerPragmas = `PRAGMA wal_autocheckpoint=0; PRAGMA journal_size_limit=67108864;`

func init() {
	sql.Register(writerDriver, &sqlite3.SQLiteDriver{ConnectHook: func(c *sqlite3.SQLiteConn) error {
		_, err := c.Exec(writerPragmas, nil)
		return err
	}})
}

//go:embed migrations/*.sql
var migrations embed.FS

// DB holds the writer and the reader pool.
type DB struct {
	W    *sql.DB // single writer connection
	R    *sql.DB // read-only pool
	Path string

	cp     *sql.DB // connection for checkpoints
	stop   chan struct{}
	done   chan struct{}
	later  sync.Map // keys of background writes in flight
	wg     sync.WaitGroup
	closed sync.Once
}

// Open opens (and creates) the database at path and migrates it to the
// latest schema. Before migrating an existing database it writes a backup to
// backupDir.
func Open(path, backupDir string, log *slog.Logger) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	common := commonDSN
	w, err := openWriter(path)
	if err != nil {
		return nil, err
	}

	d := &DB{W: w, Path: path}
	if err := d.migrate(backupDir, log); err != nil {
		d.W.Close()
		return nil, err
	}

	r, err := sql.Open("sqlite3", "file:"+path+"?_query_only=1&"+common)
	if err != nil {
		w.Close()
		return nil, err
	}
	n := runtime.NumCPU() * 2
	if n < 4 {
		n = 4
	}
	r.SetMaxOpenConns(n)
	r.SetMaxIdleConns(n)
	if _, err := r.Exec(`PRAGMA cache_size=-16000; PRAGMA temp_store=MEMORY; PRAGMA mmap_size=268435456;`); err != nil {
		w.Close()
		r.Close()
		return nil, err
	}
	d.R = r

	cp, err := sql.Open("sqlite3", "file:"+path+"?"+common)
	if err != nil {
		w.Close()
		r.Close()
		return nil, err
	}
	cp.SetMaxOpenConns(1)
	d.cp = cp
	d.stop, d.done = make(chan struct{}), make(chan struct{})
	go d.checkpointer()
	return d, nil
}

// checkpointInterval is how often the WAL is copied into the database.
const checkpointInterval = 2 * time.Second

// checkpointer copies the WAL into the database file in the background. A
// passive checkpoint never blocks the writer or the readers; it copies what
// no reader still needs, and the WAL starts over once all of it is copied.
func (d *DB) checkpointer() {
	defer close(d.done)
	t := time.NewTicker(checkpointInterval)
	defer t.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-t.C:
			_, _, _ = d.Checkpoint(context.Background())
		}
	}
}

// Checkpoint runs a passive checkpoint and returns the frames in the WAL
// and how many of them are in the database file now.
func (d *DB) Checkpoint(ctx context.Context) (logFrames, copied int64, err error) {
	var busy int
	err = d.cp.QueryRowContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`).Scan(&busy, &logFrames, &copied)
	return
}

// Later runs a small write in the background, for bookkeeping a page should
// not wait for (last seen, viewed spots) while a retrieve keeps the writer
// busy. A write for a key that is still in flight is skipped.
func (d *DB) Later(key, query string, args ...any) {
	if _, busy := d.later.LoadOrStore(key, true); busy {
		return
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer d.later.Delete(key)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _ = d.W.ExecContext(ctx, query, args...)
	}()
}

// Wait waits for writes started with Later.
func (d *DB) Wait() { d.wg.Wait() }

// Close closes both pools after an optimize pass.
func (d *DB) Close() error {
	var err error
	d.closed.Do(func() {
		if d.stop != nil {
			close(d.stop)
			<-d.done
		}
		d.Wait()
		_, _ = d.W.Exec(`PRAGMA optimize`)
		var err0 error
		if d.cp != nil {
			_, _ = d.cp.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`) // best effort
			err0 = d.cp.Close()
		}
		err = errors.Join(err0, d.R.Close(), d.W.Close())
	})
	return err
}

// Tx runs fn in a write transaction.
func (d *DB) Tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

type migration struct {
	version int
	name    string
	sql     string
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		name := e.Name()
		v, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			return nil, fmt.Errorf("migration %s: bad name", name)
		}
		b, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: name, sql: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

// Version returns the schema version.
func (d *DB) Version() (int, error) {
	var v int
	err := d.W.QueryRow(`PRAGMA user_version`).Scan(&v)
	return v, err
}

func (d *DB) migrate(backupDir string, log *slog.Logger) error {
	all, err := loadMigrations()
	if err != nil {
		return err
	}
	current, err := d.Version()
	if err != nil {
		return err
	}
	pending := 0
	for _, m := range all {
		if m.version > current {
			pending++
		}
	}
	if pending == 0 {
		return nil
	}
	if current > 0 && backupDir != "" {
		if err := os.MkdirAll(backupDir, 0o750); err != nil {
			return err
		}
		dst := filepath.Join(backupDir, fmt.Sprintf("spotpp-v%d-before-migration-%s.db", current, time.Now().UTC().Format("20060102-150405")))
		log.Info("backing up database before migration", "to", dst)
		if err := d.Backup(context.Background(), dst); err != nil {
			return fmt.Errorf("backup before migration: %w", err)
		}
	}
	// Foreign keys are off while migrating, so a table can be rebuilt
	// (SQLite's twelve-step procedure) without cascading deletes; they are
	// checked afterwards. The pragma has no effect inside a transaction.
	if _, err := d.W.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	for _, m := range all {
		if m.version <= current {
			continue
		}
		log.Info("migrating database", "version", m.version, "file", m.name)
		start := time.Now()
		tx, err := d.W.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %s: %w", m.name, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, m.version)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		log.Info("migration done", "version", m.version, "seconds", int(time.Since(start).Seconds()))
		if strings.HasPrefix(m.sql, "-- spotpp:reopen") {
			// The migration changed a table declaration directly; a new
			// connection reads the schema afresh.
			if err := d.reopenWriter(); err != nil {
				return err
			}
			if _, err := d.W.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
				return err
			}
		}
	}
	rows, err := d.W.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	bad := rows.Next()
	rows.Close()
	if bad {
		return errors.New("migration left rows that break a foreign key")
	}
	_, err = d.W.Exec(`PRAGMA foreign_keys = ON`)
	return err
}

// reopenWriter replaces the writer connection.
func (d *DB) reopenWriter() error {
	w, err := openWriter(d.Path)
	if err != nil {
		return err
	}
	_ = d.W.Close()
	d.W = w
	return nil
}

func openWriter(path string) (*sql.DB, error) {
	w, err := sql.Open(writerDriver, "file:"+path+"?_journal_mode=WAL&_txlock=immediate&"+commonDSN)
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := w.Ping(); err != nil {
		w.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	if _, err := w.Exec(`PRAGMA journal_mode=WAL; PRAGMA cache_size=-32000; PRAGMA temp_store=MEMORY; PRAGMA mmap_size=268435456;`); err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}

// Backup writes a consistent copy of the database to dst.
func (d *DB) Backup(ctx context.Context, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	// SQLite writes the copy next to the database first: the backup folder
	// may be a network share, where SQLite's file locking is unreliable.
	tmp := filepath.Join(filepath.Dir(d.Path), ".backup-"+strconv.FormatInt(time.Now().UnixNano(), 36)+".db")
	defer os.Remove(tmp)
	// A connection of its own: VACUUM INTO only reads, so in WAL mode it
	// runs next to the writer instead of holding it for the whole copy.
	c, err := sql.Open("sqlite3", "file:"+d.Path+"?_busy_timeout=15000")
	if err != nil {
		return err
	}
	c.SetMaxOpenConns(1)
	_, err = c.ExecContext(ctx, `VACUUM INTO ?`, tmp)
	c.Close()
	if err != nil {
		return err
	}
	return moveFile(tmp, dst)
}

// moveFile renames src to dst, or copies it when dst is on another file
// system. The copy is written as dst.partial and renamed when complete.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	part := dst + ".partial"
	out, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(part, dst)
	}
	if err != nil {
		_ = os.Remove(part)
		return err
	}
	return os.Remove(src)
}

// IntegrityCheck runs SQLite's quick check and the FTS integrity checks.
func (d *DB) IntegrityCheck(ctx context.Context) error {
	var res string
	if err := d.R.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return fmt.Errorf("quick_check: %s", res)
	}
	for _, t := range []string{"spots_words", "spots_tri", "comments_words"} {
		if _, err := d.W.ExecContext(ctx, fmt.Sprintf(`INSERT INTO %s(%s) VALUES('integrity-check')`, t, t)); err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
	}
	return nil
}

// Size returns the size in bytes of the database files.
func (d *DB) Size() int64 {
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if st, err := os.Stat(d.Path + suffix); err == nil {
			total += st.Size()
		}
	}
	return total
}
