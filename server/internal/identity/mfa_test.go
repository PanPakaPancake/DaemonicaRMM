package identity

import (
	"encoding/base32"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/audit"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/password"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/recovery"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/totp"
)

func auth(t *testing.T, s *Service, token string) *Session {
	t.Helper()
	sess, err := s.Authenticate(bg, token)
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	return sess
}

func decodeSecret(t *testing.T, b32 string) []byte {
	t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(b32)
	if err != nil || len(raw) != totp.SecretLen {
		t.Fatalf("secret %q: %v", b32, err)
	}
	return raw
}

// enrollTOTP richtet TOTP für den Admin aus setup ein und liefert Geheimnis,
// verwendeten Zeitschritt, Wiederherstellungscodes und das neue Token.
func enrollTOTP(t *testing.T, s *Service, token string) (secret []byte, step int64, codes []string, newToken string) {
	t.Helper()
	sess := auth(t, s, token)
	en, err := s.BeginTOTP(bg, sess, Meta{})
	if err != nil {
		t.Fatal(err)
	}
	secret = decodeSecret(t, en.Secret)
	step = totp.Step(time.Now())
	res, err := s.ConfirmTOTP(bg, sess, totp.Code(secret, step), Meta{})
	if err != nil {
		t.Fatal(err)
	}
	return secret, step, res.RecoveryCodes, res.Token
}

