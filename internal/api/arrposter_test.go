package api

import (
	"net/url"
	"testing"
)

// Covers are only fetched from the TMDB and TVDB image hosts, so the
// endpoint cannot be used to reach other servers (such as the local
// network).
func TestPosterAllowed(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://image.tmdb.org/t/p/w185/abc.jpg":            true,
		"https://artworks.thetvdb.com/banners/posters/1.jpg": true,
		"http://image.tmdb.org/t/p/w185/abc.jpg":             false,
		"https://image.tmdb.org:8443/x.jpg":                  false,
		"https://user@image.tmdb.org/x.jpg":                  false,
		"https://image.tmdb.org.evil.example/x.jpg":          false,
		"https://192.168.2.1/x.jpg":                          false,
		"https://localhost/x.jpg":                            false,
		"file:///etc/passwd":                                 false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := posterAllowed(u); got != want {
			t.Errorf("%s: %v, want %v", raw, got, want)
		}
	}
}
