package config

import (
	"log/slog"
	"reflect"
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
	if !reflect.DeepEqual(cfg, Defaults) {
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

func TestLoadAuthSettings(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"DAEMONICA_PUBLIC_ORIGIN":   "https://RMM.example.com:8443/",
		"DAEMONICA_TRUSTED_PROXIES": "10.0.0.0/8, 192.168.1.7/32 ,fd00::/8",
		"DAEMONICA_SETUP_CODE_FILE": "/var/lib/daemonica/setup-code",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicOrigin != "https://rmm.example.com:8443" || len(cfg.TrustedProxies) != 3 || cfg.SetupCodeFile == "" {
		t.Fatalf("%+v", cfg)
	}
	for _, bad := range []map[string]string{
		{"DAEMONICA_PUBLIC_ORIGIN": "http://rmm.example.com"},
		{"DAEMONICA_PUBLIC_ORIGIN": "https://rmm.example.com/app"},
		{"DAEMONICA_PUBLIC_ORIGIN": "https://user@rmm.example.com"},
		{"DAEMONICA_PUBLIC_ORIGIN": "rmm.example.com"},
		{"DAEMONICA_TRUSTED_PROXIES": "10.0.0.1"},
		{"DAEMONICA_TRUSTED_PROXIES": "10.0.0.0/8,,"},
	} {
		if _, err := Load(env(bad)); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestLoadSecretKeys(t *testing.T) {
	cfg, err := Load(env(map[string]string{EnvSecretKeys: "k2=/run/secrets/k2.key, k1=/run/secrets/../secrets/k1.key"}))
	if err != nil {
		t.Fatal(err)
	}
	want := []SecretKey{{ID: "k2", Path: "/run/secrets/k2.key"}, {ID: "k1", Path: "/run/secrets/k1.key"}}
	if !reflect.DeepEqual(cfg.SecretKeys, want) {
		t.Fatalf("got %+v", cfg.SecretKeys)
	}
	for _, bad := range []string{"k1", "K1=/a", "k1=relative.key", "k1=/a,k1=/b", "=/a", "k_1=/a"} {
		if _, err := Load(env(map[string]string{EnvSecretKeys: bad})); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
