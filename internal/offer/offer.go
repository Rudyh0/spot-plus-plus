// Package offer gives new films and episodes to Radarr and Sonarr as soon as
// a retrieve has stored them. The app decides, by its own rules, whether it
// wants the release and downloads it itself; Spot++ only reports what it
// decided.
package offer

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/arr"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

// States of an offered spot.
const (
	StateApproved   = "approved"    // the app wants it and took the NZB
	StateNotFetched = "not_fetched" // the app wants it, but never took the NZB
	StateWaiting    = "waiting"     // it fits, but waits (delay profile, minimum age)
	StateRejected   = "rejected"    // in the library, but not wanted
	StateUnknown    = "unknown"     // the film or series is not in the library
	StateUnreadable = "unreadable"  // the app cannot read the release name
	StateFailed     = "failed"      // the app gave an error for this spot, repeatedly
)

const (
	// maxAge: older spots are not offered. After a longer outage the app's
	// own RSS sync and searches fill the gap.
	maxAge     = 24 * time.Hour
	batch      = 200
	retryAfter = 2 * time.Minute
	maxTries   = 3
	keepRecent = 50
	keepSpots  = 5000
	cursorName = "offer:"
)

// Result is the answer for one spot.
type Result struct {
	App     string   `json:"app"`
	SpotID  int64    `json:"spot_id"`
	Title   string   `json:"title"`
	State   string   `json:"state"`
	Reasons []string `json:"reasons"`
	At      int64    `json:"at"`
}

// Status is the state of the link with one app since the last start.
type Status struct {
	Active    bool   `json:"active"`
	LastRun   int64  `json:"last_run"`   // last time all new spots were offered
	ErrorCode string `json:"error_code"` // arr_auth | arr_down | no_key | internal; "" = fine
	Error     string `json:"error"`
	Offered   int    `json:"offered"`
	Approved  int    `json:"approved"`
}

// Service offers new spots. Run must be running.
type Service struct {
	Store    *store.Store
	Settings *settings.Store
	Log      *slog.Logger
	// Link returns a link to the NZB of a spot that works without a login.
	Link func(ctx context.Context, base string, s *store.Spot) (string, error)
	// Publish is called after a round that offered something.
	Publish func()

	once sync.Once
	wake chan struct{}

	mu      sync.Mutex
	status  map[string]*Status
	results map[int64]*Result
	order   []int64 // spot IDs in results, oldest first
	recent  []*Result
	fetched map[int64]bool // NZBs taken since the offer started

	// Only used by Run.
	done  map[string]map[int64]bool // offered, but the cursor is not past them yet
	tries map[int64]int
}

func (s *Service) init() {
	s.once.Do(func() {
		s.wake = make(chan struct{}, 1)
		s.status = map[string]*Status{arr.Radarr: {}, arr.Sonarr: {}}
		s.results = map[int64]*Result{}
		s.fetched = map[int64]bool{}
		s.done = map[string]map[int64]bool{arr.Radarr: {}, arr.Sonarr: {}}
		s.tries = map[int64]int{}
	})
}

// Kick starts a round soon: there are new spots, or the settings changed.
func (s *Service) Kick() {
	s.init()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run offers new spots until ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.init()
	s.Kick()
	var retry <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-retry:
		}
		retry = nil
		if !s.round(ctx) {
			retry = time.After(retryAfter)
		}
	}
}

// round offers the new spots to both apps; false when an app must be tried
// again.
func (s *Service) round(ctx context.Context) bool {
	app := s.Settings.Get()
	ok, offered := true, 0
	// Both at once, so a slow Radarr does not hold up Sonarr.
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, x := range []struct {
		name, z, secret string
		cfg             settings.ArrApp
	}{{arr.Radarr, "z0", settings.SecretRadarrKey, app.Radarr}, {arr.Sonarr, "z1", settings.SecretSonarrKey, app.Sonarr}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := s.app(ctx, app, x.name, x.z, x.secret, x.cfg)
			s.setError(x.name, err)
			if err != nil && ctx.Err() == nil {
				s.Log.Warn("offering spots stopped", "app", x.name, "err", err)
			}
			mu.Lock()
			defer mu.Unlock()
			ok, offered = ok && err == nil, offered+n
		}()
	}
	wg.Wait()
	if offered > 0 && s.Publish != nil {
		s.Publish()
	}
	return ok
}

