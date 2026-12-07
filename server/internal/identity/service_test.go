package identity

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/audit"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/dbtest"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/password"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/sealed"
	"github.com/jackc/pgx/v5"
)

var bg = context.Background()

const (
	adminPW = "Pferdestall Kerze Fahrrad Wolke 7"
	newPW   = "noch ein ganz anderes Passwort!"
)

var testKeys = func() *sealed.Keyring {
	key, err := sealed.NewKey()
	if err != nil {
		panic(err)
	}
	k, err := sealed.NewKeyring("t1", map[string][]byte{"t1": key})
	if err != nil {
		panic(err)
	}
	return k
}()

func testCfg() Config {
	c := DefaultConfig
	c.Hash = password.Params{MemoryKiB: 64, Time: 1, Threads: 1}
	c.Secrets = testKeys
	return c
}

func newSvc(t *testing.T, e *dbtest.Env) *Service {
	t.Helper()
	return New(e.App, e.Signer, slog.New(slog.NewTextHandler(io.Discard, nil)), testCfg())
}

// setup richtet MSP und ersten Admin ein und liefert dessen Login-Ergebnis.
func setup(t *testing.T, s *Service) *LoginResult {
	t.Helper()
	code, _, err := s.IssueSetupCode(bg)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.CompleteSetup(bg, SetupInput{
		Code: code, MSPName: "Beispiel IT", Login: "Admin", DisplayName: "Erika Muster", Password: adminPW,
	}, Meta{Client: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func exec(t *testing.T, e *dbtest.Env, sql string, args ...any) {
	t.Helper()
	if _, err := e.Super.Exec(bg, sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSetupFlow(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)

	if open, err := s.SetupRequired(bg); err != nil || !open {
		t.Fatalf("open=%v err=%v", open, err)
	}
	if _, err := s.Login(bg, "admin", adminPW, Meta{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("login before setup: %v", err)
	}
	old, _, err := s.IssueSetupCode(bg)
	if err != nil {
		t.Fatal(err)
	}
	code, exp, err := s.IssueSetupCode(bg)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(exp); d < 59*time.Minute || d > 61*time.Minute {
		t.Fatalf("expiry %v", d)
	}
	in := SetupInput{Code: code, MSPName: "Beispiel IT", Login: "Admin", DisplayName: "Erika Muster", Password: adminPW}

	// Älterer Code ist mit dem neuen ungültig geworden.
	bad := in
	bad.Code = old
	if _, err := s.CompleteSetup(bg, bad, Meta{}); !errors.Is(err, ErrSetupCode) {
		t.Fatalf("old code: %v", err)
	}
	bad.Code = "drmm_otl_" + strings.Repeat("A", 43)
	if _, err := s.CompleteSetup(bg, bad, Meta{}); !errors.Is(err, ErrSetupCode) {
		t.Fatalf("unknown code: %v", err)
	}
	bad.Code = "nonsense"
	if _, err := s.CompleteSetup(bg, bad, Meta{}); !errors.Is(err, ErrSetupCode) {
		t.Fatalf("malformed code: %v", err)
	}
	weak := in
	weak.Password = "zu kurz"
	var pe *PolicyError
	if _, err := s.CompleteSetup(bg, weak, Meta{}); !errors.As(err, &pe) {
		t.Fatalf("weak password: %v", err)
	}
	weak.Password = "Erika Muster ist die Beste!"
	if _, err := s.CompleteSetup(bg, weak, Meta{}); !errors.As(err, &pe) {
		t.Fatalf("password with name accepted: %v", err)
	}
	for _, l := range []string{"", "ab", "a b", "ädmin", strings.Repeat("a", 101)} {
		x := in
		x.Login = l
		if _, err := s.CompleteSetup(bg, x, Meta{}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("login %q: %v", l, err)
		}
	}

	res, err := s.CompleteSetup(bg, in, Meta{Client: "Mozilla/5.0\x00\x1b[31m"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Session.State != StateMFAEnrollmentRequired || res.Session.MSPRole != "platform_admin" || res.Session.Login != "admin" {
		t.Fatalf("session %+v", res.Session)
	}
	if !strings.HasPrefix(res.Token, "drmm_ses_") {
		t.Fatal("token format")
	}
	// Einrichtung ist jetzt geschlossen, Code verbraucht.
	if open, _ := s.SetupRequired(bg); open {
		t.Fatal("still open")
	}
	if _, err := s.CompleteSetup(bg, in, Meta{}); !errors.Is(err, ErrSetupClosed) {
		t.Fatalf("second setup: %v", err)
	}
	if _, _, err := s.IssueSetupCode(bg); !errors.Is(err, ErrSetupClosed) {
		t.Fatalf("issue after setup: %v", err)
	}
	// Nur Hashes gespeichert, Client bereinigt, genau ein MSP-Mandant.
	var hash, client string
	var tenants int
	if err := e.Super.QueryRow(bg, "SELECT password_hash FROM iam.users").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") || strings.Contains(hash, adminPW) {
		t.Fatal("password not hashed")
	}
	if err := e.Super.QueryRow(bg, "SELECT client FROM iam.sessions").Scan(&client); err != nil {
		t.Fatal(err)
	}
	if client != "Mozilla/5.0[31m" {
		t.Fatalf("client %q", client)
	}
	if err := e.Super.QueryRow(bg, "SELECT count(*) FROM core.tenants WHERE kind = 'msp'").Scan(&tenants); err != nil || tenants != 1 {
		t.Fatalf("msp tenants %d %v", tenants, err)
	}
	var digests int
	if err := e.Super.QueryRow(bg, "SELECT count(*) FROM iam.sessions WHERE token_digest = sha256($1::bytea)", []byte(res.Token)).Scan(&digests); err != nil || digests != 1 {
		t.Fatalf("token digest not stored as sha256: %d %v", digests, err)
	}
}

func TestSetupRace(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	code, _, err := s.IssueSetupCode(bg)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.CompleteSetup(bg, SetupInput{
				Code: code, MSPName: "MSP", Login: "admin" + string(rune('a'+i)), DisplayName: "A", Password: adminPW,
			}, Meta{})
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	ok := 0
	for err := range results {
		if err == nil {
			ok++
		} else if !errors.Is(err, ErrSetupCode) && !errors.Is(err, ErrSetupClosed) {
			t.Errorf("unexpected: %v", err)
		}
	}
	var users int
	_ = e.Super.QueryRow(bg, "SELECT count(*) FROM iam.users").Scan(&users)
	if ok != 1 || users != 1 {
		t.Fatalf("ok=%d users=%d", ok, users)
	}
}

func TestLoginAndAuthenticate(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	setup(t, s)

	for _, c := range []struct{ login, pw string }{
		{"admin", "falsch falsch falsch"}, {"niemand", adminPW}, {"", adminPW}, {"admin", ""},
		{"admin", strings.Repeat("x", 2000)}, {"ADMIN ", strings.ToUpper(adminPW)},
	} {
		if _, err := s.Login(bg, c.login, c.pw, Meta{}); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%q: %v", c.login, err)
		}
	}
	// Groß-/Kleinschreibung und Leerzeichen am Namen sind egal, am Passwort nicht.
	res, err := s.Login(bg, " ADMIN", adminPW, Meta{})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := s.Authenticate(bg, res.Token)
	if err != nil || sess.UserID != res.Session.UserID || sess.State != StateMFAEnrollmentRequired {
		t.Fatalf("auth: %+v %v", sess, err)
	}
	for _, tok := range []string{"", "x", res.Token + "A", strings.Replace(res.Token, "ses", "pat", 1), "drmm_ses_" + strings.Repeat("A", 43)} {
		if _, err := s.Authenticate(bg, tok); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%q accepted: %v", tok, err)
		}
	}
	// Leerlauf und absolute Laufzeit, Widerruf, deaktivierter Benutzer.
	exec(t, e, "UPDATE iam.sessions SET idle_expires_at = clock_timestamp() - interval '1 second' WHERE id = $1", sess.ID)
	if _, err := s.Authenticate(bg, res.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("idle-expired session accepted")
	}
	res2, _ := s.Login(bg, "admin", adminPW, Meta{})
	exec(t, e, "UPDATE iam.sessions SET expires_at = clock_timestamp() - interval '1 second', idle_expires_at = clock_timestamp() - interval '1 second' WHERE id = $1", res2.Session.ID)
	if _, err := s.Authenticate(bg, res2.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("expired session accepted")
	}
	res3, _ := s.Login(bg, "admin", adminPW, Meta{})
	if err := s.Logout(bg, &res3.Session, Meta{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(bg, res3.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("logged-out session accepted")
	}
	res4, _ := s.Login(bg, "admin", adminPW, Meta{})
	exec(t, e, "UPDATE iam.users SET status = 'disabled'")
	if _, err := s.Authenticate(bg, res4.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("session of disabled user accepted")
	}
	if _, err := s.Login(bg, "admin", adminPW, Meta{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("disabled user logged in")
	}
}

func TestIdleExtensionCapped(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	res := setup(t, s)
	// Kurz vor dem absoluten Ende: Leerlauf darf nicht darüber hinaus verlängert werden.
	exec(t, e, `UPDATE iam.sessions SET expires_at = clock_timestamp() + interval '5 minutes',
	            idle_expires_at = clock_timestamp() + interval '1 minute', last_seen_at = clock_timestamp() - interval '10 minutes'`)
	sess, err := s.Authenticate(bg, res.Token)
	if err != nil {
		t.Fatal(err)
	}
	if !sess.IdleExpiresAt.Equal(sess.ExpiresAt) {
		t.Fatalf("idle %v beyond/below max %v", sess.IdleExpiresAt, sess.ExpiresAt)
	}
}

func TestNextFailure(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var cnt int32
	var since *time.Time
	wantLock := map[int32]time.Duration{5: time.Second, 6: 2 * time.Second, 7: 4 * time.Second, 8: 8 * time.Second, 9: 16 * time.Second, 10: 15 * time.Minute, 11: 15 * time.Minute}
	for i := int32(1); i <= 11; i++ {
		c, s, lock := nextFailure(cnt, since, now)
		if c != i || !s.Equal(now) {
			t.Fatalf("step %d: count %d since %v", i, c, s)
		}
		d, want := wantLock[i]
		if want != (lock != nil) || (lock != nil && lock.Sub(now) != d) {
			t.Fatalf("step %d: lock %v want %v", i, lock, d)
		}
		cnt, since = c, &s
	}
	// Nach Ablauf des Fensters beginnt die Zählung neu.
	c, s, lock := nextFailure(cnt, since, now.Add(16*time.Minute))
	if c != 1 || !s.Equal(now.Add(16*time.Minute)) || lock != nil {
		t.Fatalf("window reset: %d %v %v", c, s, lock)
	}
}

func TestLockout(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	setup(t, s)
	unlockDelay := func() {
		// Wartezeit nach Fehlversuch 5–9 überspringen, Zähler bleibt.
		exec(t, e, "UPDATE iam.users SET locked_until = clock_timestamp() - interval '1 second' WHERE failed_count < 10")
	}
	for i := 1; i <= 10; i++ {
		if _, err := s.Login(bg, "admin", "falsches Passwort Nummer x", Meta{}); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal(err)
		}
		unlockDelay()
	}
	var cnt int
	var locked bool
	if err := e.Super.QueryRow(bg, "SELECT failed_count, locked_until > clock_timestamp() + interval '14 minutes' FROM iam.users").Scan(&cnt, &locked); err != nil {
		t.Fatal(err)
	}
	if cnt != 10 || !locked {
		t.Fatalf("count=%d locked=%v", cnt, locked)
	}
	// Gesperrt: auch das richtige Passwort hilft nicht, Zähler läuft nicht weiter.
	if _, err := s.Login(bg, "admin", adminPW, Meta{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("locked account logged in")
	}
	if err := e.Super.QueryRow(bg, "SELECT failed_count FROM iam.users").Scan(&cnt); err != nil || cnt != 10 {
		t.Fatalf("count moved during lock: %d", cnt)
	}
	// Während einer Verzögerung (Fehlversuch 5–9) ebenso.
	exec(t, e, "UPDATE iam.users SET failed_count = 5, locked_until = clock_timestamp() + interval '1 minute'")
	if _, err := s.Login(bg, "admin", adminPW, Meta{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("login during delay")
	}
	// Nach Ablauf: Anmeldung klappt, Zähler zurückgesetzt.
	exec(t, e, "UPDATE iam.users SET locked_until = clock_timestamp() - interval '1 second'")
	if _, err := s.Login(bg, "admin", adminPW, Meta{}); err != nil {
		t.Fatal(err)
	}
	if err := e.Super.QueryRow(bg, "SELECT failed_count FROM iam.users").Scan(&cnt); err != nil || cnt != 0 {
		t.Fatalf("count not reset: %d", cnt)
	}
}

func TestRehashOnLogin(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	setup(t, s)
	s2 := New(e.App, e.Signer, slog.New(slog.NewTextHandler(io.Discard, nil)), func() Config {
		c := testCfg()
		c.Hash.MemoryKiB = 128
		return c
	}())
	if _, err := s2.Login(bg, "admin", adminPW, Meta{}); err != nil {
		t.Fatal(err)
	}
	var hash string
	_ = e.Super.QueryRow(bg, "SELECT password_hash FROM iam.users").Scan(&hash)
	if !strings.Contains(hash, "m=128,") {
		t.Fatalf("not rehashed: %s", hash)
	}
}

func TestSessionsAreOwnerScoped(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	a := setup(t, s)
	// Zweiter Benutzer (Teil 3 bringt die Benutzerverwaltung; hier direkt).
	h, _ := password.Hash(newPW, testCfg().Hash)
	exec(t, e, "INSERT INTO iam.users (login, display_name, kind, msp_role, password_hash) VALUES ('tech', 'T', 'msp', 'technician', $1)", h)
	b, err := s.Login(bg, "tech", newPW, Meta{})
	if err != nil {
		t.Fatal(err)
	}
	// A kann B's Sitzung weder sehen noch beenden (IDOR).
	list, err := s.ListSessions(bg, &a.Session)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range list {
		if it.ID == b.Session.ID {
			t.Fatal("foreign session listed")
		}
	}
	if err := s.RevokeSession(bg, &a.Session, b.Session.ID, Meta{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign revoke: %v", err)
	}
	if err := s.RevokeSession(bg, &a.Session, "kein-uuid", Meta{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad id: %v", err)
	}
	if _, err := s.Authenticate(bg, b.Token); err != nil {
		t.Fatal("B's session was affected")
	}
	// Eigene zweite Sitzung beenden; "alle anderen" lässt die aktuelle bestehen.
	a2, _ := s.Login(bg, "admin", adminPW, Meta{})
	a3, _ := s.Login(bg, "admin", adminPW, Meta{})
	if err := s.RevokeSession(bg, &a.Session, a2.Session.ID, Meta{}); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeSession(bg, &a.Session, a2.Session.ID, Meta{}); !errors.Is(err, ErrNotFound) {
		t.Fatal("double revoke")
	}
	n, err := s.RevokeOtherSessions(bg, &a.Session, Meta{})
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if _, err := s.Authenticate(bg, a3.Token); err == nil {
		t.Fatal("other session alive")
	}
	if _, err := s.Authenticate(bg, a.Token); err != nil {
		t.Fatal("current session revoked")
	}
	list, _ = s.ListSessions(bg, &a.Session)
	cur := 0
	for _, it := range list {
		if it.Current {
			cur++
			if !it.Active || it.ID != a.Session.ID {
				t.Fatal("current entry wrong")
			}
		} else if it.Active {
			t.Fatal("revoked session shown active")
		}
	}
	if cur != 1 || len(list) != 3 {
		t.Fatalf("cur=%d len=%d", cur, len(list))
	}
}

func TestChangePassword(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	a := setup(t, s)
	other, _ := s.Login(bg, "admin", adminPW, Meta{})

	var pe *PolicyError
	if err := s.ChangePassword(bg, &a.Session, adminPW, "kurz", Meta{}); !errors.As(err, &pe) {
		t.Fatalf("weak: %v", err)
	}
	if err := s.ChangePassword(bg, &a.Session, "falsches aktuelles Passwort", newPW, Meta{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong current: %v", err)
	}
	var cnt int
	_ = e.Super.QueryRow(bg, "SELECT failed_count FROM iam.users").Scan(&cnt)
	if cnt != 1 {
		t.Fatalf("failure not counted: %d", cnt)
	}
	if err := s.ChangePassword(bg, &a.Session, adminPW, newPW, Meta{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(bg, other.Token); err == nil {
		t.Fatal("other session survived password change")
	}
	if _, err := s.Authenticate(bg, a.Token); err != nil {
		t.Fatal("current session revoked")
	}
	if _, err := s.Login(bg, "admin", adminPW, Meta{}); err == nil {
		t.Fatal("old password works")
	}
	if _, err := s.Login(bg, "admin", newPW, Meta{}); err != nil {
		t.Fatal(err)
	}
}

func TestAuditTrail(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	a := setup(t, s)
	_, _ = s.Login(bg, "admin", "falsch falsch falsch falsch", Meta{RequestID: strings.Repeat("ab", 16)})
	_, _ = s.Login(bg, "unbekannt", adminPW, Meta{})
	_ = s.Logout(bg, &a.Session, Meta{})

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
	if err != nil {
		t.Fatal(err)
	}
	if !v.OK {
		t.Fatalf("chain broken: %+v", v)
	}
	var actions []string
	for _, r := range recs {
		actions = append(actions, r.Action+":"+string(r.Outcome))
		body := string(r.Details)
		if strings.Contains(body, adminPW) || strings.Contains(body, "drmm_") || strings.Contains(body, "unbekannt") {
			t.Fatalf("secret or login name in audit: %s", body)
		}
	}
	want := []string{"auth.setup:success", "auth.session_create:success", "auth.login:failure", "auth.login:failure", "auth.logout:success"}
	if strings.Join(actions, ",") != strings.Join(want, ",") {
		t.Fatalf("audit %v", actions)
	}
}

// TestEveryFailurePathHashes: Ohne passenden Hash (unbekannter Name,
// deaktiviert, gesperrt, kein Passwort) wird trotzdem ein Hash geprüft,
// damit die Antwortzeit nichts verrät (ASVS 6.3.8).
func TestEveryFailurePathHashes(t *testing.T) {
	e := dbtest.New(t)
	s := newSvc(t, e)
	setup(t, s)
	var calls int
	orig := verifyDummy
	verifyDummy = func(pw string, p password.Params) { calls++; orig(pw, p) }
	defer func() { verifyDummy = orig }()

	check := func(name, login string, prep string) {
		t.Helper()
		if prep != "" {
			exec(t, e, prep)
		}
		calls = 0
		if _, err := s.Login(bg, login, adminPW, Meta{}); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("%s: %v", name, err)
		}
		if calls != 1 {
			t.Errorf("%s: %d Dummy-Prüfungen", name, calls)
		}
	}
	check("unbekannt", "niemand", "")
	check("ungültiger Name", "ä", "")
	check("gesperrt", "admin", "UPDATE iam.users SET locked_until = clock_timestamp() + interval '1 hour'")
	check("deaktiviert", "admin", "UPDATE iam.users SET locked_until = NULL, status = 'disabled'")
	check("ohne Passwort", "admin", "UPDATE iam.users SET status = 'active', password_hash = NULL")
}
