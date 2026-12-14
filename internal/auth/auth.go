// Package auth manages users, roles and permissions, sessions, CSRF tokens,
// API keys, one-time links and login rate limiting.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rudyh0/spot-plus-plus/internal/db"
)

// Permissions.
const (
	PermView      = "view"      // browse and search
	PermDownload  = "download"  // send to client, save NZB
	PermComment   = "comment"   // post comments and reports
	PermIncognito = "incognito" // use incognito mode
	PermAPI       = "api"       // own Newznab API key
	PermAdult     = "adult"     // see erotica (category and search)
	PermAdmin     = "admin"     // settings and users
)

// AllPerms in display order.
var AllPerms = []string{PermView, PermDownload, PermComment, PermIncognito, PermAPI, PermAdult, PermAdmin}

// Roles.
const (
	RoleAdmin    = "admin"
	RoleUser     = "user"
	RoleReadOnly = "readonly"
	RoleAPI      = "api"
)

// Roles lists the role names in display order.
var Roles = []string{RoleAdmin, RoleUser, RoleReadOnly, RoleAPI}

// RoleDefaults are the permissions a role starts with.
var RoleDefaults = map[string]map[string]bool{
	RoleAdmin:    {PermView: true, PermDownload: true, PermComment: true, PermIncognito: true, PermAPI: true, PermAdult: true, PermAdmin: true},
	RoleUser:     {PermView: true, PermDownload: true, PermComment: true, PermIncognito: true, PermAPI: true, PermAdult: true},
	RoleReadOnly: {PermView: true},
	RoleAPI:      {PermAPI: true},
}

// ValidRole reports whether r is a known role.
func ValidRole(r string) bool { _, ok := RoleDefaults[r]; return ok }

// User is an account.
type User struct {
	ID          int64           `json:"id"`
	Username    string          `json:"username"`
	DisplayName string          `json:"display_name"`
	Role        string          `json:"role"`
	Overrides   map[string]bool `json:"perm_overrides"`
	Prefs       map[string]any  `json:"prefs"`
	CreatedAt   int64           `json:"created_at"`
	LastActive  int64           `json:"last_active"`
	PrevVisit   int64           `json:"prev_visit"`
	Disabled    bool            `json:"disabled"`
	HasPassword bool            `json:"has_password"`
	PwChangedAt int64           `json:"pw_changed_at"`
	Perms       map[string]bool `json:"perms"`
	hash        string
	rsaKey      string
}

// Can reports whether the user has a permission.
func (u *User) Can(perm string) bool { return u != nil && !u.Disabled && u.Perms[perm] }

// Pref returns a preference with a default.
func (u *User) Pref(key string, def any) any {
	if v, ok := u.Prefs[key]; ok {
		return v
	}
	return def
}

func effective(role string, overrides map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k, v := range RoleDefaults[role] {
		out[k] = v
	}
	for k, v := range overrides {
		if k == PermAdmin && role != RoleAdmin {
			continue // admin follows the role only
		}
		out[k] = v
	}
	if role == RoleAdmin {
		out[PermAdmin] = true
	}
	return out
}

// Service is the auth store.
type Service struct {
	db *db.DB
	// Limiter limits login attempts.
	Limiter *Limiter
	// UserLimiter counts failed logins per user name from all addresses
	// together, with a high limit: enough to stop mass guessing, too high for
	// someone else to lock you out by typing a wrong password a few times.
	UserLimiter *Limiter
	now         func() time.Time
}

// later writes activity (last seen, last visit) in the background, so a
// page never waits for the database writer while a retrieve keeps it busy.
func (s *Service) later(key, query string, args ...any) { s.db.Later(key, query, args...) }

// Wait waits for background activity writes.
func (s *Service) Wait() { s.db.Wait() }

// New returns a service.
func New(d *db.DB) *Service {
	return &Service{db: d, Limiter: NewLimiter(5, 15*time.Minute, 5*time.Minute), UserLimiter: NewLimiter(100, 15*time.Minute, 5*time.Minute), now: time.Now}
}

