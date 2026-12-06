package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
)

// testSpec deckt die Konventionen ab, die der Validator durchsetzen muss:
// Paging-Parameter, Idempotency-Key, Körper ohne Zusatzfelder und eine
// Operation mit Anmeldepflicht.
const testSpec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /items:
    get:
      operationId: listItems
      security: []
      parameters:
        - name: limit
          in: query
          schema: {type: integer, minimum: 1, maximum: 200}
        - name: cursor
          in: query
          schema: {type: string, maxLength: 512, pattern: "^[A-Za-z0-9_-]+$"}
      responses:
        "200": {description: ok}
    post:
      operationId: createItem
      security: []
      parameters:
        - name: Idempotency-Key
          in: header
          schema: {type: string, minLength: 16, maxLength: 128, pattern: "^[A-Za-z0-9_.:-]+$"}
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              additionalProperties: false
              required: [name]
              properties:
                name: {type: string, minLength: 1, maxLength: 50}
      responses:
        "201": {description: ok}
  /secret:
    get:
      operationId: getSecret
      responses:
        "200": {description: ok}
components:
  securitySchemes:
    bearer: {type: http, scheme: bearer}
security:
  - bearer: []
`

// sampleIdempotency ist ein gültiger Idempotency-Key-Wert (kein Geheimnis).
const sampleIdempotency = "idempotenz-test-0001"

func newValidatedTestRouter(t *testing.T) http.Handler {
	t.Helper()
	spec, err := openapi3.NewLoader().LoadFromData([]byte(testSpec))
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.Validate(t.Context()); err != nil {
		t.Fatal(err)
	}
	validate, err := requestValidator(spec, "/api/v1")
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	r.Use(requestID)
	r.Use(limitBody(1024))
	r.Route("/api/v1", func(sub chi.Router) {
		sub.Use(validate)
		ok := func(status int) http.HandlerFunc {
			return func(w http.ResponseWriter, req *http.Request) {
				b, _ := io.ReadAll(req.Body)
				w.WriteHeader(status)
				_, _ = w.Write(b)
			}
		}
		sub.Get("/items", ok(http.StatusOK))
		sub.Post("/items", ok(http.StatusCreated))
		sub.Get("/secret", ok(http.StatusOK))
	})
	return r
}

func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("Content-Type %q, Körper %s", ct, rec.Body.String())
	}
	var p map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p["request_id"] != rec.Header().Get(RequestIDHeader) {
		t.Fatalf("request_id %v passt nicht zum Header", p["request_id"])
	}
	return p
}

func TestValidatorAcceptsValidRequests(t *testing.T) {
	h := newValidatedTestRouter(t)
	if rec := do(h, http.MethodGet, "/api/v1/items?limit=200&cursor=abc_-1", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET: %d %s", rec.Code, rec.Body.String())
	}
	body := `{"name":"x"}`
	rec := do(h, http.MethodPost, "/api/v1/items", strings.NewReader(body), map[string]string{
		"Content-Type":    "application/json",
		"Idempotency-Key": sampleIdempotency,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST: %d %s", rec.Code, rec.Body.String())
	}
	// Der Handler muss den Körper nach der Validierung noch vollständig lesen können.
	if rec.Body.String() != body {
		t.Fatalf("Körper nach Validierung verändert: %q", rec.Body.String())
	}
}

func TestValidatorRejectsInvalidRequests(t *testing.T) {
	h := newValidatedTestRouter(t)
	json := map[string]string{"Content-Type": "application/json"}
	cases := []struct {
		name, method, target, body string
		hdr                        map[string]string
		field                      string
	}{
		{"limit zu klein", http.MethodGet, "/api/v1/items?limit=0", "", nil, "query:limit"},
		{"limit zu groß", http.MethodGet, "/api/v1/items?limit=201", "", nil, "query:limit"},
		{"limit keine Zahl", http.MethodGet, "/api/v1/items?limit=abc", "", nil, "query:limit"},
		{"cursor mit Sonderzeichen", http.MethodGet, "/api/v1/items?cursor=a%27b", "", nil, "query:cursor"},
		{"cursor zu lang", http.MethodGet, "/api/v1/items?cursor=" + strings.Repeat("a", 513), "", nil, "query:cursor"},
		{"Idempotency-Key zu kurz", http.MethodPost, "/api/v1/items", `{"name":"x"}`,
			map[string]string{"Content-Type": "application/json", "Idempotency-Key": "kurz"}, "header:Idempotency-Key"},
		{"Idempotency-Key mit Leerzeichen", http.MethodPost, "/api/v1/items", `{"name":"x"}`,
			map[string]string{"Content-Type": "application/json", "Idempotency-Key": "idempotenz test 0001"}, "header:Idempotency-Key"},
		{"Zusatzfeld im Körper", http.MethodPost, "/api/v1/items", `{"name":"x","tenant_id":"fremd"}`, json, "body"},
		{"Pflichtfeld fehlt", http.MethodPost, "/api/v1/items", `{}`, json, "body"},
		{"kein JSON", http.MethodPost, "/api/v1/items", `nicht json`, json, "body"},
		{"falscher Content-Type", http.MethodPost, "/api/v1/items", `{"name":"x"}`,
			map[string]string{"Content-Type": "text/plain"}, "body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body io.Reader
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			rec := do(h, tc.method, tc.target, body, tc.hdr)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status %d, Körper %s", rec.Code, rec.Body.String())
			}
			p := decodeProblem(t, rec)
			if p["code"] != CodeInvalidRequest {
				t.Fatalf("code %v", p["code"])
			}
			errs, _ := p["errors"].([]any)
			if len(errs) == 0 {
				t.Fatalf("keine Feldfehler: %s", rec.Body.String())
			}
			found := false
			for _, e := range errs {
				f, _ := e.(map[string]any)["field"].(string)
				if strings.HasPrefix(f, tc.field) {
					found = true
				}
			}
			if !found {
				t.Fatalf("Feld %q nicht gemeldet: %s", tc.field, rec.Body.String())
			}
		})
	}
}

func TestValidatorFailsClosedForProtectedOperations(t *testing.T) {
	h := newValidatedTestRouter(t)
	for _, hdr := range []map[string]string{nil, {"Authorization": "Bearer irgendwas"}} {
		rec := do(h, http.MethodGet, "/api/v1/secret", nil, hdr)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status %d (Header %v)", rec.Code, hdr)
		}
		if p := decodeProblem(t, rec); p["code"] != CodeUnauthenticated {
			t.Fatalf("code %v", p["code"])
		}
	}
}

func TestValidatorDoesNotEchoClientValues(t *testing.T) {
	h := newValidatedTestRouter(t)
	rec := do(h, http.MethodGet, "/api/v1/items?cursor=GEHEIMNIS%3Cscript%3E", nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "GEHEIMNIS") || strings.Contains(rec.Body.String(), "<script>") {
		t.Fatalf("Client-Wert in Fehlerantwort: %s", rec.Body.String())
	}
}

func TestValidatorBodyLimitGives413(t *testing.T) {
	h := newValidatedTestRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/items", strings.NewReader(`{"name":"`+strings.Repeat("a", 2000)+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = -1
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
}

func TestValidatorPassesUnknownRoutesToRouter(t *testing.T) {
	h := newValidatedTestRouter(t)
	// chi ohne eigenen NotFound-Handler antwortet mit 404/405 im Klartext;
	// wichtig ist hier nur, dass der Validator nicht mit 400 antwortet.
	if rec := do(h, http.MethodGet, "/api/v1/gibt-es-nicht", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
	if rec := do(h, http.MethodDelete, "/api/v1/items", nil, nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status %d", rec.Code)
	}
}
