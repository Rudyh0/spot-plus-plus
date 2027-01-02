package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
)

// ImportOptions controls what an import keeps.
type ImportOptions struct {
	ImportAdult bool
	MinStamp    int64 // skip spots older than this (retention); 0 = keep all
}

// ModerationCmd is a dispose message seen in the spots group.
type ModerationCmd struct {
	Target    string
	SpotterID string // set for a poster withdrawing their own spot
	Stamp     int64
}

// InsertHeaders adds new spots from overview lines inside tx and returns the
// number inserted. Existing and disposed spots are skipped.
func (s *Store) InsertHeaders(ctx context.Context, tx *sql.Tx, hs []*spotnet.Header, opt ImportOptions) (int, error) {
	if len(hs) == 0 {
		return 0, nil
	}
	ins, err := tx.PrepareContext(ctx, `INSERT INTO spots(message_id, article_nr, title, tag, poster, spotter_id, category, subcat_z, subcats, key_id, size, stamp, verified, adult, filename, newznab_cat, added_at, release_name, imdb, tvdb, tvmaze, season, episode, year, resolution)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		WHERE NOT EXISTS (SELECT 1 FROM disposed WHERE message_id = ?)
		ON CONFLICT(message_id) DO NOTHING`)
	if err != nil {
		return 0, err
	}
	defer ins.Close()
	sub, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO spot_subcats(code, spot_id) VALUES (?, ?)`)
	if err != nil {
		return 0, err
	}
	defer sub.Close()
	now := s.Now().Unix()
	n := 0
	for _, h := range hs {
		adult := spotnet.IsAdult(h.Category, h.Z)
		if adult && !opt.ImportAdult {
			continue
		}
		if opt.MinStamp > 0 && h.Stamp < opt.MinStamp {
			continue
		}
		r := spotnet.Recognize(h.Category, h.Z, h.Subcats, h.Title, h.Tag, h.Filename, "", "")
		res, err := ins.ExecContext(ctx, h.MessageID, h.ArticleNr, h.Title, h.Tag, h.Poster, h.SpotterID, h.Category, h.Z, h.Subcats.String(), h.KeyID, h.Size, h.Stamp,
			boolInt(h.Verified), boolInt(adult), h.Filename, spotnet.NewznabCategory(h.Category, h.Z, h.Subcats), now,
			r.Release, r.IMDb, r.TVDB, r.TVMaze, r.Season, r.Episode, r.Year, r.Resolution, h.MessageID)
		if err != nil {
			return n, err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			continue
		}
		id, _ := res.LastInsertId()
		for _, code := range h.Subcats {
			if _, err := sub.ExecContext(ctx, code, id); err != nil {
				return n, err
			}
		}
		n++
	}
	return n, nil
}

// ApplyModeration removes disposed spots. A poster's own withdrawal must
// come from the same spotter within five days of the spot (Spotweb's rule).
func (s *Store) ApplyModeration(ctx context.Context, tx *sql.Tx, cmds []ModerationCmd) (int, error) {
	removed := 0
	for _, c := range cmds {
		if !spotnet.ValidMessageID(c.Target) {
			continue
		}
		var spotter string
		var stamp int64
		err := tx.QueryRowContext(ctx, `SELECT spotter_id, stamp FROM spots WHERE message_id = ?`, c.Target).Scan(&spotter, &stamp)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return removed, err
		}
		if err == nil && c.SpotterID != "" {
			if spotter != c.SpotterID || c.Stamp-stamp > 432000 {
				continue
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO disposed(message_id, stamp) VALUES (?, ?)`, c.Target, c.Stamp); err != nil {
			return removed, err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM spots WHERE message_id = ?`, c.Target)
		if err != nil {
			return removed, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			removed++
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM comments WHERE spot_msgid = ?`, c.Target); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// PendingFull returns spots that still need their full article, after afterID.
func (s *Store) PendingFull(ctx context.Context, since, afterID int64, limit int) (ids []int64, msgids []string, err error) {
	q, args := `SELECT id, message_id FROM spots WHERE full_state = 0 AND id > ? ORDER BY id LIMIT ?`, []any{afterID, limit}
	if since > 0 {
		// The date index: the recent spots are few, the pending ones may be
		// millions during a backfill.
		q, args = `SELECT id, message_id FROM spots INDEXED BY spots_stamp WHERE stamp >= ? AND full_state = 0 AND id > ? ORDER BY id LIMIT ?`, []any{since, afterID, limit}
	}
	rows, err := s.DB.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var m string
		if err := rows.Scan(&id, &m); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		msgids = append(msgids, m)
	}
	return ids, msgids, rows.Err()
}

