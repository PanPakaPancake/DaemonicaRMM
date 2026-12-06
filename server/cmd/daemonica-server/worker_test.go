package main

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
)

// workerEnv liefert eine Umgebung für runWorker: URL ohne Passwort,
// Passwort- und Schlüsseldatei mit Rechten 0600.
func workerEnv(t *testing.T, e *dbtest.Env, roleURL string) map[string]string {
	t.Helper()
	u, err := url.Parse(roleURL)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	u.User = url.User(u.User.Username())
	dir := t.TempDir()
	pwFile := filepath.Join(dir, "pw")
	if err := os.WriteFile(pwFile, []byte(pw+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "ctx.key")
	if err := tenantctx.WriteKeyFile(keyFile, e.Key); err != nil {
		t.Fatal(err)
	}
	return map[string]string{envWorkerURL: u.String(), envWorkerPWFile: pwFile, envCtxKeyFile: keyFile}
}

func TestWorkerRunsMaintenance(t *testing.T) {
	e := dbtest.New(t)
	env := workerEnv(t, e, e.WorkerURL)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runWorker(ctx, func(k string) string { return env[k] }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()

	deadline := time.Now().Add(10 * time.Second)
	for {
		var n int
		if err := e.Super.QueryRow(context.Background(), "SELECT count(*) FROM jobs.schedules WHERE last_run_at IS NOT NULL").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("nur %d Wartungsaufgaben gelaufen", n)
		}
		time.Sleep(100 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestWorkerRefusesUnsafeConfiguration(t *testing.T) {
	e := dbtest.New(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	run := func(env map[string]string) error {
		return runWorker(context.Background(), func(k string) string { return env[k] }, logger)
	}
	good := workerEnv(t, e, e.WorkerURL)
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range good {
			m[a] = b
		}
		m[k] = v
		return m
	}
	cases := map[string]struct {
		env  map[string]string
		want string
	}{
		"Passwort in der URL":    {with(envWorkerURL, e.WorkerURL), "kein Passwort"},
		"ohne Schlüsseldatei":    {with(envCtxKeyFile, ""), "müssen gesetzt sein"},
		"App-Rolle statt Worker": {workerEnv(t, e, e.AppURL), "daemonica_worker"},
		"Superuser":              {workerEnv(t, e, e.SuperURL), "daemonica_worker"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := run(c.env)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Fehler mit %q erwartet, bekam %v", c.want, err)
			}
		})
	}
	// Passwortdatei, die andere lesen können, wird abgewiesen.
	if err := os.Chmod(good[envWorkerPWFile], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(good); err == nil || !strings.Contains(err.Error(), "lesbar") {
		t.Fatalf("lesbare Passwortdatei akzeptiert: %v", err)
	}
}
