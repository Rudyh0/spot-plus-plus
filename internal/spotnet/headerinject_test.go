package spotnet

import (
	"strings"
	"testing"
	"time"
)

// A spot title with a hidden line break must not add header lines (such as
// another newsgroup) to a comment or report about that spot.
func TestNoHeaderInjection(t *testing.T) {
	s, _ := NewSigner()
	evil := "Film&#13;&#10;Newsgroups: alt.binaries.evil&#13;&#10;&#13;&#10;X-Injected: ja"
	a, err := BuildSpot(s, SpotSpec{Title: evil, Poster: "x&#10;y", Tag: "t&#13;&#10;Path: z", Description: "regel 1\nregel 2", Category: 0, Subcats: []string{"a9", "z0"}, Size: 1, Stamp: time.Now(), NZBSegments: []string{"a@b"}})
	if err != nil {
		t.Fatal(err)
	}
	f, err := ParseFull(a.Header, a.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]string{"title": f.Title, "poster": f.Poster, "tag": f.Tag} {
		if strings.ContainsAny(v, "\r\n") {
			t.Errorf("%s keeps a line break: %q", name, v)
		}
	}
	if !strings.Contains(f.Description, "regel 1") || !strings.Contains(f.Description, "regel 2") {
		t.Errorf("description changed: %q", f.Description)
	}
	user, _ := NewSigner()
	check := func(kind string, art BuiltArticle) {
		raw := string(art.Bytes())
		head, _, _ := strings.Cut(raw, "\r\n\r\n")
		groups := 0
		for _, l := range strings.Split(head, "\r\n") {
			if strings.HasPrefix(l, "Newsgroups:") {
				groups++
			}
			if strings.HasPrefix(l, "X-Injected") || strings.HasPrefix(l, "Path:") {
				t.Errorf("%s: injected header %q", kind, l)
			}
		}
		if groups != 1 {
			t.Errorf("%s: %d Newsgroups lines", kind, groups)
		}
	}
	// The raw title, as it could also arrive from an older database.
	raw := "Film\r\nNewsgroups: alt.binaries.evil\r\n\r\nX-Injected: ja"
	c, err := BuildComment(user, nil, CommentPost{SpotMsgID: a.MessageID, SpotTitle: raw, Nickname: "rudy\r\nX-Injected: 1 <x>", Body: "Mooi", Stamp: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	check("comment", c)
	r, err := BuildReport(user, nil, ReportPost{SpotMsgID: a.MessageID, SpotTitle: raw, Nickname: "rudy", Reason: "spam", Stamp: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	check("report", r)
	if _, err := BuildComment(user, nil, CommentPost{SpotMsgID: "a\r\nb@c", SpotTitle: "x", Nickname: "y", Body: "z", Stamp: time.Now()}); err == nil {
		t.Error("comment on an invalid message-id")
	}
}

func TestWebLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.imdb.com/title/tt1/": "https://www.imdb.com/title/tt1/",
		" http://example.com ":            "http://example.com",
		"javascript:alert(1)":             "",
		"JaVaScRiPt:alert(1)":             "",
		"data:text/html,x":                "",
		"//evil.example":                  "",
		"https://x.example/\"onmouseover": "",
	} {
		if got := webLink(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
