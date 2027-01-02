// Package retrieve fetches spots, comments and reports from Usenet. Jobs
// (first retrieve, update, backfill, cleanup) run one per kind, store a
// checkpoint in the same transaction as the data, and resume after a restart.
package retrieve

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/nntp"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

// ErrBusy is returned when a job of that kind is already queued or running.
var ErrBusy = errors.New("a job of this kind is already running")

// ErrNotReady is returned when an update is requested before the first
// retrieve completed.
var ErrNotReady = errors.New("the first retrieve has not completed")

// ErrCommentsOff is returned when comments are requested while fetching
// them is switched off.
var ErrCommentsOff = errors.New("comments are not fetched")

// maxNewGap is the longest pause between two checks for new spots after
// failures.
const maxNewGap = 30 * time.Minute

// Manager runs and schedules jobs.
type Manager struct {
	Store    *store.Store
	Settings *settings.Store
	Log      *slog.Logger

	// Publish receives progress updates (at most a few per second).
	Publish func(Progress)
	// Cleanup runs the daily maintenance (retention, caches, backups).
	Cleanup func(ctx context.Context) error
	// OnSpots runs when a job has stored new spots completely (release
	// name, IDs and NZB references are known). It must not block.
	OnSpots func()
	// Now is the clock (tests).
	Now func() time.Time
	// Dial overrides the NNTP configuration (tests).
	NNTPConfig func(post bool) (nntp.Config, error)

	mu       sync.Mutex
	running  map[string]*run
	updating atomic.Int32                 // running updates and checks; the backfill waits
	work     chan struct{}                // held by every job but the backfill and cleanup
	gate     sync.RWMutex                 // and this too; the backfill shares it per request
	onUse    func(kind string, delta int) // tests: a job uses the server or stores
	wg       sync.WaitGroup
	ctx      context.Context
	stop     context.CancelFunc
	wake     chan struct{}
	nextRun  atomic.Int64
	lastDone atomic.Int64
	lastNew  atomic.Int64 // end of the last check for new spots
	newFails atomic.Int32 // checks for new spots that failed in a row
}

// foreground reports whether a kind is part of the regular maintenance. Such
// jobs run one at a time and go before the backfill.
func foreground(kind string) bool {
	return kind == KindUpdate || kind == KindNew || kind == KindComments
}

type run struct {
	id      int64
	kind    string
	cancel  context.CancelCauseFunc
	tracker *tracker
}

var errUserCancel = errors.New("cancelled by user")

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Start resumes interrupted jobs and starts the scheduler.
func (m *Manager) Start(parent context.Context) error {
	m.mu.Lock()
	m.running = map[string]*run{}
	m.ctx, m.stop = context.WithCancel(parent)
	m.wake = make(chan struct{}, 1)
	m.work = make(chan struct{}, 1)
	m.mu.Unlock()

	rows, err := m.Store.DB.R.QueryContext(m.ctx, `SELECT id, kind, trigger, progress FROM jobs WHERE status IN ('queued', 'running') ORDER BY id`)
	if err != nil {
		return err
	}
	type pending struct {
		id        int64
		kind, trg string
		prog      string
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.kind, &p.trg, &p.prog); err == nil {
			todo = append(todo, p)
		}
	}
	rows.Close()
	for _, p := range todo {
		var prog Progress
		_ = json.Unmarshal([]byte(p.prog), &prog)
		m.Log.Info("resuming interrupted job", "kind", p.kind, "job", p.id)
		m.launch(p.id, p.kind, p.trg, &prog)
	}
	m.wg.Add(1)
	go m.scheduler()
	return nil
}

