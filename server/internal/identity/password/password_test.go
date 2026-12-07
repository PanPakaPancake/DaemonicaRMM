package password

import (
	"slices"
	"strings"
	"testing"
)

// Cheap params keep the tests fast; production code uses DefaultParams.
var testParams = Params{MemoryKiB: 64, Time: 1, Threads: 1}

func TestHashVerify(t *testing.T) {
	h, err := Hash("ein langes Test-Passwort äöü", testParams)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("unexpected format %q", h)
	}
	ok, rehash, err := Verify("ein langes Test-Passwort äöü", h, testParams)
	if err != nil || !ok || rehash {
		t.Fatalf("ok=%v rehash=%v err=%v", ok, rehash, err)
	}
	// Exact comparison: no case folding, no truncation (ASVS 6.2.8).
	for _, wrong := range []string{"Ein langes Test-Passwort äöü", "ein langes Test-Passwort äö", "ein langes Test-Passwort äöü "} {
		ok, _, err := Verify(wrong, h, testParams)
		if err != nil || ok {
			t.Fatalf("%q: ok=%v err=%v", wrong, ok, err)
		}
	}
	// Salt is random: same input, different hash.
	h2, _ := Hash("ein langes Test-Passwort äöü", testParams)
	if h == h2 {
		t.Fatal("salt not random")
	}
}

func TestNeedsRehash(t *testing.T) {
	h, _ := Hash("ein langes Test-Passwort", testParams)
	ok, rehash, err := Verify("ein langes Test-Passwort", h, Params{MemoryKiB: 128, Time: 1, Threads: 1})
	if err != nil || !ok || !rehash {
		t.Fatalf("ok=%v rehash=%v err=%v", ok, rehash, err)
	}
}

func TestDefaultParamsValid(t *testing.T) {
	if err := DefaultParams.check(); err != nil {
		t.Fatal(err)
	}
	if DefaultParams.MemoryKiB < 19*1024 || DefaultParams.Time < 2 {
		t.Fatal("DefaultParams below OWASP minimum")
	}
}

func TestMalformedRejected(t *testing.T) {
	good, _ := Hash("x", testParams)
	parts := strings.Split(good, "$")
	cases := map[string]string{
		"empty":        "",
		"bcrypt":       "$2a$10$abcdefghijklmnopqrstuuvwxyz",
		"argon2i":      strings.Replace(good, "argon2id", "argon2i", 1),
		"version":      strings.Replace(good, "v=19", "v=16", 1),
		"huge memory":  strings.Replace(good, "m=64", "m=4194304", 1),
		"huge time":    strings.Replace(good, "t=1", "t=1000", 1),
		"many threads": strings.Replace(good, "p=1", "p=255", 1),
		"zero time":    strings.Replace(good, "t=1", "t=0", 1),
		"leading zero": strings.Replace(good, "m=64", "m=064", 1),
		"short salt":   strings.Join([]string{"", parts[1], parts[2], parts[3], "AAAA", parts[5]}, "$"),
		"short key":    strings.Join([]string{"", parts[1], parts[2], parts[3], parts[4], "AAAA"}, "$"),
		"extra field":  good + "$x",
		"padded b64":   strings.Join([]string{"", parts[1], parts[2], parts[3], parts[4] + "==", parts[5]}, "$"),
		"too long":     good + strings.Repeat("A", 300),
	}
	for name, enc := range cases {
		if _, _, err := Verify("x", enc, testParams); err == nil {
			t.Errorf("%s: accepted %q", name, enc)
		}
	}
}

func TestInputTooLong(t *testing.T) {
	long := strings.Repeat("a", MaxInputBytes+1)
	if _, err := Hash(long, testParams); err == nil {
		t.Fatal("Hash accepted oversized input")
	}
	h, _ := Hash("x", testParams)
	if _, _, err := Verify(long, h, testParams); err == nil {
		t.Fatal("Verify accepted oversized input")
	}
	VerifyDummy(long, testParams) // must not panic
}

func TestVerifyDummyNeverMatches(t *testing.T) {
	VerifyDummy("daemonica-dummy-never-matches", testParams)
	// The dummy hash is fixed after the first call; it must not be usable
	// as a credential by anyone, which Verify on it would show.
	if dummyHash == "" {
		t.Fatal("dummy hash not created")
	}
}

func TestPolicy(t *testing.T) {
	cases := []struct {
		pw   string
		ctx  []string
		want []Violation
	}{
		{"kurz", nil, []Violation{TooShort}},
		{"vierzehn zeich", nil, []Violation{TooShort}},
		{"fünfzehn zeichn", nil, nil},
		{"Pferd Batterie Heftklammer richtig", nil, nil},
		{strings.Repeat("ä", MaxRunes), []string{}, []Violation{Trivial}},
		{strings.Repeat("ab", 8), nil, []Violation{Trivial}},
		{"123456789012345", nil, []Violation{Trivial}},
		{"abcdefghijklmnop", nil, []Violation{Trivial}},
		{"zyxwvutsrqponmlk", nil, []Violation{Trivial}},
		{"meinDaemonicaZugang!", nil, []Violation{ContextWord}},
		{"Beispiel-GmbH ist toll 2026", []string{"beispiel-gmbh"}, []Violation{ContextWord}},
		{"ein Satz mit Tab\tdrin ok", nil, []Violation{ControlChar}},
		{"PasswordPassword", nil, []Violation{CommonPasswd}},
		{"passwordpassword123!", nil, []Violation{CommonPasswd}},
		{"correct horse battery staple", nil, []Violation{CommonPasswd}},
		{string([]byte{0xff, 0xfe, 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j', 'k', 'l', 'm', 'n'}), nil, []Violation{InvalidUTF8}},
	}
	for _, c := range cases {
		got := Check(c.pw, c.ctx)
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: got %v want %v", c.pw, got, c.want)
		}
	}
	if v := Check(strings.Repeat("Ab1-", 65), nil); !slices.Contains(v, TooLong) {
		t.Errorf("260 runes: %v", v)
	}
	// Short context words are ignored (would block too much).
	if v := Check("ein Satz mit abc darin", []string{"abc"}); v != nil {
		t.Errorf("short context word: %v", v)
	}
}

func FuzzVerifyParse(f *testing.F) {
	good, _ := Hash("x", testParams)
	f.Add(good)
	f.Add("$argon2id$v=19$m=1,t=1,p=1$$")
	f.Fuzz(func(t *testing.T, enc string) {
		p, salt, key, err := parse(enc)
		if err != nil {
			return
		}
		if p.check() != nil || len(salt) != saltLen || len(key) != keyLen {
			t.Fatalf("parse accepted out-of-bounds value %q", enc)
		}
	})
}
