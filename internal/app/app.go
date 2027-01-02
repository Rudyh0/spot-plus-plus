// Package app builds and runs all parts of Spot++.
package app

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/api"
	"github.com/rudyh0/spot-plus-plus/internal/auth"
	"github.com/rudyh0/spot-plus-plus/internal/cache"
	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/downloads"
	"github.com/rudyh0/spot-plus-plus/internal/events"
	"github.com/rudyh0/spot-plus-plus/internal/images"
	"github.com/rudyh0/spot-plus-plus/internal/newznab"
	"github.com/rudyh0/spot-plus-plus/internal/nntp"
	"github.com/rudyh0/spot-plus-plus/internal/offer"
	"github.com/rudyh0/spot-plus-plus/internal/retrieve"
	"github.com/rudyh0/spot-plus-plus/internal/secrets"
	"github.com/rudyh0/spot-plus-plus/internal/server"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/store"
	"github.com/rudyh0/spot-plus-plus/internal/updates"
	"github.com/rudyh0/spot-plus-plus/internal/usenet"
)

// SecretPath is where Docker mounts the master key.
const SecretPath = "/run/secrets/spotpp_master_key"

// Options configure an App.
type Options struct {
	DataDir    string
	SecretPath string
	Log        *slog.Logger
	// NNTPConfig overrides the news server (tests and the dev server).
	NNTPConfig func(post bool) (nntp.Config, error)
}

// App is a running Spot++.
type App struct {
	opt       Options
	Log       *slog.Logger
	DB        *db.DB
	Box       *secrets.Box
	Settings  *settings.Store
	Auth      *auth.Service
	Store     *store.Store
	Hub       *events.Hub
	Usenet    *usenet.Client
	Cache     *cache.Cache
	Images    *images.Service
	Downloads *downloads.Service
	Retrieve  *retrieve.Manager
	Offer     *offer.Service
	Newznab   *newznab.Handler
	API       *api.API
	Handler   http.Handler

	tokenMu sync.Mutex
	token   string

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New opens the database and builds all services.
func New(ctx context.Context, opt Options) (*App, error) {
	log := opt.Log
	if opt.SecretPath == "" {
		opt.SecretPath = SecretPath
	}
	if err := os.MkdirAll(opt.DataDir, 0o750); err != nil {
		return nil, fmt.Errorf("data directory %s: %w", opt.DataDir, err)
	}
	box, err := secrets.Load(opt.SecretPath, opt.DataDir)
	if err != nil {
		return nil, err
	}
	if box.Source == secrets.SourceGenerated {
		log.Warn("no Docker secret with the master key found; using a key in the data volume (a backup of the volume then also contains the key)", "path", box.Path)
	}
	d, err := db.Open(filepath.Join(opt.DataDir, "spotpp.db"), filepath.Join(opt.DataDir, "backups"), log)
	if err != nil {
		return nil, err
	}
	set, err := settings.Load(ctx, d, box)
	if err != nil {
		d.Close()
		return nil, err
	}
	if bad := set.UndecryptableSecrets(ctx); len(bad) > 0 {
		log.Error("some stored secrets cannot be decrypted with the current master key; enter them again in the settings", "secrets", strings.Join(bad, ", "))
	}
	a := &App{opt: opt, Log: log, DB: d, Box: box, Settings: set}
	a.Auth = auth.New(d)
	a.Store = store.New(d)
	a.Hub = events.NewHub()
	a.Usenet = &usenet.Client{Settings: set, Config: opt.NNTPConfig}
	a.Cache = &cache.Cache{Dir: filepath.Join(opt.DataDir, "cache"), DB: d, Limit: func() int64 { return int64(set.Get().ImageCacheMB) << 20 }}
	a.Images = &images.Service{Cache: a.Cache, Usenet: a.Usenet, External: func() bool { return set.Get().ExternalImages }}
	a.Downloads = &downloads.Service{Store: a.Store, Settings: set, Cache: a.Cache, Usenet: a.Usenet, Log: log}
	a.Retrieve = &retrieve.Manager{Store: a.Store, Settings: set, Log: log, NNTPConfig: opt.NNTPConfig}
	nz := newznab.New()
	nz.Auth, nz.Store, nz.Downloads, nz.Log = a.Auth, a.Store, a.Downloads, log
	nz.SpamThreshold = func() int { return set.Get().SpamThreshold }
	nz.SignKey = set.LinkKey
	a.Newznab = nz
	a.Offer = &offer.Service{Store: a.Store, Settings: set, Log: log, Link: nz.SignedURL}
	nz.OnSigned = a.Offer.Taken
	a.Retrieve.OnSpots = a.Offer.Kick
	set.OnChange(func(settings.App) { a.Offer.Kick() })
	arrLog := &api.ArrLog{}
	a.API = &api.API{
		Log: log, DB: d, DataDir: opt.DataDir, Secrets: box, Auth: a.Auth, Settings: set, Store: a.Store,
		Retrieve: a.Retrieve, Downloads: a.Downloads, Images: a.Images, Cache: a.Cache, Usenet: a.Usenet,
		Hub: a.Hub, Newznab: nz, Offer: a.Offer, ArrLog: arrLog, SetupToken: a.setupToken, Backup: a.backup,
		Updates: updates.New(func() bool { return set.Get().UpdateCheck }),
	}
	nz.BaseURL = a.API.BaseURL
	nz.Record = arrLog.Count
	nz.OnRequest = func(uid int64, ua, fn, q string, n int, ms int64) {
		arrLog.Add(uid, api.ArrEntry{At: time.Now().Unix(), Client: ua, Function: fn, Query: q, Results: n, Ms: ms})
	}
	a.Downloads.Publish = a.API.PublishDownload
	a.Offer.Publish = a.API.PublishOffers
	a.Retrieve.Publish = a.API.PublishProgress
	a.Retrieve.Cleanup = a.cleanup
	a.Handler = server.New(log, server.Routes{API: a.API.Routes(), Newznab: nz})
	return a, nil
}

// Start runs the background work and prints the setup token when there is
// no user yet.
func (a *App) Start(ctx context.Context) error {
	ctx, a.cancel = context.WithCancel(ctx)
	a.Store.Base = ctx
	a.Store.WarmStats()
	n, err := a.Auth.Count(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		t := a.setupToken()
		a.Log.Info("no administrator yet: open Spot++ in your browser and enter this setup token", "setup_token", t)
	}
	if err := a.Retrieve.Start(ctx); err != nil {
		return err
	}
	a.wg.Add(4)
	go func() { defer a.wg.Done(); a.Offer.Run(ctx) }()
	go func() { defer a.wg.Done(); a.Downloads.Run(ctx) }()
	go func() { defer a.wg.Done(); a.API.Updates.Run(ctx) }()
	go func() {
		defer a.wg.Done()
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.Auth.PurgeExpired(ctx)
			}
		}
	}()
	return nil
}

