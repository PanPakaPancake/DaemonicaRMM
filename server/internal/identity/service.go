// Package identity implementiert Anmeldung, Sitzungen und die
// Ersteinrichtung (Phase 1 / M5, Teil 1). Entscheidungen: D-01, D-02, D-06,
// D-09 bis D-14 in docs/adr/PHASE1_DECISIONS.md; ADR-0024.
//
// Grundsätze:
//   - Fehlermeldungen nach außen verraten nie, ob ein Benutzer existiert,
//     gesperrt oder deaktiviert ist (ASVS 6.3.8). Auch die Laufzeit ist
//     gleich: Ohne passenden Benutzer wird ein Dummy-Hash geprüft.
//   - Gespeichert werden nur Hashes (Passwort: Argon2id; Sitzungs- und
//     Einmal-Token: SHA-256 von 256 Zufallsbits).
//   - Alle Zeiten (Sitzungsablauf, Sperren) nach der Datenbankuhr.
//   - Jede sicherheitsrelevante Aktion steht im Audit-Log des MSP-Mandanten,
//     in derselben Transaktion wie die Änderung.
package identity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/audit"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/coredb"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/pgid"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/tenantctx"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/opaque"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/password"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/sealed"
)

// Config enthält Laufzeiten und Kostenparameter.
type Config struct {
	IdleTimeout  time.Duration // D-02: 30 min
	MaxSession   time.Duration // D-02: 12 h
	SetupCodeTTL time.Duration // D-06: 60 min
	Hash         password.Params
	// Secrets verschlüsselt TOTP-Geheimnisse. nil: TOTP nicht verfügbar
	// (der Server startet ohne Schlüssel nicht, siehe cmd/serve.go).
	Secrets *sealed.Keyring
}

// DefaultConfig folgt den Entscheidungen D-02 und D-06.
var DefaultConfig = Config{
	IdleTimeout:  30 * time.Minute,
	MaxSession:   12 * time.Hour,
	SetupCodeTTL: 60 * time.Minute,
	Hash:         password.DefaultParams,
}

// Fehlversuche (D-12).
const (
	failureWindow    = 15 * time.Minute
	delayAfter       = 5  // ab dem 5. Fehlversuch wachsende Wartezeit
	lockAfter        = 10 // nach 10 Fehlversuchen im Fenster ...
	lockDuration     = 15 * time.Minute
	touchGranularity = time.Minute // last_seen höchstens einmal pro Minute schreiben
)

var (
	// ErrInvalidCredentials deckt falschen Namen, falsches Passwort, gesperrte
	// und deaktivierte Konten gleichermaßen ab.
	ErrInvalidCredentials = errors.New("identity: Anmeldung fehlgeschlagen")
	ErrUnauthenticated    = errors.New("identity: nicht angemeldet")
	ErrSetupClosed        = errors.New("identity: Einrichtung bereits abgeschlossen")
	ErrSetupCode          = errors.New("identity: Einrichtungscode ungültig oder abgelaufen")
	ErrNotFound           = errors.New("identity: nicht gefunden")
	ErrInvalidInput       = errors.New("identity: ungültige Eingabe")
)

// PolicyError meldet ein neues Passwort, das die Regeln (D-13) verletzt.
type PolicyError struct{ Violations []password.Violation }

func (e *PolicyError) Error() string {
	return fmt.Sprintf("identity: Passwortregeln verletzt: %v", e.Violations)
}

// State ist der Anmeldezustand einer Sitzung.
type State string

const (
	StateComplete              State = "complete"
	StateMFARequired           State = "mfa_required"
	StateMFAEnrollmentRequired State = "mfa_enrollment_required"
)

// Session ist eine gültige Sitzung mit Benutzerangaben.
type Session struct {
	ID            string
	UserID        string
	Login         string
	DisplayName   string
	Kind          string
	MSPRole       string
	MFARequired   bool
	HasMFA        bool // mindestens ein bestätigter Faktor
	MFAAt         *time.Time
	CreatedAt     time.Time
	ExpiresAt     time.Time
	IdleExpiresAt time.Time
	State         State
}

