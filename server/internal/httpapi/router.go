// Package httpapi stellt den HTTP-Router des Servers bereit.
//
// Phase 1 / M1: nur Grundgerüst mit Health-Endpunkt und den Querschnitts-
// Middlewares (Request-ID, Logging, Panic-Schutz, Sicherheits-Header,
// Größenlimit). Fachliche Endpunkte folgen ab M3 aus dem OpenAPI-Vertrag.
package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// MaxRequestBody ist die Standardobergrenze für Anfragekörper. Endpunkte, die
// mehr brauchen (z. B. Uploads), setzen später ein eigenes Limit.
const MaxRequestBody = 1 << 20 // 1 MiB

// NewRouter baut den Router mit allen Basis-Middlewares.
func NewRouter(logger *slog.Logger) http.Handler {
	return newMux(logger)
}

// newMux liefert den konkreten Router, damit Tests eigene Routen über
// denselben Middleware-Stack einhängen können.
func newMux(logger *slog.Logger) *chi.Mux {
	r := chi.NewRouter()

	// Reihenfolge: Request-ID zuerst (für Logs), dann Logging, dann der
	// Panic-Schutz, damit auch abgefangene Panics geloggt werden.
	r.Use(requestID)
	r.Use(accessLog(logger))
	r.Use(recoverer(logger))
	r.Use(securityHeaders)
	r.Use(limitBody(MaxRequestBody))

	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeProblem(w, http.StatusNotFound, "Nicht gefunden")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		writeProblem(w, http.StatusMethodNotAllowed, "Methode nicht erlaubt")
	})

	// Health-Endpunkt für Container und Reverse Proxy. Gibt bewusst keine
	// Versions- oder Systeminformationen preis.
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	return r
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeProblem schreibt eine minimale Fehlerantwort im Format von RFC 9457.
// Das vollständige Fehlermodell wird in M3 im OpenAPI-Vertrag festgelegt.
func writeProblem(w http.ResponseWriter, status int, title string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   "about:blank",
		"title":  title,
		"status": status,
	})
}
