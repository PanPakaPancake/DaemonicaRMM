package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/sealed"
)

// runSecrets: `daemonica-server secrets new-key <datei>` erzeugt eine neue
// Schlüsseldatei (256 Bit, hex) mit Rechten 0600. Eine vorhandene Datei
// wird nie überschrieben. Der Schlüssel erscheint nicht auf der Konsole.
func runSecrets(args []string, stdout, stderr io.Writer) error {
	if len(args) != 2 || args[0] != "new-key" {
		fmt.Fprintln(stderr, "Aufruf: daemonica-server secrets new-key <datei>")
		return errUsage
	}
	path := filepath.Clean(args[1])
	if err := writeNewKey(path); err != nil {
		return fmt.Errorf("secrets: %w", err)
	}
	fmt.Fprintf(stdout, "Neuer Schlüssel in %s (Rechte 0600). Sicher aufbewahren: Ohne ihn sind TOTP-Einrichtungen nicht mehr lesbar.\n", path)
	return nil
}

func writeNewKey(path string) error {
	key, err := sealed.NewKey()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 G703 -- Pfad vom Betreiber auf der Kommandozeile
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s existiert bereits; wird nicht überschrieben", path)
	}
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(f, hex.EncodeToString(key)); err != nil {
		_ = f.Close()
		_ = os.Remove(path) // #nosec G703 -- Pfad vom Betreiber, gerade selbst angelegt
		return err
	}
	return f.Close()
}
