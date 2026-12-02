package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rudyh0/spot-plus-plus/internal/search"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
)

// Adult modes for listings.
const (
	AdultExclude = "exclude"
	AdultInclude = "include"
	AdultOnly    = "only"
)

// ListParams selects and orders spots.
type ListParams struct {
	Query  string
	Fields []string // search fields; empty = title only

	Types         []string // type keys ("0z1", "2"); empty = all
	Subcats       []string // codes; OR within a letter, AND across letters
	MinSize       int64
	MaxSize       int64
	Since         int64 // stamp >= Since
	Until         int64 // stamp < Until (exclusive), 0 = no limit
	Poster        string
	Spotter       string
	OnlyVerified  bool
	Adult         string // AdultExclude (default), AdultInclude, AdultOnly
	SpamThreshold int    // hide spots with at least this many reports (0 = off)

	// Newznab-style ID filters.
	IMDb        string
	TVDB        int
	TVMaze      int
	Season      *int  // nil = any
	Episode     *int  // nil = any
	NewznabCats []int // 2000 = range 2000-2999; 2040 = exact

	// Per user.
	UserID    int64
	NewSince  int64 // spots added after this are "new"
	OnlyNew   bool
	Favorites bool
	MinID     int64 // only spots with id > MinID
	// ExcludeViewedBy hides spots this user has opened (0 = off).
	ExcludeViewedBy int64

	Sort   string // relevance | date | size | comments | rating | title
	Asc    bool
	Limit  int
	Offset int
	Count  bool // also count the total
}

// ListResult is a page of spots.
type ListResult struct {
	Spots      []*Spot  `json:"spots"`
	Total      int64    `json:"total"`      // -1 when not counted
	Suggestion string   `json:"suggestion"` // only when there are no results
	Terms      []string `json:"terms"`
}

// ErrBadQuery is returned for queries FTS5 cannot run.
var ErrBadQuery = errors.New("invalid search query")

type builder struct {
	where []string
	args  []any
}

func (b *builder) add(cond string, args ...any) {
	b.where = append(b.where, cond)
	b.args = append(b.args, args...)
}

// textConditions adds the strict search conditions for q.
func (b *builder) textConditions(q search.Query, fields []string) {
	if len(fields) == 0 {
		fields = []string{search.FieldTitle}
	}
	words, tri, comments := search.Columns(fields)
	descOnly := false
	for _, f := range fields {
		if f == search.FieldDescription {
			descOnly = true
		}
	}
	simple := !comments && !descOnly // every field is in both indexes

	if simple {
		// One MATCH per index: long terms in the trigram index, short terms
		// and phrases in the word index.
		var triParts, wordParts []string
		for _, t := range q.Terms {
			if search.ShortTerm(t) {
				wordParts = append(wordParts, search.WordMatch(words, t))
			} else {
				triParts = append(triParts, search.TriMatch(tri, t))
			}
		}
		for _, p := range q.Phrases {
			wordParts = append(wordParts, search.PhraseMatch(words, p))
		}
		if len(triParts) > 0 {
			b.add(`s.id IN (SELECT rowid FROM spots_tri WHERE spots_tri MATCH ?)`, strings.Join(triParts, " AND "))
		}
		if len(wordParts) > 0 {
			b.add(`s.id IN (SELECT rowid FROM spots_words WHERE spots_words MATCH ?)`, strings.Join(wordParts, " AND "))
		}
	} else {
		for _, t := range q.Terms {
			b.termCondition(t, false, words, tri, comments)
		}
		for _, p := range q.Phrases {
			b.phraseCondition(p, false, words, comments)
		}
	}
	for _, t := range q.Not {
		if strings.Contains(t, " ") {
			b.phraseCondition(t, true, words, comments)
		} else {
			b.termCondition(t, true, words, tri, comments)
		}
	}
}

