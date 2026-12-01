package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	b, err := New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	enc, err := b.Encrypt("geheim wachtwoord")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(enc, "geheim") {
		t.Fatal("plaintext visible")
	}
	dec, err := b.Decrypt(enc)
	if err != nil || dec != "geheim wachtwoord" {
		t.Fatalf("got %q, %v", dec, err)
	}
	if e, _ := b.Encrypt(""); e != "" {
		t.Fatal("empty should stay empty")
	}
	other, _ := New([]byte("ffffffffffffffffffffffffffffffffffff"))
	if _, err := other.Decrypt(enc); err != ErrWrongKey {
		t.Fatalf("expected ErrWrongKey, got %v", err)
	}
	tampered := enc[:len(enc)-2] + "AA"
	if _, err := b.Decrypt(tampered); err == nil {
		t.Fatal("tampered value accepted")
	}
}

func TestLoadSources(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(secret, dir); err != ErrNoKey {
		t.Fatalf("expected ErrNoKey, got %v", err)
	}
	if err := os.WriteFile(secret, []byte("q2Lw9c7Y0b1Zt5n3X8a6V4m2K0p9R7s5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := Load(secret, dir)
	if err != nil || b.Source != SourceDockerSecret {
		t.Fatalf("docker secret: %v %v", b, err)
	}

	missing := filepath.Join(dir, "nope")
	g1, err := Load(missing, dir)
	if err != nil || g1.Source != SourceGenerated {
		t.Fatalf("generated: %v", err)
	}
	g2, err := Load(missing, dir)
	if err != nil || g1.KeyID() != g2.KeyID() {
		t.Fatal("generated key not reused")
	}
	st, err := os.Stat(filepath.Join(dir, "keys", "master.key"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode: %v %v", st, err)
	}
}