var errNoKey = errors.New("no API key")

func (s *Service) setError(name string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status[name]
	st.ErrorCode, st.Error = "", ""
	switch {
	case err == nil, errors.Is(err, context.Canceled):
		return
	case errors.Is(err, errNoKey):
		st.ErrorCode = "no_key"
	case errors.Is(err, arr.ErrAuth):
		st.ErrorCode = "arr_auth"
	case errors.Is(err, arr.ErrDown):
		st.ErrorCode = "arr_down"
	default:
		st.ErrorCode = "internal"
	}
	st.Error = err.Error()
}

// app offers the new spots to one app and moves its cursor. An error means
// the app cannot be used now; the spots not yet offered wait.
func (s *Service) app(ctx context.Context, set settings.App, name, z, secret string, cfg settings.ArrApp) (offered int, err error) {
	base := set.InternalURL
	if base == "" {
		base = set.PublicURL
	}
	active := set.SetupComplete && cfg.Enabled && cfg.Push && cfg.URL != "" && base != ""
	s.mu.Lock()
	st := s.status[name]
	st.Active = active
	s.mu.Unlock()
	cur, ok := store.Checkpoint(ctx, s.Store.DB.R, cursorName+name)
	if !active {
		clear(s.doneFor(name))
		if ok {
			return 0, s.Store.DeleteCheckpoints(ctx, cursorName+name)
		}
		return 0, nil
	}
	if !ok {
		// Just switched on: start with what comes in from now on.
		if cur, err = s.Store.LatestSpotID(ctx); err != nil {
			return 0, err
		}
		return 0, s.setCursor(ctx, name, cur)
	}
	var c *arr.Client
	indexer := 0
	approved := 0
	defer func() {
		if offered > 0 {
			s.Log.Info("offered new spots", "app", name, "spots", offered, "approved", approved)
		}
	}()
	done := s.doneFor(name)
	for {
		spots, upto, more, err := s.Store.Offerable(ctx, z, cur, time.Now().Add(-maxAge).Unix(), batch)
		if err != nil {
			return offered, err
		}
		// The app judges one release at a time. With the best first it does
		// not take a 720p seconds before the 1080p of the same episode.
		sort.SliceStable(spots, func(i, j int) bool { return lines(spots[i]) > lines(spots[j]) })
		for _, sp := range spots {
			if done[sp.ID] || spotnet.AnyErotic(sp.Category, sp.Z, sp.Subcats) || (set.SpamThreshold > 0 && sp.ReportCount >= set.SpamThreshold) {
				continue
			}
			if c == nil {
				key, err := s.Settings.Secret(ctx, secret)
				if err != nil {
					return offered, err
				}
				if key == "" {
					return offered, errNoKey
				}
				c = arr.New(name, arr.Config{URL: cfg.URL, APIKey: key})
				if indexer, err = c.SpotIndexer(ctx); err != nil {
					return offered, err
				}
			}
			res, err := s.offer(ctx, c, base, indexer, sp)
			if err != nil {
				if !spotError(err) {
					return offered, err
				}
				if s.addTry(sp.ID) < maxTries {
					return offered, err
				}
				res = &Result{State: StateFailed, Reasons: []string{err.Error()}}
			}
			res.App, res.SpotID, res.Title, res.At = name, sp.ID, sp.Title, time.Now().Unix()
			done[sp.ID] = true
			offered++
			if res.State == StateApproved || res.State == StateNotFetched {
				approved++
			}
			s.record(res)
		}
		if upto != cur {
			if err := s.setCursor(ctx, name, upto); err != nil {
				return offered, err
			}
		}
		for id := range done {
			if id <= upto {
				delete(done, id)
			}
		}
		cur = upto
		if !more {
			break
		}
	}
	s.mu.Lock()
	st.LastRun = time.Now().Unix()
	s.mu.Unlock()
	return offered, nil
}

func (s *Service) doneFor(name string) map[int64]bool { return s.done[name] }

