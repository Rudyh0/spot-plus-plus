package spotnet

import (
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
)

// chunk splits s into lines of at most n bytes for X-XML style headers.
func chunk(s string, n int) []string {
	var out []string
	for len(s) > 0 {
		k := n
		if k > len(s) {
			k = len(s)
		}
		// Do not end a chunk on a space; some servers trim trailing spaces.
		for k > 1 && k < len(s) && s[k-1] == ' ' {
			k--
		}
		out = append(out, s[:k])
		s = s[k:]
	}
	return out
}

// SpotSpec describes a spot to create (used by the development NNTP server
// and the tests; Spot++ does not post spots).
type SpotSpec struct {
	Title, Tag, Poster, Description, Website, Filename string
	Category                                           int
	Subcats                                            []string // including the z-code
	Size                                               int64
	Stamp                                              time.Time
	ImageSegments                                      []string
	ImageW, ImageH                                     int
	NZBSegments                                        []string
}

// BuiltArticle is an article ready to serve or post.
type BuiltArticle struct {
	MessageID string
	Subject   string
	From      string
	Date      string
	Header    []string // header lines, without the trailing blank line
	Body      []string
}

// Bytes renders the article with CRLF line endings.
func (a BuiltArticle) Bytes() []byte {
	var b strings.Builder
	for _, l := range a.Header {
		// Last safety net: a header line never carries a line break, so
		// nothing can add header lines or start the body early.
		b.WriteString(strings.NewReplacer("\r", " ", "\n", " ").Replace(l) + "\r\n")
	}
	b.WriteString("\r\n")
	for _, l := range a.Body {
		b.WriteString(l + "\r\n")
	}
	return []byte(b.String())
}

func subcatHeader(s []string) string {
	var b strings.Builder
	for _, c := range s {
		if len(c) < 2 {
			continue
		}
		n, _ := strconv.Atoi(c[1:])
		fmt.Fprintf(&b, "%c%02d", c[0], n)
	}
	return b.String()
}

func spotXML(spec SpotSpec) string {
	cat := fmt.Sprintf("%02d", spec.Category+1)
	var b strings.Builder
	b.WriteString("<Spotnet><Posting>")
	b.WriteString("<Key>7</Key>")
	fmt.Fprintf(&b, "<Created>%d</Created>", spec.Stamp.Unix())
	b.WriteString("<Poster>" + html.EscapeString(spec.Poster) + "</Poster>")
	fmt.Fprintf(&b, "<Size>%d</Size>", spec.Size)
	if spec.Tag != "" {
		b.WriteString("<Tag>" + html.EscapeString(spec.Tag) + "</Tag>")
	}
	if spec.Filename != "" {
		b.WriteString("<Filename>" + html.EscapeString(spec.Filename) + "</Filename>")
	}
	b.WriteString("<Title><![CDATA[" + spec.Title + "]]></Title>")
	b.WriteString("<Description><![CDATA[" + strings.NewReplacer("\r\n", "[br]", "\n", "[br]").Replace(spec.Description) + "]]></Description>")
	b.WriteString("<Website><![CDATA[" + spec.Website + "]]></Website>")
	b.WriteString("<Category>" + cat)
	for _, c := range spec.Subcats {
		n, _ := strconv.Atoi(c[1:])
		fmt.Fprintf(&b, "<Sub>%s%c%02d</Sub>", cat, c[0], n)
	}
	b.WriteString("</Category>")
	fmt.Fprintf(&b, `<Image Width="%d" Height="%d">`, spec.ImageW, spec.ImageH)
	for _, s := range spec.ImageSegments {
		b.WriteString("<Segment>" + s + "</Segment>")
	}
	b.WriteString("</Image><NZB>")
	for _, s := range spec.NZBSegments {
		b.WriteString("<Segment>" + s + "</Segment>")
	}
	b.WriteString("</NZB></Posting></Spotnet>")
	return b.String()
}

