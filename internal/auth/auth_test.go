package auth

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/db"
)

func newService(t *testing.T) *Service {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"), "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return New(d)
}

func TestPasswordHash(t *testing.T) {
	if _, err := HashPassword("kort"); err != ErrWeakPassword {
		t.Fatal("short password accepted")
	}
	h, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "correct horse battery staple") || CheckPassword(h, "correct horse battery stapl") {
		t.Fatal("check failed")
	}
}

func TestUsersSessionsKeys(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	admin, err := s.Create(ctx, "rudy", "Rudy", RoleAdmin, "een lang wachtwoord", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "Rudy", "", RoleUser, "een lang wachtwoord", nil); err != ErrExists {
		t.Fatalf("duplicate (case-insensitive): %v", err)
	}
	if _, err := s.Authenticate(ctx, "RUDY", "een lang wachtwoord"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "rudy", "fout wachtwoord!!"); err != ErrInvalidLogin {
		t.Fatal("wrong password accepted")
	}
	if _, err := s.Authenticate(ctx, "onbekend", "een lang wachtwoord"); err != ErrInvalidLogin {
		t.Fatal("unknown user accepted")
	}

	token, ses, err := s.CreateSession(ctx, admin.ID, true, 30, "test", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	ses2, u, err := s.SessionByToken(ctx, token)
	if err != nil || u.ID != admin.ID || ses2.CSRF != ses.CSRF {
		t.Fatalf("session lookup: %v", err)
	}
	if !CheckCSRF(ses2, ses.CSRF) || CheckCSRF(ses2, "x") || CheckCSRF(ses2, "") {
		t.Fatal("csrf check")
	}

	// The last admin cannot be removed or demoted.
	if err := s.Delete(ctx, admin.ID); err != ErrLastAdmin {
		t.Fatalf("last admin delete: %v", err)
	}
	if err := s.Update(ctx, admin.ID, "Rudy", RoleUser, nil, false); err != ErrLastAdmin {
		t.Fatalf("last admin demote: %v", err)
	}

	// API keys: shown once, stored hashed, tied to the api permission.
	api, _ := s.Create(ctx, "prowlarr", "Prowlarr", RoleAPI, "", nil)
	key, err := s.NewAPIKey(ctx, api.ID)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := s.UserByAPIKey(ctx, key); err != nil || u.ID != api.ID {
		t.Fatalf("api key: %v", err)
	}
	if _, err := s.UserByAPIKey(ctx, key+"x"); err == nil {
		t.Fatal("wrong key accepted")
	}
	// Without the api permission the key stops working.
	_ = s.Update(ctx, api.ID, "Prowlarr", RoleAPI, map[string]bool{PermAPI: false}, false)
	if _, err := s.UserByAPIKey(ctx, key); err == nil {
		t.Fatal("key works without permission")
	}

	// One-time link sets a password and ends other sessions.
	reader, _ := s.Create(ctx, "gast", "", RoleReadOnly, "", nil)
	if reader.HasPassword {
		t.Fatal("invited user has a password")
	}
	link, _ := s.NewUserToken(ctx, reader.ID, "invite")
	if _, err := s.UseUserToken(ctx, link, "nieuw wachtwoord 123"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UseUserToken(ctx, link, "nieuw wachtwoord 456"); err == nil {
		t.Fatal("token reused")
	}
	if _, err := s.Authenticate(ctx, "gast", "nieuw wachtwoord 123"); err != nil {
		t.Fatal(err)
	}
	g, _ := s.ByUsername(ctx, "gast")
	if g.Can(PermDownload) || !g.Can(PermView) {
		t.Fatalf("readonly perms: %v", g.Perms)
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3, time.Minute, time.Minute)
	l.Fail("k")
	l.Fail("k")
	if l.Blocked("k") > 0 || l.Remaining("k") != 1 {
		t.Fatal("blocked too early")
	}
	if !l.Fail("k") || l.Blocked("k") == 0 {
		t.Fatal("not blocked after max")
	}
	b := NewBucket(1, 2)
	if !b.Allow("x") || !b.Allow("x") || b.Allow("x") {
		t.Fatal("bucket")
	}
}

// A request after a long pause records activity, but must not wait for the
// writer while a retrieve keeps it busy.
func TestActivityDoesNotWaitForWriter(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	u, err := s.Create(ctx, "rudy", "Rudy", RoleAdmin, "een lang wachtwoord", nil)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := s.CreateSession(ctx, u.ID, true, 30, "test", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	// Pretend the last activity was an hour ago.
	s.now = func() time.Time { return time.Now().Add(time.Hour) }

	tx, err := s.db.W.BeginTx(ctx, nil) // the writer is busy
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, u2, err := s.SessionByToken(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	s.Touch(ctx, u2)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("request waited %s for the writer", d)
	}
	if u2.PrevVisit != u.LastActive {
		t.Fatalf("prev visit %d, want %d", u2.PrevVisit, u.LastActive)
	}
	_ = tx.Rollback()
	s.Wait()
	var seen, active int64
	_ = s.db.R.QueryRow(`SELECT last_seen FROM sessions`).Scan(&seen)
	_ = s.db.R.QueryRow(`SELECT last_active FROM users WHERE id = ?`, u.ID).Scan(&active)
	if seen != s.now().Unix() || active != s.now().Unix() {
		t.Fatalf("activity not written: last_seen %d, last_active %d", seen, active)
	}
}
