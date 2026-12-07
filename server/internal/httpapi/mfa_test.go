package httpapi

import (
	"encoding/base32"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/totp"
)

func TestMFAFlowHTTP(t *testing.T) {
	a := newAuthEnv(t)
	tok := a.setup(t)

	// Während der Pflicht-Einrichtung: Status und Einrichtung erlaubt,
	// Bestätigung per verify nicht (noch kein Faktor), Rest gesperrt.
	rec := a.call("GET", "/api/v1/auth/mfa", "", tok, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"totp":false`) || !strings.Contains(rec.Body.String(), `"required":true`) {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/mfa/verify", `{"totp_code":"123456"}`, tok, nil)
	if rec.Code != http.StatusForbidden || problemCode(t, rec) != "mfa_required" {
		t.Fatalf("verify during enrollment: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/mfa/recovery-codes", "", tok, nil)
	if rec.Code != http.StatusForbidden || problemCode(t, rec) != "mfa_required" {
		t.Fatalf("regenerate during enrollment: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/mfa/totp", "", tok, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("begin: %d %s", rec.Code, rec.Body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("secret response cacheable: %q", cc)
	}
	var en struct {
		Secret string `json:"secret"`
		URI    string `json:"otpauth_uri"`
		TTL    int    `json:"expires_in_seconds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &en); err != nil || en.TTL != 600 {
		t.Fatalf("enrollment: %v %s", err, rec.Body)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(en.Secret)
	if err != nil {
		t.Fatal(err)
	}
	step := totp.Step(time.Now())

	for _, bad := range []string{`{"code":"12345"}`, `{"code":"abcdef"}`, `{}`, `{"code":"123456","x":1}`} {
		if rec = a.call("POST", "/api/v1/auth/mfa/totp/confirm", bad, tok, nil); rec.Code != 400 {
			t.Errorf("confirm %s: %d", bad, rec.Code)
		}
	}
	rec = a.call("POST", "/api/v1/auth/mfa/totp/confirm", `{"code":"`+totp.Code(secret, step)+`"}`, tok, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"complete"`) {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	var res struct {
		Codes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if len(res.Codes) != 10 {
		t.Fatalf("recovery codes: %s", rec.Body)
	}
	full := sessionToken(t, rec)
	if full == tok {
		t.Fatal("session token not rotated")
	}
	if rec = a.call("GET", "/api/v1/auth/session", "", tok, nil); rec.Code != 401 {
		t.Fatalf("old token: %d", rec.Code)
	}
	if rec = a.call("GET", "/api/v1/auth/sessions", "", full, nil); rec.Code != 200 {
		t.Fatalf("complete session: %d %s", rec.Code, rec.Body)
	}

	// Weitere Schritte von einer anderen Adresse (Ratenbegrenzung je IP).
	a.remote = "192.0.2.20:4000"

	// Neue Anmeldung: zweiter Faktor nötig; Einrichtung dort nicht erlaubt.
	rec = a.call("POST", "/api/v1/auth/login", `{"login":"admin","password":"`+testAdminPW+`"}`, "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"mfa_required"`) {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	part := sessionToken(t, rec)
	rec = a.call("POST", "/api/v1/auth/mfa/totp", "", part, nil)
	if rec.Code != http.StatusForbidden || problemCode(t, rec) != "mfa_required" {
		t.Fatalf("enroll in mfa_required: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/mfa/verify", `{"totp_code":"`+totp.Code(secret, step)+`"}`, part, nil)
	if rec.Code != http.StatusUnauthorized || problemCode(t, rec) != "mfa_invalid" {
		t.Fatalf("replayed code: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/mfa/verify", `{"totp_code":"123456","recovery_code":"`+res.Codes[0]+`"}`, part, nil)
	if rec.Code != 400 {
		t.Fatalf("two codes: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/mfa/verify", `{"recovery_code":"`+res.Codes[0]+`"}`, part, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"recovery_codes_remaining":9`) {
		t.Fatalf("recovery: %d %s", rec.Code, rec.Body)
	}
	part2 := sessionToken(t, rec)

	// Step-up innerhalb von 15 min: neue Codes ohne weitere Bestätigung.
	rec = a.call("POST", "/api/v1/auth/mfa/recovery-codes", "", part2, nil)
	if rec.Code != 200 || strings.Count(rec.Body.String(), "-") < 40 {
		t.Fatalf("regenerate: %d %s", rec.Code, rec.Body)
	}
	if _, err := a.e.Super.Exec(t.Context(), "UPDATE iam.sessions SET mfa_at = clock_timestamp() - interval '20 minutes' WHERE mfa_at IS NOT NULL"); err != nil {
		t.Fatal(err)
	}
	rec = a.call("DELETE", "/api/v1/auth/mfa/totp", "", part2, nil)
	if rec.Code != http.StatusForbidden || problemCode(t, rec) != "step_up_required" {
		t.Fatalf("remove without step-up: %d %s", rec.Code, rec.Body)
	}
	rec = a.call("POST", "/api/v1/auth/mfa/verify", `{"totp_code":"`+totp.Code(secret, step+1)+`"}`, part2, nil)
	if rec.Code != 200 || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("step-up: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if rec = a.call("DELETE", "/api/v1/auth/mfa/totp", "", part2, nil); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	// MFA-Pflicht ohne Faktor: zurück in die Einrichtung.
	rec = a.call("GET", "/api/v1/auth/sessions", "", part2, nil)
	if rec.Code != http.StatusForbidden || problemCode(t, rec) != "mfa_required" {
		t.Fatalf("after removal: %d %s", rec.Code, rec.Body)
	}
	if rec = a.call("GET", "/api/v1/auth/session", "", full, nil); rec.Code != 401 {
		t.Fatalf("other session after removal: %d", rec.Code)
	}
}

func TestMFAVerifyRateLimited(t *testing.T) {
	a := newAuthEnv(t)
	tok := a.setup(t)
	var last int
	for range authRateBurst + 1 {
		last = a.call("POST", "/api/v1/auth/mfa/verify", `{"totp_code":"123456"}`, tok, nil).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("verify not rate limited: %d", last)
	}
}