func (b *builder) termCondition(t string, neg bool, words, tri []string, comments bool) {
	var ors []string
	var args []any
	if !search.ShortTerm(t) && len(tri) > 0 {
		ors = append(ors, `s.id IN (SELECT rowid FROM spots_tri WHERE spots_tri MATCH ?)`)
		args = append(args, search.TriMatch(tri, t))
		// Description is only in the word index.
		var rest []string
		for _, c := range words {
			if c == "description" {
				rest = append(rest, c)
			}
		}
		if len(rest) > 0 {
			ors = append(ors, `s.id IN (SELECT rowid FROM spots_words WHERE spots_words MATCH ?)`)
			args = append(args, search.WordMatch(rest, t))
		}
	} else if len(words) > 0 {
		ors = append(ors, `s.id IN (SELECT rowid FROM spots_words WHERE spots_words MATCH ?)`)
		args = append(args, search.WordMatch(words, t))
	}
	if comments {
		ors = append(ors, `s.message_id IN (SELECT spot_msgid FROM comments WHERE id IN (SELECT rowid FROM comments_words WHERE comments_words MATCH ?))`)
		args = append(args, search.WordMatch(nil, t))
	}
	if len(ors) == 0 {
		return
	}
	cond := "(" + strings.Join(ors, " OR ") + ")"
	if neg {
		cond = "NOT " + cond
	}
	b.add(cond, args...)
}

func (b *builder) phraseCondition(p string, neg bool, words []string, comments bool) {
	var ors []string
	var args []any
	if len(words) > 0 {
		ors = append(ors, `s.id IN (SELECT rowid FROM spots_words WHERE spots_words MATCH ?)`)
		args = append(args, search.PhraseMatch(words, p))
	}
	if comments {
		ors = append(ors, `s.message_id IN (SELECT spot_msgid FROM comments WHERE id IN (SELECT rowid FROM comments_words WHERE comments_words MATCH ?))`)
		args = append(args, search.PhraseMatch(nil, p))
	}
	if len(ors) == 0 {
		return
	}
	cond := "(" + strings.Join(ors, " OR ") + ")"
	if neg {
		cond = "NOT " + cond
	}
	b.add(cond, args...)
}

