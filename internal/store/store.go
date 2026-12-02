// Package store reads and writes spots, comments and per-user data.
package store

import (
	"context"
	"encoding/json"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
)

// Store wraps the database.
type Store struct {
	DB  *db.DB
	Now func() time.Time
	// Base bounds background work (counting); cancel it before closing the
	// database. Set it before the store is used concurrently.
	Base context.Context

	stats statsCache
}

// New returns a store.
func New(d *db.DB) *Store { return &Store{DB: d, Now: time.Now} }

// Spot is a spot as listed.
type Spot struct {
	ID           int64           `json:"id"`
	MessageID    string          `json:"message_id"`
	Title        string          `json:"title"`
	Tag          string          `json:"tag"`
	Poster       string          `json:"poster"`
	SpotterID    string          `json:"spotter_id"`
	Category     int             `json:"category"`
	Z            string          `json:"z"`
	TypeKey      string          `json:"type"`
	Subcats      spotnet.Subcats `json:"subcats"`
	Size         int64           `json:"size"`
	Stamp        int64           `json:"stamp"`
	Verified     bool            `json:"verified"`
	Adult        bool            `json:"adult"`
	FullState    int             `json:"full_state"`
	HasImage     bool            `json:"has_image"`
	CommentCount int             `json:"comments"`
	Rating       float64         `json:"rating"` // average 1–10, 0 = none
	ReportCount  int             `json:"reports"`
	NewznabCat   int             `json:"newznab_cat"`
	Release      string          `json:"release"`
	IMDb         string          `json:"imdb,omitempty"`
	TVDB         int             `json:"tvdb,omitempty"`
	TVMaze       int             `json:"tvmaze,omitempty"`
	Season       int             `json:"season"`
	Episode      int             `json:"episode"`
	Year         int             `json:"year,omitempty"`
	Resolution   string          `json:"resolution,omitempty"`
	ArticleNr    int64           `json:"-"`

	// Per user (filled when a user is known).
	Seen     bool `json:"seen"`
	Favorite bool `json:"favorite"`
	New      bool `json:"new"`

	Snippet *Snippet `json:"snippet,omitempty"`
}

// Snippet shows where a term matched when not in the title.
type Snippet struct {
	Field string `json:"field"`
	Text  string `json:"text"`
}

// Detail is a full spot.
type Detail struct {
	Spot
	Description string           `json:"description_html"`
	DescText    string           `json:"-"`
	Website     string           `json:"website"`
	Filename    string           `json:"filename"`
	Image       spotnet.ImageRef `json:"image"`
	NZB         []string         `json:"nzb_segments"`
	AddedAt     int64            `json:"added_at"`
}

const spotCols = `s.id, s.message_id, s.title, s.tag, s.poster, s.spotter_id, s.category, s.subcat_z, s.subcats, s.size, s.stamp, s.verified, s.adult, s.full_state,
  s.image <> '', s.comment_count, s.rating_sum, s.rating_count, s.report_count, s.newznab_cat, s.release_name, s.imdb, s.tvdb, s.tvmaze, s.season, s.episode, s.year, s.resolution, s.article_nr`

func scanSpot(sc interface{ Scan(...any) error }, extra ...any) (*Spot, error) {
	s := &Spot{}
	var subcats string
	var verified, adult, hasImage int
	var rsum, rcount int
	dest := []any{&s.ID, &s.MessageID, &s.Title, &s.Tag, &s.Poster, &s.SpotterID, &s.Category, &s.Z, &subcats, &s.Size, &s.Stamp, &verified, &adult, &s.FullState,
		&hasImage, &s.CommentCount, &rsum, &rcount, &s.ReportCount, &s.NewznabCat, &s.Release, &s.IMDb, &s.TVDB, &s.TVMaze, &s.Season, &s.Episode, &s.Year, &s.Resolution, &s.ArticleNr}
	dest = append(dest, extra...)
	if err := sc.Scan(dest...); err != nil {
		return nil, err
	}
	s.Subcats = spotnet.ParseSubcatString(subcats)
	s.Verified, s.Adult, s.HasImage = verified != 0, adult != 0, hasImage != 0
	if rcount > 0 {
		s.Rating = float64(rsum) / float64(rcount)
	}
	s.TypeKey = spotnet.TypeKey(s.Category, s.Z)
	if s.Subcats == nil {
		s.Subcats = spotnet.Subcats{}
	}
	return s, nil
}

// ParseTypeKey reads "0z1" (category 0, type z1) or "2" (category 2).
func ParseTypeKey(k string) (cat int, z string, ok bool) {
	if k == "" {
		return 0, "", false
	}
	c, err := strconv.Atoi(k[:1])
	if err != nil || c < 0 || c > 3 {
		return 0, "", false
	}
	if len(k) > 1 {
		z = k[1:]
		if len(z) < 2 || z[0] != 'z' {
			return 0, "", false
		}
		if _, err := strconv.Atoi(z[1:]); err != nil {
			return 0, "", false
		}
	}
	return c, z, true
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }

var reTag = regexp.MustCompile(`<[^>]*>`)

// HTMLText turns sanitized description HTML into plain text.
func HTMLText(h string) string {
	h = strings.ReplaceAll(h, "<br>", "\n")
	h = strings.ReplaceAll(h, "</p>", "\n")
	return strings.TrimSpace(html.UnescapeString(reTag.ReplaceAllString(h, "")))
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// placeholders returns "?, ?, ?".
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?, ", n-1) + "?"
}

func typeKey(cat int, z string) string { return spotnet.TypeKey(cat, z) }