// Errors.
var (
	ErrInvalidLogin = errors.New("invalid username or password")
	ErrNotFound     = errors.New("not found")
	ErrExists       = errors.New("username already exists")
	ErrLastAdmin    = errors.New("the last administrator cannot be removed or demoted")
	ErrBadUsername  = errors.New("username: 2-32 characters, letters, digits, dot, dash or underscore")
	ErrBadDisplay   = errors.New("display name: at most 64 characters, no control characters")
)

const userCols = `id, username, display_name, role, password_hash, perms, prefs, rsa_key, created_at, last_active, prev_visit, pw_changed_at, disabled`

func scanUser(sc interface{ Scan(...any) error }) (*User, error) {
	u := &User{}
	var perms, prefs string
	var disabled int
	if err := sc.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.hash, &perms, &prefs, &u.rsaKey, &u.CreatedAt, &u.LastActive, &u.PrevVisit, &u.PwChangedAt, &disabled); err != nil {
		return nil, err
	}
	u.Disabled = disabled != 0
	u.HasPassword = u.hash != ""
	_ = json.Unmarshal([]byte(perms), &u.Overrides)
	_ = json.Unmarshal([]byte(prefs), &u.Prefs)
	if u.Overrides == nil {
		u.Overrides = map[string]bool{}
	}
	if u.Prefs == nil {
		u.Prefs = map[string]any{}
	}
	u.Perms = effective(u.Role, u.Overrides)
	return u, nil
}

// Count returns the number of users.
func (s *Service) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.R.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

// Get loads a user by ID.
func (s *Service) Get(ctx context.Context, id int64) (*User, error) {
	u, err := scanUser(s.db.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

// ByUsername loads a user by name (case-insensitive).
func (s *Service) ByUsername(ctx context.Context, name string) (*User, error) {
	u, err := scanUser(s.db.R.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username = ?`, strings.TrimSpace(name)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

// List returns all users.
func (s *Service) List(ctx context.Context) ([]*User, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY role = 'admin' DESC, username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func validUsername(n string) bool {
	if len(n) < 2 || len(n) > 32 {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// Create adds a user. password may be empty for invited users.
func (s *Service) Create(ctx context.Context, username, display, role, password string, overrides map[string]bool) (*User, error) {
	username = strings.TrimSpace(username)
	if !validUsername(username) {
		return nil, ErrBadUsername
	}
	if !ValidRole(role) {
		return nil, errors.New("unknown role")
	}
	display, err := cleanDisplay(display)
	if err != nil {
		return nil, err
	}
	if display == "" {
		display = username
	}
	hash := ""
	if password != "" {
		var err error
		if hash, err = HashPassword(password); err != nil {
			return nil, err
		}
	}
	if overrides == nil {
		overrides = map[string]bool{}
	}
	ob, _ := json.Marshal(overrides)
	now := s.now().Unix()
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO users(username, display_name, role, password_hash, perms, created_at, pw_changed_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		username, strings.TrimSpace(display), role, hash, string(ob), now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, ErrExists
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.Get(ctx, id)
}

// Update changes display name, role, permissions and the disabled flag.
func (s *Service) Update(ctx context.Context, id int64, display, role string, overrides map[string]bool, disabled bool) error {
	if !ValidRole(role) {
		return errors.New("unknown role")
	}
	display, err := cleanDisplay(display)
	if err != nil {
		return err
	}
	u, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if u.Role == RoleAdmin && (role != RoleAdmin || disabled) {
		if err := s.ensureOtherAdmin(ctx, id); err != nil {
			return err
		}
	}
	ob, _ := json.Marshal(overrides)
	_, err = s.db.W.ExecContext(ctx, `UPDATE users SET display_name = ?, role = ?, perms = ?, disabled = ? WHERE id = ?`, strings.TrimSpace(display), role, string(ob), boolInt(disabled), id)
	if err == nil && disabled {
		_, err = s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
	}
	return err
}

func (s *Service) ensureOtherAdmin(ctx context.Context, id int64) error {
	var n int
	if err := s.db.R.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND disabled = 0 AND id <> ?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrLastAdmin
	}
	return nil
}

// Delete removes a user and everything that belongs to them.
func (s *Service) Delete(ctx context.Context, id int64) error {
	u, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if u.Role == RoleAdmin {
		if err := s.ensureOtherAdmin(ctx, id); err != nil {
			return err
		}
	}
	_, err = s.db.W.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	return err
}

// SetPassword sets a new password and ends the user's other sessions.
func (s *Service) SetPassword(ctx context.Context, id int64, password string, keepSession []byte) error {
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, pw_changed_at = ? WHERE id = ?`, hash, s.now().Unix(), id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, id, keepSession)
		return err
	})
}

