package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/password"
)

func TestOpenIdentityRequiresAppRole(t *testing.T) {
	e := dbtest.New(t)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	ok := workerEnv(t, e, e.AppURL)
	env := map[string]string{envAppURL: ok[envWorkerURL], envAppPWFile: ok[envWorkerPWFile], envCtxKeyFile: ok[envCtxKeyFile]}
	ident, closeDB, err := openIdentity(t.Context(), func(k string) string { return env[k] }, testKeyring(t), quiet)
	if err != nil || ident == nil {
		t.Fatalf("app role: %v", err)
	}
	closeDB()

	// Ohne Schlüssel startet die API nicht.
	if _, _, err := openIdentity(t.Context(), func(k string) string { return env[k] }, nil, quiet); err == nil {
		t.Fatal("started without secrets keyring")
	}

	// Falsche Rolle (Worker) und Passwort in der URL werden abgewiesen.
	w := workerEnv(t, e, e.WorkerURL)
	wrong := map[string]string{envAppURL: w[envWorkerURL], envAppPWFile: w[envWorkerPWFile], envCtxKeyFile: w[envCtxKeyFile]}
	if _, _, err := openIdentity(t.Context(), func(k string) string { return wrong[k] }, testKeyring(t), quiet); err == nil {
		t.Fatal("worker role accepted for API")
	}
	withPW := map[string]string{envAppURL: e.AppURL, envAppPWFile: env[envAppPWFile], envCtxKeyFile: env[envCtxKeyFile]}
	if _, _, err := openIdentity(t.Context(), func(k string) string { return withPW[k] }, testKeyring(t), quiet); err == nil || !strings.Contains(err.Error(), "kein Passwort") {
		t.Fatalf("password in URL: %v", err)
	}
}

func TestSetupCodeLoggedAndFileRemoved(t *testing.T) {
	e := dbtest.New(t)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	cfg := identity.DefaultConfig
	cfg.Hash = password.Params{MemoryKiB: 64, Time: 1, Threads: 1}
	ident := identity.New(e.App, e.Signer, logger, cfg)
	file := filepath.Join(t.TempDir(), "setup-code")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { runSetupCodes(ctx, ident, file, logger); close(done) }()

	var code string
	deadline := time.Now().Add(5 * time.Second)
	for code == "" {
		if b, err := os.ReadFile(file); err == nil {
			code = strings.TrimSpace(string(b))
		}
		if time.Now().After(deadline) {
			t.Fatal("no setup code file")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v", fi.Mode().Perm())
	}
	if !strings.Contains(logBuf.String(), code) {
		t.Fatal("code not in log (D-06)")
	}
	if _, err := ident.CompleteSetup(t.Context(), identity.SetupInput{
		Code: code, MSPName: "M", Login: "admin", DisplayName: "E", Password: "Pferdestall Kerze Fahrrad Wolke 7",
	}, identity.Meta{}); err != nil {
		t.Fatal(err)
	}
	cancel()
	<-done
	// Beim nächsten Start: Einrichtung geschlossen, Datei wird entfernt.
	if err := writeSetupFile(file, "alt"); err != nil {
		t.Fatal(err)
	}
	runSetupCodes(t.Context(), ident, file, logger)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("file not removed: %v", err)
	}
}
