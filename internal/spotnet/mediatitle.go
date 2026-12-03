package spotnet

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	// Where the name of a film or series ends in a spot title: the year,
	// a season or episode, or the first technical word.
	reTitleEnd = regexp.MustCompile(`(?i)(?:^|[\s(\[])(?:S\d{1,2}(?:[ ._-]?E\d{1,3})?|seizoen\s*\d|season\s*\d|\d{3,4}[pi]|4k|uhd|hdr\d*|dv|x26[45]|h\.?26[45]|hevc|avc|av1|xvid|blu-?ray|bdrip|brrip|remux|web(?:-?dl|-?rip)?|hdtv|dvd(?:rip|r|9|5)?|amzn|nf|hmax|dsnp|atvp|retail|dutch|nl ?subs?|multi(?:sub)?s?|dts|ddp?\d|aac\d*|atmos|proper|repack|complete|integrale)(?:$|[\s.)\]:,_-])`)
	reSceneSep = regexp.MustCompile(`[._]+`)
	reSpaces   = regexp.MustCompile(`\s+`)
	reYearWord = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)
)

// MediaTitle returns the name of the film or series in a spot title or
// release name, without the year, season or technical details, and the
// year in it (0 when none): "The.Man.with.the.Bag.2026.2160p.AMZN.WEB-DL"
// gives "The Man with the Bag", 2026. The name is "" when none is left.
func MediaTitle(title string) (string, int) {
	s := strings.TrimSpace(title)
	// Scene names separate words with dots or underscores.
	if !strings.Contains(s, " ") {
		s = reSceneSep.ReplaceAllString(s, " ")
	}
	end := len(s)
	if m := reTitleEnd.FindStringIndex(s); m != nil && m[0] > 0 {
		end = m[0]
	}
	// The last year before the technical part, as long as a name is left
	// before it: "Blade Runner 2049 (2017)", "1917 (2019)", "2012 2009".
	year := 0
	for _, m := range reYearWord.FindAllStringIndex(s[:end], -1) {
		if strings.TrimSpace(strings.Trim(s[:m[0]], " ([-")) != "" {
			year, _ = strconv.Atoi(s[m[0]:m[1]])
			end = m[0]
		}
	}
	s = strings.TrimRight(s[:end], " -([:,.–|")
	return strings.TrimSpace(reSpaces.ReplaceAllString(s, " ")), year
}
