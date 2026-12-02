package search

import "unicode"

// foldTable maps Latin letters with a diacritic to their base letter. Only
// letters that decompose to base+mark are listed (like SQLite's
// remove_diacritics); ø, ł, đ, ß and æ stay as they are.
var foldTable = map[rune]string{}

func init() {
	groups := map[string]string{
		"a": "àáâãäåāăą", "c": "çćĉċč", "d": "ďđ", "e": "èéêëēĕėęě", "g": "ĝğġģ", "h": "ĥħ",
		"i": "ìíîïĩīĭį", "j": "ĵ", "k": "ķ", "l": "ĺļľŀ", "n": "ñńņň", "o": "òóôõöōŏő",
		"r": "ŕŗř", "s": "śŝşš", "t": "ţť", "u": "ùúûüũūŭůűų", "w": "ŵ", "y": "ýÿŷ", "z": "źżž",
	}
	for base, chars := range groups {
		for _, r := range chars {
			foldTable[r] = base
			foldTable[unicode.ToUpper(r)] = base
		}
	}
}

// Fold lowercases s and removes diacritics, for comparisons in Go.
func Fold(s string) string {
	var b []rune
	for _, r := range s {
		for _, x := range foldRune(r) {
			b = append(b, x)
		}
	}
	return string(b)
}

// foldRune returns the lowercase base form of r ("" for combining marks).
func foldRune(r rune) string {
	if unicode.Is(unicode.Mn, r) {
		return ""
	}
	r = unicode.ToLower(r)
	if s, ok := foldTable[r]; ok {
		return s
	}
	return string(r)
}
