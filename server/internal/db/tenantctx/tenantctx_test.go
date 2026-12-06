package tenantctx

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const tA = "aaaaaaaa-0000-4000-8000-000000000001"

func testKey() Key { return Key{ID: "k1", Secret: []byte(strings.Repeat("s", 32))} }

func TestNewSignerValidates(t *testing.T) {
	cases := map[string]struct {
		k    Key
		opts []Option
	}{
		"kurzer Schlüssel": {Key{ID: "k1", Secret: []byte("kurz")}, nil},
		"leere ID":         {Key{ID: "", Secret: testKey().Secret}, nil},
		"ID mit Punkt":     {Key{ID: "k.1", Secret: testKey().Secret}, nil},
		"TTL zu kurz":      {testKey(), []Option{WithTTL(time.Second)}},
		"TTL zu lang":      {testKey(), []Option{WithTTL(time.Hour)}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := NewSigner(c.k, c.opts...); err == nil {
				t.Fatal("ungültiger Signer wurde akzeptiert")
			}
		})
	}
}

func TestTokenFormatAndSignature(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s, err := NewSigner(testKey(), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.Token(42, []string{strings.ToUpper(tA), tA})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 4 || parts[0] != "v1" || parts[1] != "k1" {
		t.Fatalf("unerwartetes Format: %q", tok)
	}
	m := hmac.New(sha256.New, testKey().Secret)
	m.Write([]byte(strings.Join(parts[:3], ".")))
	if hex.EncodeToString(m.Sum(nil)) != parts[3] {
		t.Fatal("Signatur passt nicht")
	}
	raw, _ := hex.DecodeString(parts[2])
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.PID != 42 || p.Exp != now.Add(DefaultTTL).Unix() || len(p.Tenants) != 1 || p.Tenants[0] != tA {
		t.Fatalf("unerwarteter Payload: %+v", p)
	}
}

func TestTokenRejectsInvalidInput(t *testing.T) {
	s, _ := NewSigner(testKey())
	if _, err := s.Token(0, []string{tA}); err == nil {
		t.Fatal("PID 0 akzeptiert")
	}
	for _, bad := range []string{"", "x", tA + "' OR 1=1 --", "aaaaaaaa00004000800000000000001"} {
		if _, err := s.Token(1, []string{bad}); err == nil {
			t.Fatalf("ungültige Mandanten-ID %q akzeptiert", bad)
		}
	}
	many := make([]string, MaxTenants+1)
	for i := range many {
		many[i] = tA
	}
	if _, err := s.Token(1, many); err == nil {
		t.Fatal("zu viele Mandanten akzeptiert")
	}
}

func TestEmptyTenantListIsValid(t *testing.T) {
	s, _ := NewSigner(testKey())
	tok, err := s.Token(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := hex.DecodeString(strings.Split(tok, ".")[2])
	if !strings.Contains(string(raw), `"tenants":[]`) {
		t.Fatalf("leere Liste muss als [] kodiert werden: %s", raw)
	}
}

func TestKeyFileRoundTripAndPermissions(t *testing.T) {
	dir := t.TempDir()
	k, err := GenerateKey("k2")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ctx.key")
	if err := WriteKeyFile(path, k); err != nil {
		t.Fatal(err)
	}
	if err := WriteKeyFile(path, k); err == nil {
		t.Fatal("bestehende Schlüsseldatei wurde überschrieben")
	}
	got, err := LoadKeyFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != k.ID || !hmac.Equal(got.Secret, k.Secret) {
		t.Fatal("Schlüssel nach dem Laden verändert")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadKeyFile(path); err == nil {
			t.Fatal("für andere lesbare Schlüsseldatei wurde akzeptiert")
		}
	}
	for _, bad := range []string{"", "k1", "k1:zz", "k1:abcd", "k.1:" + strings.Repeat("ab", 32)} {
		if _, err := ParseKey(bad); err == nil {
			t.Fatalf("ungültige Schlüsseldatei %q akzeptiert", bad)
		}
	}
}
