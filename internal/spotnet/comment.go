package spotnet

import (
	"strconv"
	"strings"
)

// CommentRef is what the overview line of a comment tells: which spot it
// belongs to and the rating, both encoded in the message-ID
// (<spotid>.<rating>.<random>...@spot.net).
type CommentRef struct {
	MessageID string
	SpotMsgID string
	Rating    int
	Stamp     int64
}

// ParseCommentOverview derives the spot reference and rating from a comment's
// message-ID, as Spotweb does.
func ParseCommentOverview(messageID, date string) (CommentRef, bool) {
	at := strings.Index(messageID, "@")
	if at <= 0 {
		return CommentRef{}, false
	}
	parts := strings.Split(messageID, ".")
	if len(parts) < 2 {
		return CommentRef{}, false
	}
	ref := CommentRef{MessageID: messageID, SpotMsgID: parts[0] + messageID[at:]}
	// The first part must not contain '@' (that would make the comment its own spot).
	if strings.Contains(parts[0], "@") {
		return CommentRef{}, false
	}
	if len(parts) >= 4 {
		if r, err := strconv.Atoi(parts[1]); err == nil && r >= 0 && r <= 10 {
			ref.Rating = r
		}
	}
	ref.Stamp, _ = ParseDate(date)
	return ref, true
}

// Comment is a full comment article.
type Comment struct {
	Poster    string
	Body      string
	Stamp     int64
	Rating    int // from X-User-Rating, when present
	Verified  bool
	SpotterID string
}

// MaxCommentBody limits stored comment bodies (Spotweb uses 10 kB).
const MaxCommentBody = 10 * 1024

// ParseComment parses a comment article (ARTICLE response).
func ParseComment(messageID string, header, body []string) Comment {
	var c Comment
	c.Rating = -1
	var userSig, fromName string
	var key RSAKey
	for _, l := range header {
		if v, ok := headerValue(l, "From"); ok {
			if i := strings.Index(v, "<"); i >= 0 {
				fromName = strings.TrimSpace(v[:i])
			} else {
				fromName = strings.TrimSpace(v)
			}
		} else if v, ok := headerValue(l, "Date"); ok {
			c.Stamp, _ = ParseDate(v)
		} else if v, ok := headerValue(l, "X-User-Signature"); ok {
			userSig = UnprepareBase64(v)
		} else if v, ok := headerValue(l, "X-User-Key"); ok {
			if k, ok := ParseKeyXML(v); ok {
				key = k
			}
		} else if v, ok := headerValue(l, "X-User-Rating"); ok {
			if r, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && r >= 0 && r <= 10 {
				c.Rating = r
			}
		}
	}
	rawBody := strings.Join(body, "\r\n")
	if userSig != "" && key.Modulus != "" {
		c.Verified = Verify([]byte("<"+messageID+">"), userSig, key)
		if !c.Verified {
			c.Verified = Verify([]byte("<"+messageID+">"+rawBody+"\r\n"+fromName), userSig, key)
		}
		if c.Verified {
			c.SpotterID = SpotterID(key.Modulus)
		}
	}
	c.Poster = Text(fromName)
	b := Text(rawBody)
	if len(b) > MaxCommentBody {
		b = strings.ToValidUTF8(b[:MaxCommentBody], "")
	}
	c.Body = strings.TrimSpace(strings.ReplaceAll(b, "\r\n", "\n"))
	return c
}

// ParseReportSubject reads "REPORT <spot-msgid> title".
func ParseReportSubject(subject string) (spotMsgID string, ok bool) {
	f := strings.Fields(subject)
	if len(f) < 3 || !strings.EqualFold(f[0], "REPORT") {
		return "", false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(f[1], "<"), ">")
	if !ValidMessageID(id) {
		return "", false
	}
	return id, true
}

// SpotBase returns the part of a spot message-ID before '@', used as the
// prefix of comment and report IDs.
func SpotBase(spotMsgID string) string {
	if i := strings.Index(spotMsgID, "@"); i >= 0 {
		return spotMsgID[:i]
	}
	return spotMsgID
}
