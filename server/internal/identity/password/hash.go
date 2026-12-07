// Package password hashes and checks user passwords (M5, ASVS 5.0 V6.2).
//
// Hashes use Argon2id and are stored in the PHC string format
// ($argon2id$v=19$m=...,t=...,p=...$salt$hash). Parsing a stored hash is
// strict and bounded, so a manipulated database row cannot make the server
// spend unbounded memory or time.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// Params are the Argon2id cost parameters.
type Params struct {
	MemoryKiB uint32
	Time      uint32
	Threads   uint8
}

// DefaultParams follow the OWASP Password Storage Cheat Sheet minimum
// (m=19 MiB, t=2, p=1). Raising them later is safe: Verify reports
// needsRehash for older hashes and the caller stores a new one after a
// successful login.
var DefaultParams = Params{MemoryKiB: 19 * 1024, Time: 2, Threads: 1}

const (
	saltLen = 16
	keyLen  = 32

	// Upper bounds accepted when parsing a stored hash.
	maxMemoryKiB = 256 * 1024
	maxTime      = 10
	maxThreads   = 8
	maxEncoded   = 256

	// MaxInputBytes bounds the bytes hashed per attempt (DoS guard). The
	// policy limit of 256 characters fits: 256 runes × 4 bytes.
	MaxInputBytes = 1024
)

// ErrMalformed is returned for stored hashes that cannot be parsed.
var ErrMalformed = errors.New("password: gespeicherter Hash ungültig")

// ErrInputTooLong is returned when the candidate exceeds MaxInputBytes.
var ErrInputTooLong = errors.New("password: Eingabe zu lang")

var b64 = base64.RawStdEncoding

// Hash returns the PHC-encoded Argon2id hash of pw with a fresh salt.
func Hash(pw string, p Params) (string, error) {
	if len(pw) > MaxInputBytes {
		return "", ErrInputTooLong
	}
	if err := p.check(); err != nil {
		return "", err
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("password: Zufall: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, p.Time, p.MemoryKiB, p.Threads, keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Time, p.Threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify reports whether pw matches the encoded hash. needsRehash is true
// when the hash was created with parameters other than want.
func Verify(pw, encoded string, want Params) (ok, needsRehash bool, err error) {
	if len(pw) > MaxInputBytes {
		return false, false, ErrInputTooLong
	}
	p, salt, key, err := parse(encoded)
	if err != nil {
		return false, false, err
	}
	got := argon2.IDKey([]byte(pw), salt, p.Time, p.MemoryKiB, p.Threads, uint32(len(key))) // #nosec G115 -- len(key) == keyLen, checked in parse
	ok = subtle.ConstantTimeCompare(got, key) == 1
	return ok, p != want, nil
}

var (
	dummyOnce sync.Once
	dummyHash string
)

// VerifyDummy spends the same work as Verify against a hash that never
// matches. Call it when the user does not exist, so response time does not
// reveal valid user names (ASVS 6.3.8).
func VerifyDummy(pw string, p Params) {
	dummyOnce.Do(func() {
		h, err := Hash("daemonica-dummy-never-matches", p)
		if err == nil {
			dummyHash = h
		}
	})
	if dummyHash == "" || len(pw) > MaxInputBytes {
		return
	}
	_, _, _ = Verify(pw, dummyHash, p)
}

func (p Params) check() error {
	if p.MemoryKiB < 8*uint32(p.Threads) || p.MemoryKiB > maxMemoryKiB ||
		p.Time < 1 || p.Time > maxTime || p.Threads < 1 || p.Threads > maxThreads {
		return fmt.Errorf("password: Parameter außerhalb der Grenzen: %+v", p)
	}
	return nil
}

func parse(s string) (Params, []byte, []byte, error) {
	var p Params
	if len(s) > maxEncoded {
		return p, nil, nil, ErrMalformed
	}
	parts := strings.Split(s, "$")
	// "", "argon2id", "v=19", "m=..,t=..,p=..", salt, key
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return p, nil, nil, ErrMalformed
	}
	fields := strings.Split(parts[3], ",")
	if len(fields) != 3 {
		return p, nil, nil, ErrMalformed
	}
	m, err1 := parseField(fields[0], "m=", maxMemoryKiB)
	t, err2 := parseField(fields[1], "t=", maxTime)
	th, err3 := parseField(fields[2], "p=", maxThreads)
	if err1 != nil || err2 != nil || err3 != nil || th < 1 || th > maxThreads {
		return p, nil, nil, ErrMalformed
	}
	p = Params{MemoryKiB: m, Time: t, Threads: uint8(th)} // #nosec G115 -- 1 <= th <= maxThreads (8), direkt oben geprüft
	if p.check() != nil {
		return Params{}, nil, nil, ErrMalformed
	}
	salt, err := b64.Strict().DecodeString(parts[4])
	if err != nil || len(salt) != saltLen {
		return Params{}, nil, nil, ErrMalformed
	}
	key, err := b64.Strict().DecodeString(parts[5])
	if err != nil || len(key) != keyLen {
		return Params{}, nil, nil, ErrMalformed
	}
	return p, salt, key, nil
}

func parseField(f, prefix string, max uint64) (uint32, error) {
	v, ok := strings.CutPrefix(f, prefix)
	if !ok || v == "" || (len(v) > 1 && v[0] == '0') {
		return 0, ErrMalformed
	}
	n, err := strconv.ParseUint(v, 10, 32)
	if err != nil || n > max {
		return 0, ErrMalformed
	}
	return uint32(n), nil
}
