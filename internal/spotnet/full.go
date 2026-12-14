package spotnet

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ImageRef points to a spot's image: either an URL (old spots) or Usenet segments.
type ImageRef struct {
	URL      string   `json:"url,omitempty"`
	Segments []string `json:"segments,omitempty"`
	Width    int      `json:"w,omitempty"`
	Height   int      `json:"h,omitempty"`
}

// Empty reports whether there is no image.
func (r ImageRef) Empty() bool { return r.URL == "" && len(r.Segments) == 0 }

// Full is the complete spot, from the X-XML headers of the article.
type Full struct {
	Title       string
	Tag         string
	Poster      string
	Description string // raw UBB text (use Sanitize for display)
	Website     string
	Filename    string
	Image       ImageRef
	NZB         []string
	Size        int64
	Created     int64
	Key         int
	Category    int
	Subcats     Subcats
	Z           string

	UserKey   RSAKey
	Verified  bool
	SpotterID string
}

// MaxXML is the largest spot XML accepted; bigger spots are spam (Spotweb).
const MaxXML = 50 * 1024

// ErrTooLarge rejects oversized spots.
var ErrTooLarge = errors.New("spot XML too large")

// headerValue returns the value of a header line "Name: value".
func headerValue(line, name string) (string, bool) {
	if len(line) < len(name)+1 || !strings.EqualFold(line[:len(name)], name) || line[len(name)] != ':' {
		return "", false
	}
	return strings.TrimPrefix(line[len(name)+1:], " "), true
}

// ParseFull parses the header lines of a spot article (HEAD response).
func ParseFull(headerLines []string, messageID string) (*Full, error) {
	var xmlb strings.Builder
	var userSig, xmlSig string
	f := &Full{}
	for _, l := range headerLines {
		if v, ok := headerValue(l, "X-XML"); ok {
			xmlb.WriteString(v)
		} else if v, ok := headerValue(l, "X-User-Signature"); ok {
			userSig = UnprepareBase64(v)
		} else if v, ok := headerValue(l, "X-XML-Signature"); ok {
			xmlSig = UnprepareBase64(v)
		} else if v, ok := headerValue(l, "X-User-Key"); ok {
			if k, ok := ParseKeyXML(v); ok {
				f.UserKey = k
			}
		}
	}
	raw := xmlb.String()
	if raw == "" {
		return nil, ErrNotSpot
	}
	if len(raw) > MaxXML {
		return nil, ErrTooLarge
	}

	if userSig != "" && f.UserKey.Modulus != "" {
		f.Verified = Verify([]byte("<"+messageID+">"), userSig, f.UserKey)
		if !f.Verified && xmlSig != "" {
			f.Verified = Verify([]byte(xmlSig), userSig, f.UserKey)
		}
		if f.Verified {
			f.SpotterID = SpotterID(f.UserKey.Modulus)
		}
	}
	if err := parseSpotXML(raw, f); err != nil {
		return nil, err
	}
	return f, nil
}

var (
	reCtl        = regexp.MustCompile(`[\x00-\x08\x0B\x0C\x0E-\x1F]`)
	reXMLDecl    = regexp.MustCompile(`^\s*<\?xml[^>]*\?>`)
	reBadSegment = strings.NewReplacer("spot.net></Segment>", "spot.net</Segment>", "spot.ne</Segment>", "spot.net</Segment>")
)

// fixElements wraps element contents in CDATA when a client forgot to,
// so stray '&' and '<' in titles do not break parsing (Spotweb's
// correctElmContents).
func fixElements(s string, names ...string) string {
	for _, n := range names {
		open, close := "<"+n+">", "</"+n+">"
		lower := strings.ToLower(s)
		i := strings.Index(lower, strings.ToLower(open))
		j := strings.Index(lower, strings.ToLower(close))
		if i < 0 || j < 0 || j < i {
			continue
		}
		inner := s[i+len(open) : j]
		if strings.HasPrefix(inner, "<![CDATA[") {
			continue
		}
		if !strings.ContainsAny(inner, "&<") {
			continue
		}
		// Keep valid entities; escape what would break the parser.
		esc := strings.ReplaceAll(inner, "]]>", "]]&gt;")
		s = s[:i+len(open)] + "<![CDATA[" + esc + "]]>" + s[j:]
	}
	return s
}

func charsetReader(charset string, in io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "utf-8", "utf8", "us-ascii", "ascii", "":
		return in, nil
	case "iso-8859-1", "latin1", "iso8859-1", "windows-1252", "cp1252", "iso-8859-15":
		b, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		return strings.NewReader(Text(string(b))), nil
	}
	return nil, fmt.Errorf("unsupported charset %s", charset)
}

