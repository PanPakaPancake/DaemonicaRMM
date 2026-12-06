package tenantctx

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
)

// Schlüsseldatei: eine Zeile "<key_id>:<hex-secret>". Sie liegt außerhalb von
// Git und Image (ADR-0022) und darf nur für den Besitzer lesbar sein.

// GenerateKey erzeugt einen neuen zufälligen 32-Byte-Schlüssel.
func GenerateKey(id string) (Key, error) {
	k := Key{ID: id, Secret: make([]byte, MinKeyLen)}
	if _, err := rand.Read(k.Secret); err != nil {
		return Key{}, err
	}
	return k, k.Validate()
}

// Encode liefert den Inhalt einer Schlüsseldatei.
func (k Key) Encode() string { return k.ID + ":" + hex.EncodeToString(k.Secret) + "\n" }

// ParseKey liest den Inhalt einer Schlüsseldatei.
func ParseKey(s string) (Key, error) {
	id, secretHex, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return Key{}, errors.New("tenantctx: Schlüsseldatei hat nicht das Format <id>:<hex>")
	}
	secret, err := hex.DecodeString(secretHex)
	if err != nil {
		return Key{}, errors.New("tenantctx: Schlüssel ist kein gültiges Hex")
	}
	k := Key{ID: id, Secret: secret}
	return k, k.Validate()
}

// LoadKeyFile liest eine Schlüsseldatei und lehnt sie ab, wenn Gruppe oder
// andere Benutzer sie lesen dürfen.
func LoadKeyFile(path string) (Key, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return Key{}, err
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return Key{}, fmt.Errorf("tenantctx: %s ist für andere lesbar (Rechte %v, erwartet 0600 oder 0400)", path, fi.Mode().Perm())
	}
	if !fi.Mode().IsRegular() {
		return Key{}, fmt.Errorf("tenantctx: %s ist keine reguläre Datei", path)
	}
	b, err := os.ReadFile(path) // #nosec G304 -- Pfad kommt aus der Betreiberkonfiguration
	if err != nil {
		return Key{}, err
	}
	return ParseKey(string(b))
}

// WriteKeyFile schreibt eine neue Schlüsseldatei mit Rechten 0600. Eine
// bestehende Datei wird nicht überschrieben.
func WriteKeyFile(path string, k Key) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- Pfad vom Betreiber
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("tenantctx: %s existiert bereits", path)
		}
		return err
	}
	if _, err := f.WriteString(k.Encode()); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
