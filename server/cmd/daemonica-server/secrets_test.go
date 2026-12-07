package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/config"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/sealed"
)

func testKeyring(t *testing.T) *sealed.Keyring {
	t.Helper()
	key, err := sealed.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	k, err := sealed.NewKeyring("t1", map[string][]byte{"t1": key})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSecretsNewKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "k1.key")
	var out, errOut bytes.Buffer
	if err := runSecrets([]string{"new-key", path}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi.Mode().Perm(), err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(out.String(), strings.TrimSpace(string(raw))) {
		t.Fatal("key printed to stdout")
	}
	// Nie überschreiben.
	if err := runSecrets([]string{"new-key", path}, &out, &errOut); err == nil || !strings.Contains(err.Error(), "existiert bereits") {
		t.Fatalf("overwrite: %v", err)
	}
	raw2, _ := os.ReadFile(path)
	if !bytes.Equal(raw, raw2) {
		t.Fatal("key file changed")
	}
	if err := runSecrets([]string{"new-key"}, &out, &errOut); !errors.Is(err, errUsage) {
		t.Fatalf("usage: %v", err)
	}

	// Geladener Schlüssel ver- und entschlüsselt; zweiter Schlüssel nur zum Lesen.
	old := filepath.Join(dir, "k0.key")
	if err := writeNewKey(old); err != nil {
		t.Fatal(err)
	}
	k0, err := loadKeyring([]config.SecretKey{{ID: "k0", Path: old}})
	if err != nil {
		t.Fatal(err)
	}
	sealedOld, _ := k0.Seal([]byte("x"), "a")
	kr, err := loadKeyring([]config.SecretKey{{ID: "k1", Path: path}, {ID: "k0", Path: old}})
	if err != nil || kr.Primary() != "k1" {
		t.Fatalf("keyring: %v", err)
	}
	if p, err := kr.Open(sealedOld, "a"); err != nil || string(p) != "x" {
		t.Fatal("old key not accepted for reading")
	}
	if _, err := loadKeyring(nil); err == nil || !strings.Contains(err.Error(), config.EnvSecretKeys) {
		t.Fatalf("missing keys: %v", err)
	}
	// Zu offene Rechte werden abgewiesen.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadKeyring([]config.SecretKey{{ID: "k1", Path: path}}); err == nil {
		t.Fatal("world-readable key accepted")
	}
}