// Shutdown stops all jobs and waits for them (the current block is
// committed or rolled back; checkpoints are always consistent).
func (m *Manager) Shutdown(ctx context.Context) {
	if m.stop == nil {
		return
	}
	m.stop()
	done := make(chan struct{})
	go func() { m.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Enqueue starts a job of a kind and returns its ID. A first retrieve that
// failed or was stopped continues with its counters and finished phases.
func (m *Manager) Enqueue(kind, trigger string, userID int64) (int64, error) {
	return m.enqueue(kind, trigger, userID, kind == KindInitial)
}

// EnqueueFresh starts a job without taking over an earlier one's progress
// (used after the checkpoints were reset).
func (m *Manager) EnqueueFresh(kind, trigger string, userID int64) (int64, error) {
	return m.enqueue(kind, trigger, userID, false)
}

// unfinished returns the progress of the latest job of a kind when that job
// failed or was stopped.
func (m *Manager) unfinished(kind string) *Progress {
	var status, raw string
	err := m.Store.DB.R.QueryRowContext(m.ctx, `SELECT status, progress FROM jobs WHERE kind = ? ORDER BY id DESC LIMIT 1`, kind).Scan(&status, &raw)
	if err != nil || (status != StatusFailed && status != StatusCancelled) {
		return nil
	}
	var p Progress
	if json.Unmarshal([]byte(raw), &p) != nil {
		return nil
	}
	if kind == KindInitial {
		// Before setup completes every spot comes from the first retrieve, so
		// the index is the reliable count (older versions reset it on resume).
		var n int64
		if m.Store.DB.R.QueryRowContext(m.ctx, `SELECT count(*) FROM spots`).Scan(&n) == nil && n > p.Spots {
			p.Spots = n
		}
	}
	return &p
}

func (m *Manager) enqueue(kind, trigger string, userID int64, carry bool) (int64, error) {
	if kind != KindInitial && kind != KindBackfill && kind != KindCleanup && !foreground(kind) {
		return 0, errors.New("unknown job kind")
	}
	app := m.Settings.Get()
	if (foreground(kind) || kind == KindBackfill) && !app.SetupComplete {
		return 0, ErrNotReady
	}
	m.mu.Lock()
	if _, ok := m.running[kind]; ok {
		m.mu.Unlock()
		return 0, ErrBusy
	}
	if foreground(kind) || kind == KindBackfill {
		if _, ok := m.running[KindInitial]; ok {
			m.mu.Unlock()
			return 0, ErrBusy
		}
	}
	if kind == KindInitial {
		for k := range m.running {
			if k != KindCleanup {
				m.mu.Unlock()
				return 0, ErrBusy
			}
		}
	}
	if kind == KindNew {
		// An update fetches the new spots too.
		if _, ok := m.running[KindUpdate]; ok {
			m.mu.Unlock()
			return 0, ErrBusy
		}
	}
	m.mu.Unlock()
	var resume *Progress
	if carry {
		resume = m.unfinished(kind) // before the new row exists
	}
	var uid any
	if userID > 0 {
		uid = userID
	}
	res, err := m.Store.DB.W.ExecContext(m.ctx, `INSERT INTO jobs(kind, status, trigger, created_at, user_id) VALUES (?, 'queued', ?, ?, ?)`, kind, trigger, m.now().Unix(), uid)
	if err != nil {
		if isUnique(err) {
			return 0, ErrBusy
		}
		return 0, err
	}
	id, _ := res.LastInsertId()
	m.launch(id, kind, trigger, resume)
	return id, nil
}

func isUnique(err error) bool {
	return err != nil && (contains(err.Error(), "UNIQUE") || contains(err.Error(), "constraint"))
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// RefreshComments fetches the comments placed since the last time. It
// returns the kind of job that brings them: a running update does so too,
// and a second request joins the first. An empty kind means they were
// fetched moments ago.
func (m *Manager) RefreshComments(ctx context.Context, userID int64) (string, error) {
	app := m.Settings.Get()
	if !app.SetupComplete {
		return "", ErrNotReady
	}
	if !app.FetchComments {
		return "", ErrCommentsOff
	}
	if kind := m.CommentsRunning(); kind != "" {
		return kind, nil
	}
	if m.now().Unix()-m.CommentsAt(ctx) < 15 {
		return "", nil
	}
	_, err := m.Enqueue(KindComments, "manual", userID)
	if err != nil && !(errors.Is(err, ErrBusy) && m.CommentsRunning() != "") {
		return "", err
	}
	return KindComments, nil
}

// CommentsRunning returns the kind of the running job that fetches
// comments, or "".
func (m *Manager) CommentsRunning() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range []string{KindComments, KindUpdate} {
		if _, ok := m.running[k]; ok {
			return k
		}
	}
	return ""
}

// CommentsAt is when the comments were last fetched completely (0 = never).
func (m *Manager) CommentsAt(ctx context.Context) int64 {
	var t int64
	_ = m.Store.DB.R.QueryRowContext(ctx, `SELECT updated_at FROM checkpoints WHERE name = ?`, cpComments).Scan(&t)
	return t
}

// Cancel stops a running job of a kind. Its checkpoints stay, so a later
// job continues where it stopped.
func (m *Manager) Cancel(kind string) bool {
	m.mu.Lock()
	r, ok := m.running[kind]
	m.mu.Unlock()
	if ok {
		r.cancel(errUserCancel)
	}
	return ok
}

// Running returns the progress of the running jobs.
func (m *Manager) Running() []Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Progress
	for _, r := range m.running {
		out = append(out, r.tracker.snapshot())
	}
	return out
}

// Last returns the most recent job of a kind (running or finished).
func (m *Manager) Last(ctx context.Context, kind string) (*Progress, error) {
	m.mu.Lock()
	if r, ok := m.running[kind]; ok {
		p := r.tracker.snapshot()
		m.mu.Unlock()
		return &p, nil
	}
	m.mu.Unlock()
	var raw, status, errMsg string
	var id, started, finished int64
	err := m.Store.DB.R.QueryRowContext(ctx, `SELECT id, status, progress, error, started_at, finished_at FROM jobs WHERE kind = ? ORDER BY id DESC LIMIT 1`, kind).
		Scan(&id, &status, &raw, &errMsg, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p Progress
	_ = json.Unmarshal([]byte(raw), &p)
	p.JobID, p.Kind, p.Status = id, kind, status
	if p.Error == "" {
		p.Error = errMsg
	}
	p.StartedAt, p.FinishedAt = started, finished
	if p.Phases == nil {
		p.Phases = phasesFor(kind)
	}
	return &p, nil
}

// NextRun returns when the next scheduled update starts (0 = not scheduled).
func (m *Manager) NextRun() int64 { return m.nextRun.Load() }

// Reschedule recomputes the next update (after a settings change).
func (m *Manager) Reschedule() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) scheduler() {
	defer m.wg.Done()
	var lc sql.NullInt64
	_ = m.Store.DB.R.QueryRow(`SELECT max(finished_at) FROM jobs WHERE kind = 'cleanup'`).Scan(&lc)
	lastCleanup := time.Unix(lc.Int64, 0)
	for {
		app := m.Settings.Get()
		var wait time.Duration = time.Hour
		if app.SetupComplete && app.RetrieveEvery > 0 {
			last := time.Unix(m.lastUpdateEnd(), 0)
			next := last.Add(time.Duration(app.RetrieveEvery) * time.Minute)
			if next.Before(m.now()) {
				next = m.now()
			}
			m.nextRun.Store(next.Unix())
			wait = next.Sub(m.now())
		} else {
			m.nextRun.Store(0)
		}
		if wait < time.Second {
			if _, err := m.Enqueue(KindUpdate, "schedule", 0); err != nil && !errors.Is(err, ErrBusy) && !errors.Is(err, ErrNotReady) {
				m.Log.Warn("scheduled update not started", "err", err)
			}
			wait = time.Minute // re-evaluated when the job ends
		}
		if due, ok := m.nextNew(app); ok {
			if due < time.Second {
				if _, err := m.Enqueue(KindNew, "schedule", 0); err != nil && !errors.Is(err, ErrBusy) && !errors.Is(err, ErrNotReady) {
					m.Log.Warn("check for new spots not started", "err", err)
				}
				due = time.Minute // re-evaluated when the job ends
			}
			wait = min(wait, due)
		}
		if app.SetupComplete && time.Since(lastCleanup) > 24*time.Hour && m.Cleanup != nil {
			lastCleanup = time.Now()
			if _, err := m.Enqueue(KindCleanup, "schedule", 0); err != nil && !errors.Is(err, ErrBusy) {
				m.Log.Warn("cleanup not started", "err", err)
			}
		}
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-time.After(wait):
		}
	}
}

