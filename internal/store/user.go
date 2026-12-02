package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// --- Favorites and views ----------------------------------------------------

// SetFavorite adds or removes a favorite.
func (s *Store) SetFavorite(ctx context.Context, userID, spotID int64, on bool) error {
	if on {
		_, err := s.DB.W.ExecContext(ctx, `INSERT INTO favorites(user_id, spot_id, created_at) SELECT ?, id, ? FROM spots WHERE id = ? ON CONFLICT DO NOTHING`, userID, s.Now().Unix(), spotID)
		return err
	}
	_, err := s.DB.W.ExecContext(ctx, `DELETE FROM favorites WHERE user_id = ? AND spot_id = ?`, userID, spotID)
	return err
}

// MarkViewed records that a user opened a spot.
// The write happens in the background, so opening a spot never waits for
// the database writer.
func (s *Store) MarkViewed(ctx context.Context, userID, spotID int64) error {
	s.DB.Later(fmt.Sprintf("view:%d:%d", userID, spotID), `INSERT INTO views(user_id, spot_id, viewed_at) SELECT ?, id, ? FROM spots WHERE id = ?
		ON CONFLICT(user_id, spot_id) DO UPDATE SET viewed_at = excluded.viewed_at`, userID, s.Now().Unix(), spotID)
	return nil
}

// ClearViews removes a user's view history.
func (s *Store) ClearViews(ctx context.Context, userID int64) error {
	_, err := s.DB.W.ExecContext(ctx, `DELETE FROM views WHERE user_id = ?`, userID)
	return err
}

// HistoryItem is a spot with a time (viewed or favorited).
type HistoryItem struct {
	*Spot
	At int64 `json:"at"`
}

// Views returns recently viewed spots.
func (s *Store) Views(ctx context.Context, userID int64, limit, offset int) ([]HistoryItem, error) {
	return s.history(ctx, `SELECT `+spotCols+`, v.viewed_at FROM views v JOIN spots s ON s.id = v.spot_id WHERE v.user_id = ? ORDER BY v.viewed_at DESC LIMIT ? OFFSET ?`, userID, limit, offset)
}

// Favorites returns favorited spots.
func (s *Store) Favorites(ctx context.Context, userID int64, limit, offset int) ([]HistoryItem, error) {
	return s.history(ctx, `SELECT `+spotCols+`, f.created_at FROM favorites f JOIN spots s ON s.id = f.spot_id WHERE f.user_id = ? ORDER BY f.created_at DESC LIMIT ? OFFSET ?`, userID, limit, offset)
}

