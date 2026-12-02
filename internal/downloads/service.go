package downloads

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/cache"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

// ErrNoNZB means the spot has no NZB (or it is no longer on the server).
var ErrNoNZB = errors.New("the NZB of this spot is not available")

// Binary fetches Usenet segments.
type Binary interface {
	Binary(ctx context.Context, segments []string, maxBytes int) ([]byte, error)
}

// Service sends downloads and follows them.
type Service struct {
	Store    *store.Store
	Settings *settings.Store
	Cache    *cache.Cache
	Usenet   Binary
	Log      *slog.Logger
	// Publish sends a download update to one user.
	Publish func(userID int64, d *store.Download)
	// NewClient overrides the client (tests).
	NewClient func(app settings.App) (Client, error)

	watchers atomic.Int64
	wake     chan struct{}
	once     sync.Once

	mu        sync.Mutex
	incognito map[int64][]IncognitoJob // per user, memory only
	misses    map[string]int           // client reference -> polls in a row it was missing
}

// missedPolls is how many polls in a row an unfinished download must be
// missing from both the queue and the history before Spot++ treats it as
// removed in the client. Two polls rule out a job that moves from the queue
// to the history between the two requests of one poll.
const missedPolls = 2

// StatusRemoved is sent to the browser for a download that was removed in
// the client; the entry itself is deleted.
const StatusRemoved = "removed"

// IncognitoJob is what Spot++ remembers of an incognito download: no title,
// no spot, only the client's reference and status, in memory.
type IncognitoJob struct {
	Ref      string  `json:"ref"`
	Client   string  `json:"client"`
	Status   string  `json:"status"`
	Progress float64 `json:"progress"`
	At       int64   `json:"at"`
}

// Watch registers someone looking at downloads (faster polling); call the
// returned function when they stop.
func (s *Service) Watch() func() {
	s.watchers.Add(1)
	s.poke()
	var once sync.Once
	return func() { once.Do(func() { s.watchers.Add(-1) }) }
}

func (s *Service) poke() {
	s.once.Do(func() { s.wake = make(chan struct{}, 1) })
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// client returns the configured client.
func (s *Service) client(ctx context.Context) (Client, string, error) {
	app := s.Settings.Get()
	if s.NewClient != nil {
		c, err := s.NewClient(app)
		return c, app.Client.Type, err
	}
	switch app.Client.Type {
	case "sabnzbd":
		key, err := s.Settings.Secret(ctx, settings.SecretClientAPIKey)
		if err != nil {
			return nil, "", err
		}
		return &SABnzbd{URL: app.Client.URL, APIKey: key}, "sabnzbd", nil
	case "nzbget":
		pw, err := s.Settings.Secret(ctx, settings.SecretClientPassword)
		if err != nil {
			return nil, "", err
		}
		return &NZBGet{URL: app.Client.URL, Username: app.Client.Username, Password: pw}, "nzbget", nil
	}
	return nil, "", ErrNoClient
}

// TestClient checks a client configuration without saving it.
func TestClient(ctx context.Context, typ, u, username, secret string) (string, []string, error) {
	var c Client
	switch typ {
	case "sabnzbd":
		c = &SABnzbd{URL: u, APIKey: secret}
	case "nzbget":
		c = &NZBGet{URL: u, Username: username, Password: secret}
	default:
		return "", nil, ErrNoClient
	}
	return c.Test(ctx)
}

// NZB returns the NZB file of a spot (cached after the first fetch).
func (s *Service) NZB(ctx context.Context, d *store.Detail) ([]byte, error) {
	if b, err := s.Cache.Get(ctx, d.ID, cache.KindNZB); err == nil {
		return b, nil
	}
	if len(d.NZB) == 0 {
		return nil, ErrNoNZB
	}
	raw, err := s.Usenet.Binary(ctx, d.NZB, 64<<20)
	if err != nil {
		if isNoArticle(err) {
			return nil, ErrNoNZB
		}
		return nil, err
	}
	nzb, err := spotnet.DecodeNZB(raw)
	if err != nil || !bytes.Contains(bytes.ToLower(nzb[:min(len(nzb), 4096)]), []byte("<nzb")) {
		return nil, ErrNoNZB
	}
	if err := s.Cache.Put(ctx, d.ID, cache.KindNZB, nzb); err != nil {
		s.Log.Warn("caching NZB failed", "err", err)
	}
	return nzb, nil
}

func isNoArticle(err error) bool {
	m := err.Error()
	return bytes.Contains([]byte(m), []byte("no such article")) || bytes.Contains([]byte(m), []byte("430 ")) || bytes.Contains([]byte(m), []byte("423 "))
}

// Request is a download request.
type Request struct {
	UserID    int64
	Spot      *store.Detail
	Name      string // name for the client (rename dialog)
	Category  string // "" = the mapping from the settings
	Incognito bool
}

// Send fetches the NZB and gives it to the client.
func (s *Service) Send(ctx context.Context, r Request) (*store.Download, error) {
	c, typ, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	nzb, err := s.NZB(ctx, r.Spot)
	if err != nil {
		return nil, err
	}
	name := r.Name
	if name == "" {
		name = DefaultName(r.Spot)
	}
	cat := r.Category
	if cat == "" {
		cat = s.Settings.Get().Client.Categories[r.Spot.TypeKey]
	}
	ref, err := c.Add(ctx, nzb, name, cat)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	if r.Incognito {
		s.mu.Lock()
		if s.incognito == nil {
			s.incognito = map[int64][]IncognitoJob{}
		}
		list := append([]IncognitoJob{{Ref: ref, Client: typ, Status: StatusQueued, At: now}}, s.incognito[r.UserID]...)
		if len(list) > 20 {
			list = list[:20]
		}
		s.incognito[r.UserID] = list
		s.mu.Unlock()
		s.poke()
		return &store.Download{Client: typ, Status: StatusQueued, CreatedAt: now}, nil
	}
	d := &store.Download{UserID: r.UserID, SpotID: r.Spot.ID, Title: r.Spot.Title, Name: name, Client: typ, Category: cat, ClientRef: ref, Status: StatusQueued, Size: r.Spot.Size, CreatedAt: now}
	if err := s.Store.AddDownload(ctx, d); err != nil {
		return nil, err
	}
	s.poke()
	return d, nil
}

// RecordFile records an NZB saved as a file (not in incognito mode).
func (s *Service) RecordFile(ctx context.Context, userID int64, d *store.Detail) {
	_ = s.Store.AddDownload(ctx, &store.Download{UserID: userID, SpotID: d.ID, Title: d.Title, Name: DefaultName(d), Client: "file", Status: StatusSent, Size: d.Size, CreatedAt: time.Now().Unix(), FinishedAt: time.Now().Unix()})
}

// Incognito returns a user's incognito jobs (memory only).
func (s *Service) Incognito(userID int64) []IncognitoJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]IncognitoJob{}, s.incognito[userID]...)
}

