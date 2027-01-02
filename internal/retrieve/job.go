package retrieve

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/nntp"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

// Block sizes.
const (
	overBlock  = 5000 // articles per XOVER request (one transaction each)
	fullBatch  = 250  // spots per HEAD batch (one transaction each)
	bodyBatch  = 250  // comments per ARTICLE batch
	pipeWindow = 32   // commands in flight per connection
)

// Checkpoint names.
const (
	cpSpots         = "spots"
	cpComments      = "comments"
	cpReports       = "reports"
	cpBackSpots     = "backfill:spots"
	cpBackComments  = "backfill:comments"
	cpBackTarget    = "backfill:target:spots"
	cpBackTargetC   = "backfill:target:comments"
	cpBackStart     = "backfill:start:spots"
	cpBackStartC    = "backfill:start:comments"
	startMarginSecs = 2 * 86400
)

type job struct {
	m    *Manager
	r    *run
	st   *store.Store
	app  settings.App
	pool *nntp.Pool
	t    *tracker
}

func (m *Manager) nntpConfig() (nntp.Config, error) {
	if m.NNTPConfig != nil {
		return m.NNTPConfig(false)
	}
	app := m.Settings.Get()
	if app.NNTP.Host == "" {
		return nntp.Config{}, errNoServer
	}
	pw, err := m.Settings.Secret(context.Background(), settings.SecretNNTPPassword)
	if err != nil {
		return nntp.Config{}, err
	}
	return nntp.Config{Host: app.NNTP.Host, Port: app.NNTP.Port, TLS: app.NNTP.TLS, Username: app.NNTP.Username, Password: pw, Timeout: 60 * time.Second}, nil
}

func (m *Manager) newJob(ctx context.Context, r *run) (*job, error) {
	cfg, err := m.nntpConfig()
	if err != nil {
		return nil, err
	}
	app := m.Settings.Get()
	conns := app.ConnMaint
	if r.kind == KindInitial {
		conns = app.ConnInitial
	}
	if conns < 1 {
		conns = 1
	}
	return &job{m: m, r: r, st: m.Store, app: app, pool: nntp.NewPool(cfg, conns), t: r.tracker}, nil
}

func (j *job) close() { j.pool.Close() }

// whole reports whether phases count from the start of the whole retrieve
// rather than from this job: true for the first retrieve, which may be
// resumed several times.
func (j *job) whole() bool { return j.r.kind == KindInitial }

func (j *job) workers() int {
	n := j.pool.Max()
	if n < 1 {
		n = 1
	}
	return n
}

// retentionFloor is the oldest stamp to keep (0 = no limit).
func (j *job) retentionFloor() int64 {
	if j.app.RetentionDays <= 0 {
		return 0
	}
	return j.m.now().Add(-time.Duration(j.app.RetentionDays) * 24 * time.Hour).Unix()
}