// CountPendingFull returns how many spots wait for their full article.
func (s *Store) CountPendingFull(ctx context.Context, since int64) (int64, error) {
	var n int64
	q, args := `SELECT count(*) FROM spots WHERE full_state = 0`, []any{}
	if since > 0 {
		q, args = `SELECT count(*) FROM spots INDEXED BY spots_stamp WHERE stamp >= ? AND full_state = 0`, []any{since}
	}
	err := s.DB.R.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

// FullCounts returns the number of spots and of those still waiting for
// the full spot. Both use an index; there is no table scan.
func (s *Store) FullCounts(ctx context.Context) (all, pending int64, err error) {
	if err = s.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM spots`).Scan(&all); err != nil {
		return
	}
	err = s.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM spots WHERE full_state = 0`).Scan(&pending)
	return
}

// CommentCounts returns the number of comments and of those whose text has
// not been fetched (also of unknown spots). Both use an index.
func (s *Store) CommentCounts(ctx context.Context) (all, pending int64, err error) {
	if err = s.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM comments`).Scan(&all); err != nil {
		return
	}
	err = s.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM comments WHERE full_state = 0`).Scan(&pending)
	return
}

// SetFull stores the full spot.
func (s *Store) SetFull(ctx context.Context, tx *sql.Tx, id int64, f *spotnet.Full) error {
	desc := spotnet.Sanitize(f.Description)
	img := ""
	if !f.Image.Empty() {
		img = jsonString(f.Image)
	}
	nzb := ""
	if len(f.NZB) > 0 {
		nzb = jsonString(f.NZB)
	}
	var cat int
	var z, subcats, title, tag, filenameFromHeader string
	if err := tx.QueryRowContext(ctx, `SELECT category, subcat_z, subcats, title, tag, filename FROM spots WHERE id = ?`, id).Scan(&cat, &z, &subcats, &title, &tag, &filenameFromHeader); err != nil {
		return err
	}
	filename := f.Filename
	if filename == "" {
		filename = filenameFromHeader
	}
	// The XML title is complete (headers may be cut off); keep the header
	// title when the XML has none.
	if strings.TrimSpace(f.Title) != "" {
		title = f.Title
	}
	r := spotnet.Recognize(cat, z, spotnet.ParseSubcatString(subcats), title, tag, filename, spotnet.PlainText(f.Description), f.Website)
	// The spot row first, then its texts: the triggers keep the word index
	// in step in that order.
	if _, err := tx.ExecContext(ctx, `UPDATE spots SET full_state = 1, title = ?, has_image = ?, filename = ?,
		release_name = ?, imdb = ?, tvdb = ?, tvmaze = ?, season = ?, episode = ?, year = ?, resolution = ?,
		spotter_id = CASE WHEN spotter_id = '' THEN ? ELSE spotter_id END WHERE id = ?`,
		title, boolInt(img != ""), filename, r.Release, r.IMDb, r.TVDB, r.TVMaze, r.Season, r.Episode, r.Year, r.Resolution, f.SpotterID, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO spot_texts(id, description, website, image, nzb) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET description = excluded.description, website = excluded.website, image = excluded.image, nzb = excluded.nzb`,
		id, desc, f.Website, img, nzb)
	return err
}

// SetFullUnavailable marks a spot whose article is gone (430).
func (s *Store) SetFullUnavailable(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE spots SET full_state = -1 WHERE id = ?`, id)
	return err
}

// InsertComments adds comment headers; it returns the spot message-IDs
// touched and the number of new comments.
func (s *Store) InsertComments(ctx context.Context, tx *sql.Tx, refs []spotnet.CommentRef, artNrs []int64) (map[string]bool, int, error) {
	touched := map[string]bool{}
	ins, err := tx.PrepareContext(ctx, `INSERT INTO comments(message_id, spot_msgid, article_nr, stamp, rating) VALUES (?, ?, ?, ?, ?) ON CONFLICT(message_id) DO NOTHING`)
	if err != nil {
		return nil, 0, err
	}
	defer ins.Close()
	added := 0
	for i, r := range refs {
		res, err := ins.ExecContext(ctx, r.MessageID, r.SpotMsgID, artNrs[i], r.Stamp, r.Rating)
		if err != nil {
			return touched, added, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			touched[r.SpotMsgID] = true
			added++
		}
	}
	return touched, added, nil
}

