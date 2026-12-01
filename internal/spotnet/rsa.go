package spotnet

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"regexp"
)

// RSAKey is a public key as Spotnet transmits it: base64 modulus and exponent.
type RSAKey struct {
	Modulus  string
	Exponent string
}

// ModeratorKeys are the Spotnet moderator keys (key IDs 2, 3 and 4), as
// shipped by Spotweb. They are 384-bit keys, which Go's crypto/rsa refuses,
// so signatures are checked with Verify below.
var ModeratorKeys = map[int]RSAKey{
	2: {Modulus: "ys8WSlqonQMWT8ubG0tAA2Q07P36E+CJmb875wSR1XH7IFhEi0CCwlUzNqBFhC+P", Exponent: "AQAB"},
	3: {Modulus: "uiyChPV23eguLAJNttC/o0nAsxXgdjtvUvidV2JL+hjNzc4Tc/PPo2JdYvsqUsat", Exponent: "AQAB"},
	4: {Modulus: "1k6RNDVD6yBYWR6kHmwzmSud7JkNV4SMigBrs+jFgOK5Ldzwl17mKXJhl+su/GR9", Exponent: "AQAB"},
}

// sha1DigestInfo is the DER prefix of a PKCS#1 v1.5 SHA-1 signature.
var sha1DigestInfo = []byte{0x30, 0x21, 0x30, 0x09, 0x06, 0x05, 0x2b, 0x0e, 0x03, 0x02, 0x1a, 0x05, 0x00, 0x04, 0x14}

// Verify checks an RSASSA-PKCS1-v1_5 SHA-1 signature (base64) over msg, as
// OpenSSL's openssl_verify does in Spotweb. It works for any key size.
func Verify(msg []byte, sigB64 string, key RSAKey) bool {
	nb, err := decodeB64(key.Modulus)
	if err != nil || len(nb) == 0 {
		return false
	}
	eb, err := decodeB64(key.Exponent)
	if err != nil || len(eb) == 0 || len(eb) > 8 {
		return false
	}
	sig, err := decodeB64(sigB64)
	if err != nil || len(sig) == 0 {
		return false
	}
	n := new(big.Int).SetBytes(nb)
	e := new(big.Int).SetBytes(eb)
	k := (n.BitLen() + 7) / 8
	if len(sig) > k || n.Sign() == 0 {
		return false
	}
	s := new(big.Int).SetBytes(sig)
	if s.Cmp(n) >= 0 {
		return false
	}
	m := new(big.Int).Exp(s, e, n)
	em := m.FillBytes(make([]byte, k))

	h := sha1.Sum(msg)
	tLen := len(sha1DigestInfo) + len(h)
	if k < tLen+11 {
		return false
	}
	if em[0] != 0x00 || em[1] != 0x01 {
		return false
	}
	psEnd := k - tLen - 1
	for i := 2; i < psEnd; i++ {
		if em[i] != 0xff {
			return false
		}
	}
	if em[psEnd] != 0x00 {
		return false
	}
	return bytes.Equal(em[psEnd+1:psEnd+1+len(sha1DigestInfo)], sha1DigestInfo) &&
		bytes.Equal(em[k-len(h):], h[:])
}

// Signer holds a private key for posting.
type Signer struct{ key *rsa.PrivateKey }

// NewSigner generates a 1024-bit key, the size Spotnet clients use.
func NewSigner() (*Signer, error) {
	k, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		return nil, err
	}
	return &Signer{key: k}, nil
}

// ParseSigner reads a PEM-encoded PKCS#1 private key.
func ParseSigner(pemText string) (*Signer, error) {
	blk, _ := pem.Decode([]byte(pemText))
	if blk == nil {
		return nil, errors.New("no PEM block")
	}
	k, err := x509.ParsePKCS1PrivateKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	return &Signer{key: k}, nil
}

// PEM encodes the private key.
func (s *Signer) PEM() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(s.key)}))
}

// Public returns the public key in Spotnet form.
func (s *Signer) Public() RSAKey {
	return RSAKey{
		Modulus:  base64.StdEncoding.EncodeToString(s.key.N.Bytes()),
		Exponent: base64.StdEncoding.EncodeToString(big.NewInt(int64(s.key.E)).Bytes()),
	}
}

// Sign returns a base64 PKCS#1 v1.5 SHA-1 signature over msg.
func (s *Signer) Sign(msg []byte) (string, error) {
	h := sha1.Sum(msg)
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA1, h[:])
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// KeyXML renders the key as Spotnet's <RSAKeyValue> element.
func (k RSAKey) KeyXML() string {
	return "<RSAKeyValue><Modulus>" + k.Modulus + "</Modulus><Exponent>" + k.Exponent + "</Exponent></RSAKeyValue>"
}

var (
	reModulus  = regexp.MustCompile(`(?is)<Modulus>\s*([^<]*?)\s*</Modulus>`)
	reExponent = regexp.MustCompile(`(?is)<Exponent>\s*([^<]*?)\s*</Exponent>`)
)

// ParseKeyXML reads an <RSAKeyValue> element.
func ParseKeyXML(s string) (RSAKey, bool) {
	m := reModulus.FindStringSubmatch(s)
	e := reExponent.FindStringSubmatch(s)
	if m == nil || e == nil || m[1] == "" || e[1] == "" {
		return RSAKey{}, false
	}
	return RSAKey{Modulus: m[1], Exponent: e[1]}, true
}
