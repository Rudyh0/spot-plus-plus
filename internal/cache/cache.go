// Package cache keeps images and NZB files on disk with a size limit
// (least recently used files are removed first).
package cache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/db"
)

// Kinds.
const (
	KindThumb = "image-thumb"
	KindFull  = "image-full"
	KindNZB   = "nzb"
	// KindMissing remembers that a spot has no usable image, so the
	// server is not asked again for a while.
	KindMissing = "image-missing"
)

// Cache is the disk cache.
type Cache struct {
	Dir   string
	DB    *db.DB
	Limit func() int64 // bytes; 0 = no limit

	mu sync.Mutex
}

// ErrMiss means the file is not cached.
var ErrMiss = errors.New("not cached")

func (c *Cache) path(spotID int64, kind string) string {
	ext := ".jpg"
	if kind == KindNZB {
		ext = ".nzb"
	}
	return filepath.Join(c.Dir, kind, fmt.Sprintf("%02x", spotID%256), fmt.Sprintf("%d%s", spotID, ext))
}

// Get returns the cached bytes.
func (c *Cache) Get(ctx context.Context, spotID int64, kind string) ([]byte, error) {
	var path string
	err := c.DB.R.QueryRowContext(ctx, `SELECT path FROM cache_files WHERE spot_id = ? AND kind = ?`, spotID, kind).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMiss
	}
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(c.Dir, path))
	if err != nil {
		_, _ = c.DB.W.ExecContext(ctx, `DELETE FROM cache_files WHERE spot_id = ? AND kind = ?`, spotID, kind)
		return nil, ErrMiss
	}
	_, _ = c.DB.W.ExecContext(ctx, `UPDATE cache_files SET last_used = ? WHERE spot_id = ? AND kind = ? AND last_used < ?`, time.Now().Unix(), spotID, kind, time.Now().Add(-time.Hour).Unix())
	return b, nil
}

// Has reports whether an entry exists (also for KindMissing markers).
func (c *Cache) Has(ctx context.Context, spotID int64, kind string) bool {
	var n int
	_ = c.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM cache_files WHERE spot_id = ? AND kind = ?`, spotID, kind).Scan(&n)
	return n > 0
}

// MarkMissing records that a spot has no image (rechecked after a day).
func (c *Cache) MarkMissing(ctx context.Context, spotID int64) {
	_, _ = c.DB.W.ExecContext(ctx, `INSERT INTO cache_files(spot_id, kind, path, bytes, last_used) VALUES (?, ?, '', 0, ?) ON CONFLICT DO UPDATE SET last_used = excluded.last_used`, spotID, KindMissing, time.Now().Unix())
}

// Missing reports whether a spot was marked as having no image in the last day.
func (c *Cache) Missing(ctx context.Context, spotID int64) bool {
	var at int64
	err := c.DB.R.QueryRowContext(ctx, `SELECT last_used FROM cache_files WHERE spot_id = ? AND kind = ?`, spotID, KindMissing).Scan(&at)
	return err == nil && time.Now().Unix()-at < 86400
}

// Put stores bytes and evicts old files when over the limit.
func (c *Cache) Put(ctx context.Context, spotID int64, kind string, data []byte) error {
	full := c.path(spotID, kind)
	rel, _ := filepath.Rel(c.Dir, full)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		return err
	}
	tmp := full + ".tmp"
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		return err
	}
	if err := os.Rename(tmp, full); err != nil {
		return err
	}
	_, err := c.DB.W.ExecContext(ctx, `INSERT INTO cache_files(spot_id, kind, path, bytes, last_used) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(spot_id, kind) DO UPDATE SET path = excluded.path, bytes = excluded.bytes, last_used = excluded.last_used`, spotID, kind, rel, len(data), time.Now().Unix())
	if err != nil {
		return err
	}
	return c.Evict(ctx)
}

// Size returns the bytes in the cache per kind.
func (c *Cache) Size(ctx context.Context) (map[string]int64, error) {
	rows, err := c.DB.R.QueryContext(ctx, `SELECT kind, coalesce(sum(bytes), 0) FROM cache_files GROUP BY kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var k string
		var n int64
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// Evict removes the least recently used files until the cache fits.
func (c *Cache) Evict(ctx context.Context) error {
	if c.Limit == nil {
		return nil
	}
	limit := c.Limit()
	if limit <= 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var total int64
	if err := c.DB.R.QueryRowContext(ctx, `SELECT coalesce(sum(bytes), 0) FROM cache_files`).Scan(&total); err != nil {
		return err
	}
	if total <= limit {
		return nil
	}
	// Remove down to 90% of the limit, oldest first.
	target := total - limit*9/10
	rows, err := c.DB.R.QueryContext(ctx, `SELECT spot_id, kind, path, bytes FROM cache_files WHERE bytes > 0 ORDER BY last_used LIMIT 5000`)
	if err != nil {
		return err
	}
	type victim struct {
		id    int64
		kind  string
		path  string
		bytes int64
	}
	var vs []victim
	var freed int64
	for rows.Next() && freed < target {
		var v victim
		if rows.Scan(&v.id, &v.kind, &v.path, &v.bytes) == nil {
			vs = append(vs, v)
			freed += v.bytes
		}
	}
	rows.Close()
	for _, v := range vs {
		_ = os.Remove(filepath.Join(c.Dir, v.path))
		if _, err := c.DB.W.ExecContext(ctx, `DELETE FROM cache_files WHERE spot_id = ? AND kind = ?`, v.id, v.kind); err != nil {
			return err
		}
	}
	return nil
}

// Clear removes all cached files of a kind ("" = all).
func (c *Cache) Clear(ctx context.Context, kind string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	kinds := []string{KindThumb, KindFull, KindNZB, KindMissing}
	if kind != "" {
		kinds = []string{kind}
	}
	for _, k := range kinds {
		if err := os.RemoveAll(filepath.Join(c.Dir, k)); err != nil {
			return err
		}
		if _, err := c.DB.W.ExecContext(ctx, `DELETE FROM cache_files WHERE kind = ?`, k); err != nil {
			return err
		}
	}
	return nil
}

// RemoveOrphans deletes cache entries of spots that no longer exist.
func (c *Cache) RemoveOrphans(ctx context.Context) error {
	rows, err := c.DB.R.QueryContext(ctx, `SELECT spot_id, kind, path FROM cache_files WHERE NOT EXISTS (SELECT 1 FROM spots s WHERE s.id = cache_files.spot_id) LIMIT 50000`)
	if err != nil {
		return err
	}
	type e struct {
		id         int64
		kind, path string
	}
	var es []e
	for rows.Next() {
		var x e
		if rows.Scan(&x.id, &x.kind, &x.path) == nil {
			es = append(es, x)
		}
	}
	rows.Close()
	for _, x := range es {
		if x.path != "" {
			_ = os.Remove(filepath.Join(c.Dir, x.path))
		}
		_, _ = c.DB.W.ExecContext(ctx, `DELETE FROM cache_files WHERE spot_id = ? AND kind = ?`, x.id, x.kind)
	}
	return nil
}