// PendingComments returns comment IDs without a body (only for spots we have).
func (s *Store) PendingComments(ctx context.Context, afterID int64, limit int) (ids []int64, msgids []string, err error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT c.id, c.message_id FROM comments c WHERE c.full_state = 0 AND c.id > ?
		AND EXISTS (SELECT 1 FROM spots s WHERE s.message_id = c.spot_msgid) ORDER BY c.id LIMIT ?`, afterID, limit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var m string
		if err := rows.Scan(&id, &m); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		msgids = append(msgids, m)
	}
	return ids, msgids, rows.Err()
}

// CountPendingComments counts comments that still need a body.
func (s *Store) CountPendingComments(ctx context.Context) (int64, error) {
	var n int64
	err := s.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM comments c WHERE c.full_state = 0 AND EXISTS (SELECT 1 FROM spots s WHERE s.message_id = c.spot_msgid)`).Scan(&n)
	return n, err
}

// SetCommentBody stores a full comment.
func (s *Store) SetCommentBody(ctx context.Context, tx *sql.Tx, id int64, c spotnet.Comment) (string, error) {
	var spotMsg string
	if err := tx.QueryRowContext(ctx, `SELECT spot_msgid FROM comments WHERE id = ?`, id).Scan(&spotMsg); err != nil {
		return "", err
	}
	if c.Rating >= 0 {
		_, err := tx.ExecContext(ctx, `UPDATE comments SET full_state = 1, poster = ?, spotter_id = ?, verified = ?, body = ?, rating = ?, stamp = CASE WHEN ? > 0 THEN ? ELSE stamp END WHERE id = ?`,
			c.Poster, c.SpotterID, boolInt(c.Verified), c.Body, c.Rating, c.Stamp, c.Stamp, id)
		return spotMsg, err
	}
	_, err := tx.ExecContext(ctx, `UPDATE comments SET full_state = 1, poster = ?, spotter_id = ?, verified = ?, body = ?, stamp = CASE WHEN ? > 0 THEN ? ELSE stamp END WHERE id = ?`,
		c.Poster, c.SpotterID, boolInt(c.Verified), c.Body, c.Stamp, c.Stamp, id)
	return spotMsg, err
}

// SetCommentUnavailable marks a comment whose article is gone.
func (s *Store) SetCommentUnavailable(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE comments SET full_state = -1 WHERE id = ?`, id)
	return err
}

// RefreshCommentCounts recalculates comment counts and ratings for spots.
func (s *Store) RefreshCommentCounts(ctx context.Context, tx *sql.Tx, spotMsgIDs map[string]bool) error {
	st, err := tx.PrepareContext(ctx, `UPDATE spots SET
		comment_count = (SELECT count(*) FROM comments WHERE spot_msgid = ?1 AND full_state >= 0),
		rating_sum = (SELECT coalesce(sum(rating), 0) FROM comments WHERE spot_msgid = ?1 AND rating BETWEEN 1 AND 10),
		rating_count = (SELECT count(*) FROM comments WHERE spot_msgid = ?1 AND rating BETWEEN 1 AND 10)
		WHERE message_id = ?1`)
	if err != nil {
		return err
	}
	defer st.Close()
	for m := range spotMsgIDs {
		if _, err := st.ExecContext(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

// InsertReports adds spam reports and refreshes the counts.
func (s *Store) InsertReports(ctx context.Context, tx *sql.Tx, msgids, spotMsgIDs []string, stamps []int64) error {
	touched := map[string]bool{}
	for i := range msgids {
		res, err := tx.ExecContext(ctx, `INSERT INTO reports(message_id, spot_msgid, stamp) VALUES (?, ?, ?) ON CONFLICT(message_id) DO NOTHING`, msgids[i], spotMsgIDs[i], stamps[i])
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			touched[spotMsgIDs[i]] = true
		}
	}
	for m := range touched {
		if _, err := tx.ExecContext(ctx, `UPDATE spots SET report_count = (SELECT count(*) FROM reports WHERE spot_msgid = ?) WHERE message_id = ?`, m, m); err != nil {
			return err
		}
	}
	return nil
}

// AddOwnComment stores a comment posted from this Spot++ right away, so the
// poster sees it before the next retrieve.
func (s *Store) AddOwnComment(ctx context.Context, userID int64, msgid, spotMsgID, poster, spotterID, body string, rating int, stamp int64) error {
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO comments(message_id, spot_msgid, stamp, rating, poster, spotter_id, verified, body, full_state, own_user) VALUES (?, ?, ?, ?, ?, ?, 1, ?, 1, ?)
			ON CONFLICT(message_id) DO NOTHING`, msgid, spotMsgID, stamp, rating, poster, spotterID, body, userID); err != nil {
			return err
		}
		return s.RefreshCommentCounts(ctx, tx, map[string]bool{spotMsgID: true})
	})
}

