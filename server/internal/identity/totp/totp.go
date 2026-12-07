// Package totp implements time-based one-time passwords (RFC 6238 with
// HMAC-SHA1, 6 digits, 30-second steps), the profile every common
// authenticator app supports.
//
// Replay protection (ASVS 6.5.1): Validate returns the time step that
// matched. The caller stores it and passes it as lastStep next time; codes
// from that step or earlier are rejected.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- RFC 6238/4226 HMAC-SHA1, required for app compatibility; HMAC-SHA1 is not affected by SHA-1 collisions
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"time"
)

const (
	// SecretLen is 160 bits, as recommended by RFC 4226.
	SecretLen = 20
	Digits    = 6
	Period    = 30 * time.Second
	// Skew allows one step before and after the server time for clock
	// drift on the phone. The server time is the only trusted clock
	// (ASVS 6.5.8).
	Skew = 1
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// ErrInvalid covers wrong, reused and malformed codes alike, so callers
// cannot leak which case applied.
var ErrInvalid = errors.New("totp: Code ungültig")

// NewSecret returns a fresh random secret.
func NewSecret() ([]byte, error) {
	s := make([]byte, SecretLen)
	if _, err := rand.Read(s); err != nil {
		return nil, fmt.Errorf("totp: Zufall: %w", err)
	}
	return s, nil
}

// EncodeSecret returns the Base32 form shown to the user for manual entry.
func EncodeSecret(secret []byte) string { return b32.EncodeToString(secret) }

// URI returns the otpauth:// URI for QR codes.
func URI(secret []byte, issuer, account string) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	q := url.Values{}
	q.Set("secret", EncodeSecret(secret))
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(Digits))
	q.Set("period", fmt.Sprint(int(Period/time.Second)))
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// Step returns the RFC 6238 time step for t.
func Step(t time.Time) int64 { return t.Unix() / int64(Period/time.Second) }

// Code returns the code for a given step.
func Code(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step)) // #nosec G115 -- steps are positive for any time after 1970
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", Digits, v%1_000_000)
}

// Validate checks code against secret at time now. It returns the matched
// step. Steps at or before lastStep are rejected (replay). All candidate
// steps are computed and compared in constant time.
func Validate(secret []byte, code string, now time.Time, lastStep int64) (int64, error) {
	if len(code) != Digits {
		return 0, ErrInvalid
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return 0, ErrInvalid
		}
	}
	cur := Step(now)
	var matched int64 = -1
	for s := cur - Skew; s <= cur+Skew; s++ {
		eq := subtle.ConstantTimeCompare([]byte(Code(secret, s)), []byte(code)) == 1
		if eq && s > lastStep && matched < 0 {
			matched = s
		}
	}
	if matched < 0 {
		return 0, ErrInvalid
	}
	return matched, nil
}
