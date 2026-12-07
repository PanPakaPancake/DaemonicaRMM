// Package httpapi stellt den HTTP-Router des Servers bereit.
//
// Querschnitts-Middlewares (Request-ID, Logging, Panic-Schutz,
// Sicherheits-Header, Größenlimit), der Health-Endpunkt und die REST-API unter
// /api/v1. Die API-Routen und -Typen werden aus api/openapi.yaml erzeugt
// (Paket apigen); jede Anfrage wird vor dem Handler gegen den Vertrag geprüft.
package httpapi

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/api"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/api/apigen"
)

// MaxRequestBody ist die Standardobergrenze für Anfragekörper. Endpunkte, die
// mehr brauchen (z. B. Uploads), setzen später ein eigenes Limit.
const MaxRequestBody = 1 << 20 // 1 MiB

// APIPrefix ist der Basis-Pfad der REST-API (Hauptversion 1).
const APIPrefix = "/api/v1"

// Grenzen der IP-basierten Ratenbegrenzung für Anmeldung, Einrichtung und
// Passwortänderung (D-12): 10 Versuche je Minute und IP.
const (
	authRatePerMinute = 10
	authRateBurst     = 10
	authRateMaxIPs    = 100_000
)

// NewRouter baut den Router mit allen Basis-Middlewares und der REST-API.
func NewRouter(logger *slog.Logger, opts Options) (http.Handler, error) {
	return newMux(logger, opts)
}

// newMux liefert den konkreten Router, damit Tests eigene Routen über
// denselben Middleware-Stack einhängen können.
func newMux(logger *slog.Logger, opts Options) (*chi.Mux, error) {
	spec, err := apigen.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("api-vertrag laden: %w", err)
	}
	validate, err := requestValidator(spec, APIPrefix)
	if err != nil {
		return nil, err
	}

	r := chi.NewRouter()

	// Reihenfolge: Request-ID zuerst (für Logs), dann Logging, dann der
	// Panic-Schutz, damit auch abgefangene Panics geloggt werden.
	r.Use(requestID)
	r.Use(accessLog(logger))
	r.Use(recoverer(logger))
	r.Use(securityHeaders)
	r.Use(limitBody(MaxRequestBody))

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, r, http.StatusNotFound, CodeNotFound, "Nicht gefunden")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, r, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "Methode nicht erlaubt")
	})

	// Health-Endpunkt für Container und Reverse Proxy. Gibt bewusst keine
	// Versions- oder Systeminformationen preis.
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	authLimit := rateLimit(newIPLimiter(authRatePerMinute, authRateBurst, authRateMaxIPs), opts.TrustedProxies)
	r.Route(APIPrefix, func(sub chi.Router) {
		// Reihenfolge: CSRF-Schutz, Ratenbegrenzung der Anmeldewege,
		// Sitzung laden, dann Vertragsprüfung inkl. Anmeldepflicht.
		sub.Use(sameOrigin(opts.PublicOrigin))
		sub.Use(func(next http.Handler) http.Handler {
			limited := authLimit(next)
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && rateLimitedPaths[strings.TrimPrefix(r.URL.Path, APIPrefix)] {
					limited.ServeHTTP(w, r)
					return
				}
				next.ServeHTTP(w, r)
			})
		})
		sub.Use(loadSession(opts.Identity, logger))
		sub.Use(validate)
		strict := apigen.NewStrictHandlerWithOptions(api.New(opts.Identity),
			[]apigen.StrictMiddlewareFunc{requireCompleteSession}, apigen.StrictHTTPServerOptions{
				RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, _ error) {
					writeProblem(w, r, http.StatusBadRequest, CodeInvalidRequest, "Ungültige Anfrage")
				},
				ResponseErrorHandlerFunc: problemFromError(logger),
			})
		apigen.HandlerWithOptions(strict, apigen.ChiServerOptions{
			BaseRouter: sub,
			ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, _ error) {
				writeProblem(w, r, http.StatusBadRequest, CodeInvalidRequest, "Ungültige Anfrage")
			},
		})
	})

	return r, nil
}

// rateLimitedPaths sind die Anmeldewege mit IP-Begrenzung.
var rateLimitedPaths = map[string]bool{
	"/auth/login":    true,
	"/auth/setup":    true,
	"/auth/password": true,
	// MFA-Codes: zusätzlich zur Sperre nach Fehlversuchen (D-12).
	"/auth/mfa/verify":       true,
	"/auth/mfa/totp/confirm": true,
}

// internalError loggt den Fehler serverseitig und antwortet ohne Details.
func internalError(logger *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		logger.LogAttrs(r.Context(), slog.LevelError, "handler_error",
			slog.String("request_id", RequestIDFrom(r.Context())),
			slog.String("route", routePattern(r)),
			slog.String("error", err.Error()),
		)
		writeProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler")
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
