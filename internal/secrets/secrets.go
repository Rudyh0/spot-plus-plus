// Package secrets encrypts sensitive settings (Usenet and download client
// credentials, users' posting keys) before they are stored in the database.
//
// The master key comes from the Docker secret /run/secrets/spotpp_master_key.
// Without it Spot++ creates a key in the data volume and reports that the
// setup is less safe, because a copy of the volume then contains both the
// data and the key.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DefaultSecretPath is where Docker mounts the secret.
const DefaultSecretPath = "/run/secrets/spotpp_master_key"

// Source tells where the key came from.
type Source string

const (
	SourceDockerSecret Source = "docker-secret"
	SourceGenerated    Source = "generated"
)

// Box encrypts and decrypts values with the master key.
type Box struct {
	aead   cipher.AEAD
	keyID  string
	Source Source
	Path   string
}

// ErrNoKey means the secret file is empty or too short.
var ErrNoKey = errors.New("the master key must be at least 32 characters")

// Load reads the key from secretPath, or from (or into) dataDir/keys/master.key.
func Load(secretPath, dataDir string) (*Box, error) {
	if secretPath == "" {
		secretPath = DefaultSecretPath
	}
	if b, err := os.ReadFile(secretPath); err == nil {
		return newBox(b, SourceDockerSecret, secretPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", secretPath, err)
	}

	path := filepath.Join(dataDir, "keys", "master.key")
	if b, err := os.ReadFile(path); err == nil {
		return newBox(b, SourceGenerated, path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	key := []byte(base64.StdEncoding.EncodeToString(raw))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, append(key, '\n'), 0o600); err != nil {
		return nil, err
	}
	return newBox(key, SourceGenerated, path)
}

// New creates a box from key material; used by tests.
func New(material []byte) (*Box, error) { return newBox(material, SourceGenerated, "") }

func newBox(material []byte, src Source, path string) (*Box, error) {
	m := strings.TrimSpace(string(material))
	if len(m) < 32 {
		return nil, ErrNoKey
	}
	// The secret may be any string (for example openssl rand -base64 32);
	// derive a fixed-size AES-256 key from it.
	sum := sha256.Sum256([]byte("spotpp-master-key-v1\x00" + m))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	id := sha256.Sum256(sum[:])
	return &Box{aead: aead, keyID: hex.EncodeToString(id[:4]), Source: src, Path: path}, nil
}

// KeyID identifies the key without revealing it.
func (b *Box) KeyID() string { return b.keyID }

// Encrypt returns "v1:<keyid>:<base64(nonce|ciphertext)>". The empty string
// stays empty.
func (b *Box) Encrypt(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nonce, nonce, []byte(plain), []byte(b.keyID))
	return "v1:" + b.keyID + ":" + base64.StdEncoding.EncodeToString(ct), nil
}

// ErrWrongKey means the value was encrypted with another master key.
var ErrWrongKey = errors.New("this value was encrypted with a different master key")

// Decrypt reverses Encrypt.
func (b *Box) Decrypt(enc string) (string, error) {
	if enc == "" {
		return "", nil
	}
	parts := strings.SplitN(enc, ":", 3)
	if len(parts) != 3 || parts[0] != "v1" {
		return "", errors.New("unknown secret format")
	}
	if parts[1] != b.keyID {
		return "", ErrWrongKey
	}
	raw, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil {
		return "", err
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("secret too short")
	}
	pt, err := b.aead.Open(nil, raw[:ns], raw[ns:], []byte(parts[1]))
	if err != nil {
		return "", ErrWrongKey
	}
	return string(pt), nil
}
