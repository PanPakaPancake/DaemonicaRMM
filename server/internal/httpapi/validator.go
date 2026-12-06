package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/api/apigen"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers/legacy"
)

// requestValidator prüft jede Anfrage unter prefix gegen den OpenAPI-Vertrag,
// bevor ein Handler sie sieht: Pfad-, Query- und Header-Parameter, Körper und
// Sicherheitsanforderungen. Ungültige Anfragen enden mit 400 (bzw. 401) als
// problem+json.
//
// Authentifizierung gibt es erst ab M5. Bis dahin lehnt der Validator jede
// Operation ab, die laut Vertrag eine Anmeldung verlangt (fail closed).
// Unbekannte Pfade und Methoden reicht er an den Router weiter, der mit
// 404/405 antwortet.
func requestValidator(spec *openapi3.T, prefix string) (func(http.Handler) http.Handler, error) {
	// Der Router soll Pfade relativ zum Präfix auflösen, unabhängig davon,
	// was im servers-Abschnitt des Vertrags steht.
	doc := *spec
	doc.Servers = openapi3.Servers{{URL: "/"}}
	router, err := legacy.NewRouter(&doc)
	if err != nil {
		return nil, fmt.Errorf("openapi-router: %w", err)
	}
	opts := &openapi3filter.Options{
		MultiError:         true,
		AuthenticationFunc: denyAllAuthentication,
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rel := strings.TrimPrefix(r.URL.Path, prefix)
			if rel == r.URL.Path || rel == "" {
				next.ServeHTTP(w, r)
				return
			}
			lookup := r.Clone(r.Context())
			u := *r.URL
			u.Path, u.RawPath = rel, ""
			lookup.URL = &u
			route, pathParams, err := router.FindRoute(lookup)
			if err != nil {
				// 404/405 beantwortet der Router mit seinen eigenen Handlern.
				next.ServeHTTP(w, r)
				return
			}
			in := &openapi3filter.RequestValidationInput{
				Request:    lookup,
				PathParams: pathParams,
				Route:      route,
				Options:    opts,
			}
			if err := openapi3filter.ValidateRequest(r.Context(), in); err != nil {
				writeValidationProblem(w, r, err)
				return
			}
			// ValidateRequest liest den Körper und setzt ihn auf lookup neu.
			r.Body = lookup.Body
			next.ServeHTTP(w, r)
		})
	}, nil
}

var errAuthNotImplemented = errors.New("authentifizierung noch nicht verfügbar")

func denyAllAuthentication(_ context.Context, _ *openapi3filter.AuthenticationInput) error {
	return errAuthNotImplemented
}

func writeValidationProblem(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeProblem(w, r, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "Anfrage zu groß")
		return
	}
	var fieldErrs []apigen.FieldError
	unauthenticated := false
	var walk func(error)
	walk = func(e error) {
		// Kein errors.As für MultiError: dessen As-Methode durchsucht die
		// enthaltenen Fehler und würde nur den ersten liefern.
		if multi, ok := e.(openapi3.MultiError); ok { //nolint:errorlint // siehe oben
			for _, m := range multi {
				walk(m)
			}
			return
		}
		var secErr *openapi3filter.SecurityRequirementsError
		if errors.As(e, &secErr) {
			unauthenticated = true
			return
		}
		var reqErr *openapi3filter.RequestError
		if errors.As(e, &reqErr) {
			fieldErrs = append(fieldErrs, apigen.FieldError{
				Field:   requestErrorField(reqErr),
				Message: requestErrorMessage(reqErr),
			})
			return
		}
		fieldErrs = append(fieldErrs, apigen.FieldError{Field: "request", Message: "ungültige Anfrage"})
	}
	walk(err)
	if unauthenticated {
		writeProblem(w, r, http.StatusUnauthorized, CodeUnauthenticated, "Anmeldung erforderlich")
		return
	}
	writeProblemFull(w, r, problem{
		Status: http.StatusBadRequest,
		Code:   CodeInvalidRequest,
		Title:  "Ungültige Anfrage",
		Errors: fieldErrs,
	})
}

func requestErrorField(e *openapi3filter.RequestError) string {
	switch {
	case e.Parameter != nil:
		return e.Parameter.In + ":" + e.Parameter.Name
	case e.RequestBody != nil:
		var se *openapi3.SchemaError
		if errors.As(e.Err, &se) {
			if p := se.JSONPointer(); len(p) > 0 {
				return "body:/" + strings.Join(p, "/")
			}
		}
		return "body"
	default:
		return "request"
	}
}

// requestErrorMessage liefert eine kurze, feste Begründung. Bewusst nicht
// übernommen werden die Texte der Bibliothek: Sie enthalten den vom Client
// gesendeten Wert (Reflexion von Eingaben, ggf. Geheimnisse in Logs/Antworten).
func requestErrorMessage(e *openapi3filter.RequestError) string {
	var se *openapi3.SchemaError
	if errors.As(e.Err, &se) && schemaKeyword.MatchString(se.SchemaField) {
		return "Regel verletzt: " + se.SchemaField
	}
	if e.Parameter != nil {
		return "ungültiger oder fehlender Wert"
	}
	if e.RequestBody != nil {
		return "ungültiger oder fehlender Körper"
	}
	return "ungültige Anfrage"
}

// schemaKeyword lässt nur JSON-Schema-Schlüsselwörter (z. B. "maximum",
// "additionalProperties") in die Antwort.
var schemaKeyword = regexp.MustCompile(`^[A-Za-z]{1,40}$`)