// nextNew returns how long until the next check for new spots between two
// updates; ok is false when those checks are off. After failures the pause
// doubles, so a server that refuses us is not asked every few minutes.
func (m *Manager) nextNew(app settings.App) (due time.Duration, ok bool) {
	if !app.SetupComplete || app.NewEvery <= 0 || app.RetrieveEvery <= app.NewEvery {
		return 0, false
	}
	gap := time.Duration(app.NewEvery) * time.Minute
	for i := int32(0); i < m.newFails.Load() && gap < maxNewGap; i++ {
		gap *= 2
	}
	gap = min(gap, maxNewGap)
	last := time.Unix(max(m.lastNew.Load(), m.lastUpdateEnd()), 0)
	return max(last.Add(gap).Sub(m.now()), 0), true
}

func (m *Manager) lastUpdateEnd() int64 {
	if v := m.lastDone.Load(); v > 0 {
		return v
	}
	var t sql.NullInt64
	_ = m.Store.DB.R.QueryRow(`SELECT max(finished_at) FROM jobs WHERE kind IN ('update', 'initial') AND status IN ('completed', 'failed')`).Scan(&t)
	m.lastDone.Store(t.Int64)
	return t.Int64
}

// launch starts the goroutine of a job.
func (m *Manager) launch(id int64, kind, trigger string, resume *Progress) {
	ctx, cancel := context.WithCancelCause(m.ctx)
	p := Progress{JobID: id, Kind: kind, Status: StatusRunning, Trigger: trigger, Phases: phasesFor(kind), Percent: -1, StartedAt: m.now().Unix()}
	if resume != nil && len(resume.Phases) == len(p.Phases) {
		// Keep the counters and the log; phases restart from their checkpoints.
		p.Spots, p.Full, p.Comments, p.Reports, p.Removed = resume.Spots, resume.Full, resume.Comments, resume.Reports, resume.Removed
		p.Log, p.StartStamp, p.StartArt, p.Target = resume.Log, resume.StartStamp, resume.StartArt, resume.Target
		if resume.StartedAt > 0 {
			p.StartedAt = resume.StartedAt
		}
		for i := range p.Phases {
			if resume.Phases[i].State == StateDone || resume.Phases[i].State == StateSkipped {
				p.Phases[i] = resume.Phases[i]
			} else {
				p.Phases[i].Found = resume.Phases[i].Found
			}
		}
	}
	r := &run{id: id, kind: kind, cancel: cancel, tracker: newTracker(p, m.now)}
	m.mu.Lock()
	m.running[kind] = r
	m.mu.Unlock()
	if foreground(kind) {
		m.updating.Add(1)
	}
	if resume != nil {
		r.tracker.log("log.resumed", nil)
	} else {
		r.tracker.log("log.started", map[string]any{"trigger": trigger})
	}
	_, _ = m.Store.DB.W.Exec(`UPDATE jobs SET status = 'running', started_at = CASE WHEN started_at = 0 THEN ? ELSE started_at END WHERE id = ?`, m.now().Unix(), id)

	m.wg.Add(2)
	stopPub := make(chan struct{})
	go func() {
		defer m.wg.Done()
		m.publishLoop(r, stopPub)
	}()
	go func() {
		defer m.wg.Done()
		err := m.execute(ctx, r)
		close(stopPub)
		m.finish(ctx, r, err)
	}()
}