func (s *Service) addTry(id int64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tries[id]++
	n := s.tries[id]
	if n >= maxTries {
		delete(s.tries, id)
	}
	return n
}

func (s *Service) setCursor(ctx context.Context, name string, id int64) error {
	return s.Store.DB.Tx(ctx, func(tx *sql.Tx) error { return s.Store.SetCheckpoint(ctx, tx, cursorName+name, id) })
}

// spotError reports whether the app works but failed on this one release.
func spotError(err error) bool {
	var ae *arr.APIError
	return errors.As(err, &ae) && (ae.Status == http.StatusInternalServerError || ae.Status == http.StatusBadRequest || ae.Status == http.StatusConflict)
}

// lines is the resolution as a number (0 = unknown).
func lines(s *store.Spot) int {
	n, _ := strconv.Atoi(strings.TrimRight(strings.ToLower(s.Resolution), "pi"))
	return n
}

func (s *Service) offer(ctx context.Context, c *arr.Client, base string, indexer int, sp *store.Spot) (*Result, error) {
	link, err := s.Link(ctx, base, sp)
	if err != nil {
		return nil, err
	}
	title := sp.Release
	if title == "" {
		title = sp.Title
	}
	s.mu.Lock()
	s.fetched[sp.ID] = false
	s.mu.Unlock()
	d, err := c.Push(ctx, arr.Release{
		Title: title, URL: link, Info: strings.TrimRight(base, "/") + "/spot/" + strconv.FormatInt(sp.ID, 10),
		Size: sp.Size, Posted: time.Unix(sp.Stamp, 0), IMDb: sp.IMDb, TVDB: sp.TVDB, IndexerID: indexer,
	})
	s.mu.Lock()
	taken := s.fetched[sp.ID]
	delete(s.fetched, sp.ID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	r := &Result{Reasons: d.Reasons}
	switch {
	case d.Approved && taken:
		r.State = StateApproved
	case d.Approved:
		r.State = StateNotFetched
	case d.Waiting:
		r.State = StateWaiting
	case d.Unreadable:
		r.State = StateUnreadable
	case d.Known:
		r.State = StateRejected
	default:
		r.State = StateUnknown
	}
	if r.Reasons == nil {
		r.Reasons = []string{}
	}
	return r, nil
}

// Taken records that the app fetched the NZB of a spot. It may come after
// the offer, when the release had to wait first.
func (s *Service) Taken(spotID int64) {
	s.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.fetched[spotID]; busy {
		s.fetched[spotID] = true
		return
	}
	if r := s.results[spotID]; r != nil && (r.State == StateWaiting || r.State == StateNotFetched) {
		if r.State == StateWaiting {
			s.status[r.App].Approved++
		}
		r.State, r.Reasons, r.At = StateApproved, []string{}, time.Now().Unix()
	}
}

func (s *Service) record(r *Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status[r.App]
	st.Offered++
	if r.State == StateApproved || r.State == StateNotFetched {
		st.Approved++
	}
	if s.results[r.SpotID] == nil {
		s.order = append(s.order, r.SpotID)
	}
	s.results[r.SpotID] = r
	for len(s.order) > keepSpots {
		delete(s.results, s.order[0])
		s.order = s.order[1:]
	}
	// Most releases are of titles nobody follows; the list shows the rest.
	if r.State == StateUnknown || r.State == StateUnreadable {
		return
	}
	s.recent = append([]*Result{r}, s.recent...)
	if len(s.recent) > keepRecent {
		s.recent = s.recent[:keepRecent]
	}
}

// For returns the answer for a spot, or nil when it was not offered since
// the last start.
func (s *Service) For(spotID int64) *Result {
	s.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.results[spotID]; r != nil {
		c := *r
		return &c
	}
	return nil
}

// Overview returns the state per app and the latest answers about titles in
// the library, newest first.
func (s *Service) Overview() (map[string]Status, []Result) {
	s.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := map[string]Status{}
	for k, v := range s.status {
		st[k] = *v
	}
	out := make([]Result, 0, len(s.recent))
	for _, r := range s.recent {
		out = append(out, *r)
	}
	return st, out
}
