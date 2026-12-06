package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbadmin"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/schemacheck"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
)

// Verbindungsdaten kommen nur aus Umgebungsvariablen, nie aus Argumenten:
// Argumente sind für andere Benutzer in der Prozessliste sichtbar.
const (
	envSuperURL       = "DAEMONICA_DB_SUPERUSER_URL"
	envMigratorURL    = "DAEMONICA_DB_MIGRATOR_URL"
	envAppPWFile      = "DAEMONICA_DB_APP_PASSWORD_FILE"      // #nosec G101 -- Name einer Variable, kein Passwort
	envMigratorPWFile = "DAEMONICA_DB_MIGRATOR_PASSWORD_FILE" // #nosec G101 -- Name einer Variable, kein Passwort
	envWorkerPWFile   = "DAEMONICA_DB_WORKER_PASSWORD_FILE"   // #nosec G101 -- Name einer Variable, kein Passwort
)

const dbUsage = `Datenbankverwaltung (nicht Teil des normalen Starts):

  daemonica-server db bootstrap         Rollen und Grundrechte anlegen (Superuser, %s)
  daemonica-server db migrate           Migrationen ausführen (%s)
  daemonica-server db check             Schema gegen die Regeln der Mandantentrennung prüfen
  daemonica-server db ctx-key list      Schlüssel-IDs des Tenant-Kontexts anzeigen
  daemonica-server db ctx-key add -id <id> -out <datei>
                                        neuen Schlüssel erzeugen, in der DB hinterlegen
                                        und als Datei (0600) schreiben
  daemonica-server db ctx-key retire -id <id>
                                        Schlüssel löschen (nach Umstellung des Servers
                                        und Ablauf der Kontext-Gültigkeit)

Bei bootstrap werden die Passwörter der Login-Rollen aus Dateien gelesen,
falls %s, %s bzw. %s gesetzt sind.
`

func runDB(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	usage := fmt.Sprintf(dbUsage, envSuperURL, envMigratorURL, envAppPWFile, envMigratorPWFile, envWorkerPWFile)
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return errUsage
	}
	need := func(env string) (string, error) {
		v := getenv(env)
		if v == "" {
			return "", fmt.Errorf("%s ist nicht gesetzt", env)
		}
		return v, nil
	}
	switch args[0] {
	case "bootstrap":
		url, err := need(envSuperURL)
		if err != nil {
			return err
		}
		conn, err := pgx.Connect(ctx, url)
		if err != nil {
			return err
		}
		defer conn.Close(ctx)
		if err := dbadmin.Bootstrap(ctx, conn); err != nil {
			return err
		}
		for role, env := range map[string]string{dbadmin.RoleApp: envAppPWFile, dbadmin.RoleMigrator: envMigratorPWFile, dbadmin.RoleWorker: envWorkerPWFile} {
			path := getenv(env)
			if path == "" {
				continue
			}
			pw, err := readSecretFile(path)
			if err != nil {
				return err
			}
			if err := dbadmin.SetPassword(ctx, conn, role, pw); err != nil {
				return err
			}
		}
		fmt.Fprintln(stdout, "Bootstrap abgeschlossen.")
		return nil
	case "migrate":
		url, err := need(envMigratorURL)
		if err != nil {
			return err
		}
		logger := slog.New(slog.NewTextHandler(stdout, nil))
		if err := dbadmin.Migrate(ctx, url, logger); err != nil {
			return err
		}
		v, err := dbadmin.CurrentVersion(ctx, url)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Schema auf Version %d.\n", v)
		return nil
	case "check":
		return withMigrator(ctx, need, func(conn *pgx.Conn) error {
			viol, err := schemacheck.Check(ctx, conn)
			if err != nil {
				return err
			}
			for _, v := range viol {
				fmt.Fprintln(stdout, v)
			}
			if len(viol) > 0 {
				return fmt.Errorf("%d Regelverstöße", len(viol))
			}
			fmt.Fprintln(stdout, "Schema regelkonform.")
			return nil
		})
	case "ctx-key":
		return runCtxKey(ctx, args[1:], stdout, stderr, need, usage)
	default:
		fmt.Fprint(stderr, usage)
		return errUsage
	}
}

func runCtxKey(ctx context.Context, args []string, stdout, stderr io.Writer, need func(string) (string, error), usage string) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return errUsage
	}
	fs := flag.NewFlagSet("ctx-key "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	id := fs.String("id", "", "Schlüssel-ID (A-Z, a-z, 0-9, _ und -, höchstens 32 Zeichen)")
	out := fs.String("out", "", "Pfad der neuen Schlüsseldatei")
	if err := fs.Parse(args[1:]); err != nil {
		return errUsage
	}
	switch args[0] {
	case "list":
		return withMigrator(ctx, need, func(conn *pgx.Conn) error {
			ids, err := dbadmin.KeyIDs(ctx, conn)
			if err != nil {
				return err
			}
			fmt.Fprintln(stdout, strings.Join(ids, "\n"))
			return nil
		})
	case "add":
		if *id == "" || *out == "" {
			return errors.New("ctx-key add braucht -id und -out")
		}
		k, err := tenantctx.GenerateKey(*id)
		if err != nil {
			return err
		}
		// Erst die Datei (scheitert, wenn sie existiert), dann die Datenbank.
		if err := tenantctx.WriteKeyFile(*out, k); err != nil {
			return err
		}
		return withMigrator(ctx, need, func(conn *pgx.Conn) error {
			if err := dbadmin.AddKey(ctx, conn, k); err != nil {
				_ = os.Remove(*out) // #nosec G703 -- Pfad vom Betreiber auf der Kommandozeile, gerade selbst angelegt
				return err
			}
			fmt.Fprintf(stdout, "Schlüssel %q angelegt und nach %s geschrieben.\n", *id, *out)
			return nil
		})
	case "retire":
		if *id == "" {
			return errors.New("ctx-key retire braucht -id")
		}
		return withMigrator(ctx, need, func(conn *pgx.Conn) error {
			if err := dbadmin.RetireKey(ctx, conn, *id); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Schlüssel %q gelöscht.\n", *id)
			return nil
		})
	default:
		fmt.Fprint(stderr, usage)
		return errUsage
	}
}

func withMigrator(ctx context.Context, need func(string) (string, error), fn func(*pgx.Conn) error) error {
	url, err := need(envMigratorURL)
	if err != nil {
		return err
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	return fn(conn)
}

func readSecretFile(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%s ist für andere lesbar (Rechte %v)", path, fi.Mode().Perm())
	}
	b, err := os.ReadFile(path) // #nosec G304 -- Pfad aus der Betreiberkonfiguration
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}
