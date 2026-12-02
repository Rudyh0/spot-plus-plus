package api

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rudyh0/spot-plus-plus/internal/arr"
	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/secrets"
	"github.com/rudyh0/spot-plus-plus/internal/settings"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
	"github.com/rudyh0/spot-plus-plus/internal/store"
)

// Only films and series go to Radarr and Sonarr, never anything erotic,
// whatever type a spot claims.
func TestArrForNeverErotica(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"), "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := secrets.New([]byte(strings.Repeat("k", 40)))
	set, err := settings.Load(ctx, d, box)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = set.Update(ctx, func(a *settings.App) error {
		a.Radarr = settings.ArrApp{Enabled: true, URL: "http://radarr:7878", QualityProfile: 1, RootFolder: "/films", Monitor: "movie"}
		a.Sonarr = settings.ArrApp{Enabled: true, URL: "http://sonarr:8989", QualityProfile: 1, RootFolder: "/series", Monitor: "future"}
		return nil
	})
	a := &API{Settings: set}
	spot := func(cat int, z string, adult bool, subcats ...string) *store.Detail {
		s := &store.Detail{}
		s.Category, s.Z, s.Adult, s.Subcats = cat, z, adult, spotnet.Subcats(subcats)
		return s
	}
	cases := []struct {
		name string
		d    *store.Detail
		want string
	}{
		{"film", spot(0, "z0", false, "a9", "d4"), arr.Radarr},
		{"series", spot(0, "z1", false, "b4", "d11"), arr.Sonarr},
		{"book", spot(0, "z2", false), ""},
		{"erotica type", spot(0, "z3", true, "d75"), ""},
		{"film with an erotic genre", spot(0, "z0", false, "a9", "d75"), ""},
		{"series with an erotic genre", spot(0, "z1", false, "d23"), ""},
		{"adult flag", spot(0, "z0", true), ""},
		{"audio", spot(1, "z0", false), ""},
	}
	for _, c := range cases {
		if got, _ := a.arrFor(c.d); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	_, _ = set.Update(ctx, func(a *settings.App) error { a.Radarr.Enabled = false; return nil })
	if got, _ := a.arrFor(spot(0, "z0", false)); got != "" {
		t.Error("Radarr used while switched off")
	}
}
