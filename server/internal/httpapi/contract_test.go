package httpapi

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/api/apigen"
)

// publicOperations sind die einzigen Operationen, die ohne Anmeldung
// erreichbar sein dürfen. Jede Erweiterung dieser Liste ist eine
// Sicherheitsentscheidung und gehört in den Review (CODEOWNERS).
var publicOperations = []string{
	"getApiVersion",
	// M5: Anmeldung und Ersteinrichtung (Schutz: Einrichtungscode D-06,
	// Sperre D-12, IP-Begrenzung, Herkunftsprüfung).
	"getSetupStatus", "completeSetup", "login",
}

func loadSpec(t *testing.T) *openapi3.T {
	t.Helper()
	spec, err := apigen.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.Validate(t.Context()); err != nil {
		t.Fatalf("Vertrag ungültig: %v", err)
	}
	return spec
}

// validateAgainstSpec prüft eine echte Serverantwort gegen den Vertrag
// (Statuscode, Content-Type, Schema). Pfade außerhalb des Vertrags (404/405)
// werden gegen das Problem-Schema geprüft.
func validateAgainstSpec(t *testing.T, spec *openapi3.T, req *http.Request, rec *httptest.ResponseRecorder) {
	t.Helper()
	doc := *spec
	doc.Servers = openapi3.Servers{{URL: APIPrefix}}
	router, err := legacy.NewRouter(&doc)
	if err != nil {
		t.Fatal(err)
	}
	route, params, err := router.FindRoute(req)
	if err != nil {
		validateProblem(t, spec, rec)
		return
	}
	in := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{
			Request: req, PathParams: params, Route: route,
			Options: &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc},
		},
		Status: rec.Code,
		Header: rec.Header(),
		Body:   io.NopCloser(bytes.NewReader(rec.Body.Bytes())),
		Options: &openapi3filter.Options{
			IncludeResponseStatus: true,
			MultiError:            true,
		},
	}
	if err := openapi3filter.ValidateResponse(t.Context(), in); err != nil {
		t.Fatalf("%s %s: Antwort verletzt den Vertrag: %v\nKörper: %s", req.Method, req.URL, err, rec.Body.String())
	}
}

func validateProblem(t *testing.T, spec *openapi3.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	p := decodeProblem(t, rec)
	if err := spec.Components.Schemas["Problem"].Value.VisitJSON(p, openapi3.EnableJSONSchema2020()); err != nil {
		t.Fatalf("Problem verletzt Schema: %v\n%s", err, rec.Body.String())
	}
	if int(p["status"].(float64)) != rec.Code {
		t.Fatalf("status im Körper %v != %d", p["status"], rec.Code)
	}
}

func TestContractResponses(t *testing.T) {
	spec := loadSpec(t)
	h, _ := newTestRouter(t)
	cases := []struct {
		method, target string
		want           int
	}{
		{http.MethodGet, "/api/v1/version", http.StatusOK},
		{http.MethodGet, "/api/v1/version?unbekannt=1", http.StatusOK},
		{http.MethodGet, "/api/v1/gibt-es-nicht", http.StatusNotFound},
		{http.MethodGet, "/api/v1", http.StatusNotFound},
		{http.MethodPost, "/api/v1/version", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/v1/version", http.StatusMethodNotAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.target, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status %d, erwartet %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			validateAgainstSpec(t, spec, req, rec)
		})
	}
}

func TestVersionRevealsNoBuildInformation(t *testing.T) {
	h, _ := newTestRouter(t)
	rec := do(h, http.MethodGet, "/api/v1/version", nil, nil)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"api":"v1"}` {
		t.Fatalf("unerwartete Antwort %q", got)
	}
}

// TestEveryOperationRequiresAuthUnlessListed stellt sicher, dass neue
// Operationen standardmäßig eine Anmeldung verlangen (fail closed).
func TestEveryOperationRequiresAuthUnlessListed(t *testing.T) {
	spec := loadSpec(t)
	if len(spec.Security) == 0 {
		t.Fatal("globale security-Anforderung fehlt")
	}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.OperationID == "" {
				t.Errorf("%s %s: operationId fehlt", method, path)
			}
			public := op.Security != nil && len(*op.Security) == 0
			// Der eingebettete Vertrag enthält die operationId so, wie der
			// Generator sie normalisiert (z. B. "GetApiVersion").
			listed := slices.ContainsFunc(publicOperations, func(id string) bool { return strings.EqualFold(id, op.OperationID) })
			if public != listed {
				t.Errorf("%s %s (%s): öffentlich=%v, Liste publicOperations sagt etwas anderes", method, path, op.OperationID, public)
			}
		}
	}
}

// TestErrorResponsesUseProblemJSON: Jede Nicht-2xx-Antwort im Vertrag muss
// application/problem+json mit dem Problem-Schema liefern.
func TestErrorResponsesUseProblemJSON(t *testing.T) {
	spec := loadSpec(t)
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.Responses.Value("default") == nil {
				t.Errorf("%s %s: default-Antwort fehlt", method, path)
			}
			for code, resp := range op.Responses.Map() {
				if strings.HasPrefix(code, "2") || strings.HasPrefix(code, "3") {
					continue
				}
				mt := resp.Value.Content.Get("application/problem+json")
				if mt == nil || len(resp.Value.Content) != 1 {
					t.Errorf("%s %s %s: nur application/problem+json erlaubt", method, path, code)
					continue
				}
				if mt.Schema == nil || mt.Schema.Ref != "#/components/schemas/Problem" {
					t.Errorf("%s %s %s: Schema muss Problem sein", method, path, code)
				}
			}
		}
	}
}

// Den fail-closed-Pfad für geschützte Operationen prüft validator_test.go
// mit einem Testvertrag, weil der echte Vertrag noch keine enthält.

func TestRequestIDIsServerGenerated(t *testing.T) {
	h, _ := newTestRouter(t)
	rec := do(h, http.MethodGet, "/api/v1/gibt-es-nicht", nil, map[string]string{RequestIDHeader: "client-wert"})
	if rec.Header().Get(RequestIDHeader) == "client-wert" {
		t.Fatal("Request-ID vom Client übernommen")
	}
	validateProblem(t, loadSpec(t), rec)
}
