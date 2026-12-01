package spotnet

import (
	"regexp"
	"strconv"
	"strings"
)

// Recognized holds what Spot++ derives from a spot for the Arr stack.
type Recognized struct {
	IMDb       string // digits, without "tt"
	TVDB       int
	TVMaze     int
	Year       int
	Season     int // -1 unknown
	Episode    int // -1 unknown or whole season
	Resolution string
	Release    string
}

var (
	reIMDb       = regexp.MustCompile(`(?i)\btt(\d{7,8})\b`)
	reTVDB       = regexp.MustCompile(`(?i)thetvdb\.com/(?:\?tab=series&(?:amp;)?id=|series/|\?id=|.*?[?&](?:amp;)?(?:series)?id=)(\d+)`)
	reTVMaze     = regexp.MustCompile(`(?i)tvmaze\.com/shows/(\d+)`)
	reYear       = regexp.MustCompile(`(?:^|[\s.(\[_-])((?:19|20)\d{2})(?:$|[\s.)\]_-])`)
	reSxxExx     = regexp.MustCompile(`(?i)\bS(\d{1,2})[ ._-]?E(\d{1,3})\b`)
	reSxx        = regexp.MustCompile(`(?i)\bS(\d{1,2})\b`)
	reNxNN       = regexp.MustCompile(`\b(\d{1,2})x(\d{2,3})\b`)
	reSeizoen    = regexp.MustCompile(`(?i)\b(?:seizoen|season|serie)\s*(\d{1,2})\b`)
	reAflevering = regexp.MustCompile(`(?i)\b(?:aflevering|afl\.?|episode|ep\.?)\s*(\d{1,3})\b`)
	reRes        = regexp.MustCompile(`(?i)\b(2160p|1080p|1080i|720p|576p|480p|4k|uhd)\b`)
	reSceneName  = regexp.MustCompile(`^[\w.()\[\]+&'-]+$`)
	reExt        = regexp.MustCompile(`(?i)\.(nzb|mkv|mp4|avi|rar|par2|zip|iso|epub|pdf|mp3|flac)$`)
	reNonWord    = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	rePartSuffix = regexp.MustCompile(`(?i)\.(part\d+|vol\d+\+\d+)$`)
)

// Recognize extracts IDs and release information from a spot.
func Recognize(hcat int, z string, s Subcats, title, tag, filename, description, website string) Recognized {
	r := Recognized{Season: -1, Episode: -1}
	hay := website + " " + description + " " + title
	if m := reIMDb.FindStringSubmatch(hay); m != nil {
		r.IMDb = m[1]
	}
	if m := reTVDB.FindStringSubmatch(hay); m != nil {
		r.TVDB, _ = strconv.Atoi(m[1])
	}
	if m := reTVMaze.FindStringSubmatch(hay); m != nil {
		r.TVMaze, _ = strconv.Atoi(m[1])
	}
	name := title
	if fn := cleanFilename(filename); fn != "" {
		name = fn + " " + title
	}
	if m := reYear.FindAllStringSubmatch(name, -1); m != nil {
		// The last year in a title is usually the release year ("2001 A Space Odyssey (1968)").
		r.Year, _ = strconv.Atoi(m[len(m)-1][1])
	}
	if m := reSxxExx.FindStringSubmatch(name); m != nil {
		r.Season, _ = strconv.Atoi(m[1])
		r.Episode, _ = strconv.Atoi(m[2])
	} else if m := reNxNN.FindStringSubmatch(name); m != nil && hcat == CatImage && z == "z1" {
		r.Season, _ = strconv.Atoi(m[1])
		r.Episode, _ = strconv.Atoi(m[2])
	} else if m := reSeizoen.FindStringSubmatch(name); m != nil {
		r.Season, _ = strconv.Atoi(m[1])
		if e := reAflevering.FindStringSubmatch(name); e != nil {
			r.Episode, _ = strconv.Atoi(e[1])
		}
	} else if m := reSxx.FindStringSubmatch(name); m != nil && hcat == CatImage && z == "z1" {
		r.Season, _ = strconv.Atoi(m[1])
	}
	if hcat == CatImage && (z == "z0" || z == "z1" || z == "z3") {
		r.Resolution = resolution(name, s)
	}
	r.Release = releaseName(hcat, z, s, title, filename, r)
	return r
}

func resolution(name string, s Subcats) string {
	if m := reRes.FindStringSubmatch(name); m != nil {
		switch v := strings.ToLower(m[1]); v {
		case "4k", "uhd":
			return "2160p"
		default:
			return v
		}
	}
	switch {
	case s.Has("a15"):
		return "2160p"
	case s.Has("a6"), s.Has("a4"), s.Has("a7"), s.Has("a8"):
		return "1080p"
	case s.Has("a0"), s.Has("a1"), s.Has("a2"), s.Has("a3"), s.Has("a10"):
		return "480p"
	}
	return ""
}

func cleanFilename(fn string) string {
	fn = strings.TrimSpace(fn)
	if fn == "" || strings.ContainsAny(fn, " \t") || !reSceneName.MatchString(fn) {
		return ""
	}
	fn = reExt.ReplaceAllString(fn, "")
	fn = rePartSuffix.ReplaceAllString(fn, "")
	if len(fn) < 6 || !strings.Contains(fn, ".") {
		return ""
	}
	return fn
}

// releaseName returns a scene-style name for the Newznab API. A release
// name the poster supplied wins; otherwise one is built from the title and
// the categories, so the Arr apps can parse quality and source.
func releaseName(hcat int, z string, s Subcats, title, filename string, r Recognized) string {
	if fn := cleanFilename(filename); fn != "" {
		return fn
	}
	t := strings.TrimSpace(title)
	if reSceneName.MatchString(t) && strings.Count(t, ".") >= 2 {
		return t
	}
	words := strings.Fields(reNonWord.ReplaceAllString(t, " "))
	base := strings.Join(words, ".")
	if base == "" {
		return ""
	}
	if hcat != CatImage || (z != "z0" && z != "z1" && z != "z3") {
		return base
	}
	lower := strings.ToLower(base)
	add := func(tok string) {
		if tok != "" && !strings.Contains(lower, strings.ToLower(tok)) {
			base += "." + tok
			lower = strings.ToLower(base)
		}
	}
	if z == "z0" && r.Year > 0 {
		add(strconv.Itoa(r.Year))
	}
	add(r.Resolution)
	switch {
	case s.Has("b11"):
		add("WEB-DL")
	case s.Has("b12"):
		add("WEBRip")
	case s.Has("b13"):
		add("HDRip")
	case s.Has("a6"):
		add("BluRay")
	case s.Has("b4"):
		add("HDTV")
	case s.Has("b0"):
		add("CAM")
	case s.Has("b9"):
		add("TS")
	case s.Has("a3"), s.Has("a10"):
		add("DVDR")
	}
	switch {
	case s.Has("a9"):
		add("x264")
	case s.Has("a0"):
		add("XviD")
	}
	if s.Has("c11") && !strings.Contains(lower, "dutch") {
		add("DUTCH")
	}
	return base
}