// ApplyRetention deletes spots older than minStamp in batches; it returns
// the number removed.
func (s *Store) ApplyRetention(ctx context.Context, minStamp int64) (int64, error) {
	var total int64
	for {
		var n int64
		err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
			res, err := tx.ExecContext(ctx, `DELETE FROM spots WHERE id IN (SELECT id FROM spots WHERE stamp < ? LIMIT 5000)`, minStamp)
			if err != nil {
				return err
			}
			n, _ = res.RowsAffected()
			return nil
		})
		if err != nil {
			return total, err
		}
		total += n
		if n < 5000 {
			break
		}
	}
	_, err := s.DB.W.ExecContext(ctx, `DELETE FROM comments WHERE stamp < ? AND NOT EXISTS (SELECT 1 FROM spots s WHERE s.message_id = comments.spot_msgid)`, minStamp)
	return total, err
}

// Checkpoint returns a saved article number.
func Checkpoint(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, name string) (int64, bool) {
	var n int64
	if err := q.QueryRowContext(ctx, `SELECT article FROM checkpoints WHERE name = ?`, name).Scan(&n); err != nil {
		return 0, false
	}
	return n, true
}

// SetCheckpoint saves an article number inside tx.
func (s *Store) SetCheckpoint(ctx context.Context, tx *sql.Tx, name string, article int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO checkpoints(name, article, updated_at) VALUES (?, ?, ?) ON CONFLICT(name) DO UPDATE SET article = excluded.article, updated_at = excluded.updated_at`, name, article, s.Now().Unix())
	return err
}

// DeleteCheckpoints removes checkpoints whose names start with prefix.
func (s *Store) DeleteCheckpoints(ctx context.Context, prefix string) error {
	_, err := s.DB.W.ExecContext(ctx, `DELETE FROM checkpoints WHERE name LIKE ? || '%'`, prefix)
	return err
}

// LatestSpotID returns the highest spot ID (0 without spots), or an error.
func (s *Store) LatestSpotID(ctx context.Context) (int64, error) {
	var n sql.NullInt64
	err := s.DB.R.QueryRowContext(ctx, `SELECT max(id) FROM spots`).Scan(&n)
	return n.Int64, err
}

// Offerable lists complete spots of a video type (z0 films, z1 series) with
// an NZB, added after afterID and posted since minStamp, in order of ID. It
// returns the ID to continue from: never past a recent spot that is still
// waiting for its details, so that one is listed next time. more means the
// limit was reached.
func (s *Store) Offerable(ctx context.Context, z string, afterID, minStamp int64, limit int) (spots []*Spot, upto int64, more bool, err error) {
	hi, err := s.LatestSpotID(ctx)
	if err != nil {
		return nil, afterID, false, err
	}
	if hi <= afterID {
		// Lower when the newest spot was withdrawn: its ID is used again.
		return nil, hi, false, nil
	}
	var pending sql.NullInt64
	if err := s.DB.R.QueryRowContext(ctx, `SELECT min(id) FROM spots INDEXED BY spots_stamp WHERE full_state = 0 AND id > ? AND id <= ? AND stamp >= ?`, afterID, hi, minStamp).Scan(&pending); err != nil {
		return nil, afterID, false, err
	}
	if pending.Valid {
		hi = pending.Int64 - 1
	}
	rows, err := s.DB.R.QueryContext(ctx, `SELECT `+spotCols+` FROM spots s JOIN spot_texts t ON t.id = s.id
		WHERE s.id > ? AND s.id <= ? AND +s.category = 0 AND +s.subcat_z = ? AND s.adult = 0 AND s.full_state = 1 AND +s.stamp >= ? AND t.nzb <> ''
		ORDER BY s.id LIMIT ?`, afterID, hi, z, minStamp, limit)
	if err != nil {
		return nil, afterID, false, err
	}
	defer rows.Close()
	for rows.Next() {
		sp, err := scanSpot(rows)
		if err != nil {
			return nil, afterID, false, err
		}
		spots = append(spots, sp)
	}
	if err := rows.Err(); err != nil {
		return nil, afterID, false, err
	}
	if len(spots) == limit {
		return spots, spots[len(spots)-1].ID, true, nil
	}
	return spots, hi, false, nil
}
