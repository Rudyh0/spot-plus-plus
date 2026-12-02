// Package search parses the search syntax and builds the FTS5 queries.
//
// Searching is strict: a spot matches only when every term literally occurs
// in one of the selected fields. Terms of one to three characters match the
// start of a word; longer terms also match inside words (trigram index) in
// title, poster, tag and release name. Description and comments use the word
// index (whole words and word starts).
package search

import (
	"strconv"
	"strings"
	"unicode"
)

// Fields a user can search in.
const (
	FieldTitle       = "title"
	FieldPoster      = "poster"
	FieldTag         = "tag"
	FieldDescription = "description"
	FieldRelease     = "release"
	FieldComments    = "comments"
)

// AllFields in display order.
var AllFields = []string{FieldTitle, FieldPoster, FieldTag, FieldDescription, FieldRelease, FieldComments}

// ValidField reports whether f is a known field.
func ValidField(f string) bool {
	for _, x := range AllFields {
		if x == f {
			return true
		}
	}
	return false
}

// Query is a parsed search string.
type Query struct {
	Terms   []string // normalized words that must all occur
	Not     []string // words that must not occur
	Phrases []string // normalized phrases that must occur
	Poster  string   // poster: filter
	Cat     string   // cat: filter (free text, matched against category names)
	MinSize int64    // >4gb
	MaxSize int64    // <700mb
}

// Empty reports whether the query has no text conditions.
func (q Query) Empty() bool { return len(q.Terms) == 0 && len(q.Phrases) == 0 && len(q.Not) == 0 }

// HasText reports whether there are positive text conditions.
func (q Query) HasText() bool { return len(q.Terms) > 0 || len(q.Phrases) > 0 }

// Normalize lowercases and turns everything that is not a letter or digit
// into a space. Diacritics are kept: the FTS tokenizers fold them the same
// way for the index and the query.
func Normalize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// Parse reads the search syntax:
//
//	word            must occur
//	"two words"     exact phrase
//	-word           must not occur
//	poster:name     only spots by this poster
//	cat:series      category filter
//	>4gb  <700mb    size filters
func Parse(s string) Query {
	var q Query
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		neg := false
		if s[i] == '-' && i+1 < len(s) && s[i+1] != ' ' {
			neg = true
			i++
		}
		var tok string
		quoted := false
		if s[i] == '"' {
			j := strings.IndexByte(s[i+1:], '"')
			if j < 0 {
				tok = s[i+1:]
				i = len(s)
			} else {
				tok = s[i+1 : i+1+j]
				i = i + 2 + j
			}
			quoted = true
		} else {
			j := i
			for j < len(s) && s[j] != ' ' && s[j] != '\t' {
				// key:"quoted value"
				if s[j] == ':' && j+1 < len(s) && s[j+1] == '"' {
					k := strings.IndexByte(s[j+2:], '"')
					if k >= 0 {
						j = j + 2 + k + 1
						continue
					}
				}
				j++
			}
			tok = s[i:j]
			i = j
		}
		if quoted {
			n := Normalize(tok)
			if n == "" {
				continue
			}
			if neg {
				q.Not = append(q.Not, n)
			} else if strings.Contains(n, " ") {
				q.Phrases = append(q.Phrases, n)
			} else {
				q.Terms = append(q.Terms, n)
			}
			continue
		}
		if k := strings.IndexByte(tok, ':'); k > 0 && !neg {
			key := strings.ToLower(tok[:k])
			val := strings.Trim(tok[k+1:], `"`)
			switch key {
			case "poster", "spotter":
				q.Poster = val
				continue
			case "cat", "categorie", "category":
				q.Cat = Normalize(val)
				continue
			}
		}
		if !neg && len(tok) > 2 && (tok[0] == '>' || tok[0] == '<') {
			if v, ok := parseSize(tok[1:]); ok {
				if tok[0] == '>' {
					q.MinSize = v
				} else {
					q.MaxSize = v
				}
				continue
			}
		}
		for _, w := range strings.Fields(Normalize(tok)) {
			if neg {
				q.Not = append(q.Not, w)
			} else {
				q.Terms = append(q.Terms, w)
			}
		}
	}
	q.Terms = dedupe(q.Terms)
	q.Not = dedupe(q.Not)
	return q
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range in {
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

func parseSize(s string) (int64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "gb"):
		mult, s = 1<<30, strings.TrimSuffix(s, "gb")
	case strings.HasSuffix(s, "mb"):
		mult, s = 1<<20, strings.TrimSuffix(s, "mb")
	case strings.HasSuffix(s, "kb"):
		mult, s = 1<<10, strings.TrimSuffix(s, "kb")
	default:
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
	if err != nil || f < 0 {
		return 0, false
	}
	return int64(f * float64(mult)), true
}

