// Package settings stores the application settings in the database. Plain
// settings are one JSON document; secrets (passwords, API keys, private keys)
// are encrypted per value with the master key.
package settings

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/secrets"
)

// Server is a news server.
type Server struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLS      bool   `json:"tls"`
	Username string `json:"username"`
}

// Groups are the Spotnet newsgroups.
type Groups struct {
	Spots    string `json:"spots"`
	NZB      string `json:"nzb"`
	Comments string `json:"comments"`
	Reports  string `json:"reports"`
}

// Client is the download client.
type Client struct {
	Type string `json:"type"` // sabnzbd | nzbget | none
	URL  string `json:"url"`
	// WebURL is where browsers open the client's own web interface, when
	// that differs from URL (for example a Docker-internal name).
	WebURL     string            `json:"web_url"`
	Username   string            `json:"username"`
	Categories map[string]string `json:"categories"` // Spot++ type key → client category
}

// ArrApp is the link with Radarr or Sonarr: films and series sent to the
// download client are added to its library first, and sent in the category
// it watches, so it imports them.
type ArrApp struct {
	Enabled        bool   `json:"enabled"`
	URL            string `json:"url"`
	QualityProfile int    `json:"quality_profile"`
	RootFolder     string `json:"root_folder"`
	Category       string `json:"category"` // the download-client category the app watches
	Monitor        string `json:"monitor"`  // Radarr: movie | none; Sonarr: future | all | none
	// Push offers every new film or episode to the app right after the
	// retrieve; the app decides by its own rules and downloads it itself.
	Push bool `json:"push"`
}

// App holds all non-secret settings.
type App struct {
	SetupComplete bool   `json:"setup_complete"`
	SetupStage    string `json:"setup_stage"` // "", "retrieving", "done"
	InstallID     string `json:"install_id"`
	FirstRetrieve int64  `json:"first_retrieve"` // when the first retrieve completed

	NNTP          Server `json:"nntp"`
	PostSeparate  bool   `json:"post_separate"`
	Post          Server `json:"post"`
	ConnInitial   int    `json:"conn_initial"`
	ConnMaint     int    `json:"conn_maint"`
	Groups        Groups `json:"groups"`
	RetrieveEvery int    `json:"retrieve_every"` // minutes; 0 = manual only
	NewEvery      int    `json:"new_every"`      // minutes between checks for new spots only; 0 = off
	RangeMonths   int    `json:"range_months"`   // first retrieve: 3, 6, 12, 24 or 0 (all)
	RetrieveFrom  int64  `json:"retrieve_from"`  // unix time the first retrieve starts at
	Backfill      bool   `json:"backfill"`
	BackfillTo    int64  `json:"backfill_to"`    // unix time; 0 = as far as the server goes
	RetentionDays int    `json:"retention_days"` // 0 = keep everything
	FetchComments bool   `json:"fetch_comments"`
	FetchReports  bool   `json:"fetch_reports"`
	ImportAdult   bool   `json:"import_adult"`
	SpamThreshold int    `json:"spam_threshold"` // hide spots with this many reports; 0 = never

	ImageCacheMB int `json:"image_cache_mb"` // 0 = unlimited
	// ExternalImages: also load spot images that live on a website instead
	// of on Usenet. Off by default: fetching them tells that website the
	// server's IP address and that someone looked at the spot.
	ExternalImages bool `json:"external_images"`
	PrefetchImages bool `json:"prefetch_images"`

	Client          Client `json:"client"`
	ProgressPolling bool   `json:"progress_polling"`
	// UpdateCheck lets Spot++ ask GitHub every six hours for a newer build
	// of its release channel.
	UpdateCheck bool   `json:"update_check"`
	Radarr      ArrApp `json:"radarr"`
	Sonarr      ArrApp `json:"sonarr"`

	PublicURL string `json:"public_url"`
	// InternalURL is where Radarr and Sonarr reach Spot++ for the NZB of an
	// offered spot, when that differs from PublicURL.
	InternalURL    string   `json:"internal_url"`
	Language       string   `json:"language"` // default language for new users
	SessionDays    int      `json:"session_days"`
	TrustedProxies []string `json:"trusted_proxies"`
	BackupDaily    bool     `json:"backup_daily"`
	BackupKeep     int      `json:"backup_keep"`
	UpdateChannel  string   `json:"update_channel"`
}

// Defaults returns the settings of a new installation.
func Defaults() App {
	return App{
		NNTP:          Server{Port: 563, TLS: true},
		Post:          Server{Port: 563, TLS: true},
		ConnInitial:   20,
		ConnMaint:     4,
		Groups:        Groups{Spots: "free.pt", NZB: "alt.binaries.ftd", Comments: "free.usenet", Reports: "free.willey"},
		RetrieveEvery: 15,
		NewEvery:      2,
		RangeMonths:   12,
		Backfill:      true,
		FetchComments: true,
		FetchReports:  true,
		ImportAdult:   true,
		SpamThreshold: 5,
		ImageCacheMB:  10240,
		Client: Client{Type: "none", Categories: map[string]string{
			"0z0": "movies", "0z1": "tv", "0z2": "books", "0z3": "", "0z4": "",
			"1z0": "music", "1z1": "music", "1z2": "audio", "1z3": "audiobooks",
			"2": "games", "3": "software",
		}},
		ProgressPolling: true,
		UpdateCheck:     true,
		Radarr:          ArrApp{Monitor: "movie"},
		Sonarr:          ArrApp{Monitor: "future"},
		Language:        "nl",
		SessionDays:     30,
		BackupDaily:     true,
		BackupKeep:      7,
		UpdateChannel:   "stable",
	}
}

