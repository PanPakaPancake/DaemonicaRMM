package config

import (
	"log/slog"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg != Defaults {
		t.Fatalf("got %+v, want defaults %+v", cfg, Defaults)
	}
	if cfg.HTTPAddr != "127.0.0.1:8080" {
		t.Fatalf("Standardadresse muss lokal sein, ist %q", cfg.HTTPAddr)
	}
}

func TestLoadValid(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		envHTTPAddr:        "0.0.0.0:9000",
		envLogLevel:        "debug",
		envShutdownTimeout: "30s",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPAddr != "0.0.0.0:9000" || cfg.LogLevel != slog.LevelDebug || cfg.ShutdownTimeout != 30*time.Second {
		t.Fatalf("unerwartete Konfiguration: %+v", cfg)
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	cases := map[string]map[string]string{
		"Adresse ohne Port":    {envHTTPAddr: "localhost"},
		"Port zu groß":         {envHTTPAddr: ":70000"},
		"Port nicht numerisch": {envHTTPAddr: ":http"},
		"Log-Stufe":            {envLogLevel: "laut"},
		"Dauer kaputt":         {envShutdownTimeout: "bald"},
		"Dauer zu kurz":        {envShutdownTimeout: "10ms"},
		"Dauer zu lang":        {envShutdownTimeout: "1h"},
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(env(m)); err == nil {
				t.Fatal("ungültiger Wert wurde akzeptiert")
			}
		})
	}
}
