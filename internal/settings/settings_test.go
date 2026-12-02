package settings

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/secrets"
)

func TestSettingsAndSecrets(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	d, err := db.Open(path, "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := secrets.New([]byte(strings.Repeat("a", 40)))
	s, err := Load(ctx, d, box)
	if err != nil {
		t.Fatal(err)
	}
	if s.Get().ConnInitial != 20 || s.Get().Groups.Spots != "free.pt" {
		t.Fatal("defaults")
	}
	changed := 0
	s.OnChange(func(App) { changed++ })
	if _, err := s.Update(ctx, func(a *App) error { a.NNTP.Host = "news.example.com"; a.Client.Categories["0z0"] = "films"; return nil }); err != nil {
		t.Fatal(err)
	}
	// A copy is not shared with the store.
	g := s.Get()
	g.Client.Categories["0z0"] = "x"
	if s.Get().Client.Categories["0z0"] != "films" || changed != 1 {
		t.Fatal("copy shared or no change event")
	}
	if err := s.SetSecret(ctx, SecretNNTPPassword, "geheim"); err != nil {
		t.Fatal(err)
	}
	var raw string
	_ = d.R.QueryRow(`SELECT value FROM secrets WHERE key = ?`, SecretNNTPPassword).Scan(&raw)
	if strings.Contains(raw, "geheim") || raw == "" {
		t.Fatalf("secret stored in plain text: %q", raw)
	}
	// Reload: values persist.
	s2, err := Load(ctx, d, box)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Get().NNTP.Host != "news.example.com" {
		t.Fatal("not persisted")
	}
	if v, _ := s2.Secret(ctx, SecretNNTPPassword); v != "geheim" || !s2.HasSecret(ctx, SecretNNTPPassword) {
		t.Fatal("secret")
	}
	// Another key cannot read it and it is reported.
	other, _ := secrets.New([]byte(strings.Repeat("b", 40)))
	s3, _ := Load(ctx, d, other)
	if bad := s3.UndecryptableSecrets(ctx); len(bad) != 1 {
		t.Fatalf("undecryptable %v", bad)
	}
	_ = s.SetSecret(ctx, SecretNNTPPassword, "")
	if s.HasSecret(ctx, SecretNNTPPassword) {
		t.Fatal("secret not deleted")
	}
}