// BuildSpot creates a self-signed (key 7) spot the way Spotweb posts one.
// Text fields are encoded as ISO-8859-1, as on the wire.
func BuildSpot(s *Signer, spec SpotSpec) (BuiltArticle, error) {
	msgid, err := MakeHashcashID(RandomString(10), "@spot.net")
	if err != nil {
		return BuiltArticle{}, err
	}
	pub := s.Public()
	hdr := fmt.Sprintf("%d7%s.%d.10.%d.%s.%s", spec.Category+1, subcatHeader(spec.Subcats), spec.Size, spec.Stamp.Unix(), RandomString(4), RandomString(3))
	title := ToLatin1(spec.Title)
	if spec.Tag != "" {
		title += " | " + ToLatin1(spec.Tag)
	}
	poster := ToLatin1(spec.Poster)
	userSig, err := s.Sign([]byte("<" + msgid + ">"))
	if err != nil {
		return BuiltArticle{}, err
	}
	headerSig, err := s.Sign([]byte(title + hdr + poster))
	if err != nil {
		return BuiltArticle{}, err
	}
	xmlDoc := ToLatin1(spotXML(spec))
	xmlSig, err := s.Sign([]byte(xmlDoc))
	if err != nil {
		return BuiltArticle{}, err
	}
	from := poster + " <" + PrepareBase64(pub.Modulus) + "." + PrepareBase64(userSig) + "@" + hdr + "." + PrepareBase64(headerSig) + ">"
	subject := title
	if spec.Filename != "" {
		if spec.Tag == "" {
			subject += " | "
		}
		subject += " | " + ToLatin1(spec.Filename)
	}
	date := spec.Stamp.UTC().Format(time.RFC1123Z)
	a := BuiltArticle{MessageID: msgid, Subject: subject, From: from, Date: date}
	a.Header = []string{
		"From: " + from,
		"Subject: " + subject,
		"Newsgroups: free.pt",
		"Date: " + date,
		"Message-ID: <" + msgid + ">",
		"X-User-Signature: " + PrepareBase64(userSig),
		"X-User-Key: " + pub.KeyXML(),
	}
	for _, c := range chunk(xmlDoc, 900) {
		a.Header = append(a.Header, "X-XML: "+c)
	}
	a.Header = append(a.Header, "X-XML-Signature: "+PrepareBase64(xmlSig))
	a.Body = []string{"Deze spot is gemaakt met Spot++."}
	return a, nil
}

// CommentPost describes a comment to post.
type CommentPost struct {
	SpotMsgID  string
	SpotTitle  string
	Nickname   string
	Body       string
	Rating     int // 0 = no rating
	Stamp      time.Time
	Newsgroup  string
	Newsreader string
}

