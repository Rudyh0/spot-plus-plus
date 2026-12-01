package spotnet

import (
	"errors"
	"mime"
	"net/mail"
	"strconv"
	"strings"
	"time"
)

// Header is a spot as described by its overview (XOVER) line.
type Header struct {
	MessageID string
	ArticleNr int64
	Title     string // UTF-8
	Tag       string
	Filename  string
	Poster    string
	Category  int
	KeyID     int
	Subcats   Subcats
	Z         string
	Size      int64
	Stamp     int64
	Verified  bool
	SpotterID string

	// Moderation command (moderator key 2): delete/dispose/remove <msgid>.
	Command       string
	CommandTarget string
}

// ErrNotSpot means the line is not a parseable spot.
var ErrNotSpot = errors.New("not a spot")

// oldestSignedStamp: spots after 2010 must be signed (Spotweb).
const oldestSignedStamp = 1293870080

// ParseDate parses an RFC 5322 date as found in Usenet headers.
func ParseDate(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if t, err := mail.ParseDate(s); err == nil {
		return t.Unix(), true
	}
	// Some clients write the zone as a name only or add a trailing comment.
	for _, layout := range []string{
		"Mon, 2 Jan 2006 15:04:05 MST",
		"2 Jan 2006 15:04:05 MST",
		"Mon, 2 Jan 2006 15:04:05",
		"2 Jan 2006 15:04:05",
		"Mon, 2 Jan 06 15:04:05 -0700",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix(), true
		}
	}
	if i := strings.Index(s, " ("); i > 0 {
		return ParseDate(s[:i])
	}
	return 0, false
}

// decodeEncodedWords decodes RFC 2047 encoded words in old subjects.
func decodeEncodedWords(s string) string {
	if !strings.Contains(s, "=?") || !strings.Contains(s, "?=") {
		return s
	}
	s = strings.ReplaceAll(s, "?= =?", "?==?")
	dec := &mime.WordDecoder{CharsetReader: charsetReader}
	if out, err := dec.DecodeHeader(s); err == nil {
		return strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(out))
	}
	return s
}

// ParseHeader parses and verifies a spot from its overview fields. The
// fields are the raw header bytes as they came from the server. now is used
// to clamp dates in the future.
func ParseHeader(subject, from, date, messageID string, now time.Time) (*Header, error) {
	lt := strings.Index(from, "<")
	if lt < 0 {
		return nil, ErrNotSpot
	}
	addr := strings.TrimSuffix(strings.TrimSpace(from[lt+1:]), ">")
	at := strings.Index(addr, "@")
	if at < 0 {
		return nil, ErrNotSpot
	}
	local, header := addr[:at], addr[at+1:]
	localParts := strings.Split(local, ".")
	selfSignedPub := UnprepareBase64(localParts[0])
	userSig := ""
	if len(localParts) > 1 {
		userSig = UnprepareBase64(localParts[1])
	}

	fields := strings.Split(header, ".")
	if len(fields) < 6 || len(fields[0]) < 2 {
		return nil, ErrNotSpot
	}
	h := &Header{MessageID: messageID}
	if ts, ok := ParseDate(date); ok {
		h.Stamp = ts
	}
	posterRaw := strings.TrimSpace(from[:lt])
	cat, err1 := strconv.Atoi(fields[0][0:1])
	key, err2 := strconv.Atoi(fields[0][1:2])
	if err1 != nil || err2 != nil || cat < 1 || cat > 4 {
		return nil, ErrNotSpot
	}
	h.Category = cat - 1
	h.KeyID = key
	h.Size, _ = strconv.ParseInt(fields[1], 10, 64)

	h.Subcats = parseSubcatList(fields[0][2:])
	h.Subcats, h.Z = normalize(h.Category, h.Subcats)

	subj := decodeEncodedWords(subject)
	isRecentKey := h.KeyID != 1
	var titleRaw, tagRaw string
	parts := strings.Split(subj, "|")
	if isRecentKey {
		titleRaw = strings.TrimSpace(parts[0])
		if len(parts) > 1 {
			tagRaw = strings.TrimSpace(parts[1])
		}
		if len(parts) > 2 {
			h.Filename = Text(strings.TrimSpace(parts[2]))
		}
	} else {
		tagRaw = strings.TrimSpace(parts[len(parts)-1])
		if len(parts) > 2 {
			titleRaw = strings.TrimSpace(strings.Join(parts[:len(parts)-2], "|"))
		} else if len(parts) == 2 {
			titleRaw = ""
		} else {
			titleRaw = strings.TrimSpace(subj)
			tagRaw = ""
		}
	}
	if titleRaw == "" || posterRaw == "" {
		return nil, ErrNotSpot
	}

	mustBeSigned := isRecentKey || h.Stamp > oldestSignedStamp
	headerSign := fields[len(fields)-1]
	wasSigned := false
	if mustBeSigned {
		wasSigned = headerSign != ""
	} else {
		h.Verified = true
	}

	if wasSigned {
		sig := UnprepareBase64(headerSign)
		toCheck := []byte(titleRaw + header[:len(header)-len(headerSign)-1] + posterRaw)
		switch {
		case h.KeyID == 7:
			// Self-signed spot: hashcash plus the poster's own key.
			if HashcashOK(messageID) {
				h.Verified = true
				if Verify(toCheck, sig, RSAKey{Modulus: selfSignedPub, Exponent: "AQAB"}) {
					h.SpotterID = SpotterID(selfSignedPub)
				}
			}
		case h.KeyID == 2 && len(selfSignedPub) > 50:
			// A poster withdrawing their own spot.
			if HashcashOK(messageID) {
				h.Verified = true
				if Verify(toCheck, sig, RSAKey{Modulus: selfSignedPub, Exponent: "AQAB"}) {
					h.SpotterID = SpotterID(selfSignedPub)
				}
			}
		default:
			if k, ok := ModeratorKeys[h.KeyID]; ok {
				h.Verified = Verify(toCheck, sig, k)
			}
		}

		// Recent spots also carry the poster's key and a signature over the
		// message-ID in the From address.
		if h.Verified && userSig != "" && selfSignedPub != "" {
			h.SpotterID = SpotterID(selfSignedPub)
			h.Verified = Verify([]byte("<"+messageID+">"), userSig, RSAKey{Modulus: selfSignedPub, Exponent: "AQAB"})
		}
	}
	if !h.Verified {
		return h, nil
	}

	h.Title = Text(titleRaw)
	h.Tag = Text(tagRaw)
	h.Poster = Text(posterRaw)
	if n := now.Unix(); h.Stamp > n {
		h.Stamp = n
	}

	if h.KeyID == 2 {
		words := strings.Fields(h.Title)
		if len(words) >= 2 {
			switch strings.ToLower(words[0]) {
			case "delete", "dispose", "remove":
				h.Command = strings.ToLower(words[0])
				h.CommandTarget = strings.Trim(words[1], "<>")
			}
		}
	}
	return h, nil
}
