package downloads

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/secrets"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

type fakeClient struct {
	mu     sync.Mutex
	states map[string]State
}

func (f *fakeClient) Add(context.Context, []byte, string, string) (string, error) { return "", nil }
func (f *fakeClient) Test(context.Context) (string, []string, error)              { return "", nil, nil }
func (f *fakeClient) States(context.Context) (map[string]State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]State{}
	for k, v := range f.states {
		out[k] = v
	}
	return out, nil
}

// A download removed in SABnzbd disappears from Spot++ after it was missing
// from the queue and the history in two polls in a row.
func TestRemovedInClient(t *testing.T) {
	ctx := context.Background()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"), "", quiet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := secrets.New([]byte(strings.Repeat("k", 40)))
	set, err := settings.Load(ctx, d, box)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = set.Update(ctx, func(a *settings.App) error { a.Client.Type = "sabnzbd"; a.ProgressPolling = true; return nil })
	if _, err := d.W.Exec(`INSERT INTO users(id, username, display_name, role, password_hash, perms, created_at, pw_changed_at) VALUES (1, 'rudy', 'Rudy', 'admin', 'x', '{}', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	st := store.New(d)
	fc := &fakeClient{states: map[string]State{"SAB_1": {Ref: "SAB_1", Status: StatusDownloading, Progress: 10, Found: true}}}
	var published []string
	s := &Service{Store: st, Settings: set, Log: quiet, NewClient: func(settings.App) (Client, error) { return fc, nil },
		Publish: func(_ int64, dl *store.Download) { published = append(published, dl.Status) }}
	dl := &store.Download{UserID: 1, Title: "Testfilm", Name: "Testfilm", Client: "sabnzbd", ClientRef: "SAB_1", Status: StatusQueued, CreatedAt: time.Now().Unix()}
	if err := st.AddDownload(ctx, dl); err != nil {
		t.Fatal(err)
	}
	s.incognito = map[int64][]IncognitoJob{1: {{Ref: "SAB_2", Client: "sabnzbd", Status: StatusQueued}}}
	fc.states["SAB_2"] = State{Ref: "SAB_2", Status: StatusDownloading, Found: true}
	count := func() int {
		var n int
		_ = d.R.QueryRow(`SELECT count(*) FROM downloads`).Scan(&n)
		return n
	}

	s.poll(ctx) // seen: downloading
	fc.mu.Lock()
	delete(fc.states, "SAB_1")
	delete(fc.states, "SAB_2")
	fc.mu.Unlock()
	s.poll(ctx) // missing once: still there
	if count() != 1 || len(s.incognito[1]) != 1 {
		t.Fatalf("removed after one missed poll: %d rows, %d incognito", count(), len(s.incognito[1]))
	}
	fc.mu.Lock()
	fc.states["SAB_1"] = State{Ref: "SAB_1", Status: StatusDownloading, Progress: 50, Found: true}
	fc.mu.Unlock()
	s.poll(ctx) // back again: the count starts over
	fc.mu.Lock()
	delete(fc.states, "SAB_1")
	fc.mu.Unlock()
	s.poll(ctx) // missing once more
	if count() != 1 {
		t.Fatal("a download that came back was removed after one more miss")
	}
	s.poll(ctx) // missing twice in a row: gone
	if count() != 0 {
		t.Fatal("download removed in the client is still listed")
	}
	if len(s.incognito[1]) != 0 {
		t.Fatal("incognito download removed in the client is still listed")
	}
	if published[len(published)-1] != StatusRemoved {
		t.Fatalf("browser not told: %v", published)
	}
}