// ShortTerm reports whether a term only matches word starts.
func ShortTerm(t string) bool { return len([]rune(t)) <= 3 }

// quote makes an FTS5 string literal.
func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// WordMatch builds an FTS5 query for the word index (prefix match) on the
// given columns.
func WordMatch(cols []string, term string) string {
	return colFilter(cols) + "(" + quote(term) + "*)"
}

// PhraseMatch builds an FTS5 phrase query on the word index.
func PhraseMatch(cols []string, phrase string) string {
	return colFilter(cols) + "(" + quote(phrase) + ")"
}

// TriMatch builds an FTS5 substring query on the trigram index.
func TriMatch(cols []string, term string) string {
	return colFilter(cols) + "(" + quote(term) + ")"
}

func colFilter(cols []string) string {
	if len(cols) == 0 {
		return ""
	}
	return "{" + strings.Join(cols, " ") + "}: "
}

// Columns maps search fields to FTS columns of the spots indexes. Release is
// stored as release_name.
func Columns(fields []string) (words, tri []string, comments bool) {
	for _, f := range fields {
		switch f {
		case FieldTitle:
			words, tri = append(words, "title"), append(tri, "title")
		case FieldPoster:
			words, tri = append(words, "poster"), append(tri, "poster")
		case FieldTag:
			words, tri = append(words, "tag"), append(tri, "tag")
		case FieldRelease:
			words, tri = append(words, "release_name"), append(tri, "release_name")
		case FieldDescription:
			words = append(words, "description")
		case FieldComments:
			comments = true
		}
	}
	return words, tri, comments
}

// Snippet returns a short fragment of text around the first occurrence of
// any term, or "" when none occurs. The match uses the normalized text.
func Snippet(text string, terms []string, width int) string {
	if text == "" || len(terms) == 0 {
		return ""
	}
	runes := []rune(text)
	// Build a normalized copy with a rune index map.
	var normRunes []rune
	var idx []int
	for i, r := range runes {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			for _, nr := range foldRune(r) {
				normRunes = append(normRunes, nr)
				idx = append(idx, i)
			}
		} else {
			normRunes = append(normRunes, ' ')
			idx = append(idx, i)
		}
	}
	hay := string(normRunes)
	best := -1
	for _, t := range terms {
		t = Fold(t)
		var p int
		if ShortTerm(t) {
			p = strings.Index(" "+hay, " "+t)
		} else {
			p = strings.Index(hay, t)
		}
		if p >= 0 && (best < 0 || p < best) {
			best = p
		}
	}
	if best < 0 {
		return ""
	}
	pos := idx[len([]rune(hay[:best]))]
	start := pos - width/3
	if start < 0 {
		start = 0
	}
	for start > 0 && start < len(runes) && !unicode.IsSpace(runes[start-1]) {
		start++
		if start >= pos {
			break
		}
	}
	end := start + width
	if end > len(runes) {
		end = len(runes)
	}
	out := strings.TrimSpace(string(runes[start:end]))
	if start > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out += "…"
	}
	return out
}