func maxI(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// pause waits while an update runs (the backfill has the lowest priority).
func (j *job) pause(ctx context.Context) error {
	if j.r.kind != KindBackfill {
		return nil
	}
	for j.m.updating.Load() > 0 {
		j.pool.SetMax(1)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if max := j.m.Settings.Get().ConnMaint; j.pool.Max() < max {
		j.pool.SetMax(max)
	}
	return nil
}

// use marks the job as using the news server or storing what it fetched,
// until the returned function runs. Jobs never do that at the same time: the
// others hold the gate for as long as they run (see Manager.execute), and
// the backfill, which takes days, takes it per request and per block, so it
// steps aside within one request.
func (j *job) use() func() {
	done := func() {}
	if j.r.kind == KindBackfill {
		j.m.gate.RLock()
		done = j.m.gate.RUnlock
	}
	if j.m.onUse == nil {
		return done
	}
	j.m.onUse(j.r.kind, 1)
	return func() { j.m.onUse(j.r.kind, -1); done() }
}

// retry runs a request to the news server with retries. The pauses between
// the attempts do not count as use.
func (j *job) retry(ctx context.Context, fn func() error) error {
	return withRetry(ctx, j.pool, defaultRetry, func() error {
		defer j.use()()
		if err := ctx.Err(); err != nil {
			return err
		}
		return fn()
	})
}

// ordered is runOrdered with the workers of the job. fetch must use retry;
// commit must not.
func ordered[T any](ctx context.Context, j *job, n int, fetch func(context.Context, int) (T, error), commit func(int, T) error) error {
	return runOrdered(ctx, n, j.workers(), fetch, func(i int, v T) error {
		defer j.use()()
		return commit(i, v)
	})
}

// group returns the article range of a group.
func (j *job) group(ctx context.Context, name string) (low, high int64, err error) {
	err = j.retry(ctx, func() error {
		return j.pool.Do(ctx, "", func(c *nntp.Conn) error {
			var e error
			_, low, high, e = c.Group(name)
			return e
		})
	})
	return low, high, err
}

// probe returns the date of the first article at or after n (0 when there
// is none within a few thousand articles).
func (j *job) probe(ctx context.Context, group string, n, high int64) (int64, int64, error) {
	var stamp, art int64
	for _, width := range []int64{50, 1000, 10000} {
		hi := n + width
		if hi > high {
			hi = high
		}
		err := j.retry(ctx, func() error {
			return j.pool.Do(ctx, group, func(c *nntp.Conn) error {
				return c.Over(n, hi, func(ov nntp.Overview) error {
					if stamp == 0 {
						if s, ok := spotnet.ParseDate(ov.Date); ok {
							stamp, art = s, ov.Number
						}
					}
					return nil
				})
			})
		})
		if err != nil {
			return 0, 0, err
		}
		if stamp > 0 || hi >= high {
			break
		}
	}
	return stamp, art, nil
}

// locate finds the first article dated at or after target (binary search).
func (j *job) locate(ctx context.Context, group string, target int64) (int64, error) {
	low, high, err := j.group(ctx, group)
	if err != nil {
		return 0, err
	}
	if high < low || target <= 0 {
		return low, nil
	}
	if s, _, err := j.probe(ctx, group, low, high); err != nil {
		return 0, err
	} else if s == 0 || s >= target {
		return low, nil
	}
	lo, hi := low, high
	for hi-lo > 100 {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		mid := lo + (hi-lo)/2
		s, art, err := j.probe(ctx, group, mid, high)
		if err != nil {
			return 0, err
		}
		switch {
		case s == 0:
			lo = mid // a gap: expired articles are older
		case s < target:
			lo = mid
			if art > lo && art < hi {
				lo = art
			}
		default:
			hi = mid
		}
	}
	// Narrowed down to at most ~100 articles: take the first one that is
	// dated at or after the target.
	first := int64(0)
	err = j.retry(ctx, func() error {
		first = 0
		return j.pool.Do(ctx, group, func(c *nntp.Conn) error {
			return c.Over(lo, hi, func(ov nntp.Overview) error {
				if s, ok := spotnet.ParseDate(ov.Date); ok && s >= target && first == 0 {
					first = ov.Number
				}
				return nil
			})
		})
	})
	if err != nil {
		return 0, err
	}
	if first == 0 {
		return hi, nil
	}
	return first, nil
}

// --- Headers ---------------------------------------------------------------

type headerBlock struct {
	low, high int64
	spots     []*spotnet.Header
	mods      []store.ModerationCmd
}

// fetchHeaderBlock reads and verifies one block of the spots group.
func (j *job) fetchHeaderBlock(ctx context.Context, group string, lo, hi int64) (headerBlock, error) {
	b := headerBlock{low: lo, high: hi}
	now := j.m.now()
	err := j.retry(ctx, func() error {
		b.spots, b.mods = nil, nil
		return j.pool.Do(ctx, group, func(c *nntp.Conn) error {
			return c.Over(lo, hi, func(ov nntp.Overview) error {
				h, err := spotnet.ParseHeader(ov.Subject, ov.From, ov.Date, ov.MessageID, now)
				if err != nil || !h.Verified {
					return nil
				}
				h.ArticleNr = ov.Number
				if h.KeyID == 2 {
					if h.Command != "" && h.CommandTarget != "" {
						b.mods = append(b.mods, store.ModerationCmd{Target: h.CommandTarget, SpotterID: h.SpotterID, Stamp: h.Stamp})
					}
					return nil
				}
				b.spots = append(b.spots, h)
				return nil
			})
		})
	})
	return b, err
}

// headersForward reads the spots group from the checkpoint to the end.
func (j *job) headersForward(ctx context.Context, minStamp int64) error {
	group := j.app.Groups.Spots
	low, high, err := j.group(ctx, group)
	if err != nil {
		return err
	}
	cp, ok := store.Checkpoint(ctx, j.st.DB.R, cpSpots)
	if !ok {
		return errors.New("no checkpoint for the spots group")
	}
	start := cp + 1
	if start < low {
		start = low
	}
	total := high - start + 1
	if total < 0 {
		total = 0
	}
	j.t.startPhase(PhaseHeaders, total, group)
	j.t.update(func(p *Progress) { p.Checkpoint = cp })
	if j.whole() {
		if first, ok := store.Checkpoint(ctx, j.st.DB.R, cpBackSpots); ok && first <= start {
			var n int64
			_ = j.st.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM spots`).Scan(&n)
			j.t.seed(PhaseHeaders, start-first, maxI(high-first+1, 0), n)
		}
	}
	if total == 0 {
		j.t.endPhase(PhaseHeaders, StateDone)
		return nil
	}
	n := int((total + overBlock - 1) / overBlock)
	opt := store.ImportOptions{ImportAdult: j.app.ImportAdult, MinStamp: minStamp}
	err = ordered(ctx, j, n, func(ctx context.Context, i int) (headerBlock, error) {
		lo := start + int64(i)*overBlock
		hi := lo + overBlock - 1
		if hi > high {
			hi = high
		}
		return j.fetchHeaderBlock(ctx, group, lo, hi)
	}, func(i int, b headerBlock) error {
		var added, removed int
		err := j.st.DB.Tx(ctx, func(tx *sql.Tx) error {
			var err error
			if added, err = j.st.InsertHeaders(ctx, tx, b.spots, opt); err != nil {
				return err
			}
			if removed, err = j.st.ApplyModeration(ctx, tx, b.mods); err != nil {
				return err
			}
			return j.st.SetCheckpoint(ctx, tx, cpSpots, b.high)
		})
		if err != nil {
			return err
		}
		j.t.advance(PhaseHeaders, b.high-b.low+1, int64(added))
		j.t.update(func(p *Progress) {
			p.Spots += int64(added)
			p.Removed += int64(removed)
			p.Checkpoint = b.high
		})
		if i%20 == 19 {
			j.t.log("log.checkpoint", map[string]any{"article": b.high, "group": group})
			j.st.InvalidateStats()
		}
		return nil
	})
	if err != nil {
		return err
	}
	j.t.endPhase(PhaseHeaders, StateDone)
	j.t.log("log.phase_done", map[string]any{"phase": PhaseHeaders})
	return nil
}

// --- Full spots --------------------------------------------------------------

type fullResult struct {
	ids  []int64
	full []*spotnet.Full // nil = unavailable
}

// recentSpots is how far back a check for new spots looks for spots that
// still need their details.
const recentSpots = 48 * time.Hour

// fullSpots fetches the details of spots that only have a header. New spots
// go first, and OnSpots runs as soon as those are complete: the backfill may
// have left many older ones. A check for new spots leaves the older ones to
// the next update.
func (j *job) fullSpots(ctx context.Context) error {
	var since int64
	if j.r.kind == KindNew {
		since = j.m.now().Add(-recentSpots).Unix()
	}
	total, err := j.st.CountPendingFull(ctx, since)
	if err != nil {
		return err
	}
	j.t.startPhase(PhaseFull, total, j.app.Groups.Spots)
	if j.whole() {
		if all, pending, err := j.st.FullCounts(ctx); err == nil {
			j.t.seed(PhaseFull, all-pending, all, -1)
		}
	}
	if j.r.kind == KindNew || j.r.kind == KindUpdate {
		if err := j.fullPass(ctx, j.m.now().Add(-recentSpots).Unix()); err != nil {
			return err
		}
		if j.m.OnSpots != nil {
			j.m.OnSpots()
		}
	}
	if j.r.kind != KindNew {
		if err := j.fullPass(ctx, 0); err != nil {
			return err
		}
	}
	j.t.endPhase(PhaseFull, StateDone)
	j.t.log("log.phase_done", map[string]any{"phase": PhaseFull})
	return nil
}

// fullPass fetches the details of the pending spots posted since a date (0 =
// all of them).
func (j *job) fullPass(ctx context.Context, since int64) error {
	var after int64
	for {
		if err := j.pause(ctx); err != nil {
			return err
		}
		// Work in rounds of a few batches per connection, so new pending
		// spots (from a parallel phase) are picked up and memory stays small.
		ids, msgids, err := j.st.PendingFull(ctx, since, after, fullBatch*j.workers()*4)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		after = ids[len(ids)-1]
		n := (len(ids) + fullBatch - 1) / fullBatch
		err = ordered(ctx, j, n, func(ctx context.Context, i int) (fullResult, error) {
			lo, hi := i*fullBatch, (i+1)*fullBatch
			if hi > len(ids) {
				hi = len(ids)
			}
			return j.fetchFull(ctx, ids[lo:hi], msgids[lo:hi])
		}, func(_ int, res fullResult) error {
			var got int64
			err := j.st.DB.Tx(ctx, func(tx *sql.Tx) error {
				for k, id := range res.ids {
					if res.full[k] == nil {
						if err := j.st.SetFullUnavailable(ctx, tx, id); err != nil {
							return err
						}
						continue
					}
					if err := j.st.SetFull(ctx, tx, id, res.full[k]); err != nil {
						return err
					}
					got++
				}
				return nil
			})
			if err != nil {
				return err
			}
			j.t.advance(PhaseFull, int64(len(res.ids)), got)
			j.t.update(func(p *Progress) { p.Full += got })
			return nil
		})
		if err != nil {
			return err
		}
	}
}

func (j *job) fetchFull(ctx context.Context, ids []int64, msgids []string) (fullResult, error) {
	res := fullResult{ids: ids, full: make([]*spotnet.Full, len(ids))}
	idx := map[string]int{}
	for i, m := range msgids {
		idx[m] = i
	}
	todo := append([]string(nil), msgids...)
	err := j.retry(ctx, func() error {
		if len(todo) == 0 {
			return nil
		}
		var mu sync.Mutex
		seen := map[string]bool{}
		err := j.pool.Do(ctx, "", func(c *nntp.Conn) error {
			return c.Pipeline("HEAD", todo, pipeWindow, func(r nntp.Result) {
				mu.Lock()
				defer mu.Unlock()
				seen[r.ID] = true
				if r.Err != nil {
					return // 430: stays nil = unavailable
				}
				if f, err := spotnet.ParseFull(r.Header, r.ID); err == nil {
					res.full[idx[r.ID]] = f
				}
			})
		})
		// Retry only what has not been answered.
		var rest []string
		for _, m := range todo {
			if !seen[m] {
				rest = append(rest, m)
			}
		}
		todo = rest
		return err
	})
	return res, err
}

// --- Comments ------------------------------------------------------------------

type commentBlock struct {
	low, high int64
	refs      []spotnet.CommentRef
	arts      []int64
}

func (j *job) fetchCommentBlock(ctx context.Context, group string, lo, hi int64) (commentBlock, error) {
	b := commentBlock{low: lo, high: hi}
	err := j.retry(ctx, func() error {
		b.refs, b.arts = nil, nil
		return j.pool.Do(ctx, group, func(c *nntp.Conn) error {
			return c.Over(lo, hi, func(ov nntp.Overview) error {
				ref, ok := spotnet.ParseCommentOverview(ov.MessageID, ov.Date)
				if !ok || !spotnet.ValidMessageID(ref.SpotMsgID) {
					return nil
				}
				b.refs = append(b.refs, ref)
				b.arts = append(b.arts, ov.Number)
				return nil
			})
		})
	})
	return b, err
}

// commentsRange reads comment overviews between from and to (inclusive) in
// the given direction and stores the checkpoint after each block.
func (j *job) commentsRange(ctx context.Context, group, cpName string, from, to int64, backward bool) error {
	if to < from {
		return nil
	}
	total := to - from + 1
	n := int((total + overBlock - 1) / overBlock)
	return ordered(ctx, j, n, func(ctx context.Context, i int) (commentBlock, error) {
		if err := j.pause(ctx); err != nil {
			return commentBlock{}, err
		}
		var lo, hi int64
		if backward {
			hi = to - int64(i)*overBlock
			lo = hi - overBlock + 1
			if lo < from {
				lo = from
			}
		} else {
			lo = from + int64(i)*overBlock
			hi = lo + overBlock - 1
			if hi > to {
				hi = to
			}
		}
		return j.fetchCommentBlock(ctx, group, lo, hi)
	}, func(_ int, b commentBlock) error {
		var added int
		err := j.st.DB.Tx(ctx, func(tx *sql.Tx) error {
			touched, n, err := j.st.InsertComments(ctx, tx, b.refs, b.arts)
			if err != nil {
				return err
			}
			added = n
			if err := j.st.RefreshCommentCounts(ctx, tx, touched); err != nil {
				return err
			}
			cp := b.high
			if backward {
				cp = b.low
			}
			return j.st.SetCheckpoint(ctx, tx, cpName, cp)
		})
		if err != nil {
			return err
		}
		j.t.advance(PhaseComments, b.high-b.low+1, int64(added))
		j.t.update(func(p *Progress) { p.Comments += int64(added) })
		return nil
	})
}

func (j *job) commentsForward(ctx context.Context) error {
	if !j.app.FetchComments {
		j.t.endPhase(PhaseComments, StateSkipped)
		return nil
	}
	group := j.app.Groups.Comments
	low, high, err := j.group(ctx, group)
	if err != nil {
		return err
	}
	cp, ok := store.Checkpoint(ctx, j.st.DB.R, cpComments)
	if !ok {
		// Comments were switched on after the first retrieve: start now.
		cp = high
		if err := j.st.DB.Tx(ctx, func(tx *sql.Tx) error { return j.st.SetCheckpoint(ctx, tx, cpComments, high) }); err != nil {
			return err
		}
	}
	start := maxI(cp+1, low)
	j.t.startPhase(PhaseComments, maxI(high-start+1, 0), group)
	j.t.setStep(PhaseComments, "overview", "articles", maxI(high-start+1, 0))
	if j.whole() {
		if first, ok := store.Checkpoint(ctx, j.st.DB.R, cpBackComments); ok && first <= start {
			var n int64
			_ = j.st.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM comments`).Scan(&n)
			j.t.seed(PhaseComments, start-first, maxI(high-first+1, 0), n)
		}
	}
	if err := j.commentsRange(ctx, group, cpComments, start, high, false); err != nil {
		return err
	}
	if err := j.commentBodies(ctx); err != nil {
		return err
	}
	// Also without new comments: the checkpoint tells when they were last
	// fetched.
	if err := j.st.DB.Tx(ctx, func(tx *sql.Tx) error { return j.st.SetCheckpoint(ctx, tx, cpComments, maxI(cp, high)) }); err != nil {
		return err
	}
	j.t.endPhase(PhaseComments, StateDone)
	j.t.log("log.phase_done", map[string]any{"phase": PhaseComments})
	return nil
}

type bodyResult struct {
	ids      []int64
	comments []*spotnet.Comment
}

// commentBodies fetches the text of comments of known spots.
func (j *job) commentBodies(ctx context.Context) error {
	total, err := j.st.CountPendingComments(ctx)
	if err != nil {
		return err
	}
	j.t.setStep(PhaseComments, "bodies", "comments", total)
	if j.whole() {
		// Fetched so far (the text, or known to be unavailable) plus what is
		// still to fetch for known spots; comments of unknown spots wait.
		if all, pending, err := j.st.CommentCounts(ctx); err == nil {
			j.t.seed(PhaseComments, all-pending, all-pending+total, -1)
		}
	}
	var after int64
	for {
		if err := j.pause(ctx); err != nil {
			return err
		}
		ids, msgids, err := j.st.PendingComments(ctx, after, bodyBatch*j.workers()*4)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		after = ids[len(ids)-1]
		n := (len(ids) + bodyBatch - 1) / bodyBatch
		err = ordered(ctx, j, n, func(ctx context.Context, i int) (bodyResult, error) {
			lo, hi := i*bodyBatch, (i+1)*bodyBatch
			if hi > len(ids) {
				hi = len(ids)
			}
			return j.fetchBodies(ctx, ids[lo:hi], msgids[lo:hi])
		}, func(_ int, res bodyResult) error {
			touched := map[string]bool{}
			err := j.st.DB.Tx(ctx, func(tx *sql.Tx) error {
				for k, id := range res.ids {
					if res.comments[k] == nil {
						if err := j.st.SetCommentUnavailable(ctx, tx, id); err != nil {
							return err
						}
						continue
					}
					spot, err := j.st.SetCommentBody(ctx, tx, id, *res.comments[k])
					if err != nil {
						return err
					}
					touched[spot] = true
				}
				return j.st.RefreshCommentCounts(ctx, tx, touched)
			})
			if err != nil {
				return err
			}
			j.t.advance(PhaseComments, int64(len(res.ids)), 0)
			return nil
		})
		if err != nil {
			return err
		}
	}
}

func (j *job) fetchBodies(ctx context.Context, ids []int64, msgids []string) (bodyResult, error) {
	res := bodyResult{ids: ids, comments: make([]*spotnet.Comment, len(ids))}
	idx := map[string]int{}
	for i, m := range msgids {
		idx[m] = i
	}
	todo := append([]string(nil), msgids...)
	err := j.retry(ctx, func() error {
		if len(todo) == 0 {
			return nil
		}
		seen := map[string]bool{}
		err := j.pool.Do(ctx, "", func(c *nntp.Conn) error {
			return c.Pipeline("ARTICLE", todo, pipeWindow, func(r nntp.Result) {
				seen[r.ID] = true
				if r.Err != nil {
					return
				}
				cm := spotnet.ParseComment(r.ID, r.Header, r.Body)
				res.comments[idx[r.ID]] = &cm
			})
		})
		var rest []string
		for _, m := range todo {
			if !seen[m] {
				rest = append(rest, m)
			}
		}
		todo = rest
		return err
	})
	return res, err
}

// --- Reports -----------------------------------------------------------------------

func (j *job) reportsForward(ctx context.Context) error {
	if !j.app.FetchReports {
		j.t.endPhase(PhaseModeration, StateSkipped)
		return nil
	}
	group := j.app.Groups.Reports
	low, high, err := j.group(ctx, group)
	if err != nil {
		return err
	}
	cp, ok := store.Checkpoint(ctx, j.st.DB.R, cpReports)
	if !ok {
		cp = high
		if err := j.st.DB.Tx(ctx, func(tx *sql.Tx) error { return j.st.SetCheckpoint(ctx, tx, cpReports, high) }); err != nil {
			return err
		}
	}
	start := maxI(cp+1, low)
	total := maxI(high-start+1, 0)
	j.t.startPhase(PhaseModeration, total, group)
	n := int((total + overBlock - 1) / overBlock)
	type rep struct {
		high, low  int64
		ids, spots []string
		stamps     []int64
	}
	err = ordered(ctx, j, n, func(ctx context.Context, i int) (rep, error) {
		lo := start + int64(i)*overBlock
		hi := lo + overBlock - 1
		if hi > high {
			hi = high
		}
		r := rep{low: lo, high: hi}
		err := j.retry(ctx, func() error {
			r.ids, r.spots, r.stamps = nil, nil, nil
			return j.pool.Do(ctx, group, func(c *nntp.Conn) error {
				return c.Over(lo, hi, func(ov nntp.Overview) error {
					spot, ok := spotnet.ParseReportSubject(spotnet.Text(ov.Subject))
					if !ok {
						return nil
					}
					st, _ := spotnet.ParseDate(ov.Date)
					r.ids = append(r.ids, ov.MessageID)
					r.spots = append(r.spots, spot)
					r.stamps = append(r.stamps, st)
					return nil
				})
			})
		})
		return r, err
	}, func(_ int, r rep) error {
		err := j.st.DB.Tx(ctx, func(tx *sql.Tx) error {
			if err := j.st.InsertReports(ctx, tx, r.ids, r.spots, r.stamps); err != nil {
				return err
			}
			return j.st.SetCheckpoint(ctx, tx, cpReports, r.high)
		})
		if err != nil {
			return err
		}
		j.t.advance(PhaseModeration, r.high-r.low+1, int64(len(r.ids)))
		j.t.update(func(p *Progress) { p.Reports += int64(len(r.ids)) })
		return nil
	})
	if err != nil {
		return err
	}
	j.t.endPhase(PhaseModeration, StateDone)
	j.t.log("log.phase_done", map[string]any{"phase": PhaseModeration})
	return nil
}

// --- Job kinds ------------------------------------------------------------------

func (j *job) phaseDone(name string) bool {
	p := j.t.snapshot()
	for _, ph := range p.Phases {
		if ph.Name == name {
			return ph.State == StateDone || ph.State == StateSkipped
		}
	}
	return false
}

// seedFinished fills in the counts of phases a resumed first retrieve took
// over as finished, from the checkpoints and the database (earlier jobs may
// only have counted their own part).
func (j *job) seedFinished(ctx context.Context) {
	if j.phaseDone(PhaseHeaders) {
		first, ok1 := store.Checkpoint(ctx, j.st.DB.R, cpBackSpots)
		last, ok2 := store.Checkpoint(ctx, j.st.DB.R, cpSpots)
		var n int64
		if ok1 && ok2 && last >= first && j.st.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM spots`).Scan(&n) == nil {
			j.t.seed(PhaseHeaders, last-first+1, last-first+1, n)
		}
	}
	if j.phaseDone(PhaseFull) {
		if all, pending, err := j.st.FullCounts(ctx); err == nil {
			j.t.seed(PhaseFull, all-pending, all-pending, -1)
		}
	}
	if j.phaseDone(PhaseComments) {
		if all, pending, err := j.st.CommentCounts(ctx); err == nil {
			j.t.seed(PhaseComments, all-pending, all-pending, all)
		}
	}
}

func (j *job) runInitial(ctx context.Context) error {
	from := j.app.RetrieveFrom
	if j.app.RangeMonths > 0 && from == 0 {
		from = j.m.now().AddDate(0, -j.app.RangeMonths, 0).Unix()
	}
	target := from
	if target > 0 {
		target -= startMarginSecs
	}
	j.seedFinished(ctx)
	if !j.phaseDone(PhaseLocate) {
		j.t.startPhase(PhaseLocate, 0, j.app.Groups.Spots)
		_, hasSpots := store.Checkpoint(ctx, j.st.DB.R, cpSpots)
		if !hasSpots {
			// Locate the start in every group, then store all checkpoints at once.
			spots, err := j.locate(ctx, j.app.Groups.Spots, target)
			if err != nil {
				return fmt.Errorf("%s: %w", j.app.Groups.Spots, err)
			}
			cps := map[string]int64{cpSpots: spots - 1, cpBackSpots: spots}
			if j.app.FetchComments {
				c, err := j.locate(ctx, j.app.Groups.Comments, target)
				if err != nil {
					return fmt.Errorf("%s: %w", j.app.Groups.Comments, err)
				}
				cps[cpComments], cps[cpBackComments] = c-1, c
			} else {
				_, high, err := j.group(ctx, j.app.Groups.Comments)
				if err == nil {
					cps[cpComments], cps[cpBackComments] = high, high+1
				}
			}
			if j.app.FetchReports {
				r, err := j.locate(ctx, j.app.Groups.Reports, target)
				if err != nil {
					return fmt.Errorf("%s: %w", j.app.Groups.Reports, err)
				}
				cps[cpReports] = r - 1
			} else {
				_, high, err := j.group(ctx, j.app.Groups.Reports)
				if err == nil {
					cps[cpReports] = high
				}
			}
			err = j.st.DB.Tx(ctx, func(tx *sql.Tx) error {
				for k, v := range cps {
					if err := j.st.SetCheckpoint(ctx, tx, k, v); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			j.t.update(func(p *Progress) { p.StartArt, p.StartStamp = spots, from })
			j.t.log("log.start_point", map[string]any{"article": spots, "date": from, "group": j.app.Groups.Spots})
		}
		if _, err := j.m.Settings.Update(ctx, func(a *settings.App) error { a.RetrieveFrom = from; a.SetupStage = "retrieving"; return nil }); err != nil {
			return err
		}
		j.t.endPhase(PhaseLocate, StateDone)
	}
	// Everything from the start article on is imported (only the retention
	// limit applies); older articles are for the backfill.
	if !j.phaseDone(PhaseHeaders) {
		if err := j.headersForward(ctx, j.retentionFloor()); err != nil {
			return err
		}
	}
	if !j.phaseDone(PhaseFull) {
		if err := j.fullSpots(ctx); err != nil {
			return err
		}
	}
	if !j.phaseDone(PhaseComments) {
		if err := j.commentsForward(ctx); err != nil {
			return err
		}
	}
	if !j.phaseDone(PhaseModeration) {
		if err := j.reportsForward(ctx); err != nil {
			return err
		}
	}
	if !j.phaseDone(PhaseIndex) {
		j.t.startPhase(PhaseIndex, 0, "")
		for _, q := range []string{
			`INSERT INTO spots_words(spots_words) VALUES ('optimize')`,
			`INSERT INTO spots_tri(spots_tri) VALUES ('optimize')`,
			`INSERT INTO comments_words(comments_words) VALUES ('optimize')`,
			`PRAGMA optimize`,
			`ANALYZE`,
		} {
			if _, err := j.st.DB.W.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		j.t.endPhase(PhaseIndex, StateDone)
		j.t.log("log.phase_done", map[string]any{"phase": PhaseIndex})
	}
	return nil
}

// runNew fetches new spots completely, and nothing else.
func (j *job) runNew(ctx context.Context) error {
	if err := j.headersForward(ctx, j.retentionFloor()); err != nil {
		return err
	}
	return j.fullSpots(ctx)
}

func (j *job) runUpdate(ctx context.Context) error {
	if err := j.runNew(ctx); err != nil {
		return err
	}
	if err := j.commentsForward(ctx); err != nil {
		return err
	}
	return j.reportsForward(ctx)
}

// runBackfill reads older articles, from the oldest checkpoint backwards to
// the configured date (or as far as the server keeps articles).
func (j *job) runBackfill(ctx context.Context) error {
	target := j.app.BackfillTo
	if rf := j.retentionFloor(); rf > target {
		target = rf
	}
	group := j.app.Groups.Spots
	if !j.phaseDone(PhaseLocate) {
		j.t.startPhase(PhaseLocate, 0, group)
		if _, ok := store.Checkpoint(ctx, j.st.DB.R, cpBackTarget); !ok {
			t, err := j.locate(ctx, group, target)
			if err != nil {
				return err
			}
			cps := map[string]int64{cpBackTarget: t}
			if bs, ok := store.Checkpoint(ctx, j.st.DB.R, cpBackSpots); ok {
				cps[cpBackStart] = bs
			}
			if j.app.FetchComments {
				tc, err := j.locate(ctx, j.app.Groups.Comments, target)
				if err != nil {
					return err
				}
				cps[cpBackTargetC] = tc
				if bc, ok := store.Checkpoint(ctx, j.st.DB.R, cpBackComments); ok {
					cps[cpBackStartC] = bc
				}
			}
			err = j.st.DB.Tx(ctx, func(tx *sql.Tx) error {
				for k, v := range cps {
					if err := j.st.SetCheckpoint(ctx, tx, k, v); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		j.t.update(func(p *Progress) { p.Target = target })
		j.t.endPhase(PhaseLocate, StateDone)
	}

	// Spots, newest first.
	if !j.phaseDone(PhaseHeaders) {
		low, _, err := j.group(ctx, group)
		if err != nil {
			return err
		}
		tgt, _ := store.Checkpoint(ctx, j.st.DB.R, cpBackTarget)
		tgt = maxI(tgt, low)
		cur, ok := store.Checkpoint(ctx, j.st.DB.R, cpBackSpots)
		if !ok {
			return errors.New("no backfill checkpoint")
		}
		startAt, ok := store.Checkpoint(ctx, j.st.DB.R, cpBackStart)
		if !ok {
			startAt = cur
		}
		total := maxI(startAt-tgt, 0)
		j.t.startPhase(PhaseHeaders, total, group)
		j.t.advance(PhaseHeaders, maxI(startAt-cur, 0), 0)
		to := cur - 1
		if to >= tgt {
			n := int((to - tgt + overBlock) / overBlock)
			opt := store.ImportOptions{ImportAdult: j.app.ImportAdult, MinStamp: j.retentionFloor()}
			err = ordered(ctx, j, n, func(ctx context.Context, i int) (headerBlock, error) {
				if err := j.pause(ctx); err != nil {
					return headerBlock{}, err
				}
				hi := to - int64(i)*overBlock
				lo := hi - overBlock + 1
				if lo < tgt {
					lo = tgt
				}
				return j.fetchHeaderBlock(ctx, group, lo, hi)
			}, func(_ int, b headerBlock) error {
				var added, removed int
				err := j.st.DB.Tx(ctx, func(tx *sql.Tx) error {
					var err error
					if added, err = j.st.InsertHeaders(ctx, tx, b.spots, opt); err != nil {
						return err
					}
					if removed, err = j.st.ApplyModeration(ctx, tx, b.mods); err != nil {
						return err
					}
					return j.st.SetCheckpoint(ctx, tx, cpBackSpots, b.low)
				})
				if err != nil {
					return err
				}
				j.t.advance(PhaseHeaders, b.high-b.low+1, int64(added))
				j.t.update(func(p *Progress) { p.Spots += int64(added); p.Removed += int64(removed); p.Checkpoint = b.low })
				return nil
			})
			if err != nil {
				return err
			}
		}
		j.t.endPhase(PhaseHeaders, StateDone)
	}
	if !j.phaseDone(PhaseFull) {
		if err := j.fullSpots(ctx); err != nil {
			return err
		}
	}
	if !j.phaseDone(PhaseComments) {
		if !j.app.FetchComments {
			j.t.endPhase(PhaseComments, StateSkipped)
		} else {
			cgroup := j.app.Groups.Comments
			low, _, err := j.group(ctx, cgroup)
			if err != nil {
				return err
			}
			tgt, _ := store.Checkpoint(ctx, j.st.DB.R, cpBackTargetC)
			tgt = maxI(tgt, low)
			cur, ok := store.Checkpoint(ctx, j.st.DB.R, cpBackComments)
			if ok {
				j.t.startPhase(PhaseComments, maxI(cur-tgt, 0), cgroup)
				j.t.setStep(PhaseComments, "overview", "articles", maxI(cur-tgt, 0))
				if err := j.commentsRange(ctx, cgroup, cpBackComments, tgt, cur-1, true); err != nil {
					return err
				}
				if err := j.commentBodies(ctx); err != nil {
					return err
				}
			}
			j.t.endPhase(PhaseComments, StateDone)
		}
	}
	return nil
}

// BackfillState describes how far the backfill has come.
type BackfillState struct {
	Enabled bool    `json:"enabled"`
	Target  int64   `json:"target"`  // date it goes back to (0 = as far as possible)
	Percent float64 `json:"percent"` // of the article range; -1 = not known yet
	Done    bool    `json:"done"`
}

// Backfill returns the backfill state from the checkpoints.
func (m *Manager) Backfill(ctx context.Context) BackfillState {
	app := m.Settings.Get()
	st := BackfillState{Enabled: app.Backfill, Target: app.BackfillTo, Percent: -1}
	tgt, ok1 := store.Checkpoint(ctx, m.Store.DB.R, cpBackTarget)
	start, ok2 := store.Checkpoint(ctx, m.Store.DB.R, cpBackStart)
	cur, ok3 := store.Checkpoint(ctx, m.Store.DB.R, cpBackSpots)
	if ok1 && ok2 && ok3 && start > tgt {
		st.Percent = float64(int(float64(start-cur)/float64(start-tgt)*1000)) / 10
		if st.Percent > 100 {
			st.Percent = 100
		}
	}
	if last, _ := m.Last(ctx, KindBackfill); last != nil && last.Status == StatusCompleted {
		st.Done = true
		st.Percent = 100
	}
	return st
}

// ResetBackfill forgets the backfill target, so a new target date is used.
func (m *Manager) ResetBackfill(ctx context.Context) error {
	m.Cancel(KindBackfill)
	for _, n := range []string{cpBackTarget, cpBackTargetC, cpBackStart, cpBackStartC} {
		if _, err := m.Store.DB.W.ExecContext(ctx, `DELETE FROM checkpoints WHERE name = ?`, n); err != nil {
			return err
		}
	}
	return nil
}
