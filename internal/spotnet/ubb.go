package spotnet

import (
	"html"
	"net/url"
	"regexp"
	"strings"
)

// Sanitize turns a spot description or comment (UBB markup, as used by
// Spotnet clients) into safe HTML. Everything is escaped first; only the
// UBB tags Spotweb supports become markup: [b] [i] [u] [br] [quote]
// [url] [img] [youtube]. Images and videos become links, so the browser never
// loads third-party content.
func Sanitize(text string) string {
	s := html.EscapeString(strings.ReplaceAll(text, "\r\n", "\n"))

	s = reBR.ReplaceAllString(s, "\n")
	for _, t := range []struct{ tag, open, close string }{
		{"b", "<b>", "</b>"},
		{"i", "<i>", "</i>"},
		{"u", "<u>", "</u>"},
		{"quote", "<blockquote>", "</blockquote>"},
	} {
		s = replacePairs(s, t.tag, t.open, t.close)
	}
	s = reURLNamed.ReplaceAllStringFunc(s, func(m string) string {
		g := reURLNamed.FindStringSubmatch(m)
		return link(g[1], g[2], m)
	})
	s = reURLPlain.ReplaceAllStringFunc(s, func(m string) string {
		g := reURLPlain.FindStringSubmatch(m)
		return link(g[1], g[1], m)
	})
	s = reImg.ReplaceAllStringFunc(s, func(m string) string {
		g := reImg.FindStringSubmatch(m)
		target := g[2]
		if target == "" {
			target = g[1]
		}
		return link(target, "afbeelding", m)
	})
	s = reYouTube.ReplaceAllStringFunc(s, func(m string) string {
		g := reYouTube.FindStringSubmatch(m)
		id := strings.TrimSpace(g[1])
		if !reYouTubeID.MatchString(id) {
			return m
		}
		return link("https://www.youtube.com/watch?v="+id, "YouTube", m)
	})

	// Paragraphs: blank lines split, single newlines become <br>.
	paras := reBlank.Split(strings.TrimSpace(s), -1)
	for i, p := range paras {
		paras[i] = "<p>" + strings.ReplaceAll(strings.TrimSpace(p), "\n", "<br>") + "</p>"
	}
	out := strings.Join(paras, "")
	if out == "<p></p>" {
		return ""
	}
	return out
}

var (
	reBR        = regexp.MustCompile(`(?i)\[br\s*/?\]`)
	reBlank     = regexp.MustCompile(`\n[ \t]*\n+`)
	reURLNamed  = regexp.MustCompile(`(?is)\[url=([^\]\s]{1,1000})\](.*?)\[/url\]`)
	reURLPlain  = regexp.MustCompile(`(?is)\[url\]\s*([^\[\s]{1,1000})\s*\[/url\]`)
	reImg       = regexp.MustCompile(`(?is)\[img(?:=([^\]\s]{1,1000}))?\]\s*([^\[\s]{0,1000})\s*(?:\[/img\])?`)
	reYouTube   = regexp.MustCompile(`(?is)\[youtube\](.*?)\[/youtube\]`)
	reYouTubeID = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)
)

// replacePairs replaces balanced [tag]...[/tag] pairs; unbalanced tags stay text.
var pairRE = map[string]*regexp.Regexp{}

func init() {
	for _, t := range []string{"b", "i", "u", "quote"} {
		pairRE[t] = regexp.MustCompile(`(?is)\[` + t + `\](.*?)\[/` + t + `\]`)
	}
}

func replacePairs(s, tag, open, close string) string {
	re := pairRE[tag]
	for i := 0; i < 8; i++ { // nested tags of the same kind
		n := re.ReplaceAllString(s, open+"$1"+close)
		if n == s {
			break
		}
		s = n
	}
	return s
}

// link renders a safe external link, or the original text for bad URLs.
// The URL arrives HTML-escaped.
func link(rawEscaped, labelEscaped, original string) string {
	u := html.UnescapeString(strings.TrimSpace(rawEscaped))
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
		return original
	}
	label := strings.TrimSpace(labelEscaped)
	if label == "" {
		label = html.EscapeString(u)
	}
	return `<a href="` + html.EscapeString(p.String()) + `" target="_blank" rel="noopener noreferrer nofollow">` + label + `</a>`
}

// PlainText strips markup for search snippets and the Newznab description.
func PlainText(text string) string {
	s := reBR.ReplaceAllString(text, " ")
	s = reAnyTag.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), " ")
}

var reAnyTag = regexp.MustCompile(`(?i)\[/?[a-z]+(=[^\]]*)?\]`)
