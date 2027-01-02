package arr

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Release is a spot as it is offered to Radarr or Sonarr.
type Release struct {
	Title     string // release name; the app reads the title and quality from it
	URL       string // link to the NZB
	Info      string // page of the spot
	Size      int64
	Posted    time.Time
	IMDb      string // digits only
	TVDB      int
	IndexerID int // Spot++ as an indexer in the app; 0 = not set up there
}

// Decision is what the app decided about an offered release.
type Decision struct {
	// Approved: it fits, and the app went on to download it.
	Approved bool
	// Waiting: it fits, but a delay profile or minimum age makes it wait.
	Waiting bool
	// Known: the film or series is in the library.
	Known bool
	// Unreadable: the app cannot tell a film or episode from the name.
	Unreadable bool
	// Reasons of a rejection, in the app's own words.
	Reasons []string
}

// PushTimeout bounds one offer: the app fetches the NZB, and Spot++ gets
// that from Usenet, before it answers.
const PushTimeout = 2 * time.Minute

// Push offers a release. The app judges it with the same rules as its RSS
// sync (monitored, quality profile, custom formats, size, delay, what is
// already there or queued) and downloads it when it fits.
func (c *Client) Push(ctx context.Context, r Release) (Decision, error) {
	body := map[string]any{
		"title": r.Title, "downloadUrl": r.URL, "infoUrl": r.Info, "size": r.Size,
		"protocol": "usenet", "publishDate": r.Posted.UTC().Format(time.RFC3339),
	}
	if r.IndexerID > 0 {
		body["indexerId"] = r.IndexerID
	} else {
		body["indexer"] = "Spot++"
	}
	if r.IMDb != "" {
		if c.App == Radarr {
			if n, err := strconv.Atoi(r.IMDb); err == nil {
				body["imdbId"] = n
			}
		} else {
			body["imdbId"] = "tt" + r.IMDb
		}
	}
	if r.TVDB > 0 && c.App == Sonarr {
		body["tvdbId"] = r.TVDB
	}
	var out []struct {
		Approved    bool     `json:"approved"`
		Temporarily bool     `json:"temporarilyRejected"`
		Movie       int      `json:"mappedMovieId"`
		Series      int      `json:"mappedSeriesId"`
		Rejections  []string `json:"rejections"`
	}
	slow := *c
	slow.HTTP = &http.Client{Timeout: PushTimeout}
	if err := slow.do(ctx, http.MethodPost, "/release/push", nil, body, &out); err != nil {
		var ae *APIError
		if errors.As(err, &ae) && ae.Status == http.StatusBadRequest && strings.Contains(ae.Body, "Unable to parse") {
			return Decision{Unreadable: true}, nil
		}
		return Decision{}, err
	}
	if len(out) == 0 {
		return Decision{Unreadable: true}, nil
	}
	o := out[0]
	return Decision{
		Approved: o.Approved && !o.Temporarily, Waiting: o.Temporarily,
		Known: o.Movie > 0 || o.Series > 0, Reasons: o.Rejections,
	}, nil
}

// SpotIndexer finds Spot++ among the app's indexers by name (also when
// Prowlarr added it), so its tags, priority and download client apply to
// offered releases. 0 = not there.
func (c *Client) SpotIndexer(ctx context.Context) (int, error) {
	var list []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if err := c.do(ctx, http.MethodGet, "/indexer", nil, nil, &list); err != nil {
		return 0, err
	}
	for _, i := range list {
		n := strings.ToLower(strings.ReplaceAll(i.Name, " ", ""))
		if strings.Contains(n, "spot++") || strings.Contains(n, "spotpp") || strings.Contains(n, "spotplusplus") {
			return i.ID, nil
		}
	}
	return 0, nil
}
