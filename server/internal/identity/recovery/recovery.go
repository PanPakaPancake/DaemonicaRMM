// Package recovery creates and checks MFA recovery codes (ASVS 6.5).
//
// Each code carries 125 random bits (25 Crockford-Base32 characters,
// shown in five groups). With at least 112 bits ASVS 6.5.2 permits a plain
// SHA-256 for storage, which allows a direct lookup without trying every
// stored hash. A code works only once; the caller deletes or marks the
// matching row in the same transaction.
package recovery

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"strings"
)

const (
	Count     = 10
	codeChars = 25
	group     = 5
	alphabet  = "0123456789ABCDEFGHJKMNPQRSTVWXYZ" // Crockford Base32
)

// Generate returns Count new codes in display form (XXXXX-XXXXX-…).
func Generate() ([]string, error) {
	out := make([]string, 0, Count)
	buf := make([]byte, codeChars)
	for range Count {
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("recovery: Zufall: %w", err)
		}
		var b strings.Builder
		for i, x := range buf {
			if i > 0 && i%group == 0 {
				b.WriteByte('-')
			}
			b.WriteByte(alphabet[x&31]) // 256 is a multiple of 32: no bias
		}
		out = append(out, b.String())
	}
	return out, nil
}

// Normalize turns user input into the canonical form, or returns "" if it
// cannot be a code. Separators, spaces and case are ignored; I, L and O
// are read as 1, 1 and 0 as in Crockford Base32.
func Normalize(in string) string {
	if len(in) > 64 {
		return ""
	}
	var b strings.Builder
	for _, r := range strings.ToUpper(in) {
		switch {
		case r == '-' || r == ' ':
			continue
		case r == 'I' || r == 'L':
			r = '1'
		case r == 'O':
			r = '0'
		}
		if r > 127 || !strings.ContainsRune(alphabet, r) {
			return ""
		}
		b.WriteRune(r)
	}
	if b.Len() != codeChars {
		return ""
	}
	return b.String()
}

// Digest returns the stored form of a code (SHA-256 of the canonical
// form), or nil if the input is not a well-formed code.
func Digest(in string) []byte {
	n := Normalize(in)
	if n == "" {
		return nil
	}
	sum := sha256.Sum256([]byte("daemonica-recovery-v1:" + n))
	return sum[:]
}