func (m *Manager) publishLoop(r *run, stop chan struct{}) {
	pub := time.NewTicker(500 * time.Millisecond)
	defer pub.Stop()
	lastSave := time.Now()
	for {
		select {
		case <-stop:
			return
		case <-pub.C:
			if !r.tracker.takeDirty() {
				continue
			}
			p := r.tracker.snapshot()
			if m.Publish != nil {
				m.Publish(p)
			}
			if time.Since(lastSave) > 2*time.Second {
				m.saveProgress(context.Background(), r.id, p)
				lastSave = time.Now()
			}
		}
	}
}

func (m *Manager) saveProgress(ctx context.Context, id int64, p Progress) {
	b, _ := json.Marshal(p)
	if _, err := m.Store.DB.W.ExecContext(ctx, `UPDATE jobs SET progress = ? WHERE id = ?`, string(b), id); err != nil {
		m.Log.Warn("saving job progress failed", "err", err)
	}
}

func (m *Manager) finish(ctx context.Context, r *run, err error) {
	cause := context.Cause(ctx)
	shutdown := m.ctx.Err() != nil && !errors.Is(cause, errUserCancel)
	status := StatusCompleted
	switch {
	case shutdown:
		// Interrupted by a restart: stays "running" and resumes on start.
		status = StatusRunning
	case errors.Is(cause, errUserCancel):
		status = StatusCancelled
		r.tracker.log("log.cancelled", nil)
	case err != nil:
		status = StatusFailed
		code := errorCode(err)
		r.tracker.update(func(p *Progress) {
			p.Error, p.ErrorCode = err.Error(), code
			if p.Current >= 0 && p.Current < len(p.Phases) && p.Phases[p.Current].State == StateRun {
				p.Phases[p.Current].State = StateFailed
			}
		})
		r.tracker.log("log.failed", map[string]any{"code": code, "error": err.Error()})
		m.Log.Warn("job failed", "kind", r.kind, "job", r.id, "code", code, "err", err)
	default:
		r.tracker.log("log.completed", nil)
	}
	now := m.now().Unix()
	r.tracker.update(func(p *Progress) {
		p.Status = status
		p.Rate, p.ETA = 0, 0
		if status != StatusRunning {
			p.FinishedAt = now
		}
	})
	p := r.tracker.snapshot()
	b, _ := json.Marshal(p)
	bg := context.Background()
	if status == StatusRunning {
		_, _ = m.Store.DB.W.ExecContext(bg, `UPDATE jobs SET progress = ? WHERE id = ?`, string(b), r.id)
	} else {
		errMsg := ""
		if err != nil && status == StatusFailed {
			errMsg = err.Error()
		}
		_, _ = m.Store.DB.W.ExecContext(bg, `UPDATE jobs SET status = ?, progress = ?, error = ?, finished_at = ? WHERE id = ?`, status, string(b), errMsg, now, r.id)
		// Keep the job history short.
		_, _ = m.Store.DB.W.ExecContext(bg, `DELETE FROM jobs WHERE kind = ? AND id NOT IN (SELECT id FROM jobs WHERE kind = ? ORDER BY id DESC LIMIT 50)`, r.kind, r.kind)
	}
	m.mu.Lock()
	delete(m.running, r.kind)
	m.mu.Unlock()
	if foreground(r.kind) {
		m.updating.Add(-1)
	}
	if r.kind == KindUpdate || r.kind == KindInitial {
		m.lastDone.Store(now)
	}
	if r.kind == KindNew {
		m.lastNew.Store(now)
		if status == StatusFailed {
			m.newFails.Add(1)
		} else {
			m.newFails.Store(0)
		}
	}
	// Counting a large index takes a while: after a check for new spots the
	// counts just follow their normal refresh.
	if r.kind != KindNew && r.kind != KindComments {
		m.Store.InvalidateStats()
	}
	if m.Publish != nil {
		m.Publish(p)
	}
	if shutdown {
		return
	}
	// After the first retrieve: mark the installation complete and start
	// the backfill.
	if r.kind == KindInitial && status == StatusCompleted {
		_, _ = m.Settings.Update(bg, func(a *settings.App) error {
			a.SetupComplete = true
			a.SetupStage = "done"
			a.FirstRetrieve = now
			return nil
		})
		if m.Settings.Get().Backfill {
			if _, err := m.Enqueue(KindBackfill, "setup", 0); err != nil && !errors.Is(err, ErrBusy) {
				m.Log.Warn("backfill not started", "err", err)
			}
		}
	}
	m.Reschedule()
}

// execute runs the phases of a job.
func (m *Manager) execute(ctx context.Context, r *run) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			m.Log.Error("job panicked", "kind", r.kind, "panic", rec)
			err = errors.New("internal error")
		}
	}()
	if r.kind == KindCleanup {
		if m.Cleanup == nil {
			return nil
		}
		return m.Cleanup(ctx)
	}
	if r.kind != KindBackfill {
		// Retrieves never overlap: wait for the one that is running, and for
		// the request the backfill is busy with.
		select {
		case m.work <- struct{}{}:
			defer func() { <-m.work }()
		case <-ctx.Done():
			return ctx.Err()
		}
		m.gate.Lock()
		defer m.gate.Unlock()
	}
	j, err := m.newJob(ctx, r)
	if err != nil {
		return err
	}
	defer j.close()
	switch r.kind {
	case KindInitial:
		return j.runInitial(ctx)
	case KindUpdate:
		return j.runUpdate(ctx)
	case KindNew:
		return j.runNew(ctx)
	case KindComments:
		return j.commentsForward(ctx)
	case KindBackfill:
		return j.runBackfill(ctx)
	}
	return nil
}