// Meta sind Angaben zur Anfrage für Audit und Sitzungsliste.
type Meta struct {
	RequestID string
	Client    string // User-Agent; wird gekürzt und bereinigt
}

// LoginResult enthält das Sitzungstoken (nur für das Cookie) und die Sitzung.
type LoginResult struct {
	Token   string
	Session Session
}

// Service ist der Einstiegspunkt des Moduls.
type Service struct {
	pool   *pgxpool.Pool
	signer *tenantctx.Signer
	log    *slog.Logger
	cfg    Config

	mu    sync.Mutex
	mspID string // nach der Einrichtung unveränderlich, daher zwischengespeichert
}

// New erzeugt den Service. pool muss als daemonica_app verbunden sein.
func New(pool *pgxpool.Pool, signer *tenantctx.Signer, log *slog.Logger, cfg Config) *Service {
	return &Service{pool: pool, signer: signer, log: log, cfg: cfg}
}

// verifyDummy ist in Tests ersetzbar, um nachzuweisen, dass jeder
// Fehlerpfad dieselbe Hash-Arbeit leistet (ASVS 6.3.8).
var verifyDummy = password.VerifyDummy

var loginRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._@+-]{2,99}$`)

// NormalizeLogin bringt einen Anmeldenamen in die gespeicherte Form oder
// liefert "" bei ungültiger Form.
func NormalizeLogin(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if !loginRe.MatchString(s) {
		return ""
	}
	return s
}

// mspTenant liefert die ID des MSP-Mandanten ("" vor der Einrichtung).
func (s *Service) mspTenant(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mspID != "" {
		return s.mspID, nil
	}
	id, err := coredb.New(s.pool).MSPTenantID(ctx)
	if err != nil {
		return "", fmt.Errorf("identity: MSP-Mandant: %w", err)
	}
	s.mspID = id
	return id, nil
}

// inMSP führt fn in einer Transaktion mit dem Kontext des MSP-Mandanten aus.
func (s *Service) inMSP(ctx context.Context, fn func(q *coredb.Queries, tx pgx.Tx, msp string) error) error {
	msp, err := s.mspTenant(ctx)
	if err != nil {
		return err
	}
	if msp == "" {
		return ErrUnauthenticated
	}
	return s.signer.InTx(ctx, s.pool, []string{msp}, func(tx pgx.Tx) error {
		return fn(coredb.New(tx), tx, msp)
	})
}

// ---------------------------------------------------------------------------
// Ersteinrichtung (D-06)

// SetupRequired meldet, ob noch kein Benutzer existiert.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	n, err := coredb.New(s.pool).CountUsers(ctx)
	if err != nil {
		return false, fmt.Errorf("identity: %w", err)
	}
	return n == 0, nil
}

// IssueSetupCode erzeugt einen neuen Einrichtungscode und macht ältere
// ungültig. Nur solange noch kein Benutzer existiert.
func (s *Service) IssueSetupCode(ctx context.Context) (code string, expires time.Time, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := coredb.New(tx)
		n, err := q.CountUsers(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrSetupClosed
		}
		if err := q.ExpireOpenSetupCodes(ctx); err != nil {
			return err
		}
		tok, digest, err := opaque.New(opaque.OneTime)
		if err != nil {
			return err
		}
		row, err := q.CreateOneTimeCode(ctx, coredb.CreateOneTimeCodeParams{
			Purpose: "setup", TokenDigest: digest, Ttl: interval(s.cfg.SetupCodeTTL),
		})
		if err != nil {
			return err
		}
		code, expires = tok, row.ExpiresAt.Time
		return nil
	})
	return code, expires, err
}

// SetupInput sind die Angaben für den ersten Administrator.
type SetupInput struct {
	Code        string
	MSPName     string
	Login       string
	DisplayName string
	Password    string
}

// CompleteSetup legt MSP-Mandant und ersten Plattform-Administrator an und
// meldet ihn an. Der Code wird dabei verbraucht.
func (s *Service) CompleteSetup(ctx context.Context, in SetupInput, meta Meta) (*LoginResult, error) {
	login := NormalizeLogin(in.Login)
	if login == "" || !validText(in.MSPName, 200) || !validText(in.DisplayName, 200) {
		return nil, ErrInvalidInput
	}
	if v := password.Check(in.Password, contextWords(login, in.DisplayName, in.MSPName)); len(v) > 0 {
		return nil, &PolicyError{Violations: v}
	}
	digest, err := opaque.Parse(in.Code, opaque.OneTime)
	if err != nil {
		return nil, ErrSetupCode
	}
	hash, err := password.Hash(in.Password, s.cfg.Hash)
	if err != nil {
		return nil, err
	}
	mspID := uuid.NewString()
	var res *LoginResult
	err = s.signer.InTx(ctx, s.pool, []string{mspID}, func(tx pgx.Tx) error {
		q := coredb.New(tx)
		n, err := q.CountUsers(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrSetupClosed
		}
		if _, err := q.UseOneTimeCode(ctx, coredb.UseOneTimeCodeParams{TokenDigest: digest, Purpose: "setup"}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrSetupCode
			}
			return err
		}
		mspUUID, _ := pgid.Parse(mspID)
		if err := q.CreateMSPTenant(ctx, coredb.CreateMSPTenantParams{ID: mspUUID, Name: in.MSPName}); err != nil {
			return err
		}
		userID, err := q.CreateUser(ctx, coredb.CreateUserParams{
			Login: login, DisplayName: in.DisplayName, Kind: "msp",
			MspRole: pgid.Text("platform_admin"), PasswordHash: pgid.Text(hash), MfaRequired: true,
		})
		if err != nil {
			return err
		}
		uid := pgid.String(userID)
		if err := s.audit(ctx, tx, mspID, uid, "auth.setup", "user", uid, audit.Success, meta, nil); err != nil {
			return err
		}
		res, err = s.newSession(ctx, q, tx, mspID, userID, meta)
		if err != nil {
			return err
		}
		res.Session.Login, res.Session.DisplayName, res.Session.Kind = login, in.DisplayName, "msp"
		res.Session.MSPRole, res.Session.MFARequired = "platform_admin", true
		res.Session.State = stateOf(&res.Session)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.mspID = mspID
	s.mu.Unlock()
	s.log.Info("setup_completed", slog.String("user_id", res.Session.UserID))
	return res, nil
}

// ---------------------------------------------------------------------------
// Anmeldung (D-12)

// Login prüft Benutzername und Passwort. Bei Erfolg entsteht eine neue
// Sitzung; ob noch MFA fehlt, steht in Session.State.
func (s *Service) Login(ctx context.Context, loginName, pw string, meta Meta) (*LoginResult, error) {
	login := NormalizeLogin(loginName)
	msp, err := s.mspTenant(ctx)
	if err != nil {
		return nil, err
	}
	if login == "" || msp == "" || len(pw) > password.MaxInputBytes {
		verifyDummy(pw, s.cfg.Hash)
		return nil, ErrInvalidCredentials
	}
	var res *LoginResult
	authErr := ErrInvalidCredentials
	err = s.signer.InTx(ctx, s.pool, []string{msp}, func(tx pgx.Tx) error {
		q := coredb.New(tx)
		u, err := q.GetUserForLogin(ctx, login)
		if errors.Is(err, pgx.ErrNoRows) {
			verifyDummy(pw, s.cfg.Hash)
			return s.auditSystem(ctx, tx, msp, "auth.login", audit.Failure, meta, map[string]any{"reason": "unknown_user"})
		}
		if err != nil {
			return err
		}
		uid := pgid.String(u.ID)
		now := u.DbNow.Time
		fail := func(reason string, extra map[string]any) error {
			d := map[string]any{"reason": reason}
			for k, v := range extra {
				d[k] = v
			}
			return s.audit(ctx, tx, msp, uid, "auth.login", "user", uid, audit.Failure, meta, d)
		}
		switch {
		case u.Status != "active":
			verifyDummy(pw, s.cfg.Hash)
			return fail("disabled", nil)
		case u.LockedUntil.Valid && u.LockedUntil.Time.After(now):
			// Während der Sperre wird nicht geprüft und nicht weitergezählt.
			verifyDummy(pw, s.cfg.Hash)
			return fail("locked", nil)
		case !u.PasswordHash.Valid:
			verifyDummy(pw, s.cfg.Hash)
			return fail("no_password", nil)
		}
		ok, rehash, verr := password.Verify(pw, u.PasswordHash.String, s.cfg.Hash)
		if verr != nil {
			s.log.Error("password_hash_invalid", slog.String("user_id", uid))
		}
		if !ok {
			var since *time.Time
			if u.FailedSince.Valid {
				since = &u.FailedSince.Time
			}
			cnt, newSince, lock := nextFailure(u.FailedCount, since, now)
			if err := q.RecordLoginFailure(ctx, coredb.RecordLoginFailureParams{
				ID: u.ID, FailedCount: cnt, FailedSince: ts(&newSince), LockedUntil: ts(lock),
			}); err != nil {
				return err
			}
			return fail("wrong_password", map[string]any{"failed_count": cnt, "locked": lock != nil && cnt >= lockAfter})
		}
		var newHash pgtype.Text
		if rehash {
			if h, err := password.Hash(pw, s.cfg.Hash); err == nil {
				newHash = pgid.Text(h)
			}
		}
		if err := q.RecordLoginSuccess(ctx, coredb.RecordLoginSuccessParams{ID: u.ID, NewHash: newHash}); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, msp, uid, "auth.login", "user", uid, audit.Success, meta, nil); err != nil {
			return err
		}
		res, err = s.newSession(ctx, q, tx, msp, u.ID, meta)
		if err != nil {
			return err
		}
		res.Session.Login, res.Session.DisplayName, res.Session.Kind = u.Login, u.DisplayName, u.Kind
		res.Session.MSPRole, res.Session.MFARequired = u.MspRole.String, u.MfaRequired
		res.Session.HasMFA = u.HasMfa
		res.Session.State = stateOf(&res.Session)
		authErr = nil
		return nil
	})
	if err != nil {
		return nil, err
	}
	if authErr != nil {
		return nil, authErr
	}
	return res, nil
}

// nextFailure berechnet Zähler, Fensterbeginn und Sperre nach einem
// Fehlversuch (D-12): Fenster 15 min; ab dem 5. Fehlversuch 1, 2, 4, 8,
// 16 s Wartezeit; ab dem 10. eine Sperre von 15 min.
func nextFailure(count int32, since *time.Time, now time.Time) (int32, time.Time, *time.Time) {
	if since == nil || now.Sub(*since) > failureWindow {
		count, since = 0, &now
	}
	count++
	var lock *time.Time
	switch {
	case count >= lockAfter:
		t := now.Add(lockDuration)
		lock = &t
	case count >= delayAfter:
		t := now.Add(time.Second << (count - delayAfter))
		lock = &t
	}
	return count, *since, lock
}

func (s *Service) newSession(ctx context.Context, q *coredb.Queries, tx pgx.Tx, msp string, userID pgtype.UUID, meta Meta) (*LoginResult, error) {
	tok, digest, err := opaque.New(opaque.Session)
	if err != nil {
		return nil, err
	}
	row, err := q.CreateSession(ctx, coredb.CreateSessionParams{
		UserID: userID, TokenDigest: digest,
		Idle: interval(s.cfg.IdleTimeout), MaxAge: interval(s.cfg.MaxSession),
		Client: pgid.Text(cleanClient(meta.Client)),
	})
	if err != nil {
		return nil, err
	}
	uid := pgid.String(userID)
	sid := pgid.String(row.ID)
	if err := s.audit(ctx, tx, msp, uid, "auth.session_create", "session", sid, audit.Success, meta, nil); err != nil {
		return nil, err
	}
	return &LoginResult{Token: tok, Session: Session{
		ID: sid, UserID: uid, CreatedAt: row.CreatedAt.Time,
		ExpiresAt: row.ExpiresAt.Time, IdleExpiresAt: row.IdleExpiresAt.Time,
	}}, nil
}

// ---------------------------------------------------------------------------
// Sitzungen

// Authenticate prüft ein Sitzungstoken aus dem Cookie und verlängert den
// Leerlauf-Ablauf.
func (s *Service) Authenticate(ctx context.Context, token string) (*Session, error) {
	digest, err := opaque.Parse(token, opaque.Session)
	if err != nil {
		return nil, ErrUnauthenticated
	}
	q := coredb.New(s.pool)
	row, err := q.GetActiveSessionByDigest(ctx, digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, fmt.Errorf("identity: %w", err)
	}
	sess := &Session{
		ID: pgid.String(row.ID), UserID: pgid.String(row.UserID), Login: row.Login,
		DisplayName: row.DisplayName, Kind: row.Kind, MSPRole: row.MspRole.String,
		MFARequired: row.MfaRequired, HasMFA: row.HasMfa, CreatedAt: row.CreatedAt.Time,
		ExpiresAt: row.ExpiresAt.Time, IdleExpiresAt: row.IdleExpiresAt.Time,
	}
	if row.MfaAt.Valid {
		t := row.MfaAt.Time
		sess.MFAAt = &t
	}
	sess.State = stateOf(sess)
	if time.Since(row.LastSeenAt.Time) >= touchGranularity || row.IdleExpiresAt.Time.Sub(row.LastSeenAt.Time) < s.cfg.IdleTimeout-touchGranularity {
		idle, err := q.TouchSession(ctx, coredb.TouchSessionParams{ID: row.ID, Idle: interval(s.cfg.IdleTimeout)})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil, ErrUnauthenticated // zwischenzeitlich widerrufen
		case err != nil:
			return nil, fmt.Errorf("identity: %w", err)
		}
		sess.IdleExpiresAt = idle.Time
	}
	return sess, nil
}

// Logout widerruft die aktuelle Sitzung.
func (s *Service) Logout(ctx context.Context, sess *Session, meta Meta) error {
	return s.inMSP(ctx, func(q *coredb.Queries, tx pgx.Tx, msp string) error {
		sid, uid, err := ids(sess.ID, sess.UserID)
		if err != nil {
			return err
		}
		if _, err := q.RevokeSession(ctx, coredb.RevokeSessionParams{ID: sid, UserID: uid, RevokeReason: pgid.Text("logout")}); err != nil {
			return err
		}
		return s.audit(ctx, tx, msp, sess.UserID, "auth.logout", "session", sess.ID, audit.Success, meta, nil)
	})
}

// SessionListItem ist ein Eintrag der eigenen Sitzungsliste.
type SessionListItem struct {
	ID           string
	CreatedAt    time.Time
	LastSeenAt   time.Time
	ExpiresAt    time.Time
	Active       bool
	Current      bool
	Client       string
	RevokeReason string
}

// ListSessions liefert die Sitzungen des angemeldeten Benutzers.
func (s *Service) ListSessions(ctx context.Context, sess *Session) ([]SessionListItem, error) {
	uid, err := pgid.Parse(sess.UserID)
	if err != nil {
		return nil, err
	}
	q := coredb.New(s.pool)
	now, err := q.DBNow(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListUserSessions(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := make([]SessionListItem, 0, len(rows))
	for _, r := range rows {
		id := pgid.String(r.ID)
		end := r.ExpiresAt.Time
		if r.IdleExpiresAt.Time.Before(end) {
			end = r.IdleExpiresAt.Time
		}
		out = append(out, SessionListItem{
			ID: id, CreatedAt: r.CreatedAt.Time, LastSeenAt: r.LastSeenAt.Time, ExpiresAt: end,
			Active:  !r.RevokedAt.Valid && end.After(now.Time),
			Current: id == sess.ID, Client: r.Client.String, RevokeReason: r.RevokeReason.String,
		})
	}
	return out, nil
}

// RevokeSession beendet eine eigene Sitzung. Fremde, unbekannte oder schon
// beendete Sitzungen liefern ErrNotFound (keine Unterscheidung nach außen).
func (s *Service) RevokeSession(ctx context.Context, sess *Session, sessionID string, meta Meta) error {
	return s.inMSP(ctx, func(q *coredb.Queries, tx pgx.Tx, msp string) error {
		sid, uid, err := ids(sessionID, sess.UserID)
		if err != nil {
			return ErrNotFound
		}
		n, err := q.RevokeSession(ctx, coredb.RevokeSessionParams{ID: sid, UserID: uid, RevokeReason: pgid.Text("logout")})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return s.audit(ctx, tx, msp, sess.UserID, "auth.session_revoke", "session", sessionID, audit.Success, meta, nil)
	})
}

// RevokeOtherSessions beendet alle eigenen Sitzungen außer der aktuellen.
func (s *Service) RevokeOtherSessions(ctx context.Context, sess *Session, meta Meta) (int64, error) {
	var n int64
	err := s.inMSP(ctx, func(q *coredb.Queries, tx pgx.Tx, msp string) error {
		sid, uid, err := ids(sess.ID, sess.UserID)
		if err != nil {
			return err
		}
		n, err = q.RevokeUserSessions(ctx, coredb.RevokeUserSessionsParams{UserID: uid, ExceptID: sid, Reason: pgid.Text("logout_all")})
		if err != nil {
			return err
		}
		return s.audit(ctx, tx, msp, sess.UserID, "auth.session_revoke_others", "user", sess.UserID, audit.Success, meta,
			map[string]any{"count": n})
	})
	return n, err
}

// ChangePassword ändert das eigene Passwort. Das aktuelle Passwort ist
// nötig; Fehlversuche zählen wie bei der Anmeldung. Alle anderen Sitzungen
// werden beendet.
func (s *Service) ChangePassword(ctx context.Context, sess *Session, current, next string, meta Meta) error {
	if v := password.Check(next, contextWords(sess.Login, sess.DisplayName)); len(v) > 0 {
		return &PolicyError{Violations: v}
	}
	if len(current) > password.MaxInputBytes {
		return ErrInvalidCredentials
	}
	authErr := ErrInvalidCredentials
	err := s.inMSP(ctx, func(q *coredb.Queries, tx pgx.Tx, msp string) error {
		u, err := q.GetUserForLogin(ctx, sess.Login)
		if err != nil {
			return err
		}
		now := u.DbNow.Time
		fail := func(reason string) error {
			return s.audit(ctx, tx, msp, sess.UserID, "auth.password_change", "user", sess.UserID, audit.Failure, meta,
				map[string]any{"reason": reason})
		}
		if pgid.String(u.ID) != sess.UserID {
			return ErrUnauthenticated
		}
		if u.LockedUntil.Valid && u.LockedUntil.Time.After(now) {
			verifyDummy(current, s.cfg.Hash)
			return fail("locked")
		}
		ok := false
		if u.PasswordHash.Valid {
			ok, _, _ = password.Verify(current, u.PasswordHash.String, s.cfg.Hash)
		} else {
			verifyDummy(current, s.cfg.Hash)
		}
		if !ok {
			var since *time.Time
			if u.FailedSince.Valid {
				since = &u.FailedSince.Time
			}
			cnt, newSince, lock := nextFailure(u.FailedCount, since, now)
			if err := q.RecordLoginFailure(ctx, coredb.RecordLoginFailureParams{
				ID: u.ID, FailedCount: cnt, FailedSince: ts(&newSince), LockedUntil: ts(lock),
			}); err != nil {
				return err
			}
			return fail("wrong_password")
		}
		hash, err := password.Hash(next, s.cfg.Hash)
		if err != nil {
			return err
		}
		if err := q.StoreNewHash(ctx, coredb.StoreNewHashParams{ID: u.ID, PasswordHash: pgid.Text(hash)}); err != nil {
			return err
		}
		if err := q.RecordLoginSuccess(ctx, coredb.RecordLoginSuccessParams{ID: u.ID}); err != nil {
			return err
		}
		sid, _ := pgid.Parse(sess.ID)
		n, err := q.RevokeUserSessions(ctx, coredb.RevokeUserSessionsParams{UserID: u.ID, ExceptID: sid, Reason: pgid.Text("password_changed")})
		if err != nil {
			return err
		}
		authErr = nil
		return s.audit(ctx, tx, msp, sess.UserID, "auth.password_change", "user", sess.UserID, audit.Success, meta,
			map[string]any{"revoked_count": n})
	})
	if err != nil {
		return err
	}
	return authErr
}

// ---------------------------------------------------------------------------
// Hilfsfunktionen

// stateOf: Bei MFA-Pflicht ohne Faktor muss zuerst ein Faktor eingerichtet
// werden (auch wenn die Sitzung schon einmal bestätigt war, z. B. nach dem
// Entfernen des letzten Faktors). Wer einen Faktor hat, muss ihn in jeder
// Sitzung einmal bestätigen, auch ohne Pflicht.
func stateOf(s *Session) State {
	switch {
	case s.MFARequired && !s.HasMFA:
		return StateMFAEnrollmentRequired
	case s.HasMFA && s.MFAAt == nil:
		return StateMFARequired
	default:
		return StateComplete
	}
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, tenant, actor, action, targetType, targetID string, outcome audit.Outcome, meta Meta, details map[string]any) error {
	return audit.Append(ctx, tx, audit.Event{
		TenantID: tenant, ActorType: audit.ActorUser, ActorID: actor, Action: action,
		TargetType: targetType, TargetID: targetID, Outcome: outcome, RequestID: meta.RequestID, Details: details,
	})
}

func (s *Service) auditSystem(ctx context.Context, tx pgx.Tx, tenant, action string, outcome audit.Outcome, meta Meta, details map[string]any) error {
	return audit.Append(ctx, tx, audit.Event{
		TenantID: tenant, ActorType: audit.ActorSystem, Action: action, Outcome: outcome, RequestID: meta.RequestID, Details: details,
	})
}

func ids(a, b string) (pgtype.UUID, pgtype.UUID, error) {
	x, err := pgid.Parse(a)
	if err != nil {
		return x, x, err
	}
	y, err := pgid.Parse(b)
	return x, y, err
}

func interval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}

func ts(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

// validText: 1..max Zeichen, gültiges UTF-8, keine Steuerzeichen.
func validText(s string, maxRunes int) bool {
	n := utf8.RuneCountInString(s)
	if !utf8.ValidString(s) || n < 1 || n > maxRunes {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// cleanClient kürzt den User-Agent auf 200 Zeichen ohne Steuerzeichen.
func cleanClient(ua string) string {
	var b strings.Builder
	for _, r := range ua {
		if b.Len() >= 200 {
			break
		}
		if r >= 0x20 && r != 0x7f && r != utf8.RuneError {
			b.WriteRune(r)
		}
	}
	out := b.String()
	for len(out) > 200 {
		_, size := utf8.DecodeLastRuneInString(out)
		out = out[:len(out)-size]
	}
	return out
}

// contextWords sammelt Wörter, die im Passwort nicht vorkommen dürfen
// (ASVS 6.2.11): Anmeldename, Teile des Namens und des MSP-Namens.
func contextWords(parts ...string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p)
		out = append(out, strings.FieldsFunc(p, func(r rune) bool {
			return r == ' ' || r == '.' || r == '@' || r == '-' || r == '_' || r == '+'
		})...)
	}
	return out
}

// ---------------------------------------------------------------------------
// Anfragekontext

type ctxKey int

const (
	sessionKey ctxKey = iota
	metaKey
)

// WithSession legt die geprüfte Sitzung in den Kontext (HTTP-Middleware).
func WithSession(ctx context.Context, s *Session) context.Context {
	return context.WithValue(ctx, sessionKey, s)
}

// SessionFrom liefert die geprüfte Sitzung oder nil.
func SessionFrom(ctx context.Context) *Session {
	s, _ := ctx.Value(sessionKey).(*Session)
	return s
}

// WithMeta legt Anfrageangaben in den Kontext.
func WithMeta(ctx context.Context, m Meta) context.Context {
	return context.WithValue(ctx, metaKey, m)
}

// MetaFrom liefert die Anfrageangaben.
func MetaFrom(ctx context.Context) Meta {
	m, _ := ctx.Value(metaKey).(Meta)
	return m
}
