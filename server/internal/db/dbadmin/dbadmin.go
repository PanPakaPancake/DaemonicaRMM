// Package dbadmin enthält die Verwaltungsschritte für die Datenbank:
// Bootstrap (Superuser), Migrationen und HMAC-Schlüssel (Migrator). Nichts
// davon läuft beim normalen Start der Anwendung (CLAUDE.md Abschnitt 2).
package dbadmin

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/migrations"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
)

//go:embed bootstrap.sql
var bootstrapSQL string

// Rollennamen (siehe bootstrap.sql).
const (
	RoleOwner    = "daemonica_owner"
	RoleCtx      = "daemonica_ctx"
	RoleSystem   = "daemonica_system"
	RoleMigrator = "daemonica_migrator"
	RoleApp      = "daemonica_app"
	RoleWorker   = "daemonica_worker"
)

// VersionTable ist die Goose-Versionstabelle.
const VersionTable = "meta.goose_db_version"

// Bootstrap legt Rollen, Grundrechte und Erweiterungen an. conn muss eine
// Superuser-Verbindung zur Zieldatenbank sein. Idempotent.
func Bootstrap(ctx context.Context, conn *pgx.Conn) error {
	// Mehrere Anweisungen: einfaches Protokoll, keine Parameter.
	_, err := conn.PgConn().Exec(ctx, bootstrapSQL).ReadAll()
	if err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}
	return nil
}

// SetPassword setzt das Passwort einer Login-Rolle. Übertragen wird nur ein
// SCRAM-SHA-256-Verifier, nie das Klartextpasswort; es landet damit auch bei
// aktiviertem Statement-Logging nicht im PostgreSQL-Log.
func SetPassword(ctx context.Context, conn *pgx.Conn, role, password string) error {
	if role != RoleApp && role != RoleMigrator && role != RoleWorker {
		return fmt.Errorf("SetPassword: Rolle %q hat kein Login", role)
	}
	if len(password) < 16 {
		return errors.New("SetPassword: Passwort muss mindestens 16 Zeichen lang sein")
	}
	v, err := scramVerifier(password)
	if err != nil {
		return err
	}
	// Der Verifier enthält nur [A-Za-z0-9+/=:$-]; Rollenname ist eine Konstante.
	_, err = conn.Exec(ctx, fmt.Sprintf("ALTER ROLE %s PASSWORD '%s'", pgx.Identifier{role}.Sanitize(), v))
	return err
}

// scramVerifier berechnet einen SCRAM-SHA-256-Verifier nach RFC 5803 im
// Format, das PostgreSQL in pg_authid speichert.
func scramVerifier(password string) (string, error) {
	const iterations = 4096
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", err
	}
	mac := func(key []byte, msg string) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(msg))
		return m.Sum(nil)
	}
	clientKey := mac(salted, "Client Key")
	storedKey := sha256.Sum256(clientKey)
	serverKey := mac(salted, "Server Key")
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", iterations, b64(salt), b64(storedKey[:]), b64(serverKey)), nil
}

// Migrate führt alle ausstehenden Migrationen aus. connString muss für die
// Rolle daemonica_migrator gelten. Ein Advisory Lock verhindert parallele Läufe.
func Migrate(ctx context.Context, connString string, logger *slog.Logger) error {
	return MigrateTo(ctx, connString, 0, logger)
}

// MigrateTo migriert bis einschließlich version (0 = alle). Für Upgrade-Tests.
func MigrateTo(ctx context.Context, connString string, version int64, logger *slog.Logger) error {
	cfg, err := pgx.ParseConfig(connString)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	return migrateDB(ctx, db, version, logger)
}

// CurrentVersion liefert die aktuelle Schemaversion.
func CurrentVersion(ctx context.Context, connString string) (int64, error) {
	cfg, err := pgx.ParseConfig(connString)
	if err != nil {
		return 0, err
	}
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	p, err := newProvider(db, nil)
	if err != nil {
		return 0, err
	}
	return p.GetDBVersion(ctx)
}

func newProvider(db *sql.DB, logger *slog.Logger) (*goose.Provider, error) {
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, err
	}
	opts := []goose.ProviderOption{
		goose.WithTableName(VersionTable),
		goose.WithSessionLocker(locker),
		goose.WithDisableGlobalRegistry(true),
	}
	if logger != nil {
		opts = append(opts, goose.WithSlog(logger))
	}
	return goose.NewProvider(goose.DialectPostgres, db, migrations.FS, opts...)
}

func migrateDB(ctx context.Context, db *sql.DB, version int64, logger *slog.Logger) error {
	p, err := newProvider(db, logger)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if version > 0 {
		_, err = p.UpTo(ctx, version)
	} else {
		_, err = p.Up(ctx)
	}
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// AddKey legt einen HMAC-Schlüssel in ctx.hmac_keys an (Schritt 1 der
// Rotation). conn muss als daemonica_migrator verbunden sein.
func AddKey(ctx context.Context, conn *pgx.Conn, k tenantctx.Key) error {
	if err := k.Validate(); err != nil {
		return err
	}
	return asCtxRole(ctx, conn, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO ctx.hmac_keys (key_id, secret) VALUES ($1, $2)", k.ID, k.Secret)
		return err
	})
}

// RetireKey löscht einen HMAC-Schlüssel (letzter Schritt der Rotation).
// Danach werden alle damit signierten Kontexte abgelehnt. Der letzte
// verbleibende Schlüssel kann nicht gelöscht werden.
func RetireKey(ctx context.Context, conn *pgx.Conn, keyID string) error {
	return asCtxRole(ctx, conn, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM ctx.hmac_keys").Scan(&n); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM ctx.hmac_keys WHERE key_id = $1", keyID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("RetireKey: Schlüssel %q nicht gefunden", keyID)
		}
		if n <= 1 {
			return errors.New("RetireKey: der letzte Schlüssel kann nicht gelöscht werden")
		}
		return nil
	})
}

// KeyIDs listet die vorhandenen Schlüssel-IDs (ohne Geheimnisse).
func KeyIDs(ctx context.Context, conn *pgx.Conn) ([]string, error) {
	var ids []string
	err := asCtxRole(ctx, conn, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT key_id FROM ctx.hmac_keys ORDER BY created_at, key_id")
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return ids, err
}

func asCtxRole(ctx context.Context, conn *pgx.Conn, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+RoleCtx); err != nil {
			return err
		}
		return fn(tx)
	})
}
