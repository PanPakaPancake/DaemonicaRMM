package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbadmin"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/jobs"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/outbox"
)

// Konfiguration der Hintergrundverarbeitung. Passwort und Schlüssel kommen nur
// aus Dateien, nie aus Umgebungsvariablen oder Argumenten.
const (
	envWorkerURL  = "DAEMONICA_DB_WORKER_URL" // ohne Passwort, z. B. postgres://daemonica_worker@db:5432/daemonica
	envCtxKeyFile = "DAEMONICA_CTX_KEY_FILE"  // Schlüsseldatei des Tenant-Kontexts (0600)
)

// schedulerInterval: wie oft fällige Wartungsaufgaben geprüft werden.
const schedulerInterval = 10 * time.Second

// runWorker startet Job-Worker, Outbox-Relay und Wartungsplan, bis ctx endet.
// Fachmodule registrieren ihre Job-Handler und Event-Empfänger ab den
// folgenden Meilensteinen; bis dahin laufen nur die Wartungsaufgaben.
func runWorker(ctx context.Context, getenv func(string) string, logger *slog.Logger) error {
	pool, signer, err := openWorkerDB(ctx, getenv)
	if err != nil {
		return err
	}
	defer pool.Close()

	worker := jobs.NewWorker(pool, signer, logger, jobs.WorkerConfig{})
	relay, err := outbox.NewRelay(pool, signer, logger, outbox.RelayConfig{})
	if err != nil {
		return err
	}
	sched := jobs.NewScheduler(pool, logger, jobs.MaintenanceTasks(logger))

	logger.Info("worker_start")
	var wg sync.WaitGroup
	for _, run := range []func(context.Context) error{
		worker.Run,
		relay.Run,
		func(ctx context.Context) error { return sched.Run(ctx, schedulerInterval) },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := run(ctx); err != nil {
				logger.Error("worker_component_failed", slog.String("error", err.Error()))
			}
		}()
	}
	wg.Wait()
	logger.Info("worker_stop")
	return nil
}

func openWorkerDB(ctx context.Context, getenv func(string) string) (*pgxpool.Pool, *tenantctx.Signer, error) {
	return openRuntimeDB(ctx, getenv, envWorkerURL, envWorkerPWFile, dbadmin.RoleWorker)
}

// openRuntimeDB verbindet als Laufzeitrolle (daemonica_app oder
// daemonica_worker). Das Passwort kommt nur aus einer Datei; eine URL mit
// Passwort wird abgewiesen. Danach wird die Rolle geprüft.
func openRuntimeDB(ctx context.Context, getenv func(string) string, urlEnv, pwEnv, role string) (*pgxpool.Pool, *tenantctx.Signer, error) {
	raw := getenv(urlEnv)
	if raw == "" {
		return nil, nil, fmt.Errorf("%s ist nicht gesetzt", urlEnv)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: ungültige URL", urlEnv)
	}
	if _, has := u.User.Password(); has || u.Query().Has("password") {
		return nil, nil, fmt.Errorf("%s darf kein Passwort enthalten; Passwort über %s angeben", urlEnv, pwEnv)
	}
	pwFile, keyFile := getenv(pwEnv), getenv(envCtxKeyFile)
	if pwFile == "" || keyFile == "" {
		return nil, nil, fmt.Errorf("%s und %s müssen gesetzt sein", pwEnv, envCtxKeyFile)
	}
	pw, err := readSecretFile(pwFile)
	if err != nil {
		return nil, nil, err
	}
	key, err := tenantctx.LoadKeyFile(keyFile)
	if err != nil {
		return nil, nil, err
	}
	signer, err := tenantctx.NewSigner(key)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := pgxpool.ParseConfig(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", urlEnv, err)
	}
	cfg.ConnConfig.Password = pw
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	if err := checkRuntimeRole(ctx, pool, role); err != nil {
		pool.Close()
		return nil, nil, err
	}
	return pool, signer, nil
}

// checkRuntimeRole verweigert den Start mit einer anderen oder zu mächtigen
// Rolle (z. B. Superuser): RLS würde dann nicht greifen.
func checkRuntimeRole(ctx context.Context, pool *pgxpool.Pool, role string) error {
	var user string
	var super, bypass bool
	err := pool.QueryRow(ctx, `SELECT current_user::text, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&user, &super, &bypass)
	if err != nil {
		return fmt.Errorf("datenbank: %w", err)
	}
	if user != role || super || bypass {
		return errors.New("die Verbindung muss als " + role + " ohne Superuser- oder BYPASSRLS-Recht erfolgen")
	}
	return nil
}
