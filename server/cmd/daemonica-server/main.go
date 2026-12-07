// Command daemonica-server startet den DaemonicaRMM-Server.
//
// Unterbefehle: serve (HTTP-API, Standard; verbindet als daemonica_app),
// worker (Hintergrundjobs, Outbox, Wartung; ab M4), db (Verwaltung) und
// secrets (Schlüsseldateien für verschlüsselte Geheimnisse; ab M5).
// Fachmodule folgen in den nächsten Meilensteinen (docs/product/PHASE1_PLAN.md).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/config"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/httpapi"
)

var errUsage = errors.New("ungültiger Aufruf")

func main() {
	var err error
	switch {
	case len(os.Args) > 1 && os.Args[1] == "db":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err = runDB(ctx, os.Args[2:], os.Stdout, os.Stderr, os.Getenv)
		stop()
	case len(os.Args) > 1 && os.Args[1] == "worker":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err = startWorker(ctx)
		stop()
	case len(os.Args) > 1 && os.Args[1] == "secrets":
		err = runSecrets(os.Args[2:], os.Stdout, os.Stderr)
	case len(os.Args) > 1 && os.Args[1] != "serve":
		fmt.Fprintln(os.Stderr, "Aufruf: daemonica-server [serve | worker | db ... | secrets ...]")
		err = errUsage
	default:
		err = serve()
	}
	if errors.Is(err, errUsage) {
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "daemonica-server:", err)
		os.Exit(1)
	}
}

func startWorker(ctx context.Context) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("konfiguration: %w", err)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	return runWorker(ctx, os.Getenv, logger)
}

func serve() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("konfiguration: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	keys, err := loadKeyring(cfg.SecretKeys)
	if err != nil {
		return err
	}
	ident, closeDB, err := openIdentity(ctx, os.Getenv, keys, logger)
	if err != nil {
		return fmt.Errorf("datenbank: %w", err)
	}
	defer closeDB()
	go runSetupCodes(ctx, ident, cfg.SetupCodeFile, logger)

	handler, err := httpapi.NewRouter(logger, httpapi.Options{
		Identity: ident, PublicOrigin: cfg.PublicOrigin, TrustedProxies: cfg.TrustedProxies,
	})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("server_start", slog.String("addr", cfg.HTTPAddr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	logger.Info("server_stop")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("herunterfahren: %w", err)
	}
	return <-errCh
}
