// Package spotnet implements the Spotnet protocol: parsing and verifying
// spot headers, full spots, comments and reports, decoding the NZB and image
// attachments, and creating signed comments and reports.
//
// The behaviour follows Spotweb (github.com/spotweb/spotweb), the reference
// implementation most spots in the wild are tested against.
package spotnet

import (
	"bytes"
	"compress/flate"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"hash/crc32"
	"io"
	"math/big"
	"strings"
	"unicode/utf8"
)

// PrepareBase64 encodes base64 the Spotnet way ('/' → '-s', '+' → '-p').
func PrepareBase64(s string) string {
	return strings.NewReplacer("/", "-s", "+", "-p").Replace(s)
}

// UnprepareBase64 reverses PrepareBase64 and returns standard base64 with
// correct padding.
func UnprepareBase64(s string) string {
	s = strings.NewReplacer("-s", "/", "-p", "+").Replace(strings.TrimSpace(s))
	s = strings.TrimRight(s, "=")
	if m := len(s) % 4; m != 0 {
		s += strings.Repeat("=", 4-m)
	}
	return s
}

// decodeB64 is lenient about padding, like PHP's base64_decode.
func decodeB64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	return base64.RawStdEncoding.DecodeString(s)
}

// SpotterID derives the short poster ID from the base64 RSA modulus.
func SpotterID(modulusB64 string) string {
	raw, err := decodeB64(modulusB64)
	if err != nil || len(raw) == 0 {
		return ""
	}
	c := crc32.ChecksumIEEE(raw)
	b := []byte{byte(c), byte(c >> 8), byte(c >> 16), byte(c >> 24)}
	return strings.NewReplacer("/", "", "+", "", "=", "").Replace(base64.StdEncoding.EncodeToString(b))
}

// HashcashOK reports whether sha1("<msgid>") starts with "0000".
func HashcashOK(messageID string) bool {
	sum := sha1.Sum([]byte("<" + messageID + ">"))
	return strings.HasPrefix(hex.EncodeToString(sum[:]), "0000")
}

const randomChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890"

// RandomString returns n characters from [a-zA-Z0-9].
func RandomString(n int) string {
	b := make([]byte, n)
	max := big.NewInt(int64(len(randomChars)))
	for i := range b {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(err)
		}
		b[i] = randomChars[v.Int64()]
	}
	return string(b)
}

// MakeHashcashID finds prefix+unique+suffix (without angle brackets) whose
// SHA1 over "<...>" starts with "0000", as Spotnet requires for posts.
func MakeHashcashID(prefix, suffix string) (string, error) {
	for i := 0; i < 5_000_000; i++ {
		id := prefix + RandomString(15) + suffix
		if HashcashOK(id) {
			return id, nil
		}
	}
	return "", io.ErrUnexpectedEOF
}

// Text converts header or XML bytes to UTF-8. Spotnet clients post
// ISO-8859-1; text that is already valid UTF-8 with multi-byte sequences is
// kept as it is.
func Text(raw string) string {
	if utf8.ValidString(raw) {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw) + 8)
	for i := 0; i < len(raw); i++ {
		b.WriteRune(rune(raw[i]))
	}
	return b.String()
}

// ToLatin1 converts UTF-8 to ISO-8859-1 for posting; characters outside
// Latin-1 become '?'.
func ToLatin1(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 256 {
			b.WriteByte(byte(r))
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

// unspecial reverses the escaping used for binary posts.
func unspecial(b []byte) []byte {
	if !bytes.Contains(b, []byte{'='}) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '=' && i+1 < len(b) {
			switch b[i+1] {
			case 'C':
				out = append(out, '\n')
				i++
				continue
			case 'B':
				out = append(out, '\r')
				i++
				continue
			case 'A':
				out = append(out, 0)
				i++
				continue
			case 'D':
				out = append(out, '=')
				i++
				continue
			}
		}
		out = append(out, b[i])
	}
	return out
}

// Special escapes binary data for posting (the reverse of unspecial).
func Special(b []byte) []byte {
	var out bytes.Buffer
	for _, c := range b {
		switch c {
		case '=':
			out.WriteString("=D")
		case '\n':
			out.WriteString("=C")
		case '\r':
			out.WriteString("=B")
		case 0:
			out.WriteString("=A")
		default:
			out.WriteByte(c)
		}
	}
	return out.Bytes()
}

// maxNZB limits the size of an inflated NZB.
const maxNZB = 64 << 20

// DecodeNZB turns the joined bodies of the NZB segments into the NZB XML.
func DecodeNZB(joined []byte) ([]byte, error) {
	r := flate.NewReader(bytes.NewReader(unspecial(joined)))
	defer r.Close()
	out, err := io.ReadAll(io.LimitReader(r, maxNZB+1))
	if err != nil {
		return nil, err
	}
	if len(out) > maxNZB {
		return nil, io.ErrShortBuffer
	}
	return out, nil
}

// DecodeImage turns the joined bodies of the image segments into the image bytes.
func DecodeImage(joined []byte) []byte { return unspecial(joined) }

// CompressNZB deflates an NZB the way Spotnet posts it (escape the result
// with BuildBinary); used by tests and the development server.
func CompressNZB(nzb []byte) []byte {
	var buf bytes.Buffer
	w, _ := flate.NewWriter(&buf, flate.BestCompression)
	_, _ = w.Write(nzb)
	_ = w.Close()
	return buf.Bytes()
}

// ValidMessageID rejects IDs that would break an NNTP command.
func ValidMessageID(id string) bool {
	return id != "" && !strings.ContainsAny(id, "<> \t\r\n")
}