func TestTOTPEnrollment(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	a := setup(t, s)
	sess := auth(t, s, a.Token)
	if sess.State != StateMFAEnrollmentRequired {
		t.Fatalf("state after setup: %s", sess.State)
	}
	if _, err := s.ConfirmTOTP(bg, sess, "123456", Meta{}); !errors.Is(err, ErrNoEnrollment) {
		t.Fatalf("confirm without enrollment: %v", err)
	}
	en, err := s.BeginTOTP(bg, sess, Meta{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(en.URI, "otpauth://totp/DaemonicaRMM:admin?") || !strings.Contains(en.URI, "secret="+en.Secret) {
		t.Fatalf("uri %q", en.URI)
	}
	secret := decodeSecret(t, en.Secret)

	// Geheimnis nur verschlüsselt und an den Benutzer gebunden gespeichert.
	var stored string
	if err := e.Super.QueryRow(bg, "SELECT secret_sealed FROM iam.mfa_totp").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, "s1.t1.") || strings.Contains(stored, en.Secret) {
		t.Fatalf("stored secret not sealed: %q", stored)
	}
	if _, err := testKeys.Open(stored, totpAAD("00000000-0000-4000-8000-000000000000")); err == nil {
		t.Fatal("sealed secret opens for another user")
	}

	// Neuer Start ersetzt die offene Einrichtung: altes Geheimnis gilt nicht.
	en2, err := s.BeginTOTP(bg, sess, Meta{})
	if err != nil {
		t.Fatal(err)
	}
	if en2.Secret == en.Secret {
		t.Fatal("secret reused")
	}
	now := totp.Step(time.Now())
	if _, err := s.ConfirmTOTP(bg, sess, totp.Code(secret, now), Meta{}); !errors.Is(err, ErrMFAInvalid) {
		t.Fatalf("replaced secret accepted: %v", err)
	}
	secret = decodeSecret(t, en2.Secret)
	if _, err := s.ConfirmTOTP(bg, sess, "000000", Meta{}); !errors.Is(err, ErrMFAInvalid) && totp.Code(secret, now) != "000000" {
		t.Fatalf("wrong code: %v", err)
	}
	var failed int
	_ = e.Super.QueryRow(bg, "SELECT failed_count FROM iam.users").Scan(&failed)
	if failed < 1 {
		t.Fatal("wrong enrollment code not counted")
	}

	res, err := s.ConfirmTOTP(bg, sess, totp.Code(secret, now), Meta{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.RecoveryCodes) != recovery.Count || res.Token == "" || res.Session.State != StateComplete {
		t.Fatalf("result: codes=%d token=%v state=%s", len(res.RecoveryCodes), res.Token != "", res.Session.State)
	}
	_ = e.Super.QueryRow(bg, "SELECT failed_count FROM iam.users").Scan(&failed)
	if failed != 0 {
		t.Fatalf("failures not reset: %d", failed)
	}
	// Sitzung hat ein neues Token; das alte gilt nicht mehr (ASVS 7.2.4).
	if _, err := s.Authenticate(bg, a.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("old token still valid: %v", err)
	}
	if st := auth(t, s, res.Token).State; st != StateComplete {
		t.Fatalf("state after enrollment: %s", st)
	}
	// Codes nur als Hash gespeichert.
	var n int
	_ = e.Super.QueryRow(bg, "SELECT count(*) FROM iam.recovery_codes WHERE code_digest = $1", recovery.Digest(res.RecoveryCodes[0])).Scan(&n)
	if n != 1 {
		t.Fatal("recovery code digest missing")
	}
	_ = e.Super.QueryRow(bg, "SELECT count(*) FROM iam.recovery_codes WHERE position($1::bytea in code_digest) > 0", []byte(res.RecoveryCodes[0])).Scan(&n)
	if n != 0 {
		t.Fatal("recovery code stored in clear")
	}
	full := auth(t, s, res.Token)
	if _, err := s.BeginTOTP(bg, full, Meta{}); !errors.Is(err, ErrTOTPExists) {
		t.Fatalf("second enrollment: %v", err)
	}
	if _, err := s.ConfirmTOTP(bg, full, totp.Code(secret, now+1), Meta{}); !errors.Is(err, ErrTOTPExists) {
		t.Fatalf("second confirm: %v", err)
	}
	st, err := s.MFAStatus(bg, full)
	if err != nil || !st.TOTP || !st.Required || st.RecoveryCodesRemaining != 10 || st.StepUpUntil == nil {
		t.Fatalf("status %+v %v", st, err)
	}
}

func TestTOTPEnrollmentExpires(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	a := setup(t, s)
	sess := auth(t, s, a.Token)
	en, err := s.BeginTOTP(bg, sess, Meta{})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, e, "UPDATE iam.mfa_totp SET created_at = clock_timestamp() - interval '11 minutes'")
	code := totp.Code(decodeSecret(t, en.Secret), totp.Step(time.Now()))
	if _, err := s.ConfirmTOTP(bg, sess, code, Meta{}); !errors.Is(err, ErrNoEnrollment) {
		t.Fatalf("expired enrollment: %v", err)
	}
}

func TestMFALogin(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	a := setup(t, s)
	secret, step, codes, _ := enrollTOTP(t, s, a.Token)

	login := func() *Session {
		t.Helper()
		res, err := s.Login(bg, "admin", adminPW, Meta{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Session.State != StateMFARequired {
			t.Fatalf("state after login: %s", res.Session.State)
		}
		return auth(t, s, res.Token)
	}
	sess := login()
	if sess.State != StateMFARequired {
		t.Fatalf("state: %s", sess.State)
	}
	if _, err := s.VerifyMFA(bg, sess, "", "", Meta{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("no code: %v", err)
	}
	if _, err := s.VerifyMFA(bg, sess, "123456", codes[0], Meta{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("two codes: %v", err)
	}
	// Der Code der Einrichtung gilt nicht noch einmal (Wiederverwendung).
	if _, err := s.VerifyMFA(bg, sess, totp.Code(secret, step), "", Meta{}); !errors.Is(err, ErrMFAInvalid) {
		t.Fatalf("replayed code: %v", err)
	}
	res, err := s.VerifyMFA(bg, sess, totp.Code(secret, step+1), "", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Token == "" || res.Session.State != StateComplete || res.RecoveryCodesRemaining != nil {
		t.Fatalf("verify result %+v", res)
	}
	if st := auth(t, s, res.Token).State; st != StateComplete {
		t.Fatalf("state %s", st)
	}
	// Derselbe Code in einer zweiten Sitzung: abgewiesen.
	sess2 := login()
	if _, err := s.VerifyMFA(bg, sess2, totp.Code(secret, step+1), "", Meta{}); !errors.Is(err, ErrMFAInvalid) {
		t.Fatalf("code reused across sessions: %v", err)
	}
	// Wiederherstellungscode: genau einmal, in beliebiger Schreibweise.
	res2, err := s.VerifyMFA(bg, sess2, "", strings.ToLower(strings.ReplaceAll(codes[0], "-", " ")), Meta{})
	if err != nil {
		t.Fatal(err)
	}
	if res2.RecoveryCodesRemaining == nil || *res2.RecoveryCodesRemaining != 9 {
		t.Fatalf("remaining %v", res2.RecoveryCodesRemaining)
	}
	sess3 := login()
	if _, err := s.VerifyMFA(bg, sess3, "", codes[0], Meta{}); !errors.Is(err, ErrMFAInvalid) {
		t.Fatalf("recovery code reused: %v", err)
	}
	if _, err := s.VerifyMFA(bg, sess3, "", "keinCode", Meta{}); !errors.Is(err, ErrMFAInvalid) {
		t.Fatalf("malformed recovery code: %v", err)
	}
	// Deaktivierter Benutzer: Sitzung gilt nicht mehr.
	exec(t, e, "UPDATE iam.users SET status = 'disabled'")
	if _, err := s.VerifyMFA(bg, sess3, "", codes[1], Meta{}); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("disabled user: %v", err)
	}
}

func TestMFALockout(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	a := setup(t, s)
	secret, step, codes, _ := enrollTOTP(t, s, a.Token)
	res, err := s.Login(bg, "admin", adminPW, Meta{})
	if err != nil {
		t.Fatal(err)
	}
	sess := auth(t, s, res.Token)
	wrong := "000000"
	for _, c := range []string{totp.Code(secret, step+1), totp.Code(secret, step), totp.Code(secret, step-1)} {
		if c == wrong {
			wrong = "999999"
		}
	}
	for i := 1; i <= 10; i++ {
		if _, err := s.VerifyMFA(bg, sess, wrong, "", Meta{}); !errors.Is(err, ErrMFAInvalid) {
			t.Fatal(err)
		}
		exec(t, e, "UPDATE iam.users SET locked_until = clock_timestamp() - interval '1 second' WHERE failed_count < 10")
	}
	var cnt int
	var locked bool
	if err := e.Super.QueryRow(bg, "SELECT failed_count, locked_until > clock_timestamp() + interval '14 minutes' FROM iam.users").Scan(&cnt, &locked); err != nil {
		t.Fatal(err)
	}
	if cnt != 10 || !locked {
		t.Fatalf("count=%d locked=%v", cnt, locked)
	}
	// Gesperrt: richtiger Code und Wiederherstellungscode helfen nicht, der
	// Code wird nicht verbraucht, der Zähler steht.
	if _, err := s.VerifyMFA(bg, sess, totp.Code(secret, step+1), "", Meta{}); !errors.Is(err, ErrMFAInvalid) {
		t.Fatal("verified while locked")
	}
	if _, err := s.VerifyMFA(bg, sess, "", codes[0], Meta{}); !errors.Is(err, ErrMFAInvalid) {
		t.Fatal("recovery while locked")
	}
	_ = e.Super.QueryRow(bg, "SELECT count(*) FROM iam.recovery_codes WHERE used_at IS NULL").Scan(&cnt)
	if cnt != 10 {
		t.Fatalf("recovery code consumed while locked: %d left", cnt)
	}
	_ = e.Super.QueryRow(bg, "SELECT failed_count FROM iam.users").Scan(&cnt)
	if cnt != 10 {
		t.Fatalf("count moved during lock: %d", cnt)
	}
	// Die Passwort-Anmeldung ist ebenso gesperrt (gemeinsamer Zähler, D-12).
	if _, err := s.Login(bg, "admin", adminPW, Meta{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("password login during MFA lock")
	}
}

func TestStepUp(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	a := setup(t, s)
	secret, step, codes, tok := enrollTOTP(t, s, a.Token)
	other, err := s.Login(bg, "admin", adminPW, Meta{})
	if err != nil {
		t.Fatal(err)
	}

	// Frisch bestätigt: neue Codes ohne weitere Bestätigung.
	sess := auth(t, s, tok)
	newCodes, err := s.RegenerateRecoveryCodes(bg, sess, Meta{})
	if err != nil || len(newCodes) != recovery.Count {
		t.Fatalf("regenerate: %v", err)
	}
	// Alte Codes gelten nicht mehr.
	if _, err := s.VerifyMFA(bg, auth(t, s, other.Token), "", codes[0], Meta{}); !errors.Is(err, ErrMFAInvalid) {
		t.Fatalf("old recovery code accepted: %v", err)
	}

	// Bestätigung älter als 15 min: Step-up nötig.
	exec(t, e, "UPDATE iam.sessions SET mfa_at = clock_timestamp() - interval '16 minutes' WHERE mfa_at IS NOT NULL")
	sess = auth(t, s, tok)
	if sess.State != StateComplete {
		t.Fatalf("state %s", sess.State)
	}
	if _, err := s.RegenerateRecoveryCodes(bg, sess, Meta{}); !errors.Is(err, ErrStepUpRequired) {
		t.Fatalf("regenerate without step-up: %v", err)
	}
	if err := s.RemoveTOTP(bg, sess, Meta{}); !errors.Is(err, ErrStepUpRequired) {
		t.Fatalf("remove without step-up: %v", err)
	}
	if st, _ := s.MFAStatus(bg, sess); st.StepUpUntil != nil {
		t.Fatal("step-up window reported")
	}
	// Step-up in vollständiger Sitzung: kein neues Token nötig.
	res, err := s.VerifyMFA(bg, sess, totp.Code(secret, step+1), "", Meta{})
	if err != nil || res.Token != "" {
		t.Fatalf("step-up: token=%v err=%v", res != nil && res.Token != "", err)
	}
	sess = auth(t, s, tok)
	if err := s.RemoveTOTP(bg, sess, Meta{}); err != nil {
		t.Fatal(err)
	}
	// Letzter Faktor weg: Codes gelöscht, andere Sitzungen beendet,
	// MSP-Konto muss sofort neu einrichten.
	var n int
	_ = e.Super.QueryRow(bg, "SELECT count(*) FROM iam.recovery_codes").Scan(&n)
	if n != 0 {
		t.Fatalf("%d recovery codes left", n)
	}
	if _, err := s.Authenticate(bg, other.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("other session survived factor removal")
	}
	sess = auth(t, s, tok)
	if sess.State != StateMFAEnrollmentRequired {
		t.Fatalf("state after removal: %s", sess.State)
	}
	if err := s.RemoveTOTP(bg, sess, Meta{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
	if _, err := s.RegenerateRecoveryCodes(bg, sess, Meta{}); !errors.Is(err, ErrMFANotEnrolled) {
		t.Fatalf("regenerate without factor: %v", err)
	}
	if _, err := s.VerifyMFA(bg, sess, "123456", "", Meta{}); !errors.Is(err, ErrMFANotEnrolled) {
		t.Fatalf("verify without factor: %v", err)
	}
	// Neu einrichten geht; dabei entstehen wieder 10 Codes.
	en, err := s.BeginTOTP(bg, sess, Meta{})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := s.ConfirmTOTP(bg, sess, totp.Code(decodeSecret(t, en.Secret), totp.Step(time.Now())), Meta{})
	if err != nil || len(r2.RecoveryCodes) != recovery.Count {
		t.Fatalf("re-enroll: %v", err)
	}
}

func TestOptionalMFAForCustomer(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	setup(t, s)
	h, err := password.Hash(adminPW, testCfg().Hash)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, e, "INSERT INTO iam.users (login, display_name, kind, mfa_required, password_hash) VALUES ('kunde', 'K', 'customer', false, $1)", h)
	res, err := s.Login(bg, "kunde", adminPW, Meta{})
	if err != nil || res.Session.State != StateComplete {
		t.Fatalf("customer without MFA: %v %v", err, res)
	}
	// Freiwillig eingerichtet: ab dann bei jeder Anmeldung nötig.
	sess := auth(t, s, res.Token)
	en, err := s.BeginTOTP(bg, sess, Meta{})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.ConfirmTOTP(bg, sess, totp.Code(decodeSecret(t, en.Secret), totp.Step(time.Now())), Meta{})
	if err != nil || c.Token != "" || len(c.RecoveryCodes) != 10 {
		t.Fatalf("optional enroll: %v", err)
	}
	res, err = s.Login(bg, "kunde", adminPW, Meta{})
	if err != nil || res.Session.State != StateMFARequired {
		t.Fatalf("customer with MFA: %v %v", err, res.Session.State)
	}
}

func TestMFAWithoutKeyring(t *testing.T) {
	e := dbtest.New(t)
	cfg := testCfg()
	cfg.Secrets = nil
	s := New(e.App, e.Signer, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg)
	a := setup(t, s)
	if _, err := s.BeginTOTP(bg, auth(t, s, a.Token), Meta{}); !errors.Is(err, ErrMFAUnavailable) {
		t.Fatalf("no keyring: %v", err)
	}
}

func TestMFAAudit(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	a := setup(t, s)
	secret, step, codes, _ := enrollTOTP(t, s, a.Token)
	res, _ := s.Login(bg, "admin", adminPW, Meta{})
	sess := auth(t, s, res.Token)
	_, _ = s.VerifyMFA(bg, sess, "", "AAAAA-AAAAA-AAAAA-AAAAA-AAAAA", Meta{})
	if _, err := s.VerifyMFA(bg, sess, totp.Code(secret, step+1), "", Meta{}); err != nil {
		t.Fatal(err)
	}
	msp, _ := s.mspTenant(bg)
	var recs []audit.Record
	var v audit.Verification
	err := e.Signer.InTx(bg, e.App, []string{msp}, func(tx pgx.Tx) error {
		var err error
		if recs, err = audit.List(bg, tx, msp, 0, 100); err != nil {
			return err
		}
		v, err = audit.Verify(bg, tx, msp)
		return err
	})
	if err != nil || !v.OK {
		t.Fatalf("audit: %v %+v", err, v)
	}
	var got []string
	for _, r := range recs {
		if strings.HasPrefix(r.Action, "auth.mfa") {
			got = append(got, r.Action+":"+string(r.Outcome))
		}
		body := string(r.Details)
		for _, secretText := range append([]string{totp.EncodeSecret(secret), totp.Code(secret, step+1)}, codes...) {
			if strings.Contains(body, secretText) {
				t.Fatalf("secret in audit details: %s", body)
			}
		}
	}
	want := "auth.mfa_enroll_start:success auth.mfa_enroll:success auth.mfa_verify:success auth.mfa_verify:failure auth.mfa_verify:success"
	if strings.Join(got, " ") != want {
		t.Fatalf("audit actions:\n got %v\nwant %v", strings.Join(got, " "), want)
	}
}