// Shutdown stops background work and closes the database.
func (a *App) Shutdown(ctx context.Context) {
	if a.cancel != nil {
		a.cancel()
	}
	a.Retrieve.Shutdown(ctx)
	a.wg.Wait()
	a.Auth.Wait()
	a.Usenet.Close()
	_ = a.DB.Close()
}

// setupToken returns the one-time token while no user exists.
func (a *App) setupToken() string {
	a.tokenMu.Lock()
	defer a.tokenMu.Unlock()
	if n, _ := a.Auth.Count(context.Background()); n > 0 {
		a.token = ""
		return ""
	}
	if a.token == "" {
		b := make([]byte, 10)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		t := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
		a.token = t[:4] + "-" + t[4:8] + "-" + t[8:12] + "-" + t[12:16]
	}
	return a.token
}

// SetupToken exposes the token (tests).
func (a *App) SetupToken() string { return a.setupToken() }

// errNoSpace means a backup was skipped because the disk is too full.
var errNoSpace = errors.New("not enough free disk space for a backup")

// backup writes a consistent copy and then removes old automatic backups,
// so the previous backup stays until the new one is complete. Only when the
// backup folder lacks room does the oldest go first; a backup that still
// does not fit (or has no room to be written locally first) is skipped.
func (a *App) backup(ctx context.Context) (string, error) {
	dir := filepath.Join(a.opt.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	need := a.DB.Size() + a.DB.Size()/10 + 1<<30
	if free := freeBytes(a.opt.DataDir); free >= 0 && free < need {
		a.Log.Warn("backup skipped", "reason", "data disk almost full", "free_bytes", free, "needed_bytes", need)
		return "", errNoSpace
	}
	if !sameDevice(dir, a.opt.DataDir) {
		if free := freeBytes(dir); free >= 0 && free < need {
			a.rotateBackups(dir, 1)
			if free := freeBytes(dir); free >= 0 && free < need {
				a.Log.Warn("backup skipped", "reason", "backup folder almost full", "free_bytes", free, "needed_bytes", need)
				return "", errNoSpace
			}
		}
	}
	path := filepath.Join(dir, "spotpp-"+time.Now().Format("2006-01-02-150405")+".db")
	if err := a.DB.Backup(ctx, path); err != nil {
		return "", err
	}
	a.rotateBackups(dir, 0)
	a.Log.Info("backup written", "path", path)
	return path, nil
}

// freeBytes returns the free space for the folder's file system, or -1.
func freeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

// sameDevice reports whether two folders are on the same file system.
func sameDevice(a, b string) bool {
	var sa, sb syscall.Stat_t
	if syscall.Stat(a, &sa) != nil || syscall.Stat(b, &sb) != nil {
		return true
	}
	return sa.Dev == sb.Dev
}

// rotateBackups removes the oldest automatic backups until room more fit
// without going over BackupKeep.
func (a *App) rotateBackups(dir string, room int) {
	keep := a.Settings.Get().BackupKeep
	if keep < 1 {
		keep = 7
	}
	keep -= room
	if keep < 0 {
		keep = 0
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "spotpp-") && strings.HasSuffix(e.Name(), ".db") && !strings.Contains(e.Name(), "before-migration") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for len(names) > keep {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}

// cleanup is the daily maintenance job.
func (a *App) cleanup(ctx context.Context) error {
	app := a.Settings.Get()
	if app.RetentionDays > 0 {
		n, err := a.Store.ApplyRetention(ctx, time.Now().Add(-time.Duration(app.RetentionDays)*24*time.Hour).Unix())
		if err != nil {
			return err
		}
		a.Log.Info("retention applied", "removed", n)
	}
	if err := a.Cache.RemoveOrphans(ctx); err != nil {
		return err
	}
	if err := a.Cache.Evict(ctx); err != nil {
		return err
	}
	a.Auth.PurgeExpired(ctx)
	if _, err := a.DB.W.ExecContext(ctx, `DELETE FROM audit_log WHERE at < ?`, time.Now().AddDate(0, 0, -180).Unix()); err != nil {
		return err
	}
	if _, err := a.DB.W.ExecContext(ctx, `PRAGMA optimize`); err != nil {
		return err
	}
	if app.BackupDaily {
		if _, err := a.backup(ctx); err != nil && !errors.Is(err, errNoSpace) {
			return err
		}
	}
	return nil
}
