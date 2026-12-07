package totp

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// RFC 6238 Appendix B test vectors (SHA1, 8 digits there; we compare the
// last 6 digits, which is what a 6-digit generator returns).
func TestRFC6238Vectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	vectors := map[int64]string{
		59:          "94287082",
		1111111109:  "07081804",
		1111111111:  "14050471",
		1234567890:  "89005924",
		2000000000:  "69279037",
		20000000000: "65353130",
	}
	for ts, want := range vectors {
		got := Code(secret, Step(time.Unix(ts, 0)))
		if got != want[2:] {
			t.Errorf("t=%d: got %s want %s", ts, got, want[2:])
		}
	}
}

func TestValidateWindowAndReplay(t *testing.T) {
	secret, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	cur := Step(now)

	code := Code(secret, cur)
	step, err := Validate(secret, code, now, 0)
	if err != nil || step != cur {
		t.Fatalf("step=%d err=%v", step, err)
	}
	// Same code again → replay.
	if _, err := Validate(secret, code, now, step); !errors.Is(err, ErrInvalid) {
		t.Fatal("replay accepted")
	}
	// Previous step after a newer one was used → rejected.
	if _, err := Validate(secret, Code(secret, cur-1), now, cur); err == nil {
		t.Fatal("older code accepted after newer one")
	}
	// Drift ±1 accepted, ±2 rejected.
	if _, err := Validate(secret, Code(secret, cur+1), now, 0); err != nil {
		t.Fatal("+1 step rejected")
	}
	if _, err := Validate(secret, Code(secret, cur-1), now, 0); err != nil {
		t.Fatal("-1 step rejected")
	}
	for _, d := range []int64{-2, 2, 100} {
		if _, err := Validate(secret, Code(secret, cur+d), now, 0); err == nil {
			// a collision with a code in the window is possible but extremely unlikely
			if Code(secret, cur+d) != Code(secret, cur) && Code(secret, cur+d) != Code(secret, cur-1) && Code(secret, cur+d) != Code(secret, cur+1) {
				t.Fatalf("step %+d accepted", d)
			}
		}
	}
	// Wrong secret.
	other, _ := NewSecret()
	if _, err := Validate(other, code, now, 0); err == nil && Code(other, cur) != code {
		t.Fatal("foreign secret accepted")
	}
}

func TestValidateMalformed(t *testing.T) {
	secret, _ := NewSecret()
	now := time.Now()
	for _, c := range []string{"", "12345", "1234567", "12345a", " 12345", "１２３４５６", "-12345"} {
		if _, err := Validate(secret, c, now, 0); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q accepted", c)
		}
	}
}

func TestURI(t *testing.T) {
	secret := []byte("12345678901234567890")
	u := URI(secret, "DaemonicaRMM", "timo@example.invalid")
	// RFC 4648 Testvektor für Base32 ohne Auffüllung.
	if got := EncodeSecret([]byte("foobar")); got != "MZXW6YTBOI" {
		t.Fatalf("base32: %s", got)
	}
	for _, want := range []string{"otpauth://totp/DaemonicaRMM:timo@example.invalid?", "secret=" + EncodeSecret(secret), "issuer=DaemonicaRMM", "period=30", "digits=6"} {
		if !strings.Contains(u, want) {
			t.Errorf("URI %q misses %q", u, want)
		}
	}
	s1, _ := NewSecret()
	s2, _ := NewSecret()
	if len(s1) != SecretLen || string(s1) == string(s2) {
		t.Fatal("secret not random or wrong length")
	}
}
