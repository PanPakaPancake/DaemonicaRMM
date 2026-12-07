package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/password"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/sealed"
)

const (
	testAdminPW = "Pferdestall Kerze Fahrrad Wolke 7"
	testUserPW  = "Leuchtturm Brezel Gitarre Nebel 9"
)

type authEnv struct {
	// remote ist die Absenderadresse (Ratenbegrenzung je IP); leer: 192.0.2.10.
	remote string
	h      http.Handler
	ident  *identity.Service
	e      *dbtest.Env
}

func newAuthEnv(t *testing.T) *authEnv {
	t.Helper()
	e := dbtest.New(t)
	cfg := identity.DefaultConfig
	cfg.Hash = password.Params{MemoryKiB: 64, Time: 1, Threads: 1}
	key, _ := sealed.NewKey()
	keys, err := sealed.NewKeyring("t1", map[string][]byte{"t1": key})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Secrets = keys
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ident := identity.New(e.App, e.Signer, logger, cfg)
	h, err := NewRouter(logger, Options{Identity: ident, PublicOrigin: "https://rmm.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	return &authEnv{h: h, ident: ident, e: e}
}

// call schickt eine Anfrage wie ein Browser derselben Herkunft.
func (a *authEnv) call(method, path, body, cookie string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.RemoteAddr = "192.0.2.10:4000"
	if a.remote != "" {
		req.RemoteAddr = a.remote
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "__Host-daemonica_session", Value: cookie})
	}
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

func sessionToken(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "__Host-daemonica_session" {
			if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
				t.Fatalf("unsichere Cookie-Attribute: %+v", c)
			}
			return c.Value
		}
	}
	t.Fatalf("kein Sitzungs-Cookie: %v", rec.Header())
	return ""
}

func problemCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var p struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	return p.Code
}