func (s *Store) history(ctx context.Context, q string, userID int64, limit, offset int) ([]HistoryItem, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.R.QueryContext(ctx, q, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryItem{}
	for rows.Next() {
		var at int64
		sp, err := scanSpot(rows, &at)
		if err != nil {
			return nil, err
		}
		out = append(out, HistoryItem{Spot: sp, At: at})
	}
	return out, rows.Err()
}

// --- Downloads ----------------------------------------------------------------

// Download is a history entry.
type Download struct {
	ID          int64   `json:"id"`
	SpotID      int64   `json:"spot_id"`
	Title       string  `json:"title"`
	Name        string  `json:"name"`
	Client      string  `json:"client"`
	Category    string  `json:"category"`
	ClientRef   string  `json:"-"`
	Status      string  `json:"status"`
	Progress    float64 `json:"progress"` // 0–100, only meaningful while downloading
	HasProgress bool    `json:"has_progress"`
	Size        int64   `json:"size"`
	Error       string  `json:"error"`
	CreatedAt   int64   `json:"created_at"`
	FinishedAt  int64   `json:"finished_at"`
	UserID      int64   `json:"-"`
}

// AddDownload records a download.
func (s *Store) AddDownload(ctx context.Context, d *Download) error {
	var spot any
	if d.SpotID > 0 {
		spot = d.SpotID
	}
	res, err := s.DB.W.ExecContext(ctx, `INSERT INTO downloads(user_id, spot_id, title, name, client, category, client_ref, status, size, error, created_at, finished_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.UserID, spot, d.Title, d.Name, d.Client, d.Category, d.ClientRef, d.Status, d.Size, d.Error, d.CreatedAt, d.FinishedAt)
	if err != nil {
		return err
	}
	d.ID, _ = res.LastInsertId()
	return nil
}

// UpdateDownload stores a status change from the client.
func (s *Store) UpdateDownload(ctx context.Context, id int64, status string, progress float64, errMsg string, finished int64) error {
	_, err := s.DB.W.ExecContext(ctx, `UPDATE downloads SET status = ?, progress = ?, error = ?, finished_at = ? WHERE id = ?`, status, progress, errMsg, finished, id)
	return err
}

const downloadCols = `id, coalesce(spot_id, 0), title, name, client, category, client_ref, status, progress, size, error, created_at, finished_at, user_id`

func scanDownload(sc interface{ Scan(...any) error }) (*Download, error) {
	d := &Download{}
	err := sc.Scan(&d.ID, &d.SpotID, &d.Title, &d.Name, &d.Client, &d.Category, &d.ClientRef, &d.Status, &d.Progress, &d.Size, &d.Error, &d.CreatedAt, &d.FinishedAt, &d.UserID)
	d.HasProgress = d.Status == "downloading"
	return d, err
}

// Downloads lists a user's downloads, newest first.
func (s *Store) Downloads(ctx context.Context, userID int64, limit, offset int) ([]*Download, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.R.QueryContext(ctx, `SELECT `+downloadCols+` FROM downloads WHERE user_id = ? ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Download{}
	for rows.Next() {
		d, err := scanDownload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// OpenDownloads returns downloads that are not finished (all users).
func (s *Store) OpenDownloads(ctx context.Context) ([]*Download, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT `+downloadCols+` FROM downloads WHERE status IN ('queued', 'downloading', 'postprocessing') AND client_ref <> '' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Download{}
	for rows.Next() {
		d, err := scanDownload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDownload removes one entry of a user (0 = all of the user's entries).
func (s *Store) DeleteDownload(ctx context.Context, userID, id int64) error {
	if id == 0 {
		_, err := s.DB.W.ExecContext(ctx, `DELETE FROM downloads WHERE user_id = ?`, userID)
		return err
	}
	_, err := s.DB.W.ExecContext(ctx, `DELETE FROM downloads WHERE user_id = ? AND id = ?`, userID, id)
	return err
}

// --- Saved searches -------------------------------------------------------------

// SavedParams are the stored options of a saved search.
type SavedParams struct {
	Fields   []string `json:"fields,omitempty"`
	Types    []string `json:"types,omitempty"`
	Subcats  []string `json:"subcats,omitempty"`
	MinSize  int64    `json:"min_size,omitempty"`
	MaxSize  int64    `json:"max_size,omitempty"`
	MaxAge   int      `json:"max_age_days,omitempty"`
	Sort     string   `json:"sort,omitempty"`
	Verified bool     `json:"verified,omitempty"`
}

// SavedSearch is a stored search.
type SavedSearch struct {
	ID        int64       `json:"id"`
	Name      string      `json:"name"`
	Query     string      `json:"query"`
	Params    SavedParams `json:"params"`
	LastSeen  int64       `json:"-"`
	LastRun   int64       `json:"last_run"`
	CreatedAt int64       `json:"created_at"`
	Position  int         `json:"position"`
	NewCount  int64       `json:"new_count"`
}

// SavedSearches lists a user's saved searches.
func (s *Store) SavedSearches(ctx context.Context, userID int64) ([]*SavedSearch, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT id, name, query, params, last_seen, last_run, created_at, position FROM saved_searches WHERE user_id = ? ORDER BY position, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SavedSearch{}
	for rows.Next() {
		ss := &SavedSearch{}
		var params string
		if err := rows.Scan(&ss.ID, &ss.Name, &ss.Query, &params, &ss.LastSeen, &ss.LastRun, &ss.CreatedAt, &ss.Position); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(params), &ss.Params)
		out = append(out, ss)
	}
	return out, rows.Err()
}

// SavedSearch returns one saved search of a user.
func (s *Store) SavedSearch(ctx context.Context, userID, id int64) (*SavedSearch, error) {
	all, err := s.SavedSearches(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, ss := range all {
		if ss.ID == id {
			return ss, nil
		}
	}
	return nil, ErrNotFound
}

// MaxSpotID returns the highest spot id.
func (s *Store) MaxSpotID(ctx context.Context) int64 {
	var id sql.NullInt64
	_ = s.DB.R.QueryRowContext(ctx, `SELECT max(id) FROM spots`).Scan(&id)
	return id.Int64
}

// SaveSearch creates or updates a saved search. New searches start with
// nothing "new".
func (s *Store) SaveSearch(ctx context.Context, userID int64, ss *SavedSearch) error {
	ss.Name = strings.TrimSpace(ss.Name)
	if ss.Name == "" {
		return errors.New("name required")
	}
	pb, _ := json.Marshal(ss.Params)
	if ss.ID == 0 {
		now := s.Now().Unix()
		res, err := s.DB.W.ExecContext(ctx, `INSERT INTO saved_searches(user_id, name, query, params, last_seen, last_run, created_at, position)
			VALUES (?, ?, ?, ?, ?, ?, ?, coalesce((SELECT max(position) + 1 FROM saved_searches WHERE user_id = ?), 0))`,
			userID, ss.Name, ss.Query, string(pb), s.MaxSpotID(ctx), now, now, userID)
		if err != nil {
			return err
		}
		ss.ID, _ = res.LastInsertId()
		return nil
	}
	res, err := s.DB.W.ExecContext(ctx, `UPDATE saved_searches SET name = ?, query = ?, params = ? WHERE id = ? AND user_id = ?`, ss.Name, ss.Query, string(pb), ss.ID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteSearch removes a saved search.
func (s *Store) DeleteSearch(ctx context.Context, userID, id int64) error {
	_, err := s.DB.W.ExecContext(ctx, `DELETE FROM saved_searches WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// ReorderSearches sets the order of a user's saved searches.
func (s *Store) ReorderSearches(ctx context.Context, userID int64, ids []int64) error {
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE saved_searches SET position = ? WHERE id = ? AND user_id = ?`, i, id, userID); err != nil {
				return err
			}
		}
		return nil
	})
}

// MarkSearchSeen resets the "new" count of a saved search.
func (s *Store) MarkSearchSeen(ctx context.Context, userID, id int64) error {
	_, err := s.DB.W.ExecContext(ctx, `UPDATE saved_searches SET last_seen = ?, last_run = ? WHERE id = ? AND user_id = ?`, s.MaxSpotID(ctx), s.Now().Unix(), id, userID)
	return err
}

// ListParamsFor turns a saved search into list parameters.
func (ss *SavedSearch) ListParamsFor(now time.Time) ListParams {
	p := ListParams{Query: ss.Query, Fields: ss.Params.Fields, Types: ss.Params.Types, Subcats: ss.Params.Subcats,
		MinSize: ss.Params.MinSize, MaxSize: ss.Params.MaxSize, Sort: ss.Params.Sort, OnlyVerified: ss.Params.Verified}
	if ss.Params.MaxAge > 0 {
		p.Since = now.Add(-time.Duration(ss.Params.MaxAge) * 24 * time.Hour).Unix()
	}
	return p
}

// --- Statistics -------------------------------------------------------------------

// TypeCount is the number of spots of one type.
type TypeCount struct {
	Type  string `json:"type"`
	Count int64  `json:"count"`
	New   int64  `json:"new"`
}

// Stats are the counts for the overview.
type Stats struct {
	Spots    int64       `json:"spots"`
	Types    []TypeCount `json:"types"`
	Newest   int64       `json:"newest"` // stamp of the newest spot
	Oldest   int64       `json:"oldest"` // stamp of the oldest spot
	Comments int64       `json:"comments"`
}

type statsCache struct {
	sync.Mutex
	at      time.Time
	v       *Stats
	running chan struct{} // closed when the running computation ends
}

// statsTTL is how long counts are fresh. Older counts are still returned at
// once while new ones are computed in the background, because counting
// millions of spots during a retrieve can take a minute.
const statsTTL = 30 * time.Second

// Stats counts spots per type. Only the very first call waits for the
// counts; later calls get the last counts and refresh them in the
// background when they are older than statsTTL. The counts of new spots are
// per user and computed by NewCounts.
func (s *Store) Stats(ctx context.Context) (*Stats, error) {
	s.stats.Lock()
	v, fresh := s.stats.v, time.Since(s.stats.at) < statsTTL
	done := s.stats.running
	if done == nil && (v == nil || !fresh) {
		done = make(chan struct{})
		s.stats.running = done
		go s.refreshStats(done)
	}
	s.stats.Unlock()
	if v != nil {
		return v, nil
	}
	select {
	case <-done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	s.stats.Lock()
	v = s.stats.v
	s.stats.Unlock()
	if v == nil {
		return nil, errors.New("spot counts are not available")
	}
	return v, nil
}

// WarmStats computes the counts in the background, so the first page does
// not wait for them.
func (s *Store) WarmStats() {
	s.stats.Lock()
	defer s.stats.Unlock()
	if s.stats.running == nil && s.stats.v == nil {
		s.stats.running = make(chan struct{})
		go s.refreshStats(s.stats.running)
	}
}

func (s *Store) refreshStats(done chan struct{}) {
	base := s.Base
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, 10*time.Minute)
	defer cancel()
	st, err := s.computeStats(ctx)
	s.stats.Lock()
	if err == nil {
		s.stats.v, s.stats.at = st, time.Now()
	}
	s.stats.running = nil
	s.stats.Unlock()
	close(done)
}

func (s *Store) computeStats(ctx context.Context) (*Stats, error) {
	st := &Stats{Types: []TypeCount{}}
	rows, err := s.DB.R.QueryContext(ctx, `SELECT category, subcat_z, count(*) FROM spots GROUP BY category, subcat_z`)
	if err != nil {
		return nil, err
	}
	agg := map[string]int64{}
	for rows.Next() {
		var cat int
		var z string
		var n int64
		if err := rows.Scan(&cat, &z, &n); err != nil {
			rows.Close()
			return nil, err
		}
		k := typeKey(cat, z)
		agg[k] += n
		st.Spots += n
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for k, n := range agg {
		st.Types = append(st.Types, TypeCount{Type: k, Count: n})
	}
	var newest, oldest sql.NullInt64
	_ = s.DB.R.QueryRowContext(ctx, `SELECT max(stamp), min(stamp) FROM spots`).Scan(&newest, &oldest)
	st.Newest, st.Oldest = newest.Int64, oldest.Int64
	if err := s.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM comments`).Scan(&st.Comments); err != nil {
		return nil, err
	}
	return st, nil
}

// InvalidateStats marks the counts as outdated (after a retrieve block);
// the next call refreshes them in the background.
func (s *Store) InvalidateStats() {
	s.stats.Lock()
	s.stats.at = time.Time{}
	s.stats.Unlock()
}

// NewCounts counts spots added after since, per type. New spots were
// posted at most newGrace before since, so the date index limits the work
// to recent spots; during a first retrieve nearly every spot was added after
// the last visit, and the added_at index would visit them all.
func (s *Store) NewCounts(ctx context.Context, since int64) (map[string]int64, int64, error) {
	out := map[string]int64{}
	var total int64
	rows, err := s.DB.R.QueryContext(ctx, `SELECT category, subcat_z, count(*) FROM spots INDEXED BY spots_stamp WHERE stamp > ? AND added_at > ? GROUP BY category, subcat_z`, since-newGrace, since)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var cat int
		var z string
		var n int64
		if err := rows.Scan(&cat, &z, &n); err != nil {
			return nil, 0, err
		}
		out[typeKey(cat, z)] += n
		total += n
	}
	return out, total, rows.Err()
}