func (b *builder) filters(p ListParams, q search.Query) {
	switch p.Adult {
	case AdultInclude:
	case AdultOnly:
		b.add(`s.adult = 1`)
	default:
		b.add(`s.adult = 0`)
	}
	if len(p.Types) > 0 {
		var ors []string
		for _, k := range p.Types {
			cat, z, ok := ParseTypeKey(k)
			if !ok {
				continue
			}
			if z == "" {
				ors = append(ors, `s.category = ?`)
				b.args = append(b.args, cat)
			} else {
				ors = append(ors, `(s.category = ? AND s.subcat_z = ?)`)
				b.args = append(b.args, cat, z)
			}
		}
		if len(ors) == 0 {
			b.where = append(b.where, `0`)
		} else {
			b.where = append(b.where, "("+strings.Join(ors, " OR ")+")")
		}
	}
	if len(p.Subcats) > 0 {
		byLetter := map[byte][]any{}
		for _, c := range p.Subcats {
			if len(c) >= 2 && c[0] >= 'a' && c[0] <= 'z' {
				byLetter[c[0]] = append(byLetter[c[0]], c)
			}
		}
		letters := make([]int, 0, len(byLetter))
		for l := range byLetter {
			letters = append(letters, int(l))
		}
		sort.Ints(letters)
		for _, l := range letters {
			codes := byLetter[byte(l)]
			b.add(`s.id IN (SELECT spot_id FROM spot_subcats WHERE code IN (`+placeholders(len(codes))+`))`, codes...)
		}
	}
	minSize, maxSize := p.MinSize, p.MaxSize
	if q.MinSize > 0 {
		minSize = q.MinSize
	}
	if q.MaxSize > 0 {
		maxSize = q.MaxSize
	}
	if minSize > 0 {
		b.add(`s.size >= ?`, minSize)
	}
	if maxSize > 0 {
		b.add(`s.size <= ?`, maxSize)
	}
	if p.Since > 0 {
		b.add(`s.stamp >= ?`, p.Since)
	}
	if p.Until > 0 {
		b.add(`s.stamp < ?`, p.Until)
	}
	poster := p.Poster
	if q.Poster != "" {
		poster = q.Poster
	}
	if poster != "" {
		b.add(`s.poster = ? COLLATE NOCASE`, poster)
	}
	if p.Spotter != "" {
		b.add(`s.spotter_id = ?`, p.Spotter)
	}
	if q.Cat != "" {
		b.catText(q.Cat)
	}
	if p.OnlyVerified {
		b.add(`s.verified = 1`)
	}
	if p.SpamThreshold > 0 {
		b.add(`s.report_count < ?`, p.SpamThreshold)
	}
	if p.IMDb != "" {
		b.add(`s.imdb = ?`, strings.TrimPrefix(strings.ToLower(p.IMDb), "tt"))
	}
	if p.TVDB > 0 {
		b.add(`s.tvdb = ?`, p.TVDB)
	}
	if p.TVMaze > 0 {
		b.add(`s.tvmaze = ?`, p.TVMaze)
	}
	if p.Season != nil {
		b.add(`s.season = ?`, *p.Season)
	}
	if p.Episode != nil {
		b.add(`s.episode = ?`, *p.Episode)
	}
	if len(p.NewznabCats) > 0 {
		var ors []string
		for _, c := range p.NewznabCats {
			lo, hi := spotnet.NewznabRange(c)
			ors = append(ors, `s.newznab_cat BETWEEN ? AND ?`)
			b.args = append(b.args, lo, hi)
		}
		b.where = append(b.where, "("+strings.Join(ors, " OR ")+")")
	}
	if p.MinID > 0 {
		b.add(`s.id > ?`, p.MinID)
	}
	if p.OnlyNew && p.NewSince > 0 {
		b.add(`s.added_at > ? AND s.stamp > ?`, p.NewSince, p.NewSince-newGrace)
	}
	if p.ExcludeViewedBy > 0 {
		b.add(`s.id NOT IN (SELECT spot_id FROM views WHERE user_id = ?)`, p.ExcludeViewedBy)
	}
	if p.Favorites && p.UserID > 0 {
		b.add(`s.id IN (SELECT spot_id FROM favorites WHERE user_id = ?)`, p.UserID)
	}
}

// catText matches cat:xxx against the names of head categories and types.
func (b *builder) catText(v string) {
	var ors []string
	for _, hc := range spotnet.Catalog {
		if strings.Contains(search.Fold(hc.NL), search.Fold(v)) || strings.Contains(search.Fold(hc.EN), search.Fold(v)) {
			ors = append(ors, `s.category = ?`)
			b.args = append(b.args, hc.ID)
		}
		for _, t := range hc.Types {
			if len(hc.Types) > 1 && (strings.Contains(search.Fold(t.NL), search.Fold(v)) || strings.Contains(search.Fold(t.EN), search.Fold(v))) {
				ors = append(ors, `(s.category = ? AND s.subcat_z = ?)`)
				b.args = append(b.args, hc.ID, t.Code)
			}
		}
	}
	if len(ors) == 0 {
		b.where = append(b.where, `0`)
		return
	}
	b.where = append(b.where, "("+strings.Join(ors, " OR ")+")")
}

func (b *builder) whereSQL() string {
	if len(b.where) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(b.where, " AND ")
}

// conditions builds the WHERE clause of a listing.
func conditions(p ListParams) (*builder, search.Query) {
	q := search.Parse(p.Query)
	b := &builder{}
	b.textConditions(q, p.Fields)
	b.filters(p, q)
	return b, q
}

// FacetCount is a code with its number of spots.
type FacetCount struct {
	Code  string `json:"code"`
	Count int64  `json:"count"`
}

