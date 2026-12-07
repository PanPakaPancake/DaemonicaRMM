package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/getkin/kin-openapi/openapi3filter"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/api"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/api/apigen"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity"
)

// Weitere Fehlercodes der Anmeldeschicht.
const (
	CodeCrossSite   = "cross_site_request"
	CodeRateLimited = "rate_limited"
	CodeMFARequired = api.CodeMFARequired
)

// Options konfiguriert die Anmeldeschicht des Routers.
type Options struct {
	// Identity ist der Anmelde-Service; nil bedeutet: jede Operation mit
	// Anmeldepflicht wird abgewiesen (fail closed).
	Identity *identity.Service
	// PublicOrigin ist die Herkunft der Weboberfläche, z. B.
	// "https://rmm.example.com". Leer: Vergleich mit dem Host der Anfrage.
	PublicOrigin string
	// TrustedProxies: Nur von diesen Adressen wird X-Forwarded-For
	// ausgewertet (für die Client-IP der Ratenbegrenzung).
	TrustedProxies []netip.Prefix
}

// unsafeMethod: Methoden, die etwas verändern und daher gegen CSRF
// geschützt werden.
func unsafeMethod(m string) bool {
	return m != http.MethodGet && m != http.MethodHead && m != http.MethodOptions
}

// sameOrigin schützt vor CSRF (OWASP CSRF Cheat Sheet: Fetch Metadata und
// Origin-Prüfung, zusätzlich SameSite=Strict am Cookie). Verändernde Aufrufe
// aus einem Browser müssen von derselben Herkunft kommen. Clients ohne
// Browser-Header und ohne Sitzungs-Cookie (z. B. Skripte mit API-Token)
// sind nicht betroffen.
func sameOrigin(publicOrigin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !unsafeMethod(r.Method) {
				next.ServeHTTP(w, r)
				return
			}
			deny := func() {
				writeProblem(w, r, http.StatusForbidden, CodeCrossSite, "Anfrage von fremder Herkunft abgewiesen")
			}
			if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" {
				if sfs != "same-origin" {
					deny()
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				want := publicOrigin
				if want == "" {
					want = "https://" + r.Host
				}
				if !strings.EqualFold(origin, want) {
					deny()
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			if _, err := r.Cookie(api.SessionCookieName); err == nil {
				// Browser-Cookie, aber weder Fetch Metadata noch Origin:
				// Herkunft nicht feststellbar.
				deny()
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// loadSession prüft ein vorhandenes Sitzungs-Cookie und legt die Sitzung
// sowie Anfrageangaben in den Kontext. Ein ungültiges Cookie führt nicht
// sofort zu einem Fehler; Operationen mit Anmeldepflicht lehnt danach der
// Validator ab.
func loadSession(ident *identity.Service, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := identity.WithMeta(r.Context(), identity.Meta{
				RequestID: RequestIDFrom(r.Context()), Client: r.UserAgent(),
			})
			if c, err := r.Cookie(api.SessionCookieName); err == nil && ident != nil {
				sess, err := ident.Authenticate(ctx, c.Value)
				switch {
				case err == nil:
					ctx = identity.WithSession(ctx, sess)
				case errors.Is(err, identity.ErrUnauthenticated):
				default:
					logger.LogAttrs(ctx, slog.LevelError, "session_lookup_failed",
						slog.String("request_id", RequestIDFrom(ctx)), slog.String("error", err.Error()))
					writeProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler")
					return
				}
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

var errNotAuthenticated = errors.New("nicht angemeldet")

// authenticate ist die AuthenticationFunc des Validators. "session" gilt,
// wenn loadSession eine gültige Sitzung gefunden hat. "bearer" (API-Tokens,
// Service Accounts) folgt in M5 Teil 4; bis dahin abgewiesen.
func authenticate(_ context.Context, in *openapi3filter.AuthenticationInput) error {
	if in.SecuritySchemeName == "session" && identity.SessionFrom(in.RequestValidationInput.Request.Context()) != nil {
		return nil
	}
	return errNotAuthenticated
}

// partialSessionOps sind je Sitzungszustand die einzigen Operationen, die
// eine Sitzung ohne abgeschlossene MFA aufrufen darf.
var partialSessionOps = map[identity.State]map[string]bool{
	identity.StateMFARequired: {
		"Logout": true, "GetCurrentSession": true, "GetMfaStatus": true, "VerifyMfa": true,
	},
	identity.StateMFAEnrollmentRequired: {
		"Logout": true, "GetCurrentSession": true, "GetMfaStatus": true,
		"BeginTotpEnrollment": true, "ConfirmTotpEnrollment": true,
	},
}

// requireCompleteSession weist Operationen ab, solange die Sitzung noch auf
// MFA wartet (D-01: MFA-Pflicht für MSP-Konten).
func requireCompleteSession(f apigen.StrictHandlerFunc, operationID string) apigen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
		if s := identity.SessionFrom(ctx); s != nil && s.State != identity.StateComplete && !partialSessionOps[s.State][operationID] {
			return nil, &api.Problem{Status: http.StatusForbidden, Code: CodeMFARequired, Title: "Zweiter Faktor erforderlich"}
		}
		return f(ctx, w, r, req)
	}
}

// clientIP liefert die IP für die Ratenbegrenzung. X-Forwarded-For zählt
// nur, wenn die Verbindung von einem vertrauenswürdigen Proxy kommt; dann
// gilt der rechteste Eintrag, der kein vertrauenswürdiger Proxy ist.
func clientIP(r *http.Request, trusted []netip.Prefix) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	addr = addr.Unmap()
	isTrusted := func(a netip.Addr) bool {
		for _, p := range trusted {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	if !isTrusted(addr) {
		return addr
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return addr
		}
		a = a.Unmap()
		if !isTrusted(a) {
			return a
		}
	}
	return addr
}

// problemFromError gibt fachliche Fehler (api.Problem) als problem+json aus
// und alle anderen als 500 ohne Details.
func problemFromError(logger *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	internal := internalError(logger)
	return func(w http.ResponseWriter, r *http.Request, err error) {
		var p *api.Problem
		if errors.As(err, &p) {
			out := problem{Status: p.Status, Code: p.Code, Title: p.Title}
			for _, f := range p.Fields {
				out.Errors = append(out.Errors, apigen.FieldError{Field: f.Field, Message: f.Message})
			}
			writeProblemFull(w, r, out)
			return
		}
		internal(w, r, err)
	}
}