// SetPrefs merges preferences.
func (s *Service) SetPrefs(ctx context.Context, id int64, prefs map[string]any) error {
	u, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	for k, v := range prefs {
		u.Prefs[k] = v
	}
	b, _ := json.Marshal(u.Prefs)
	_, err = s.db.W.ExecContext(ctx, `UPDATE users SET prefs = ? WHERE id = ?`, string(b), id)
	return err
}

// RSAKey returns the encrypted posting key ("" if none).
func (s *Service) RSAKey(ctx context.Context, id int64) (string, error) {
	var k string
	err := s.db.R.QueryRowContext(ctx, `SELECT rsa_key FROM users WHERE id = ?`, id).Scan(&k)
	return k, err
}

// SetRSAKey stores the encrypted posting key.
func (s *Service) SetRSAKey(ctx context.Context, id int64, enc string) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE users SET rsa_key = ? WHERE id = ?`, enc, id)
	return err
}

// Authenticate checks a username and password. It always spends the time of
// one hash, also for unknown users.
func (s *Service) Authenticate(ctx context.Context, username, password string) (*User, error) {
	u, err := s.ByUsername(ctx, username)
	if err != nil {
		CheckPassword(dummyHash, password)
		return nil, ErrInvalidLogin
	}
	if u.hash == "" || u.Disabled || !CheckPassword(u.hash, password) {
		if u.hash == "" {
			CheckPassword(dummyHash, password)
		}
		return nil, ErrInvalidLogin
	}
	return u, nil
}

// Touch records activity; the first activity after 30 minutes of quiet
// starts a new visit, which moves prev_visit (for "new since your last visit").
func (s *Service) Touch(ctx context.Context, u *User) {
	now := s.now().Unix()
	if now-u.LastActive < 60 {
		return
	}
	key := "user:" + strconv.FormatInt(u.ID, 10)
	if now-u.LastActive > 30*60 {
		s.later(key, `UPDATE users SET prev_visit = ?, last_active = ? WHERE id = ?`, u.LastActive, now, u.ID)
		u.PrevVisit = u.LastActive
	} else {
		s.later(key, `UPDATE users SET last_active = ? WHERE id = ?`, now, u.ID)
	}
	u.LastActive = now
}

// Audit records an administrative action.
func (s *Service) Audit(ctx context.Context, userID int64, action, detail string) {
	_, _ = s.db.W.ExecContext(ctx, `INSERT INTO audit_log(at, user_id, action, detail) VALUES (?, ?, ?, ?)`, s.now().Unix(), userID, action, detail)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// RandomToken returns n random bytes, base64url encoded.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken hashes a token for storage.
func HashToken(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

// cleanDisplay checks a display name: it is shown to other users and, as
// the nickname, in comments on Usenet.
func cleanDisplay(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 64 || !utf8.ValidString(s) {
		return "", ErrBadDisplay
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 {
			return "", ErrBadDisplay
		}
	}
	return s, nil
}
