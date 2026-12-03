package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Covers of the films and series Radarr and Sonarr suggest come from TMDB
// and TVDB. Spot++ fetches them itself, so the browser never contacts
// those services and the page's security policy stays 'self' only. Only
// these image hosts are fetched, over HTTPS, and only images up to 4 MB.
var posterHosts = map[string]bool{
	"image.tmdb.org":       true,
	"artworks.thetvdb.com": true,
	"www.thetvdb.com":      true,
	"thetvdb.com":          true,
}

const posterMax = 4 << 20

func posterAllowed(u *url.URL) bool {
	return u.Scheme == "https" && posterHosts[strings.ToLower(u.Hostname())] && u.Port() == "" && u.User == nil
}

var posterClient = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !posterAllowed(req.URL) {
			return errors.New("redirect not allowed")
		}
		return nil
	},
}

// arrPoster serves the cover of a suggested film or series.
func (a *API) arrPoster(w http.ResponseWriter, r *http.Request) error {
	u, err := url.Parse(r.URL.Query().Get("u"))
	if err != nil || !posterAllowed(u) {
		return errBadRequest
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	resp, err := posterClient.Do(req)
	if err != nil {
		return &Error{Status: http.StatusBadGateway, Code: "not_found"}
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "image/") || strings.Contains(ct, "svg") || resp.ContentLength > posterMax {
		return &Error{Status: http.StatusNotFound, Code: "not_found"}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, posterMax+1))
	if err != nil || len(b) > posterMax {
		return &Error{Status: http.StatusNotFound, Code: "not_found"}
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
	return nil
}