func (a *authEnv) setup(t *testing.T) string {
	t.Helper()
	code, _, err := a.ident.IssueSetupCode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	rec := a.call("POST", "/api/v1/auth/setup", `{"setup_code":"`+code+`","msp_name":"Beispiel IT","login":"admin","display_name":"Erika","password":"`+testAdminPW+`"}`, "", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	return sessionToken(t, rec)
}

func TestAuthFlowHTTP(t *testing.T) {
	a := newAuthEnv(t)

	rec := a.call("GET", "/api/v1/auth/setup", "", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"setup_required":true`) {
		t.Fatalf("setup status: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/setup", `{"setup_code":"drmm_otl_`+strings.Repeat("A", 43)+`","msp_name":"M","login":"admin","display_name":"E","password":"`+testAdminPW+`"}`, "", nil)
	if rec.Code != http.StatusForbidden || problemCode(t, rec) != "setup_code_invalid" {
		t.Fatalf("bad code: %d %s", rec.Code, rec.Body)
	}
	code, _, _ := a.ident.IssueSetupCode(t.Context())
	rec = a.call("POST", "/api/v1/auth/setup", `{"setup_code":"`+code+`","msp_name":"M","login":"admin","display_name":"E","password":"kurz"}`, "", nil)
	if rec.Code != http.StatusUnprocessableEntity || problemCode(t, rec) != "password_policy" || !strings.Contains(rec.Body.String(), "15 Zeichen") {
		t.Fatalf("policy: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "kurz\"") {
		t.Fatal("password echoed")
	}

	tok := a.setup(t)
	rec = a.call("GET", "/api/v1/auth/session", "", tok, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"mfa_enrollment_required"`) || strings.Contains(rec.Body.String(), tok) {
		t.Fatalf("session: %d %s", rec.Code, rec.Body)
	}
	// Ohne MFA nur Anmelde-Endpunkte: alles andere 403 mfa_required.
	rec = a.call("GET", "/api/v1/auth/sessions", "", tok, nil)
	if rec.Code != http.StatusForbidden || problemCode(t, rec) != "mfa_required" {
		t.Fatalf("partial session: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/password", `{"current_password":"`+testAdminPW+`","new_password":"`+testUserPW+`"}`, tok, nil)
	if rec.Code != http.StatusForbidden || problemCode(t, rec) != "mfa_required" {
		t.Fatalf("partial session password change: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/setup", `{"setup_code":"`+code+`","msp_name":"M","login":"x2y","display_name":"E","password":"`+testAdminPW+`"}`, "", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("second setup: %d", rec.Code)
	}

	// Login: gleiche Antwort für falsches Passwort und unbekannten Namen.
	r1 := a.call("POST", "/api/v1/auth/login", `{"login":"admin","password":"falsch falsch falsch"}`, "", nil)
	r2 := a.call("POST", "/api/v1/auth/login", `{"login":"niemand","password":"falsch falsch falsch"}`, "", nil)
	if r1.Code != 401 || r2.Code != 401 || problemCode(t, r1) != problemCode(t, r2) || len(r1.Result().Cookies()) != 0 {
		t.Fatalf("login failures differ: %d %s / %d %s", r1.Code, r1.Body, r2.Code, r2.Body)
	}
	rec = a.call("POST", "/api/v1/auth/login", `{"login":"Admin","password":"`+testAdminPW+`"}`, "", nil)
	if rec.Code != 200 {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	tok2 := sessionToken(t, rec)

	// Logout löscht das Cookie und beendet die Sitzung.
	rec = a.call("POST", "/api/v1/auth/logout", "", tok2, nil)
	if rec.Code != 204 {
		t.Fatalf("logout: %d %s", rec.Code, rec.Body)
	}
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].MaxAge >= 0 {
		t.Fatalf("cookie not cleared: %v", rec.Header())
	}
	if rec = a.call("GET", "/api/v1/auth/session", "", tok2, nil); rec.Code != 401 {
		t.Fatalf("after logout: %d", rec.Code)
	}
	// Ohne oder mit kaputtem Cookie: 401.
	for _, c := range []string{"", "garbage", tok2} {
		if rec = a.call("GET", "/api/v1/auth/sessions", "", c, nil); rec.Code != 401 {
			t.Errorf("cookie %q: %d", c, rec.Code)
		}
	}
	// Bearer gibt es erst mit Teil 4.
	if rec = a.call("GET", "/api/v1/auth/session", "", "", map[string]string{"Authorization": "Bearer " + tok}); rec.Code != 401 {
		t.Fatalf("session token as bearer: %d", rec.Code)
	}
}

func TestCompleteSessionHTTP(t *testing.T) {
	a := newAuthEnv(t)
	a.setup(t)
	// Kundenkonto ohne MFA-Pflicht (D-01: dort einschaltbar) ergibt eine
	// vollständige Sitzung; Kundenverwaltung folgt in Teil 3.
	h, _ := password.Hash(testUserPW, password.Params{MemoryKiB: 64, Time: 1, Threads: 1})
	if _, err := a.e.Super.Exec(t.Context(), "INSERT INTO iam.users (login, display_name, kind, password_hash, mfa_required) VALUES ('kunde', 'K', 'customer', $1, false)", h); err != nil {
		t.Fatal(err)
	}
	rec := a.call("POST", "/api/v1/auth/login", `{"login":"kunde","password":"`+testUserPW+`"}`, "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"complete"`) {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	tok := sessionToken(t, rec)
	other := sessionToken(t, a.call("POST", "/api/v1/auth/login", `{"login":"kunde","password":"`+testUserPW+`"}`, "", nil))

	rec = a.call("GET", "/api/v1/auth/sessions", "", tok, nil)
	if rec.Code != 200 || strings.Count(rec.Body.String(), `"current":true`) != 1 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), tok) || strings.Contains(rec.Body.String(), other) {
		t.Fatal("token in list")
	}
	// Fremde Sitzung (Admin) nicht beendbar: 404.
	var adminSession string
	_ = a.e.Super.QueryRow(t.Context(), "SELECT s.id::text FROM iam.sessions s JOIN iam.users u ON u.id = s.user_id WHERE u.login = 'admin' LIMIT 1").Scan(&adminSession)
	rec = a.call("DELETE", "/api/v1/auth/sessions/"+adminSession, "", tok, nil)
	if rec.Code != 404 {
		t.Fatalf("foreign revoke: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("DELETE", "/api/v1/auth/sessions/kein-uuid", "", tok, nil)
	if rec.Code != 400 {
		t.Fatalf("bad uuid: %d", rec.Code)
	}
	rec = a.call("POST", "/api/v1/auth/sessions/revoke-others", "", tok, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"revoked":1`) {
		t.Fatalf("revoke others: %d %s", rec.Code, rec.Body)
	}
	if rec = a.call("GET", "/api/v1/auth/session", "", other, nil); rec.Code != 401 {
		t.Fatal("other session alive")
	}
	// Passwort ändern.
	rec = a.call("POST", "/api/v1/auth/password", `{"current_password":"falsch falsch falsch","new_password":"`+testAdminPW+`"}`, tok, nil)
	if rec.Code != 403 || problemCode(t, rec) != "invalid_credentials" {
		t.Fatalf("wrong current: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/password", `{"current_password":"`+testUserPW+`","new_password":"`+testAdminPW+`"}`, tok, nil)
	if rec.Code != 204 {
		t.Fatalf("change: %d %s", rec.Code, rec.Body)
	}
}

func TestCrossSiteRequestsRejected(t *testing.T) {
	a := newAuthEnv(t)
	tok := a.setup(t)
	body := `{"login":"admin","password":"` + testAdminPW + `"}`
	cases := []struct {
		name string
		hdr  map[string]string
		ok   bool
	}{
		{"cross-site fetch", map[string]string{"Sec-Fetch-Site": "cross-site"}, false},
		{"same-site subdomain", map[string]string{"Sec-Fetch-Site": "same-site"}, false},
		{"user navigation", map[string]string{"Sec-Fetch-Site": "none"}, false},
		{"foreign origin", map[string]string{"Sec-Fetch-Site": "", "Origin": "https://evil.example"}, false},
		{"origin http", map[string]string{"Sec-Fetch-Site": "", "Origin": "http://rmm.example.test"}, false},
		{"own origin", map[string]string{"Sec-Fetch-Site": "", "Origin": "https://rmm.example.test"}, true},
		{"same-origin fetch", nil, true},
		{"no browser headers", map[string]string{"Sec-Fetch-Site": ""}, true},
	}
	for _, c := range cases {
		rec := a.call("POST", "/api/v1/auth/login", body, "", c.hdr)
		if (rec.Code == 200) != c.ok {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
		if !c.ok && problemCode(t, rec) != "cross_site_request" {
			t.Errorf("%s: code %s", c.name, problemCode(t, rec))
		}
	}
	// Mit Sitzungs-Cookie, aber ohne Herkunftsangaben: abgewiesen.
	rec := a.call("POST", "/api/v1/auth/logout", "", tok, map[string]string{"Sec-Fetch-Site": ""})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cookie without origin: %d", rec.Code)
	}
	// GET ist nicht betroffen.
	if rec := a.call("GET", "/api/v1/auth/session", "", tok, map[string]string{"Sec-Fetch-Site": "cross-site"}); rec.Code != 200 {
		t.Fatalf("GET: %d", rec.Code)
	}
}

func TestLoginRateLimitPerIP(t *testing.T) {
	a := newAuthEnv(t)
	a.setup(t)
	body := `{"login":"admin","password":"falsch falsch falsch"}`
	var last *httptest.ResponseRecorder
	for range authRateBurst + 1 {
		last = a.call("POST", "/api/v1/auth/login", body, "", nil)
	}
	if last.Code != http.StatusTooManyRequests || last.Header().Get("Retry-After") == "" || problemCode(t, last) != "rate_limited" {
		t.Fatalf("no rate limit: %d %s", last.Code, last.Body)
	}
	// Andere IP ist nicht betroffen; X-Forwarded-For eines nicht vertrauten Absenders zählt nicht.
	req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.RemoteAddr = "192.0.2.10:4000"
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("XFF bypass: %d", rec.Code)
	}
	req.RemoteAddr = "192.0.2.11:4000"
	rec = httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("other ip: %d", rec.Code)
	}
}

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	cases := []struct {
		remote, xff, want string
	}{
		{"192.0.2.1:1", "", "192.0.2.1"},
		{"192.0.2.1:1", "198.51.100.1", "192.0.2.1"},                // nicht vertraut: XFF ignoriert
		{"10.0.0.5:1", "198.51.100.1", "198.51.100.1"},              // vertrauter Proxy
		{"10.0.0.5:1", "203.0.113.9, 198.51.100.1", "198.51.100.1"}, // rechtester nicht vertrauter
		{"10.0.0.5:1", "198.51.100.1, 10.0.0.7", "198.51.100.1"},
		{"10.0.0.5:1", "kaputt", "10.0.0.5"},
		{"[::ffff:192.0.2.3]:1", "", "192.0.2.3"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := clientIP(r, trusted).String(); got != c.want {
			t.Errorf("%s / %q: got %s want %s", c.remote, c.xff, got, c.want)
		}
	}
}
