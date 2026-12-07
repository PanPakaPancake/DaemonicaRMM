// Package sealed encrypts small secrets that must be stored in the
// database but are needed again in clear text (TOTP seeds, later
// integration credentials). CLAUDE.md: no secrets in plain text in the
// database.
//
// AES-256-GCM with a random 96-bit nonce. Every value is bound to its
// purpose and owner through the additional data (AAD), so a sealed value
// copied into another row or column does not decrypt. Several keys may be
// active for rotation: Seal uses the primary key, Open accepts all.
//
// Format: "s1." + keyID + "." + base64url(nonce || ciphertext || tag).
package sealed

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

const (
	KeyLen   = 32
	prefix   = "s1."
	maxValue = 64 * 1024
)

var (
	ErrOpen = errors.New("sealed: Wert lässt sich nicht entschlüsseln")
	keyIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	b64     = base64.RawURLEncoding
)

// Keyring holds the active keys.
type Keyring struct {
	primary string
	aeads   map[string]cipher.AEAD
}

// NewKeyring creates a keyring. primary must be one of keys.
func NewKeyring(primary string, keys map[string][]byte) (*Keyring, error) {
	if _, ok := keys[primary]; !ok {
		return nil, fmt.Errorf("sealed: Primärschlüssel %q fehlt", primary)
	}
	k := &Keyring{primary: primary, aeads: map[string]cipher.AEAD{}}
	for id, key := range keys {
		if !keyIDRe.MatchString(id) {
			return nil, fmt.Errorf("sealed: ungültige Schlüssel-ID %q", id)
		}
		if len(key) != KeyLen {
			return nil, fmt.Errorf("sealed: Schlüssel %q hat nicht %d Byte", id, KeyLen)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		k.aeads[id] = aead
	}
	return k, nil
}

// LoadKeyFile reads a key file: 64 hex characters, optional trailing
// newline. The file must not be readable by group or others.
func LoadKeyFile(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("sealed: %s ist für andere lesbar (Rechte %o, erwartet 0600)", path, st.Mode().Perm())
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- path comes from operator configuration
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != KeyLen {
		return nil, fmt.Errorf("sealed: %s enthält keinen %d-Byte-Hex-Schlüssel", path, KeyLen)
	}
	return key, nil
}

// NewKey returns a fresh random key.
func NewKey() ([]byte, error) {
	k := make([]byte, KeyLen)
	_, err := rand.Read(k)
	return k, err
}

// Seal encrypts plain, bound to aad (e.g. "totp:"+userID).
func (k *Keyring) Seal(plain []byte, aad string) (string, error) {
	if len(plain) > maxValue {
		return "", errors.New("sealed: Wert zu groß")
	}
	if aad == "" {
		return "", errors.New("sealed: AAD fehlt")
	}
	aead := k.aeads[k.primary]
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := aead.Seal(nonce, nonce, plain, []byte(k.primary+"|"+aad))
	return prefix + k.primary + "." + b64.EncodeToString(out), nil
}

// Open decrypts a sealed value. Any error (unknown key, wrong AAD,
// tampering) yields ErrOpen without details.
func (k *Keyring) Open(s, aad string) ([]byte, error) {
	if len(s) > 2*maxValue || !strings.HasPrefix(s, prefix) || aad == "" {
		return nil, ErrOpen
	}
	id, data, ok := strings.Cut(s[len(prefix):], ".")
	if !ok {
		return nil, ErrOpen
	}
	aead, ok := k.aeads[id]
	if !ok {
		return nil, ErrOpen
	}
	raw, err := b64.Strict().DecodeString(data)
	if err != nil || len(raw) < aead.NonceSize()+aead.Overhead() {
		return nil, ErrOpen
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte(id+"|"+aad))
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}

// KeyID returns the key ID used in a sealed value (for re-encryption after
// rotation), or "" if malformed.
func KeyID(s string) string {
	if !strings.HasPrefix(s, prefix) {
		return ""
	}
	id, _, ok := strings.Cut(s[len(prefix):], ".")
	if !ok || !keyIDRe.MatchString(id) {
		return ""
	}
	return id
}

// Primary returns the ID of the key used by Seal.
func (k *Keyring) Primary() string { return k.primary }
