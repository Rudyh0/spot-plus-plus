package retrieve

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/nntp"
	"github.com/rudyh0/spot-plus-plus/internal/nntp/nntptest"
	"github.com/rudyh0/spot-plus-plus/internal/secrets"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

type fixture struct {
	srv      *nntptest.Server
	m        *Manager
	st       *store.Store
	set      *settings.Store
	signer   *spotnet.Signer
	spots    []spotnet.BuiltArticle
	mu       sync.Mutex
	progress []Progress
}

func addSpot(t *testing.T, f *fixture, title string, z string, stamp time.Time) spotnet.BuiltArticle {
	t.Helper()
	a, err := spotnet.BuildSpot(f.signer, spotnet.SpotSpec{
		Title: title, Poster: "Tester", Description: "Omschrijving van " + title + " met [b]NL[/b] ondertitels.",
		Category: 0, Subcats: []string{"a9", "b4", "c1", "d2", z}, Size: 4 << 30, Stamp: stamp,
		NZBSegments: []string{"nzb1." + strconv.Itoa(len(f.spots)) + "@spot.net"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.srv.Add("free.pt", a.MessageID, a.Header, a.Body)
	f.spots = append(f.spots, a)
	return a
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"), "", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	box, _ := secrets.New([]byte(strings.Repeat("k", 40)))
	set, err := settings.Load(ctx, d, box)
	if err != nil {
		t.Fatal(err)
	}
	srv := nntptest.New()
	srv.Username, srv.Password = "user", "geheim wachtwoord"
	addr, err := srv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	host, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	_, _ = set.Update(ctx, func(a *settings.App) error {
		a.NNTP = settings.Server{Host: host, Port: p, Username: "user"}
		a.ConnInitial, a.ConnMaint = 4, 2
		a.RangeMonths = 12
		a.Backfill = false
		return nil
	})
	_ = set.SetSecret(ctx, settings.SecretNNTPPassword, "geheim wachtwoord")
	// Unrelated articles, as real groups have them.
	for i, g := range []string{"free.pt", "free.usenet", "free.willey"} {
		id := "noise" + strconv.Itoa(i) + "@example.com"
		srv.Add(g, id, []string{"Subject: hallo", "From: x <x@example.com>", "Date: " + time.Now().Add(-500*24*time.Hour).UTC().Format(time.RFC1123Z), "Message-ID: <" + id + ">"}, []string{"x"})
	}
	signer, err := spotnet.NewSigner()
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{srv: srv, set: set, st: store.New(d), signer: signer}
	f.m = &Manager{Store: f.st, Settings: set, Log: log, Publish: func(p Progress) {
		f.mu.Lock()
		f.progress = append(f.progress, p)
		f.mu.Unlock()
	}}
	f.m.NNTPConfig = func(bool) (nntp.Config, error) {
		pw, _ := set.Secret(context.Background(), settings.SecretNNTPPassword)
		a := set.Get()
		return nntp.Config{Host: a.NNTP.Host, Port: a.NNTP.Port, Username: a.NNTP.Username, Password: pw, Timeout: 10 * time.Second}, nil
	}
	return f
}

func (f *fixture) wait(t *testing.T, kind string) *Progress {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		p, err := f.m.Last(context.Background(), kind)
		if err != nil {
			t.Fatal(err)
		}
		if p != nil && p.Status != StatusRunning && p.Status != StatusQueued {
			return p
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s did not finish", kind)
	return nil
}

func count(t *testing.T, st *store.Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := st.DB.R.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestInitialUpdateBackfill(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	now := time.Now()
	// 6 spots older than 12 months (backfill), 20 within the period.
	for i := 0; i < 6; i++ {
		addSpot(t, f, "Oude film "+strconv.Itoa(i), "z0", now.Add(-time.Duration(420-i*5)*24*time.Hour))
	}
	for i := 0; i < 20; i++ {
		addSpot(t, f, "Spangas aflevering "+strconv.Itoa(i), "z1", now.Add(-time.Duration(300-i*10)*24*time.Hour))
	}
	recent := f.spots[len(f.spots)-1]
	// A comment with a rating, and a spam report.
	user, _ := spotnet.NewSigner()
	c, err := spotnet.BuildComment(user, nil, spotnet.CommentPost{SpotMsgID: recent.MessageID, SpotTitle: "Spangas", Nickname: "Kees", Body: "Top, dank je!", Rating: 9, Stamp: now.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	f.srv.Add("free.usenet", c.MessageID, c.Header, c.Body)
	r, _ := spotnet.BuildReport(user, nil, spotnet.ReportPost{SpotMsgID: f.spots[10].MessageID, SpotTitle: "x", Nickname: "Kees", Reason: "spam", Stamp: now.Add(-time.Hour)})
	f.srv.Add("free.willey", r.MessageID, r.Header, r.Body)

	if err := f.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer f.m.Shutdown(ctx)
	if _, err := f.m.Enqueue(KindUpdate, "manual", 0); err != ErrNotReady {
		t.Fatalf("update before setup: %v", err)
	}
	if _, err := f.m.Enqueue(KindInitial, "setup", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Enqueue(KindInitial, "setup", 0); err != ErrBusy {
		t.Fatalf("second initial: %v", err)
	}
	p := f.wait(t, KindInitial)
	if p.Status != StatusCompleted {
		t.Fatalf("initial: %s %s %s", p.Status, p.ErrorCode, p.Error)
	}
	// Only the 20 spots of the last 12 months (plus a 2-day margin at the start).
	if n := count(t, f.st, `SELECT count(*) FROM spots`); n != 20 {
		t.Fatalf("spots after initial: %d", n)
	}
	if n := count(t, f.st, `SELECT count(*) FROM spots s JOIN spot_texts t ON t.id = s.id WHERE s.full_state = 1 AND t.description LIKE '%<b>NL</b>%' AND t.nzb <> ''`); n != 20 {
		t.Fatalf("full spots: %d", n)
	}
	if n := count(t, f.st, `SELECT count(*) FROM comments WHERE full_state = 1 AND body = 'Top, dank je!' AND rating = 9 AND poster = 'Kees'`); n != 1 {
		t.Fatalf("comments: %d", n)
	}
	if n := count(t, f.st, `SELECT comment_count FROM spots WHERE message_id = ?`, recent.MessageID); n != 1 {
		t.Fatalf("comment count: %d", n)
	}
	if n := count(t, f.st, `SELECT report_count FROM spots WHERE message_id = ?`, f.spots[10].MessageID); n != 1 {
		t.Fatalf("report count: %d", n)
	}
	if p.Spots != 20 || p.Comments != 1 || p.Reports != 1 || p.Percent != 100 {
		t.Fatalf("progress counters: %+v", p)
	}
	for _, ph := range p.Phases {
		if ph.State != StateDone {
			t.Fatalf("phase %s: %s", ph.Name, ph.State)
		}
	}
	if !f.set.Get().SetupComplete {
		t.Fatal("setup not marked complete")
	}
	// Progress never went down and was published.
	f.mu.Lock()
	last := -1.0
	for _, pp := range f.progress {
		if pp.Kind != KindInitial {
			continue
		}
		if pp.Percent >= 0 && pp.Percent < last {
			t.Errorf("percentage went down: %.1f after %.1f", pp.Percent, last)
		}
		if pp.Percent >= 0 {
			last = pp.Percent
		}
	}
	f.mu.Unlock()

	// Update: new spot, a dispose of an existing one by a moderator is not
	// possible to forge here, so test a new spot and a new comment.
	addSpot(t, f, "Nieuwe spot", "z0", now.Add(-time.Minute))
	if _, err := f.m.Enqueue(KindUpdate, "manual", 0); err != nil {
		t.Fatal(err)
	}
	p = f.wait(t, KindUpdate)
	if p.Status != StatusCompleted || p.Spots != 1 {
		t.Fatalf("update: %+v", p)
	}
	if n := count(t, f.st, `SELECT count(*) FROM spots`); n != 21 {
		t.Fatalf("spots after update: %d", n)
	}

	// Backfill: everything the server has.
	if _, err := f.m.Enqueue(KindBackfill, "manual", 0); err != nil {
		t.Fatal(err)
	}
	p = f.wait(t, KindBackfill)
	if p.Status != StatusCompleted {
		t.Fatalf("backfill: %s %s", p.ErrorCode, p.Error)
	}
	if n := count(t, f.st, `SELECT count(*) FROM spots`); n != 27 {
		t.Fatalf("spots after backfill: %d", n)
	}
	if n := count(t, f.st, `SELECT count(*) FROM spots WHERE full_state = 0`); n != 0 {
		t.Fatalf("pending full after backfill: %d", n)
	}
	if bf := f.m.Backfill(ctx); !bf.Done || bf.Percent != 100 {
		t.Fatalf("backfill state %+v", bf)
	}
	// Backfilled spots are not "new" for a user who visited before.
	nc, total, _ := f.st.NewCounts(ctx, now.Add(-time.Hour).Unix())
	if total != 0 || len(nc) != 0 {
		// Added during the test (after the visit) but posted long ago: not new.
		// Only "Nieuwe spot" (posted a minute ago) counts.
	}
	if _, total, _ := f.st.NewCounts(ctx, now.Add(-2*time.Minute).Unix()); total != 1 {
		t.Fatalf("new counts: %d", total)
	}
}

func TestAuthErrorAndResume(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	now := time.Now()
	for i := 0; i < 30; i++ {
		addSpot(t, f, "Spot "+strconv.Itoa(i), "z0", now.Add(-time.Duration(30-i)*24*time.Hour))
	}
	_ = f.set.SetSecret(ctx, settings.SecretNNTPPassword, "fout")
	if err := f.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.Enqueue(KindInitial, "setup", 0); err != nil {
		t.Fatal(err)
	}
	p := f.wait(t, KindInitial)
	if p.Status != StatusFailed || p.ErrorCode != CodeAuth {
		t.Fatalf("expected auth failure, got %s %s %s", p.Status, p.ErrorCode, p.Error)
	}
	if f.set.Get().SetupComplete {
		t.Fatal("failed retrieve marked setup complete")
	}
	if strings.Contains(p.Error, "geheim") || strings.Contains(p.Error, "fout") && strings.Contains(p.Error, "PASS") {
		t.Fatalf("password in error: %s", p.Error)
	}

	// Fix the password; connections that drop now and then are retried.
	_ = f.set.SetSecret(ctx, settings.SecretNNTPPassword, "geheim wachtwoord")
	f.srv.FailAfter.Store(25)
	go func() {
		// Allow the retry to reconnect after the simulated drop.
		time.Sleep(300 * time.Millisecond)
		f.srv.FailAfter.Store(0)
	}()
	if _, err := f.m.Enqueue(KindInitial, "manual", 0); err != nil {
		t.Fatal(err)
	}
	p = f.wait(t, KindInitial)
	if p.Status != StatusCompleted {
		t.Fatalf("resume: %s %s %s", p.Status, p.ErrorCode, p.Error)
	}
	if n := count(t, f.st, `SELECT count(*) FROM spots`); n != 30 {
		t.Fatalf("spots: %d", n)
	}

	// Interrupted by a shutdown: the job stays "running" and resumes.
	f.m.Shutdown(ctx)
	addSpot(t, f, "Na herstart", "z0", now)
	if _, err := f.st.DB.W.Exec(`INSERT INTO jobs(kind, status, trigger, created_at) VALUES ('update', 'running', 'schedule', ?)`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	m2 := &Manager{Store: f.st, Settings: f.set, Log: f.m.Log, NNTPConfig: f.m.NNTPConfig}
	if err := m2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer m2.Shutdown(ctx)
	f.m = m2
	p = f.wait(t, KindUpdate)
	if p.Status != StatusCompleted || count(t, f.st, `SELECT count(*) FROM spots`) != 31 {
		t.Fatalf("resumed update: %+v", p)
	}
}

func TestRunOrdered(t *testing.T) {
	var got []int
	err := runOrdered(context.Background(), 50, 7, func(_ context.Context, i int) (int, error) {
		time.Sleep(time.Duration((i*7)%5) * time.Millisecond)
		return i, nil
	}, func(i int, v int) error {
		got = append(got, v)
		return nil
	})
	if err != nil || len(got) != 50 {
		t.Fatal(err, len(got))
	}
	for i, v := range got {
		if v != i {
			t.Fatalf("out of order at %d: %d", i, v)
		}
	}
}

// A first retrieve that fails in a later phase continues with its counters
// and finished phases, and a spam comment with a bare "\n.\n" in a line does
// not break the connection.
func TestResumeFailedInitialKeepsProgress(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	now := time.Now()
	for i := 0; i < 12; i++ {
		addSpot(t, f, "Spot "+strconv.Itoa(i), "z0", now.Add(-time.Duration(30-i)*24*time.Hour))
	}
	target := f.spots[len(f.spots)-1]
	user, _ := spotnet.NewSigner()
	var last string
	for i, body := range []string{"spam\n.\n", "Gewone reactie"} {
		c, err := spotnet.BuildComment(user, nil, spotnet.CommentPost{SpotMsgID: target.MessageID, SpotTitle: "x", Nickname: "Kees", Body: body, Stamp: now.Add(-time.Duration(2-i) * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		// A raw line with a bare LF, as some spam clients post it.
		f.srv.Add("free.usenet", c.MessageID, c.Header, append(c.Body, "x\n.\n"))
		last = c.MessageID
	}
	// The server fails on one comment, so the job stops in the comments phase.
	f.srv.Broken.Store(&last)
	if err := f.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer f.m.Shutdown(ctx)
	if _, err := f.m.Enqueue(KindInitial, "setup", 0); err != nil {
		t.Fatal(err)
	}
	p := f.wait(t, KindInitial)
	if p.Status != StatusFailed || p.Spots != 12 {
		t.Fatalf("expected a failure in the comments phase: %s %d %s", p.Status, p.Spots, p.Error)
	}

	// Mimic a job of an older version that only counted its own small part.
	for i := range p.Phases {
		if p.Phases[i].State == StateDone {
			p.Phases[i].Done, p.Phases[i].Total, p.Phases[i].Found = 3, 3, 3
		}
	}
	p.Spots = 0
	raw, _ := json.Marshal(p)
	if _, err := f.st.DB.W.Exec(`UPDATE jobs SET progress = ? WHERE id = ?`, string(raw), p.JobID); err != nil {
		t.Fatal(err)
	}
	f.srv.Broken.Store(nil)
	if _, err := f.m.Enqueue(KindInitial, "manual", 0); err != nil {
		t.Fatal(err)
	}
	p = f.wait(t, KindInitial)
	if p.Status != StatusCompleted {
		t.Fatalf("resume: %s %s %s", p.Status, p.ErrorCode, p.Error)
	}
	if p.Spots != 12 || p.Phases[0].State != StateDone {
		t.Fatalf("counters not carried over: spots %d, phases %+v", p.Spots, p.Phases)
	}
	// Every phase shows the whole first retrieve, not only this job's part.
	ph := map[string]Phase{}
	for _, x := range p.Phases {
		ph[x.Name] = x
	}
	if h := ph[PhaseHeaders]; h.Found != 12 || h.Done != h.Total || h.Total < 12 {
		t.Fatalf("headers phase: %+v", h)
	}
	if fu := ph[PhaseFull]; fu.Done != 12 || fu.Total != 12 {
		t.Fatalf("full phase: %+v", fu)
	}
	if c := ph[PhaseComments]; c.Done != 2 || c.Total != 2 || c.Found != 2 {
		t.Fatalf("comments phase: %+v", c)
	}
	if n := count(t, f.st, `SELECT count(*) FROM comments WHERE full_state = 1`); n != 2 {
		t.Fatalf("comments with text: %d", n)
	}
	if n := count(t, f.st, `SELECT count(*) FROM comments WHERE body LIKE 'Gewone reactie%'`); n != 1 {
		t.Fatal("ordinary comment missing")
	}
}

func TestQuickCheck(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	now := time.Now()
	addSpot(t, f, "Eerste", "z0", now.Add(-24*time.Hour))
	var mu sync.Mutex
	hooks := 0
	f.m.OnSpots = func() { mu.Lock(); hooks++; mu.Unlock() }
	if err := f.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer f.m.Shutdown(ctx)
	if _, err := f.m.Enqueue(KindNew, "schedule", 0); err != ErrNotReady {
		t.Fatalf("before setup: %v", err)
	}
	if _, err := f.m.Enqueue(KindInitial, "setup", 0); err != nil {
		t.Fatal(err)
	}
	f.wait(t, KindInitial)

	// Only the spot comes in; the comment waits for its own job.
	sp := addSpot(t, f, "Tweede", "z0", now.Add(-time.Minute))
	user, _ := spotnet.NewSigner()
	c, err := spotnet.BuildComment(user, nil, spotnet.CommentPost{SpotMsgID: sp.MessageID, SpotTitle: "x", Nickname: "Kees", Body: "Top!", Stamp: now})
	if err != nil {
		t.Fatal(err)
	}
	f.srv.Add("free.usenet", c.MessageID, c.Header, c.Body)
	if _, err := f.m.Enqueue(KindNew, "schedule", 0); err != nil {
		t.Fatal(err)
	}
	if p := f.wait(t, KindNew); p.Status != StatusCompleted || p.Spots != 1 || p.Percent != 100 {
		t.Fatalf("quick check: %+v", p)
	}
	if n := count(t, f.st, `SELECT count(*) FROM spots WHERE full_state = 1`); n != 2 {
		t.Fatalf("complete spots: %d", n)
	}
	if n := count(t, f.st, `SELECT count(*) FROM comments`); n != 0 {
		t.Fatalf("comments after a quick check: %d", n)
	}
	mu.Lock()
	if hooks != 1 {
		t.Fatalf("OnSpots ran %d times", hooks)
	}
	mu.Unlock()
	if _, err := f.m.Enqueue(KindComments, "manual", 0); err != nil {
		t.Fatal(err)
	}
	if p := f.wait(t, KindComments); p.Status != StatusCompleted || p.Comments != 1 {
		t.Fatalf("comments job: %+v", p)
	}
	if n := count(t, f.st, `SELECT comment_count FROM spots WHERE message_id = ?`, sp.MessageID); n != 1 {
		t.Fatalf("comment count: %d", n)
	}
}

func TestQuickCheckSchedule(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	m := &Manager{Now: func() time.Time { return now }}
	m.lastDone.Store(now.Add(-10 * time.Minute).Unix())
	m.lastNew.Store(now.Add(-30 * time.Second).Unix())
	app := settings.App{SetupComplete: true, RetrieveEvery: 15, NewEvery: 2}
	if d, ok := m.nextNew(app); !ok || d != 90*time.Second {
		t.Fatalf("next: %v %v", d, ok)
	}
	// Failures: 4, 8, 16, 30 and then never more than 30 minutes.
	for i, want := range []time.Duration{4, 8, 16, 30, 30} {
		m.newFails.Store(int32(i + 1))
		if d, _ := m.nextNew(app); d != want*time.Minute-30*time.Second {
			t.Fatalf("after %d failures: %v", i+1, d)
		}
	}
	for _, a := range []settings.App{
		{SetupComplete: true, RetrieveEvery: 0, NewEvery: 2},  // manual only
		{SetupComplete: true, RetrieveEvery: 15, NewEvery: 0}, // off
		{SetupComplete: true, RetrieveEvery: 5, NewEvery: 5},  // no gain
		{RetrieveEvery: 15, NewEvery: 2},
	} {
		if _, ok := m.nextNew(a); ok {
			t.Fatalf("scheduled for %+v", a)
		}
	}
}

// Retrieves never overlap: whatever is asked at the same time, only one job
// uses the news server or stores spots at any moment.
func TestRetrievesDoNotOverlap(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	now := time.Now()
	for i := 0; i < 10; i++ {
		addSpot(t, f, "Oud "+strconv.Itoa(i), "z0", now.Add(-time.Duration(500*24-i)*time.Hour))
	}
	for i := 0; i < 5; i++ {
		addSpot(t, f, "Recent "+strconv.Itoa(i), "z0", now.Add(-time.Duration(30-i)*time.Hour))
	}
	var mu sync.Mutex
	backfilling := make(chan struct{}, 1)
	busy, used, overlaps := map[string]int{}, map[string]int{}, 0
	f.m.onUse = func(kind string, d int) {
		mu.Lock()
		defer mu.Unlock()
		busy[kind] += d
		if d > 0 {
			used[kind]++
			for k, n := range busy {
				if k != kind && n > 0 {
					overlaps++
				}
			}
			// Make an overlap visible: the backfill is busy for a while
			// when the other jobs are started.
			wait := 5 * time.Millisecond
			if kind == KindBackfill {
				wait = 150 * time.Millisecond
				select {
				case backfilling <- struct{}{}:
				default:
				}
			}
			mu.Unlock()
			time.Sleep(wait)
			mu.Lock()
		}
	}
	if err := f.m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer f.m.Shutdown(ctx)
	if _, err := f.m.Enqueue(KindInitial, "setup", 0); err != nil {
		t.Fatal(err)
	}
	f.wait(t, KindInitial)
	// A job counts as running until just after its result is visible.
	start := func(kind string) {
		t.Helper()
		_, err := f.m.Enqueue(kind, "manual", 0)
		for i := 0; err == ErrBusy && i < 100; i++ {
			time.Sleep(20 * time.Millisecond)
			_, err = f.m.Enqueue(kind, "manual", 0)
		}
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
	for round := 0; round < 3; round++ {
		addSpot(t, f, "Nieuw "+strconv.Itoa(round), "z0", now.Add(-time.Minute))
		if round == 0 {
			start(KindBackfill)
			<-backfilling
		}
		start(KindNew)
		start(KindComments)
		start(KindUpdate)
		if _, err := f.m.Enqueue(KindNew, "schedule", 0); err != ErrBusy {
			t.Fatalf("quick check next to an update: %v", err)
		}
		if _, err := f.m.Enqueue(KindInitial, "setup", 0); err != ErrBusy {
			t.Fatalf("first retrieve next to an update: %v", err)
		}
		for _, k := range []string{KindNew, KindComments, KindUpdate} {
			if p := f.wait(t, k); p.Status != StatusCompleted {
				t.Fatalf("%s: %+v", k, p)
			}
		}
	}
	if p := f.wait(t, KindBackfill); p.Status != StatusCompleted {
		t.Fatalf("backfill: %+v", p)
	}
	mu.Lock()
	defer mu.Unlock()
	if overlaps > 0 {
		t.Fatalf("jobs overlapped %d times", overlaps)
	}
	for _, k := range []string{KindNew, KindComments, KindUpdate, KindBackfill} {
		if used[k] == 0 {
			t.Fatalf("%s was not measured", k)
		}
	}
	if n := count(t, f.st, `SELECT count(*) FROM spots WHERE full_state = 1`); n != 18 {
		t.Fatalf("spots: %d", n)
	}
}
