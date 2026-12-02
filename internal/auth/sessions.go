package auth

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"
)

// Session is a logged-in browser.
type Session struct {
	TokenHash []byte
	UserID    int64
	CSRF      string
	CreatedAt int64
	ExpiresAt int64
	LastSeen  int64
	UserAgent string
	IP        string
	Remember  bool
}

// shortSession is the lifetime of a session without "remember me"; it
// slides with activity.
const shortSession = 12 * time.Hour

// CreateSession starts a session and returns the cookie token.
func (s *Service) CreateSession(ctx context.Context, userID int64, remember bool, days int, ua, ip string) (string, *Session, error) {
	token := RandomToken(32)
	now := s.now()
	exp := now.Add(shortSession)
	if remember {
		if days < 1 {
			days = 30
		}
		exp = now.Add(time.Duration(days) * 24 * time.Hour)
	}
	ses := &Session{TokenHash: HashToken(token), UserID: userID, CSRF: RandomToken(24), CreatedAt: now.Unix(), ExpiresAt: exp.Unix(), LastSeen: now.Unix(), UserAgent: truncate(ua, 200), IP: ip, Remember: remember}
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO sessions(token_hash, user_id, csrf, created_at, expires_at, last_seen, user_agent, ip) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		ses.TokenHash, ses.UserID, ses.CSRF, ses.CreatedAt, ses.ExpiresAt, ses.LastSeen, ses.UserAgent, ses.IP)
	if err != nil {
		return "", nil, err
	}
	return token, ses, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// SessionByToken returns the session and user for a cookie token.
func (s *Service) SessionByToken(ctx context.Context, token string) (*Session, *User, error) {
	if token == "" {
		return nil, nil, ErrNotFound
	}
	ses := &Session{}
	err := s.db.R.QueryRowContext(ctx, `SELECT token_hash, user_id, csrf, created_at, expires_at, last_seen, user_agent, ip FROM sessions WHERE token_hash = ?`, HashToken(token)).
		Scan(&ses.TokenHash, &ses.UserID, &ses.CSRF, &ses.CreatedAt, &ses.ExpiresAt, &ses.LastSeen, &ses.UserAgent, &ses.IP)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	now := s.now()
	if now.Unix() > ses.ExpiresAt {
		_, _ = s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, ses.TokenHash)
		return nil, nil, ErrNotFound
	}
	u, err := s.Get(ctx, ses.UserID)
	if err != nil || u.Disabled {
		return nil, nil, ErrNotFound
	}
	// Slide short sessions and record activity at most once a minute.
	if now.Unix()-ses.LastSeen > 60 {
		exp := ses.ExpiresAt
		if ses.ExpiresAt-ses.CreatedAt <= int64(shortSession/time.Second)+60 {
			exp = now.Add(shortSession).Unix()
		}
		s.later("session:"+string(ses.TokenHash), `UPDATE sessions SET last_seen = ?, expires_at = ? WHERE token_hash = ?`, now.Unix(), exp, ses.TokenHash)
	}
	return ses, u, nil
}

// CheckCSRF compares the header token with the session's token.
func CheckCSRF(ses *Session, header string) bool {
	return ses != nil && header != "" && subtle.ConstantTimeCompare([]byte(ses.CSRF), []byte(header)) == 1
}

// DeleteSession logs out.
func (s *Service) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// SessionInfo is a session as shown to administrators.
type SessionInfo struct {
	ID        string `json:"id"` // short hash prefix
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	UserAgent string `json:"user_agent"`
	IP        string `json:"ip"`
	LastSeen  int64  `json:"last_seen"`
	Current   bool   `json:"current"`
}

