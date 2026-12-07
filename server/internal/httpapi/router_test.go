package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestRouter(t *testing.T) (http.Handler, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	h, err := NewRouter(logger, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return h, &buf
}

func do(h http.Handler, method, target string, body io.Reader, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthz(t *testing.T) {
	h, _ := newTestRouter(t)
	rec := do(h, http.MethodGet, "/healthz", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got["status"] != "ok" || len(got) != 1 {
		t.Fatalf("unerwartete Antwort %q (%v)", rec.Body.String(), err)
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	h, _ := newTestRouter(t)
	for _, path := range []string{"/healthz", "/gibt-es-nicht"} {
		rec := do(h, http.MethodGet, path, nil, nil)
		for _, k := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy", "Cross-Origin-Opener-Policy", "Cache-Control"} {
			if rec.Header().Get(k) == "" {
				t.Errorf("%s: Header %s fehlt", path, k)
			}
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s: CSP ohne frame-ancestors: %q", path, csp)
		}
	}
}

func TestNotFoundAndMethodNotAllowedAreProblemJSON(t *testing.T) {
	h, _ := newTestRouter(t)
	cases := []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/gibt-es-nicht", http.StatusNotFound},
		{http.MethodPost, "/healthz", http.StatusMethodNotAllowed},
	}
	for _, c := range cases {
		rec := do(h, c.method, c.path, nil, nil)
		if rec.Code != c.status {
			t.Fatalf("%s %s: status %d, want %d", c.method, c.path, rec.Code, c.status)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
			t.Fatalf("%s %s: Content-Type %q", c.method, c.path, ct)
		}
	}
}

func TestRequestIDIgnoresClientValue(t *testing.T) {
	h, logs := newTestRouter(t)
	rec := do(h, http.MethodGet, "/healthz", nil, map[string]string{RequestIDHeader: "vom-client-gesetzt"})
	id := rec.Header().Get(RequestIDHeader)
	if id == "" || id == "vom-client-gesetzt" || len(id) != 32 {
		t.Fatalf("Request-ID %q stammt nicht vom Server", id)
	}
	if strings.Contains(logs.String(), "vom-client-gesetzt") {
		t.Fatal("Client-Wert gelangt ins Log")
	}
	if !strings.Contains(logs.String(), id) {
		t.Fatal("Server-Request-ID fehlt im Log")
	}
}

func TestAccessLogOmitsQueryAndHeaders(t *testing.T) {
	h, logs := newTestRouter(t)
	do(h, http.MethodGet, "/healthz?token=GEHEIM-123", nil, map[string]string{
		"Authorization": "Bearer GEHEIM-456",
		"Cookie":        "session=GEHEIM-789",
	})
	if strings.Contains(logs.String(), "GEHEIM") {
		t.Fatalf("Geheimnis im Log: %s", logs.String())
	}
	if !strings.Contains(logs.String(), `"route":"/healthz"`) {
		t.Fatalf("Route fehlt im Log: %s", logs.String())
	}
}

func TestAccessLogDoesNotContainRawPathOfUnknownRoutes(t *testing.T) {
	h, logs := newTestRouter(t)
	do(h, http.MethodGet, "/x%0A%7B%22level%22:%22ERROR%22%7D/GEHEIM", nil, nil)
	if strings.Contains(logs.String(), "GEHEIM") || strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Fatalf("Client-Pfad im Log: %s", logs.String())
	}
	if !strings.Contains(logs.String(), `"route":"unmatched"`) {
		t.Fatalf("unmatched fehlt im Log: %s", logs.String())
	}
}

func TestPanicIsRecoveredWithoutLeakingDetails(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	r, err := newMux(logger, Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Testroute über denselben Middleware-Stack einhängen.
	r.Get("/panic", func(http.ResponseWriter, *http.Request) { panic("interne Details XYZ") })

	rec := do(r, http.MethodGet, "/panic", nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "XYZ") {
		t.Fatal("Panic-Details an den Client geleakt")
	}
	if !strings.Contains(buf.String(), "XYZ") {
		t.Fatal("Panic wurde nicht geloggt")
	}
}

func TestBodyLimit(t *testing.T) {
	var buf bytes.Buffer
	r, err := newMux(slog.New(slog.NewJSONHandler(&buf, nil)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	r.Post("/echo", func(w http.ResponseWriter, req *http.Request) {
		if _, err := io.ReadAll(req.Body); err != nil {
			writeProblem(w, req, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "Anfrage zu groß")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	small := do(r, http.MethodPost, "/echo", strings.NewReader("ok"), nil)
	if small.Code != http.StatusNoContent {
		t.Fatalf("kleiner Körper: status %d", small.Code)
	}

	big := strings.Repeat("a", MaxRequestBody+1)
	// Mit Content-Length: wird vor dem Handler abgelehnt.
	rec := do(r, http.MethodPost, "/echo", strings.NewReader(big), nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("großer Körper mit Länge: status %d", rec.Code)
	}
	// Ohne Content-Length (chunked): MaxBytesReader greift beim Lesen.
	req := httptest.NewRequest(http.MethodPost, "/echo", io.MultiReader(strings.NewReader(big)))
	req.ContentLength = -1
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("großer Körper ohne Länge: status %d", rec2.Code)
	}
}
