package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbadmin"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity"
)

// Verbindung der API zur Datenbank. Passwort und Schlüssel nur aus Dateien.
const (
	envAppURL = "DAEMONICA_DB_APP_URL" // ohne Passwort, z. B. postgres://daemonica_app@db:5432/daemonica
)

// setupCodeInterval: Solange die Einrichtung offen ist, wird nach Ablauf ein
// neuer Code erzeugt und geloggt (D-06: 60 Minuten gültig).
const setupCodeCheck = time.Minute

// openIdentity verbindet als daemonica_app und erzeugt den Anmelde-Service.
func openIdentity(ctx context.Context, getenv func(string) string, logger *slog.Logger) (*identity.Service, func(), error) {
	pool, signer, err := openRuntimeDB(ctx, getenv, envAppURL, envAppPWFile, dbadmin.RoleApp)
	if err != nil {
		return nil, nil, err
	}
	return identity.New(pool, signer, logger, identity.DefaultConfig), pool.Close, nil
}

// runSetupCodes gibt einen Einrichtungscode aus, solange noch kein Benutzer
// existiert (D-06): im Log und, falls konfiguriert, in einer Datei mit
// Rechten 0600. Der Code gilt 60 Minuten und nur ein Mal; danach wird ein
// neuer erzeugt. Nach der Einrichtung wird die Datei gelöscht.
//
// Hinweis: Der Code steht bewusst im Log (Entscheidung D-06). Er öffnet nur
// die Ersteinrichtung und ist danach wertlos.
func runSetupCodes(ctx context.Context, ident *identity.Service, file string, logger *slog.Logger) {
	var expires time.Time
	for {
		open, err := ident.SetupRequired(ctx)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				logger.Error("setup_check_failed", slog.String("error", err.Error()))
			}
		case !open:
			if file != "" {
				if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
					logger.Warn("setup_code_file_remove_failed", slog.String("error", err.Error()))
				}
			}
			return
		case time.Now().After(expires.Add(-5 * time.Second)):
			code, exp, err := ident.IssueSetupCode(ctx)
			if errors.Is(err, identity.ErrSetupClosed) {
				continue
			}
			if err != nil {
				logger.Error("setup_code_failed", slog.String("error", err.Error()))
				break
			}
			expires = exp
			logger.Warn("setup_code",
				slog.String("hinweis", "Ersteinrichtung offen: Code auf der Einrichtungsseite eingeben"),
				slog.String("setup_code", code),
				slog.Time("expires_at", exp))
			if file != "" {
				if err := writeSetupFile(file, code); err != nil {
					logger.Error("setup_code_file_failed", slog.String("error", err.Error()))
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(setupCodeCheck):
		}
	}
}

func writeSetupFile(path, code string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".setup-code-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := fmt.Fprintln(tmp, code); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
