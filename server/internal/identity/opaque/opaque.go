// Package opaque creates and checks opaque bearer secrets: browser session
// IDs, personal API tokens, service-account access tokens and one-time
// links (setup code, password reset).
//
// A token is "drmm_<kind>_" + 43 characters of base64url (256 random
// bits). The prefix makes leaked tokens recognisable for secret scanners.
// Only SHA-256(token) is stored: with 256 bits of entropy a fast hash is
// sufficient (ASVS 6.5.2) and allows a direct index lookup. A database
// leak therefore does not reveal usable tokens.
package opaque

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"regexp"
)

// Kind separates token types; a session ID is never accepted as an API
// token and vice versa.
type Kind string

const (
	Session   Kind = "ses"
	APIToken  Kind = "pat"
	Access    Kind = "sat" // service-account access token
	OneTime   Kind = "otl" // one-time link (setup, reset, MFA enrolment)
	randomLen      = 32
)

var (
	ErrMalformed = errors.New("opaque: Token ungültig")
	formatRe     = regexp.MustCompile(`^drmm_(ses|pat|sat|otl)_[A-Za-z0-9_-]{43}$`)
)

// New returns a fresh token and its digest for storage.
func New(k Kind) (token string, digest []byte, err error) {
	b := make([]byte, randomLen)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	token = "drmm_" + string(k) + "_" + base64.RawURLEncoding.EncodeToString(b)
	return token, Digest(token), nil
}

// Parse checks the format and the expected kind and returns the digest to
// look up. Malformed input never reaches the database.
func Parse(token string, want Kind) ([]byte, error) {
	if len(token) > 64 || !formatRe.MatchString(token) || token[5:8] != string(want) {
		return nil, ErrMalformed
	}
	return Digest(token), nil
}

// Digest is the stored form.
func Digest(token string) []byte {
	s := sha256.Sum256([]byte(token))
	return s[:]
}