// ForgetIncognito clears a user's incognito list.
func (s *Service) ForgetIncognito(userID int64) {
	s.mu.Lock()
	delete(s.incognito, userID)
	s.mu.Unlock()
}

// DefaultName is the name sent to the client: the release name when known,
// else the title.
func DefaultName(d *store.Detail) string {
	if d.Release != "" {
		return d.Release
	}
	if d.Filename != "" {
		return d.Filename
	}
	return d.Title
}

// Run polls the client until ctx ends: every 2 seconds while someone
// watches the downloads, otherwise once a minute while downloads are open.
func (s *Service) Run(ctx context.Context) {
	s.once.Do(func() { s.wake = make(chan struct{}, 1) })
	for {
		wait := time.Minute
		if s.watchers.Load() > 0 {
			wait = 2 * time.Second
		}
		if s.Settings.Get().ProgressPolling {
			s.poll(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
			// A new download or watcher: poll soon, but not in a tight loop.
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		case <-time.After(wait):
		}
	}
}

func (s *Service) poll(ctx context.Context) {
	open, err := s.Store.OpenDownloads(ctx)
	if err != nil {
		return
	}
	s.mu.Lock()
	hasIncognito := false
	for _, l := range s.incognito {
		for _, j := range l {
			if j.Status != StatusCompleted && j.Status != StatusFailed {
				hasIncognito = true
			}
		}
	}
	s.mu.Unlock()
	if len(open) == 0 && !hasIncognito {
		return
	}
	c, typ, err := s.client(ctx)
	if err != nil {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	states, err := c.States(pctx)
	cancel()
	if err != nil {
		if s.Log != nil {
			s.Log.Debug("polling the download client failed", "err", err)
		}
		return
	}
	now := time.Now().Unix()
	for _, d := range open {
		if d.Client != typ {
			continue
		}
		st, ok := states[d.ClientRef]
		if !ok {
			// Not in the queue or the history: removed in the client. After
			// a second poll in a row it disappears from Spot++ as well.
			if !s.missed(typ + ":" + d.ClientRef) {
				continue
			}
			if err := s.Store.DeleteDownload(ctx, d.UserID, d.ID); err != nil {
				continue
			}
			if s.Log != nil {
				s.Log.Info("download removed in the client", "id", d.ID)
			}
			if s.Publish != nil {
				d.Status = StatusRemoved
				s.Publish(d.UserID, d)
			}
			continue
		}
		s.found(typ + ":" + d.ClientRef)
		if st.Status == d.Status && st.Progress == d.Progress && st.Error == d.Error {
			continue
		}
		finished := int64(0)
		if st.Status == StatusCompleted || st.Status == StatusFailed {
			finished = now
		}
		if err := s.Store.UpdateDownload(ctx, d.ID, st.Status, st.Progress, st.Error, finished); err != nil {
			continue
		}
		d.Status, d.Progress, d.Error, d.FinishedAt = st.Status, st.Progress, st.Error, finished
		d.HasProgress = d.Status == StatusDownloading
		if s.Publish != nil {
			s.Publish(d.UserID, d)
		}
	}
	s.mu.Lock()
	for uid, list := range s.incognito {
		keep := list[:0]
		for _, j := range list {
			if j.Client == typ && j.Status != StatusCompleted && j.Status != StatusFailed {
				if st, ok := states[j.Ref]; ok {
					delete(s.misses, "incognito:"+j.Ref)
					j.Status, j.Progress = st.Status, st.Progress
				} else if s.missedLocked("incognito:" + j.Ref) {
					continue // removed in the client
				}
			}
			keep = append(keep, j)
		}
		s.incognito[uid] = keep
	}
	s.mu.Unlock()
}

// missed counts a poll in which a download was missing and reports whether
// it has now been missing long enough to count as removed.
func (s *Service) missed(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.missedLocked(key)
}

func (s *Service) missedLocked(key string) bool {
	if s.misses == nil {
		s.misses = map[string]int{}
	}
	s.misses[key]++
	if s.misses[key] >= missedPolls {
		delete(s.misses, key)
		return true
	}
	return false
}

// found forgets earlier misses of a download.
func (s *Service) found(key string) {
	s.mu.Lock()
	delete(s.misses, key)
	s.mu.Unlock()
}
