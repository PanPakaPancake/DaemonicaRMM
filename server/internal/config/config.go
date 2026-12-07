// Package config lädt die Serverkonfiguration aus Umgebungsvariablen.
//
// Geheimnisse werden hier bewusst nicht geladen; dafür gibt es in späteren
// Meilensteinen einen eigenen Weg (Dateien mit restriktiven Rechten).
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config enthält alle Einstellungen, die der Server beim Start braucht.
type Config struct {
	// HTTPAddr ist die Adresse, auf der die HTTP-API lauscht (host:port).
	HTTPAddr string
	// LogLevel steuert die Ausführlichkeit der Logs.
	LogLevel slog.Level
	// ShutdownTimeout begrenzt, wie lange laufende Anfragen beim Beenden
	// noch abgeschlossen werden dürfen.
	ShutdownTimeout time.Duration
	// PublicOrigin ist die Herkunft der Weboberfläche (https://host[:port])
	// für die CSRF-Prüfung. Leer: Vergleich mit dem Host der Anfrage.
	PublicOrigin string
	// TrustedProxies sind Netze, deren X-Forwarded-For ausgewertet wird.
	TrustedProxies []netip.Prefix
	// SetupCodeFile: Datei für den Einrichtungscode (D-06), zusätzlich zum
	// Log. Leer: nur Log.
	SetupCodeFile string
	// SecretKeys sind die Schlüsseldateien für verschlüsselt gespeicherte
	// Geheimnisse (z. B. TOTP). Der erste Eintrag verschlüsselt, alle
	// entschlüsseln (Schlüsselwechsel). Für `serve` Pflicht.
	SecretKeys []SecretKey
}

// SecretKey ist eine Schlüsseldatei mit ihrer ID.
type SecretKey struct {
	ID   string
	Path string
}

// Defaults sind sichere Standardwerte. Die API lauscht standardmäßig nur
// lokal; erreichbar von außen wird sie erst über den Reverse Proxy.
var Defaults = Config{
	HTTPAddr:        "127.0.0.1:8080",
	LogLevel:        slog.LevelInfo,
	ShutdownTimeout: 15 * time.Second,
}

const (
	envHTTPAddr        = "DAEMONICA_HTTP_ADDR"
	envLogLevel        = "DAEMONICA_LOG_LEVEL"
	envShutdownTimeout = "DAEMONICA_SHUTDOWN_TIMEOUT"
	envPublicOrigin    = "DAEMONICA_PUBLIC_ORIGIN"
	envTrustedProxies  = "DAEMONICA_TRUSTED_PROXIES"
	envSetupCodeFile   = "DAEMONICA_SETUP_CODE_FILE"
	// EnvSecretKeys: "k2=/run/secrets/k2.key,k1=/run/secrets/k1.key".
	EnvSecretKeys = "DAEMONICA_SECRETS_KEYS"
)

var secretKeyIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Load liest die Konfiguration über getenv (in Tests ersetzbar) und prüft sie.
// Ungültige Werte führen zu einem Fehler statt zu einem stillen Fallback.
func Load(getenv func(string) string) (Config, error) {
	cfg := Defaults
	var errs []error

	if v := strings.TrimSpace(getenv(envHTTPAddr)); v != "" {
		if _, port, err := net.SplitHostPort(v); err != nil {
			errs = append(errs, fmt.Errorf("%s: ungültige Adresse %q: %w", envHTTPAddr, v, err))
		} else if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
			errs = append(errs, fmt.Errorf("%s: ungültiger Port %q", envHTTPAddr, port))
		} else {
			cfg.HTTPAddr = v
		}
	}

	if v := strings.TrimSpace(getenv(envLogLevel)); v != "" {
		var lvl slog.Level
		if err := lvl.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("%s: unbekannte Stufe %q", envLogLevel, v))
		} else {
			cfg.LogLevel = lvl
		}
	}

	if v := strings.TrimSpace(getenv(envShutdownTimeout)); v != "" {
		d, err := time.ParseDuration(v)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("%s: ungültige Dauer %q", envShutdownTimeout, v))
		case d < time.Second || d > 5*time.Minute:
			errs = append(errs, fmt.Errorf("%s: %s liegt außerhalb von 1s bis 5m", envShutdownTimeout, d))
		default:
			cfg.ShutdownTimeout = d
		}
	}

	if v := strings.TrimSpace(getenv(envPublicOrigin)); v != "" {
		u, err := url.Parse(v)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			errs = append(errs, fmt.Errorf("%s: erwartet https://host[:port] ohne Pfad, erhalten %q", envPublicOrigin, v))
		} else {
			cfg.PublicOrigin = "https://" + strings.ToLower(u.Host)
		}
	}

	if v := strings.TrimSpace(getenv(envTrustedProxies)); v != "" {
		for _, part := range strings.Split(v, ",") {
			p, err := netip.ParsePrefix(strings.TrimSpace(part))
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: ungültiges Netz %q (CIDR erwartet)", envTrustedProxies, strings.TrimSpace(part)))
				continue
			}
			cfg.TrustedProxies = append(cfg.TrustedProxies, p.Masked())
		}
	}

	cfg.SetupCodeFile = strings.TrimSpace(getenv(envSetupCodeFile))

	if v := strings.TrimSpace(getenv(EnvSecretKeys)); v != "" {
		seen := map[string]bool{}
		for _, part := range strings.Split(v, ",") {
			id, path, ok := strings.Cut(strings.TrimSpace(part), "=")
			switch {
			case !ok || !secretKeyIDRe.MatchString(id):
				errs = append(errs, fmt.Errorf("%s: erwartet id=/pfad, ID aus a-z, 0-9 und -", EnvSecretKeys))
			case !filepath.IsAbs(path):
				errs = append(errs, fmt.Errorf("%s: Pfad für %q muss absolut sein", EnvSecretKeys, id))
			case seen[id]:
				errs = append(errs, fmt.Errorf("%s: ID %q doppelt", EnvSecretKeys, id))
			default:
				seen[id] = true
				cfg.SecretKeys = append(cfg.SecretKeys, SecretKey{ID: id, Path: filepath.Clean(path)})
			}
		}
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}