// Facets counts the subcategory codes of one letter within the results.
func (s *Store) Facets(ctx context.Context, p ListParams, letter string) ([]FacetCount, error) {
	b, _ := conditions(p)
	where := b.whereSQL()
	if where == "" {
		where = " WHERE 1"
	}
	q := `SELECT ss.code, count(*) FROM spot_subcats ss JOIN spots s ON s.id = ss.spot_id` + where + ` AND ss.code GLOB ? GROUP BY ss.code ORDER BY count(*) DESC`
	args := append(b.args, letter+"[0-9]*")
	rows, err := s.DB.R.QueryContext(ctx, q, args...)
	if err != nil {
		if isFTSError(err) {
			return nil, ErrBadQuery
		}
		return nil, err
	}
	defer rows.Close()
	out := []FacetCount{}
	for rows.Next() {
		var f FacetCount
		if err := rows.Scan(&f.Code, &f.Count); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// TypeCounts counts the results per type key.
func (s *Store) TypeCounts(ctx context.Context, p ListParams) (map[string]int64, error) {
	b, _ := conditions(p)
	rows, err := s.DB.R.QueryContext(ctx, `SELECT s.category, s.subcat_z, count(*) FROM spots s`+b.whereSQL()+` GROUP BY s.category, s.subcat_z`, b.args...)
	if err != nil {
		if isFTSError(err) {
			return nil, ErrBadQuery
		}
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var cat int
		var z string
		var n int64
		if err := rows.Scan(&cat, &z, &n); err != nil {
			return nil, err
		}
		out[typeKey(cat, z)] += n
	}
	return out, rows.Err()
}

// PosterCount is a poster with the number of spots.
type PosterCount struct {
	Poster   string `json:"poster"`
	Spots    int64  `json:"spots"`
	Verified bool   `json:"verified"`
}

// Posters suggests posters whose name starts with prefix.
func (s *Store) Posters(ctx context.Context, prefix string, limit int, adult bool) ([]PosterCount, error) {
	out := []PosterCount{}
	if prefix == "" {
		return out, nil
	}
	adultCond := " AND adult = 0"
	if adult {
		adultCond = ""
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(prefix)
	rows, err := s.DB.R.QueryContext(ctx, `SELECT poster, count(*), max(verified) FROM spots WHERE poster LIKE ? ESCAPE '\'`+adultCond+` GROUP BY poster COLLATE NOCASE ORDER BY count(*) DESC LIMIT ?`, esc+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pc PosterCount
		var v int
		if err := rows.Scan(&pc.Poster, &pc.Spots, &v); err != nil {
			return nil, err
		}
		pc.Verified = v != 0
		out = append(out, pc)
	}
	return out, rows.Err()
}

// List returns spots for the parameters.
// queryHook lets tests see the SQL of List.
var queryHook func(query string, args []any)

func (s *Store) List(ctx context.Context, p ListParams) (*ListResult, error) {
	if p.Limit <= 0 || p.Limit > 500 {
		p.Limit = 50
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
	b, q := conditions(p)

	order := "s.stamp DESC, s.id DESC"
	dir := "DESC"
	if p.Asc {
		dir = "ASC"
	}
	selectRank := ""
	from := " FROM spots s"
	switch p.Sort {
	case "size":
		order = "s.size " + dir + ", s.id DESC"
	case "comments":
		order = "s.comment_count " + dir + ", s.stamp DESC"
	case "rating":
		order = "CASE WHEN s.rating_count = 0 THEN 0 ELSE s.rating_sum * 1.0 / s.rating_count END " + dir + ", s.rating_count DESC, s.stamp DESC"
	case "title":
		order = "s.title COLLATE NOCASE " + dir + ", s.id DESC"
	case "date":
		order = "s.stamp " + dir + ", s.id " + dir
	case "relevance", "":
		if q.HasText() {
			// bm25 over the word index, weighted per column (title highest).
			terms := append([]string{}, q.Terms...)
			terms = append(terms, q.Phrases...)
			var parts []string
			for _, t := range terms {
				parts = append(parts, `"`+strings.ReplaceAll(t, `"`, `""`)+`"*`)
			}
			selectRank = `, coalesce(r.rank, 0) AS rank`
			from = ` FROM spots s LEFT JOIN (SELECT rowid, bm25(spots_words, 10.0, 2.0, 3.0, 4.0, 1.0) AS rank FROM spots_words WHERE spots_words MATCH ?) r ON r.rowid = s.id`
			b.args = append([]any{strings.Join(parts, " OR ")}, b.args...)
			// Relevance first, recent spots break ties.
			order = "rank ASC, s.stamp DESC"
		}
	}

	extra := `, 0, 0, s.added_at`
	var extraArgs []any
	var seen, fav int
	var added int64
	extraDest := func() []any { return []any{&seen, &fav, &added} }
	if p.UserID > 0 {
		extra = `, EXISTS (SELECT 1 FROM views v WHERE v.user_id = ? AND v.spot_id = s.id), EXISTS (SELECT 1 FROM favorites f WHERE f.user_id = ? AND f.spot_id = s.id), s.added_at`
		extraArgs = []any{p.UserID, p.UserID}
	}

	where := b.whereSQL()
	args := append([]any{}, extraArgs...)
	args = append(args, b.args...)
	sqlq := `SELECT ` + spotCols + extra + selectRank + from + where + ` ORDER BY ` + order + ` LIMIT ? OFFSET ?`
	// Argument order: per-user columns, the rank MATCH (first in b.args
	// when sorting on relevance), the conditions, then paging.
	args = append(args, p.Limit, p.Offset)
	if queryHook != nil {
		queryHook(sqlq, args)
	}
	rows, err := s.DB.R.QueryContext(ctx, sqlq, args...)
	if err != nil {
		if isFTSError(err) {
			return nil, ErrBadQuery
		}
		return nil, err
	}
	res := &ListResult{Spots: []*Spot{}, Total: -1, Terms: append(append([]string{}, q.Terms...), q.Phrases...)}
	for rows.Next() {
		dest := extraDest()
		var rank float64
		if selectRank != "" {
			dest = append(dest, &rank)
		}
		sp, err := scanSpot(rows, dest...)
		if err != nil {
			rows.Close()
			return nil, err
		}
		sp.Seen, sp.Favorite = seen != 0, fav != 0
		sp.New = isNew(added, sp.Stamp, p.NewSince)
		res.Spots = append(res.Spots, sp)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		if isFTSError(err) {
			return nil, ErrBadQuery
		}
		return nil, err
	}
	if p.Count {
		cargs := b.args
		if selectRank != "" {
			cargs = b.args[1:]
		}
		if err := s.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM spots s`+where, cargs...).Scan(&res.Total); err != nil {
			return nil, err
		}
	}
	if len(res.Spots) > 0 && q.HasText() {
		s.addSnippets(ctx, res.Spots, q, p.Fields)
	}
	if len(res.Spots) == 0 && p.Offset == 0 && len(q.Terms) > 0 {
		res.Suggestion = s.suggest(ctx, p, q)
	}
	return res, nil
}

func isFTSError(err error) bool {
	m := err.Error()
	return strings.Contains(m, "fts5") || strings.Contains(m, "MATCH") || strings.Contains(m, "syntax error")
}

// addSnippets shows where a term matched for spots whose title does not
// contain every term (the match was in another field).
func (s *Store) addSnippets(ctx context.Context, spots []*Spot, q search.Query, fields []string) {
	terms := append(append([]string{}, q.Terms...), q.Phrases...)
	other := map[string]bool{}
	for _, f := range fields {
		if f != search.FieldTitle {
			other[f] = true
		}
	}
	if len(other) == 0 {
		return
	}
	for _, sp := range spots {
		ft := search.Fold(sp.Title)
		missing := []string{}
		for _, t := range terms {
			if !strings.Contains(ft, search.Fold(t)) {
				missing = append(missing, t)
			}
		}
		if len(missing) == 0 {
			continue
		}
		try := func(field, text string) bool {
			if text == "" {
				return false
			}
			if sn := search.Snippet(text, missing, 110); sn != "" {
				sp.Snippet = &Snippet{Field: field, Text: sn}
				return true
			}
			return false
		}
		if other[search.FieldPoster] && try(search.FieldPoster, sp.Poster) {
			continue
		}
		if other[search.FieldTag] && try(search.FieldTag, sp.Tag) {
			continue
		}
		if other[search.FieldRelease] && try(search.FieldRelease, sp.Release) {
			continue
		}
		if other[search.FieldDescription] {
			var desc string
			_ = s.DB.R.QueryRowContext(ctx, `SELECT description FROM spot_texts WHERE id = ?`, sp.ID).Scan(&desc)
			if try(search.FieldDescription, HTMLText(desc)) {
				continue
			}
		}
		if other[search.FieldComments] {
			rows, err := s.DB.R.QueryContext(ctx, `SELECT body FROM comments WHERE spot_msgid = ? AND full_state = 1 ORDER BY stamp DESC LIMIT 200`, sp.MessageID)
			if err == nil {
				for rows.Next() {
					var body string
					if rows.Scan(&body) == nil && try(search.FieldComments, body) {
						break
					}
				}
				rows.Close()
			}
		}
	}
}

// suggest proposes a spelling correction, only when it gives results.
func (s *Store) suggest(ctx context.Context, p ListParams, q search.Query) string {
	changed := false
	out := make([]string, len(q.Terms))
	for i, t := range q.Terms {
		out[i] = t
		if utf8.RuneCountInString(t) < 4 {
			continue
		}
		if s.termExists(ctx, t) {
			continue
		}
		if alt := s.closestTerm(ctx, t); alt != "" {
			out[i] = alt
			changed = true
		}
	}
	if !changed {
		return ""
	}
	sug := strings.Join(out, " ")
	for _, ph := range q.Phrases {
		sug += ` "` + ph + `"`
	}
	for _, n := range q.Not {
		sug += " -" + n
	}
	p2 := p
	p2.Query = sug
	p2.Limit = 1
	p2.Offset = 0
	p2.Count = false
	p2.Sort = "date"
	r, err := s.List(ctx, p2)
	if err != nil || len(r.Spots) == 0 {
		return ""
	}
	return sug
}

func (s *Store) termExists(ctx context.Context, t string) bool {
	var n int
	err := s.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM spots_vocab WHERE term >= ? AND term < ?`, search.Fold(t), search.Fold(t)+"\U0010FFFF").Scan(&n)
	return err == nil && n > 0
}

// closestTerm finds the vocabulary word with the smallest edit distance
// (at most 1 for words up to 5 letters, otherwise 2), preferring common words.
func (s *Store) closestTerm(ctx context.Context, t string) string {
	// Reading the vocabulary is not free; give up rather than keep the
	// user waiting.
	ctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	ft := search.Fold(t)
	r := []rune(ft)
	maxDist := 1
	if len(r) > 5 {
		maxDist = 2
	}
	first := string(r[0])
	rows, err := s.DB.R.QueryContext(ctx, `SELECT term, doc FROM spots_vocab WHERE term >= ? AND term < ? AND length(term) BETWEEN ? AND ? LIMIT 200000`,
		first, first+"\U0010FFFF", len(r)-maxDist, len(r)+maxDist)
	if err != nil {
		return ""
	}
	defer rows.Close()
	best, bestDist, bestDoc := "", maxDist+1, int64(0)
	for rows.Next() {
		var term string
		var doc int64
		if rows.Scan(&term, &doc) != nil {
			continue
		}
		d := levenshtein(r, []rune(term), maxDist)
		if d < bestDist || d == bestDist && doc > bestDoc {
			best, bestDist, bestDoc = term, d, doc
		}
	}
	if bestDist > maxDist {
		return ""
	}
	return best
}

func levenshtein(a, b []rune, limit int) int {
	if abs(len(a)-len(b)) > limit {
		return limit + 1
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if cur[j] < rowMin {
				rowMin = cur[j]
			}
		}
		if rowMin > limit {
			return limit + 1
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// newGrace: a spot counts as new when it arrived after the visit and was
// posted at most this long before it. Older spots that arrive later (the
// background backfill) are not "new".
const newGrace = 86400

func isNew(added, stamp, since int64) bool {
	return since > 0 && added > since && stamp > since-newGrace
}

// ErrNotFound is returned for unknown spots.
var ErrNotFound = errors.New("not found")

// Get returns a spot with its full data.
func (s *Store) Get(ctx context.Context, id int64, userID, newSince int64) (*Detail, error) {
	var desc, website, filename, img, nzb string
	var added int64
	sp, err := scanSpot(s.DB.R.QueryRowContext(ctx, `SELECT `+spotCols+`, coalesce(t.description, ''), coalesce(t.website, ''), s.filename, coalesce(t.image, ''), coalesce(t.nzb, ''), s.added_at FROM spots s LEFT JOIN spot_texts t ON t.id = s.id WHERE s.id = ?`, id),
		&desc, &website, &filename, &img, &nzb, &added)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d := &Detail{Spot: *sp, Description: desc, Website: website, Filename: filename, AddedAt: added}
	if img != "" {
		_ = jsonUnmarshal(img, &d.Image)
	}
	if nzb != "" {
		_ = jsonUnmarshal(nzb, &d.NZB)
	}
	if d.NZB == nil {
		d.NZB = []string{}
	}
	d.New = isNew(added, d.Stamp, newSince)
	if userID > 0 {
		var seen, fav int
		_ = s.DB.R.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM views WHERE user_id = ? AND spot_id = ?), EXISTS (SELECT 1 FROM favorites WHERE user_id = ? AND spot_id = ?)`, userID, id, userID, id).Scan(&seen, &fav)
		d.Seen, d.Favorite = seen != 0, fav != 0
	}
	return d, nil
}

// IDByMessageID looks up a spot.
func (s *Store) IDByMessageID(ctx context.Context, msgid string) (int64, error) {
	var id int64
	err := s.DB.R.QueryRowContext(ctx, `SELECT id FROM spots WHERE message_id = ?`, msgid).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// Comment as shown on the detail page.
type Comment struct {
	ID        int64  `json:"id"`
	Poster    string `json:"poster"`
	SpotterID string `json:"spotter_id"`
	Verified  bool   `json:"verified"`
	Body      string `json:"body"`
	Rating    int    `json:"rating"`
	Stamp     int64  `json:"stamp"`
	Own       bool   `json:"own"`
	Pending   bool   `json:"pending"` // body not fetched yet
}

// Comments lists the comments of a spot, oldest first.
func (s *Store) Comments(ctx context.Context, spotMsgID string, userID int64) ([]Comment, error) {
	rows, err := s.DB.R.QueryContext(ctx, `SELECT id, poster, spotter_id, verified, body, rating, stamp, coalesce(own_user, 0), full_state FROM comments WHERE spot_msgid = ? AND full_state >= 0 ORDER BY stamp, id LIMIT 2000`, spotMsgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Comment{}
	for rows.Next() {
		var c Comment
		var verified, full int
		var own int64
		if err := rows.Scan(&c.ID, &c.Poster, &c.SpotterID, &verified, &c.Body, &c.Rating, &c.Stamp, &own, &full); err != nil {
			return nil, err
		}
		c.Verified = verified != 0
		c.Own = userID > 0 && own == userID
		c.Pending = full == 0
		out = append(out, c)
	}
	return out, rows.Err()
}