// ListSessions returns active sessions, newest first.
func (s *Service) ListSessions(ctx context.Context, current []byte) ([]SessionInfo, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT s.token_hash, s.user_id, u.username, s.user_agent, s.ip, s.last_seen FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.expires_at > ? ORDER BY s.last_seen DESC`, s.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionInfo
	for rows.Next() {
		var h []byte
		var si SessionInfo
		if err := rows.Scan(&h, &si.UserID, &si.Username, &si.UserAgent, &si.IP, &si.LastSeen); err != nil {
			return nil, err
		}
		si.ID = hexPrefix(h)
		si.Current = string(h) == string(current)
		out = append(out, si)
	}
	return out, rows.Err()
}

// DeleteSessionByID ends a session by its short ID.
func (s *Service) DeleteSessionByID(ctx context.Context, id string) error {
	rows, err := s.db.R.QueryContext(ctx, `SELECT token_hash FROM sessions`)
	if err != nil {
		return err
	}
	var target []byte
	for rows.Next() {
		var h []byte
		if rows.Scan(&h) == nil && hexPrefix(h) == id {
			target = h
		}
	}
	rows.Close()
	if target == nil {
		return ErrNotFound
	}
	return s.DeleteSession(ctx, target)
}

func hexPrefix(b []byte) string {
	const hexd = "0123456789abcdef"
	var sb strings.Builder
	for i := 0; i < 6 && i < len(b); i++ {
		sb.WriteByte(hexd[b[i]>>4])
		sb.WriteByte(hexd[b[i]&15])
	}
	return sb.String()
}

// PurgeExpired removes expired sessions and one-time links.
func (s *Service) PurgeExpired(ctx context.Context) {
	now := s.now().Unix()
	_, _ = s.db.W.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, now)
	_, _ = s.db.W.ExecContext(ctx, `DELETE FROM user_tokens WHERE expires_at < ?`, now)
}

// --- API keys -------------------------------------------------------------

// APIKeyInfo describes a user's key without revealing it.
type APIKeyInfo struct {
	Hint      string `json:"hint"`
	CreatedAt int64  `json:"created_at"`
	LastUsed  int64  `json:"last_used"`
}

// NewAPIKey replaces the user's API key and returns it (shown once).
func (s *Service) NewAPIKey(ctx context.Context, userID int64) (string, error) {
	key := "spp_" + RandomToken(24)
	hint := key[:8] + "…" + key[len(key)-4:]
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO api_keys(user_id, key_hash, hint, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET key_hash = excluded.key_hash, hint = excluded.hint, created_at = excluded.created_at, last_used = 0`,
		userID, HashToken(key), hint, s.now().Unix())
	return key, err
}

// DeleteAPIKey revokes the user's key.
func (s *Service) DeleteAPIKey(ctx context.Context, userID int64) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM api_keys WHERE user_id = ?`, userID)
	return err
}

// APIKey returns info about the user's key, or nil.
func (s *Service) APIKey(ctx context.Context, userID int64) (*APIKeyInfo, error) {
	k := &APIKeyInfo{}
	err := s.db.R.QueryRowContext(ctx, `SELECT hint, created_at, last_used FROM api_keys WHERE user_id = ?`, userID).Scan(&k.Hint, &k.CreatedAt, &k.LastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return k, err
}

var keyUseMu sync.Mutex

// UserByAPIKey authenticates a Newznab request.
func (s *Service) UserByAPIKey(ctx context.Context, key string) (*User, error) {
	if !strings.HasPrefix(key, "spp_") {
		return nil, ErrNotFound
	}
	var uid int64
	var last int64
	err := s.db.R.QueryRowContext(ctx, `SELECT user_id, last_used FROM api_keys WHERE key_hash = ?`, HashToken(key)).Scan(&uid, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u, err := s.Get(ctx, uid)
	if err != nil || u.Disabled || !u.Can(PermAPI) {
		return nil, ErrNotFound
	}
	now := s.now().Unix()
	if now-last > 60 {
		keyUseMu.Lock()
		_, _ = s.db.W.ExecContext(ctx, `UPDATE api_keys SET last_used = ? WHERE user_id = ?`, now, uid)
		keyUseMu.Unlock()
	}
	return u, nil
}

// --- One-time links -------------------------------------------------------

// NewUserToken creates an invitation or reset link token (valid 24 hours).
func (s *Service) NewUserToken(ctx context.Context, userID int64, purpose string) (string, error) {
	t := RandomToken(24)
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO user_tokens(token_hash, user_id, purpose, expires_at) VALUES (?, ?, ?, ?)`, HashToken(t), userID, purpose, s.now().Add(24*time.Hour).Unix())
	return t, err
}

// TokenUser returns the user a valid token belongs to, without using it.
func (s *Service) TokenUser(ctx context.Context, token string) (*User, string, error) {
	var uid, exp int64
	var purpose string
	err := s.db.R.QueryRowContext(ctx, `SELECT user_id, purpose, expires_at FROM user_tokens WHERE token_hash = ?`, HashToken(token)).Scan(&uid, &purpose, &exp)
	if err != nil || exp < s.now().Unix() {
		return nil, "", ErrNotFound
	}
	u, err := s.Get(ctx, uid)
	if err != nil {
		return nil, "", ErrNotFound
	}
	return u, purpose, nil
}

// UseUserToken sets the password with a token and removes the token.
func (s *Service) UseUserToken(ctx context.Context, token, password string) (*User, error) {
	u, _, err := s.TokenUser(ctx, token)
	if err != nil {
		return nil, err
	}
	if err := s.SetPassword(ctx, u.ID, password, nil); err != nil {
		return nil, err
	}
	_, _ = s.db.W.ExecContext(ctx, `DELETE FROM user_tokens WHERE user_id = ?`, u.ID)
	return u, nil
}