// Secret names.
const (
	SecretNNTPPassword   = "nntp.password"
	SecretPostPassword   = "post.password"
	SecretClientAPIKey   = "client.apikey"
	SecretClientPassword = "client.password"
	SecretRadarrKey      = "radarr.apikey"
	SecretSonarrKey      = "sonarr.apikey"
	SecretServerKey      = "spotnet.server_key"
	SecretLinkKey        = "link.sign_key"
)

// Store caches the settings and writes changes through.
type Store struct {
	db  *db.DB
	box *secrets.Box

	mu   sync.RWMutex
	app  App
	subs []func(App)

	linkMu  sync.Mutex
	linkKey []byte
}

// Load reads the settings, filling in defaults.
func Load(ctx context.Context, d *db.DB, box *secrets.Box) (*Store, error) {
	s := &Store{db: d, box: box, app: Defaults()}
	var raw string
	err := d.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'app'`).Scan(&raw)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if err := s.save(ctx, s.app); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal([]byte(raw), &s.app); err != nil {
			return nil, err
		}
		if s.app.Client.Categories == nil {
			s.app.Client.Categories = Defaults().Client.Categories
		}
	}
	return s, nil
}

// Get returns a copy of the settings.
func (s *Store) Get() App {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.copyLocked()
}

// Update changes the settings with fn and saves them.
func (s *Store) Update(ctx context.Context, fn func(*App) error) (App, error) {
	s.mu.Lock()
	a := s.copyLocked()
	if err := fn(&a); err != nil {
		s.mu.Unlock()
		return App{}, err
	}
	if err := s.save(ctx, a); err != nil {
		s.mu.Unlock()
		return App{}, err
	}
	s.app = a
	subs := append([]func(App){}, s.subs...)
	s.mu.Unlock()
	for _, f := range subs {
		f(a)
	}
	return a, nil
}

// copyLocked copies the settings; the caller holds the lock.
func (s *Store) copyLocked() App {
	a := s.app
	a.Client.Categories = make(map[string]string, len(s.app.Client.Categories))
	for k, v := range s.app.Client.Categories {
		a.Client.Categories[k] = v
	}
	a.TrustedProxies = append([]string(nil), s.app.TrustedProxies...)
	return a
}

// OnChange registers fn to run after every update.
func (s *Store) OnChange(fn func(App)) {
	s.mu.Lock()
	s.subs = append(s.subs, fn)
	s.mu.Unlock()
}

func (s *Store) save(ctx context.Context, a App) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES ('app', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(b))
	return err
}

// Secret returns a decrypted secret ("" when not set).
func (s *Store) Secret(ctx context.Context, name string) (string, error) {
	var enc string
	err := s.db.R.QueryRowContext(ctx, `SELECT value FROM secrets WHERE key = ?`, name).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return s.box.Decrypt(enc)
}

// HasSecret reports whether a secret is set, without decrypting it.
func (s *Store) HasSecret(ctx context.Context, name string) bool {
	var n int
	_ = s.db.R.QueryRowContext(ctx, `SELECT count(*) FROM secrets WHERE key = ? AND value <> ''`, name).Scan(&n)
	return n > 0
}

// SetSecret encrypts and stores a secret; an empty value deletes it.
func (s *Store) SetSecret(ctx context.Context, name, value string) error {
	if value == "" {
		_, err := s.db.W.ExecContext(ctx, `DELETE FROM secrets WHERE key = ?`, name)
		return err
	}
	enc, err := s.box.Encrypt(value)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO secrets(key, value, updated_at) VALUES (?, ?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, name, enc, time.Now().Unix())
	return err
}

// LinkKey returns the key that signs NZB links, and makes one on first use
// (or when the stored one cannot be decrypted anymore).
func (s *Store) LinkKey(ctx context.Context) ([]byte, error) {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	if s.linkKey != nil {
		return s.linkKey, nil
	}
	if v, err := s.Secret(ctx, SecretLinkKey); err == nil && v != "" {
		if b, err := hex.DecodeString(v); err == nil && len(b) == 32 {
			s.linkKey = b
			return b, nil
		}
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	if err := s.SetSecret(ctx, SecretLinkKey, hex.EncodeToString(b)); err != nil {
		return nil, err
	}
	s.linkKey = b
	return b, nil
}

// Box exposes the encryption box (for users' private keys).
func (s *Store) Box() *secrets.Box { return s.box }

// UndecryptableSecrets lists secrets that fail to decrypt (e.g. after the
// master key changed).
func (s *Store) UndecryptableSecrets(ctx context.Context) []string {
	rows, err := s.db.R.QueryContext(ctx, `SELECT key, value FROM secrets`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var bad []string
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) == nil {
			if _, err := s.box.Decrypt(v); err != nil {
				bad = append(bad, k)
			}
		}
	}
	return bad
}