func parseSpotXML(raw string, f *Full) error {
	s := Text(raw)
	s = reCtl.ReplaceAllString(s, "")
	s = reXMLDecl.ReplaceAllString(s, "")
	s = reBadSegment.Replace(s)
	s = fixElements(s, "Title", "Description", "Image", "Tag", "Website")

	dec := xml.NewDecoder(strings.NewReader(s))
	dec.Strict = false
	dec.AutoClose = xml.HTMLAutoClose
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = charsetReader

	var stack []string
	var text bytes.Buffer
	var catText string
	var subs []string
	inImage := false
	var imageText bytes.Buffer
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(stack) == 0 && f.Title == "" {
				return fmt.Errorf("spot xml: %w", err)
			}
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			stack = append(stack, name)
			text.Reset()
			if strings.EqualFold(name, "Image") {
				inImage = true
				imageText.Reset()
				for _, a := range t.Attr {
					switch strings.ToLower(a.Name.Local) {
					case "width":
						f.Image.Width, _ = strconv.Atoi(strings.TrimSpace(a.Value))
					case "height":
						f.Image.Height, _ = strconv.Atoi(strings.TrimSpace(a.Value))
					}
				}
			}
		case xml.CharData:
			text.Write(t)
			if inImage && len(stack) > 0 && strings.EqualFold(stack[len(stack)-1], "Image") {
				imageText.Write(t)
			}
			if len(stack) > 0 && strings.EqualFold(stack[len(stack)-1], "Category") {
				catText += string(t)
			}
		case xml.EndElement:
			name := t.Name.Local
			val := strings.TrimSpace(text.String())
			parent := ""
			if len(stack) >= 2 {
				parent = stack[len(stack)-2]
			}
			switch strings.ToLower(name) {
			case "title":
				if strings.EqualFold(parent, "Posting") {
					f.Title = cleanLine(val)
				}
			case "description":
				f.Description = cleanText(text.String())
			case "website":
				f.Website = webLink(val)
			case "tag":
				f.Tag = cleanLine(val)
			case "poster":
				f.Poster = cleanLine(val)
			case "filename":
				f.Filename = cleanLine(val)
			case "size":
				f.Size, _ = strconv.ParseInt(val, 10, 64)
			case "created":
				f.Created, _ = strconv.ParseInt(val, 10, 64)
			case "key":
				f.Key, _ = strconv.Atoi(val)
			case "sub", "subcat":
				if strings.EqualFold(parent, "Category") {
					subs = append(subs, val)
				}
			case "segment":
				if ValidMessageID(val) {
					switch strings.ToLower(parent) {
					case "image":
						f.Image.Segments = append(f.Image.Segments, val)
					case "nzb":
						f.NZB = append(f.NZB, val)
					}
				}
			case "image":
				inImage = false
				if len(f.Image.Segments) == 0 {
					f.Image.URL = strings.TrimSpace(imageText.String())
				}
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			text.Reset()
		}
	}
	if f.Title == "" {
		return ErrNotSpot
	}
	if !strings.HasPrefix(strings.ToLower(f.Image.URL), "http://") && !strings.HasPrefix(strings.ToLower(f.Image.URL), "https://") {
		f.Image.URL = ""
	}
	cat, err := strconv.Atoi(strings.TrimSpace(catText))
	if err == nil {
		if f.Key != 1 {
			cat--
		}
		f.Category = cat
	}
	var list Subcats
	for _, sc := range subs {
		for _, c := range parseSubcatList(sc) {
			list.add(c)
		}
	}
	f.Subcats, f.Z = normalize(f.Category, list)
	return nil
}

// cleanLine is cleanText for one-line fields (title, tag, poster, file
// name): no control characters, so they cannot break a header line or the
// layout.
func cleanLine(s string) string { return HeaderValue(cleanText(s)) }

func cleanText(s string) string {
	s = html.UnescapeString(strings.TrimSpace(s))
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "?")
	}
	return s
}

// webLink keeps a spot's website only when it is a plain http(s) address:
// it becomes a link on the spot page.
func webLink(s string) string {
	s = HeaderValue(s)
	l := strings.ToLower(s)
	if !strings.HasPrefix(l, "http://") && !strings.HasPrefix(l, "https://") || strings.ContainsAny(s, " <>\"") {
		return ""
	}
	return s
}