// HeaderValue makes text safe for a header line: control characters
// (line breaks included) become spaces. Spot titles come from strangers
// and may hide a line break to add their own header lines (another
// newsgroup, for example) to a comment.
func HeaderValue(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0x2028 || r == 0x2029 {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// nickAddress is the address part of From: only letters, digits, dot, dash
// and underscore.
func nickAddress(nick string) string {
	a := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, nick)
	if a == "" {
		a = "spotter"
	}
	return a
}

func postHeaders(user, server *Signer, msgid, nickname string) ([]string, error) {
	nickname = strings.NewReplacer("<", "", ">", "", "\"", "").Replace(HeaderValue(nickname))
	userSig, err := user.Sign([]byte("<" + msgid + ">"))
	if err != nil {
		return nil, err
	}
	h := []string{
		"From: " + ToLatin1(nickname) + " <" + nickAddress(nickname) + "@spot.net>",
		"X-User-Signature: " + PrepareBase64(userSig),
		"X-User-Key: " + user.Public().KeyXML(),
	}
	if server != nil {
		srvSig, err := server.Sign([]byte("<" + msgid + ">"))
		if err != nil {
			return nil, err
		}
		h = append(h, "X-Server-Signature: "+PrepareBase64(srvSig), "X-Server-Key: "+server.Public().KeyXML())
	}
	return h, nil
}

func bodyLines(body string) []string {
	body = strings.ReplaceAll(strings.TrimSpace(body), "\r\n", "\n")
	return strings.Split(ToLatin1(body), "\n")
}

// BuildComment creates a signed comment as Spotweb posts it.
func BuildComment(user, server *Signer, c CommentPost) (BuiltArticle, error) {
	rating := c.Rating
	if rating < 0 || rating > 10 {
		rating = 0
	}
	msgid, err := MakeHashcashID(SpotBase(c.SpotMsgID)+"."+strconv.Itoa(rating)+"."+RandomString(12)+".", "@spot.net")
	if err != nil {
		return BuiltArticle{}, err
	}
	h, err := postHeaders(user, server, msgid, c.Nickname)
	if err != nil {
		return BuiltArticle{}, err
	}
	if !ValidMessageID(c.SpotMsgID) {
		return BuiltArticle{}, errors.New("invalid spot message-id")
	}
	group := HeaderValue(c.Newsgroup)
	if group == "" {
		group = "free.usenet"
	}
	subject := "Re: " + ToLatin1(HeaderValue(c.SpotTitle))
	date := c.Stamp.UTC().Format(time.RFC1123Z)
	h = append(h,
		"Subject: "+subject,
		"Newsgroups: "+group,
		"Date: "+date,
		"Message-ID: <"+msgid+">",
		"References: <"+c.SpotMsgID+">",
		"X-User-Rating: "+strconv.Itoa(rating),
		"X-Newsreader: "+HeaderValue(c.Newsreader),
		"X-No-Archive: yes",
		"Content-Type: text/plain; charset=ISO-8859-1",
		"Content-Transfer-Encoding: 8bit",
	)
	return BuiltArticle{MessageID: msgid, Subject: subject, Date: date, Header: h, Body: bodyLines(c.Body)}, nil
}

// ReportPost describes a spam report to post.
type ReportPost struct {
	SpotMsgID  string
	SpotTitle  string
	Nickname   string
	Reason     string
	Stamp      time.Time
	Newsgroup  string
	Newsreader string
}

// BuildReport creates a signed spam report as Spotweb posts it.
func BuildReport(user, server *Signer, r ReportPost) (BuiltArticle, error) {
	msgid, err := MakeHashcashID(SpotBase(r.SpotMsgID)+"."+RandomString(12)+".", "@spot.net")
	if err != nil {
		return BuiltArticle{}, err
	}
	h, err := postHeaders(user, server, msgid, r.Nickname)
	if err != nil {
		return BuiltArticle{}, err
	}
	if !ValidMessageID(r.SpotMsgID) {
		return BuiltArticle{}, errors.New("invalid spot message-id")
	}
	group := HeaderValue(r.Newsgroup)
	if group == "" {
		group = "free.willey"
	}
	subject := "REPORT <" + r.SpotMsgID + "> " + ToLatin1(HeaderValue(r.SpotTitle))
	date := r.Stamp.UTC().Format(time.RFC1123Z)
	h = append(h,
		"Subject: "+subject,
		"Newsgroups: "+group,
		"Date: "+date,
		"Message-ID: <"+msgid+">",
		"References: <"+r.SpotMsgID+">",
		"X-Newsreader: "+HeaderValue(r.Newsreader),
		"X-No-Archive: yes",
		"Content-Type: text/plain; charset=ISO-8859-1",
		"Content-Transfer-Encoding: 8bit",
	)
	return BuiltArticle{MessageID: msgid, Subject: subject, Date: date, Header: h, Body: bodyLines(r.Reason)}, nil
}

// BuildBinary splits data into escaped body lines of 900 bytes, the format
// used for NZB and image segments (one segment for small files).
func BuildBinary(data []byte) []string {
	return chunk(string(Special(data)), 900)
}
