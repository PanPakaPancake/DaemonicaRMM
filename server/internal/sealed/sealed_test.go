package sealed

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ring(t *testing.T, primary string, ids ...string) (*Keyring, map[string][]byte) {
	t.Helper()
	keys := map[string][]byte{}
	for _, id := range ids {
		k, err := NewKey()
		if err != nil {
			t.Fatal(err)
		}
		keys[id] = k
	}
	r, err := NewKeyring(primary, keys)
	if err != nil {
		t.Fatal(err)
	}
	return r, keys
}

func TestSealOpen(t *testing.T) {
	r, _ := ring(t, "k1", "k1")
	s, err := r.Seal([]byte("geheim"), "totp:u1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s, "geheim") || !strings.HasPrefix(s, "s1.k1.") {
		t.Fatalf("unexpected %q", s)
	}
	p, err := r.Open(s, "totp:u1")
	if err != nil || string(p) != "geheim" {
		t.Fatalf("p=%q err=%v", p, err)
	}
	s2, _ := r.Seal([]byte("geheim"), "totp:u1")
	if s == s2 {
		t.Fatal("nonce reused")
	}
}

func TestOpenRejects(t *testing.T) {
	r, _ := ring(t, "k1", "k1")
	other, _ := ring(t, "k1", "k1")
	s, _ := r.Seal([]byte("geheim"), "totp:u1")
	raw := s[len("s1.k1."):]
	flip := []byte(raw)
	flip[len(flip)-2] ^= 'A' ^ 'B'
	cases := map[string]func() ([]byte, error){
		"wrong aad":     func() ([]byte, error) { return r.Open(s, "totp:u2") },
		"empty aad":     func() ([]byte, error) { return r.Open(s, "") },
		"other key":     func() ([]byte, error) { return other.Open(s, "totp:u1") },
		"unknown kid":   func() ([]byte, error) { return r.Open("s1.k9."+raw, "totp:u1") },
		"trailing junk": func() ([]byte, error) { return r.Open(s+"A", "totp:u1") },
		"tampered":      func() ([]byte, error) { return r.Open("s1.k1."+string(flip), "totp:u1") },
		"no prefix":     func() ([]byte, error) { return r.Open(raw, "totp:u1") },
		"short":         func() ([]byte, error) { return r.Open("s1.k1.AAAA", "totp:u1") },
		"plain string":  func() ([]byte, error) { return r.Open("geheim", "totp:u1") },
	}
	for name, f := range cases {
		if _, err := f(); !errors.Is(err, ErrOpen) {
			t.Errorf("%s: err=%v", name, err)
		}
	}
	if _, err := r.Seal([]byte("x"), ""); err == nil {
		t.Error("seal without aad accepted")
	}
}

func TestRotation(t *testing.T) {
	old, keys := ring(t, "k1", "k1")
	s, _ := old.Seal([]byte("geheim"), "a")
	k2, _ := NewKey()
	keys["k2"] = k2
	both, err := NewKeyring("k2", keys)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := both.Open(s, "a"); err != nil || string(p) != "geheim" {
		t.Fatal("old value not readable after rotation")
	}
	n, _ := both.Seal([]byte("geheim"), "a")
	if KeyID(n) != "k2" || KeyID(s) != "k1" {
		t.Fatalf("KeyID %q %q", KeyID(n), KeyID(s))
	}
	if _, err := old.Open(n, "a"); err == nil {
		t.Fatal("old ring opened value of new key")
	}
}

func TestKeyringValidation(t *testing.T) {
	k, _ := NewKey()
	if _, err := NewKeyring("x", map[string][]byte{"k1": k}); err == nil {
		t.Error("missing primary accepted")
	}
	if _, err := NewKeyring("K1", map[string][]byte{"K1": k}); err == nil {
		t.Error("bad key id accepted")
	}
	if _, err := NewKeyring("k1", map[string][]byte{"k1": k[:16]}); err == nil {
		t.Error("short key accepted")
	}
}

func TestLoadKeyFile(t *testing.T) {
	dir := t.TempDir()
	k, _ := NewKey()
	p := filepath.Join(dir, "k")
	if err := os.WriteFile(p, []byte(hex.EncodeToString(k)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadKeyFile(p)
	if err != nil || hex.EncodeToString(got) != hex.EncodeToString(k) {
		t.Fatalf("err=%v", err)
	}
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKeyFile(p); err == nil {
		t.Error("world-readable key accepted")
	}
	bad := filepath.Join(dir, "bad")
	_ = os.WriteFile(bad, []byte("zz"), 0o600)
	if _, err := LoadKeyFile(bad); err == nil {
		t.Error("malformed key accepted")
	}
}
