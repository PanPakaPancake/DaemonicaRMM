package identity

// MFA, Teil 2a (Phase 1 / M5): TOTP und Wiederherstellungscodes.
// Entscheidungen D-01 (MFA-Pflicht für MSP-Konten), D-12 (Fehlversuche),
// D-14 (10 Wiederherstellungscodes); ADR-0024.
//
// Grundsätze:
//   - Das TOTP-Geheimnis steht nur verschlüsselt und an den Benutzer
//     gebunden in der Datenbank (internal/sealed); Wiederherstellungscodes
//     nur als SHA-256.
//   - MFA-Fehlversuche zählen wie Passwort-Fehlversuche (D-12). Während
//     einer Sperre wird kein Code geprüft.
//   - Ein angenommener TOTP-Code gilt kein zweites Mal (Zeitschritt wird
//     gespeichert), ein Wiederherstellungscode nur einmal.
//   - Faktoren hinzufügen, entfernen und neue Wiederherstellungscodes
//     erzeugen verlangt eine MFA-Bestätigung der letzten 15 Minuten
//     (Step-up), sobald schon ein Faktor existiert.
//   - Nach abgeschlossener MFA bekommt die Sitzung ein neues Token.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/audit"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/coredb"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/db/pgid"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/opaque"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/recovery"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity/totp"
)

const (
	// StepUpWindow: so lange gilt eine MFA-Bestätigung für sensible
	// Änderungen an den eigenen Faktoren.
	StepUpWindow = 15 * time.Minute
	// TOTPEnrollmentTTL: so lange kann eine begonnene Einrichtung bestätigt
	// werden (gleicher Wert in der Abfrage GetTOTP).
	TOTPEnrollmentTTL = 10 * time.Minute
	totpIssuer        = "DaemonicaRMM"
)

var (
	// ErrMFAInvalid deckt falsche, wiederverwendete und fehlerhafte Codes
	// sowie gesperrte Konten gleichermaßen ab.
	ErrMFAInvalid = errors.New("identity: MFA-Code ungültig")
	// ErrStepUpRequired: Die letzte MFA-Bestätigung ist älter als 15 min.
	ErrStepUpRequired = errors.New("identity: erneute MFA-Bestätigung nötig")
	// ErrMFANotEnrolled: Es gibt noch keinen Faktor.
	ErrMFANotEnrolled = errors.New("identity: kein zweiter Faktor eingerichtet")
	// ErrTOTPExists: TOTP ist schon eingerichtet.
	ErrTOTPExists = errors.New("identity: TOTP ist bereits eingerichtet")
	// ErrNoEnrollment: keine offene (höchstens 10 min alte) Einrichtung.
	ErrNoEnrollment = errors.New("identity: keine offene TOTP-Einrichtung")
	// ErrMFAUnavailable: Der Server hat keinen Schlüssel für Geheimnisse.
	ErrMFAUnavailable = errors.New("identity: TOTP nicht verfügbar (kein Schlüssel konfiguriert)")
)

// MFAStatus beschreibt die Faktoren des angemeldeten Benutzers.
type MFAStatus struct {
	Required               bool
	TOTP                   bool
	RecoveryCodesRemaining int
	// StepUpUntil: bis dahin sind Änderungen an den Faktoren ohne erneute
	// Bestätigung erlaubt (nil: jetzt nicht).
	StepUpUntil *time.Time
}

// TOTPEnrollment enthält das neue Geheimnis zur Anzeige (QR-Code und
// Eingabe von Hand). Es wird nie wieder ausgegeben.
type TOTPEnrollment struct {
	Secret string
	URI    string
}

// MFAResult ist das Ergebnis einer abgeschlossenen MFA-Bestätigung.
type MFAResult struct {
	Session Session
	// Token ist gesetzt, wenn die Sitzung ein neues Token bekommen hat
	// (MFA nach der Anmeldung); der Aufrufer setzt dann ein neues Cookie.
	Token string
	// RecoveryCodes ist nur bei der ersten Einrichtung gesetzt.
	RecoveryCodes []string
	// RecoveryCodesRemaining nach Verwendung eines Wiederherstellungscodes.
	RecoveryCodesRemaining *int
}

func totpAAD(userID string) string { return "iam.mfa_totp:" + userID }

// stepUpOK prüft die Step-up-Bedingung nach der Datenbankuhr.
func stepUpOK(sess *Session, now time.Time) bool {
	return sess.MFAAt != nil && now.Before(sess.MFAAt.Add(StepUpWindow))
}

// MFAStatus liefert die Faktoren des angemeldeten Benutzers.
func (s *Service) MFAStatus(ctx context.Context, sess *Session) (*MFAStatus, error) {
	uid, err := pgid.Parse(sess.UserID)
	if err != nil {
		return nil, err
	}
	q := coredb.New(s.pool)
	row, err := q.GetMFAStatus(ctx, uid)
	if err != nil {
		return nil, err
	}
	now, err := q.DBNow(ctx)
	if err != nil {
		return nil, err
	}
	st := &MFAStatus{Required: sess.MFARequired, TOTP: row.Totp, RecoveryCodesRemaining: int(row.RecoveryRemaining)}
	if stepUpOK(sess, now.Time) {
		t := sess.MFAAt.Add(StepUpWindow)
		st.StepUpUntil = &t
	}
	return st, nil
}

// BeginTOTP startet die Einrichtung von TOTP. Eine offene, unbestätigte
// Einrichtung wird ersetzt.
func (s *Service) BeginTOTP(ctx context.Context, sess *Session, meta Meta) (*TOTPEnrollment, error) {
	if s.cfg.Secrets == nil {
		return nil, ErrMFAUnavailable
	}
	secret, err := totp.NewSecret()
	if err != nil {
		return nil, err
	}
	sealedSecret, err := s.cfg.Secrets.Seal(secret, totpAAD(sess.UserID))
	if err != nil {
		return nil, err
	}
	err = s.inMSP(ctx, func(q *coredb.Queries, tx pgx.Tx, msp string) error {
		u, st, err := s.lockForMFA(ctx, q, sess)
		if err != nil {
			return err
		}
		if st.Totp {
			return ErrTOTPExists
		}
		// Ein weiterer Faktor neben einem bestehenden braucht Step-up.
		if hasFactor(st) && !stepUpOK(sess, u.DbNow.Time) {
			return ErrStepUpRequired
		}
		n, err := q.StartTOTPEnrollment(ctx, coredb.StartTOTPEnrollmentParams{UserID: u.ID, SecretSealed: sealedSecret})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrTOTPExists
		}
		return s.audit(ctx, tx, msp, sess.UserID, "auth.mfa_enroll_start", "user", sess.UserID, audit.Success, meta,
			map[string]any{"method": "totp"})
	})
	if err != nil {
		return nil, err
	}
	return &TOTPEnrollment{Secret: totp.EncodeSecret(secret), URI: totp.URI(secret, totpIssuer, sess.Login)}, nil
}

// ConfirmTOTP schließt die Einrichtung mit einem ersten Code ab. Beim
// ersten Faktor entstehen 10 Wiederherstellungscodes (D-14), die nur in
// dieser Antwort stehen. Die Sitzung gilt danach als MFA-bestätigt.
func (s *Service) ConfirmTOTP(ctx context.Context, sess *Session, code string, meta Meta) (*MFAResult, error) {
	if s.cfg.Secrets == nil {
		return nil, ErrMFAUnavailable
	}
	var res *MFAResult
	authErr := ErrMFAInvalid
	err := s.inMSP(ctx, func(q *coredb.Queries, tx pgx.Tx, msp string) error {
		u, _, err := s.lockForMFA(ctx, q, sess)
		if err != nil {
			return err
		}
		row, err := q.GetTOTP(ctx, u.ID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			authErr = ErrNoEnrollment
			return nil
		case err != nil:
			return err
		case row.ConfirmedAt.Valid:
			authErr = ErrTOTPExists
			return nil
		case !row.PendingFresh:
			authErr = ErrNoEnrollment
			return nil
		}
		if s.locked(u) {
			return s.mfaFailure(ctx, q, tx, msp, sess, u, "totp", "locked", false, meta)
		}
		secret, err := s.cfg.Secrets.Open(row.SecretSealed, totpAAD(sess.UserID))
		if err != nil {
			s.log.Error("totp_secret_unreadable", slog.String("user_id", sess.UserID))
			return err
		}
		step, verr := totp.Validate(secret, code, u.DbNow.Time, row.LastStep)
		if verr != nil {
			return s.mfaFailure(ctx, q, tx, msp, sess, u, "totp", "wrong_code", true, meta)
		}
		if err := q.ConfirmTOTP(ctx, coredb.ConfirmTOTPParams{UserID: u.ID, LastStep: step}); err != nil {
			return err
		}
		status, err := q.GetMFAStatus(ctx, u.ID)
		if err != nil {
			return err
		}
		var codes []string
		if status.RecoveryRemaining == 0 {
			if codes, err = s.replaceRecoveryCodes(ctx, q, u.ID); err != nil {
				return err
			}
		}
		if err := s.audit(ctx, tx, msp, sess.UserID, "auth.mfa_enroll", "user", sess.UserID, audit.Success, meta,
			map[string]any{"method": "totp", "backup_set_issued": len(codes)}); err != nil {
			return err
		}
		res, err = s.completeMFA(ctx, q, tx, msp, sess, u, "totp", meta)
		if err != nil {
			return err
		}
		res.RecoveryCodes = codes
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

// VerifyMFA prüft einen zweiten Faktor: nach der Anmeldung (Zustand
// mfa_required) oder als Step-up in einer vollständigen Sitzung. Genau
// einer von totpCode und recoveryCode ist gesetzt.
func (s *Service) VerifyMFA(ctx context.Context, sess *Session, totpCode, recoveryCode string, meta Meta) (*MFAResult, error) {
	if (totpCode == "") == (recoveryCode == "") {
		return nil, ErrInvalidInput
	}
	method := "totp"
	if recoveryCode != "" {
		method = "recovery_code"
	}
	var res *MFAResult
	authErr := ErrMFAInvalid
	err := s.inMSP(ctx, func(q *coredb.Queries, tx pgx.Tx, msp string) error {
		u, st, err := s.lockForMFA(ctx, q, sess)
		if err != nil {
			return err
		}
		if !hasFactor(st) {
			authErr = ErrMFANotEnrolled
			return nil
		}
		if s.locked(u) {
			// Während der Sperre wird kein Code geprüft und nicht weitergezählt.
			return s.mfaFailure(ctx, q, tx, msp, sess, u, method, "locked", false, meta)
		}
		var remaining *int
		switch method {
		case "totp":
			ok, err := s.checkTOTP(ctx, q, sess, u, totpCode)
			if err != nil {
				return err
			}
			if !ok {
				return s.mfaFailure(ctx, q, tx, msp, sess, u, method, "wrong_code", true, meta)
			}
		default:
			digest := recovery.Digest(recoveryCode)
			var n int64
			if digest != nil {
				if n, err = q.UseRecoveryCode(ctx, coredb.UseRecoveryCodeParams{UserID: u.ID, CodeDigest: digest}); err != nil {
					return err
				}
			}
			if n != 1 {
				return s.mfaFailure(ctx, q, tx, msp, sess, u, method, "wrong_code", true, meta)
			}
			after, err := q.GetMFAStatus(ctx, u.ID)
			if err != nil {
				return err
			}
			r := int(after.RecoveryRemaining)
			remaining = &r
		}
		res, err = s.completeMFA(ctx, q, tx, msp, sess, u, method, meta)
		if err != nil {
			return err
		}
		res.RecoveryCodesRemaining = remaining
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

// RemoveTOTP entfernt TOTP (Step-up nötig). Ist es der letzte Faktor,
// werden auch die Wiederherstellungscodes gelöscht und alle anderen
// Sitzungen beendet; bei MFA-Pflicht muss die aktuelle Sitzung danach
// sofort einen neuen Faktor einrichten.
func (s *Service) RemoveTOTP(ctx context.Context, sess *Session, meta Meta) error {
	return s.inMSP(ctx, func(q *coredb.Queries, tx pgx.Tx, msp string) error {
		u, st, err := s.lockForMFA(ctx, q, sess)
		if err != nil {
			return err
		}
		if !st.Totp {
			return ErrNotFound
		}
		if !stepUpOK(sess, u.DbNow.Time) {
			return ErrStepUpRequired
		}
		if _, err := q.DeleteTOTP(ctx, u.ID); err != nil {
			return err
		}
		// Bis Passkeys (Teil 2b) ist TOTP der einzige Faktor.
		deleted, err := q.DeleteRecoveryCodes(ctx, u.ID)
		if err != nil {
			return err
		}
		sid, _ := pgid.Parse(sess.ID)
		revoked, err := q.RevokeUserSessions(ctx, coredb.RevokeUserSessionsParams{UserID: u.ID, ExceptID: sid, Reason: pgid.Text("mfa_reset")})
		if err != nil {
			return err
		}
		return s.audit(ctx, tx, msp, sess.UserID, "auth.mfa_remove", "user", sess.UserID, audit.Success, meta,
			map[string]any{"method": "totp", "backup_entries_deleted": deleted, "revoked_count": revoked})
	})
}

// RegenerateRecoveryCodes ersetzt alle Wiederherstellungscodes durch 10
// neue (Step-up nötig). Die alten gelten sofort nicht mehr.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, sess *Session, meta Meta) ([]string, error) {
	var codes []string
	err := s.inMSP(ctx, func(q *coredb.Queries, tx pgx.Tx, msp string) error {
		u, st, err := s.lockForMFA(ctx, q, sess)
		if err != nil {
			return err
		}
		if !hasFactor(st) {
			return ErrMFANotEnrolled
		}
		if !stepUpOK(sess, u.DbNow.Time) {
			return ErrStepUpRequired
		}
		if codes, err = s.replaceRecoveryCodes(ctx, q, u.ID); err != nil {
			return err
		}
		return s.audit(ctx, tx, msp, sess.UserID, "auth.recovery_codes_regenerate", "user", sess.UserID, audit.Success, meta,
			map[string]any{"count": len(codes)})
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// ---------------------------------------------------------------------------
// Hilfsfunktionen

// lockForMFA sperrt die Benutzerzeile und liefert den Faktorstatus. Ein
// inzwischen deaktivierter Benutzer gilt als nicht angemeldet.
func (s *Service) lockForMFA(ctx context.Context, q *coredb.Queries, sess *Session) (coredb.GetUserForMFARow, coredb.GetMFAStatusRow, error) {
	uid, err := pgid.Parse(sess.UserID)
	if err != nil {
		return coredb.GetUserForMFARow{}, coredb.GetMFAStatusRow{}, ErrUnauthenticated
	}
	u, err := q.GetUserForMFA(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && u.Status != "active") {
		return u, coredb.GetMFAStatusRow{}, ErrUnauthenticated
	}
	if err != nil {
		return u, coredb.GetMFAStatusRow{}, err
	}
	st, err := q.GetMFAStatus(ctx, uid)
	return u, st, err
}

// hasFactor meldet, ob mindestens ein bestätigter Faktor existiert
// (Teil 2b ergänzt Passkeys).
func hasFactor(st coredb.GetMFAStatusRow) bool { return st.Totp }

func (s *Service) locked(u coredb.GetUserForMFARow) bool {
	return u.LockedUntil.Valid && u.LockedUntil.Time.After(u.DbNow.Time)
}

// checkTOTP prüft einen Code gegen das bestätigte Geheimnis und merkt sich
// den Zeitschritt.
func (s *Service) checkTOTP(ctx context.Context, q *coredb.Queries, sess *Session, u coredb.GetUserForMFARow, code string) (bool, error) {
	if s.cfg.Secrets == nil {
		return false, ErrMFAUnavailable
	}
	row, err := q.GetTOTP(ctx, u.ID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !row.ConfirmedAt.Valid) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	secret, err := s.cfg.Secrets.Open(row.SecretSealed, totpAAD(sess.UserID))
	if err != nil {
		s.log.Error("totp_secret_unreadable", slog.String("user_id", sess.UserID))
		return false, err
	}
	step, verr := totp.Validate(secret, code, u.DbNow.Time, row.LastStep)
	if verr != nil {
		return false, nil
	}
	return true, q.SetTOTPStep(ctx, coredb.SetTOTPStepParams{UserID: u.ID, LastStep: step})
}

// mfaFailure zählt einen Fehlversuch (D-12, außer bei count=false) und
// schreibt ihn ins Audit-Log. Der Aufrufer meldet danach ErrMFAInvalid;
// die Transaktion wird bestätigt, damit Zähler und Audit bleiben.
func (s *Service) mfaFailure(ctx context.Context, q *coredb.Queries, tx pgx.Tx, msp string, sess *Session,
	u coredb.GetUserForMFARow, method, reason string, count bool, meta Meta) error {
	d := map[string]any{"method": method, "reason": reason}
	if count {
		var since *time.Time
		if u.FailedSince.Valid {
			since = &u.FailedSince.Time
		}
		cnt, newSince, lock := nextFailure(u.FailedCount, since, u.DbNow.Time)
		if err := q.RecordLoginFailure(ctx, coredb.RecordLoginFailureParams{
			ID: u.ID, FailedCount: cnt, FailedSince: ts(&newSince), LockedUntil: ts(lock),
		}); err != nil {
			return err
		}
		d["failed_count"] = cnt
		d["locked"] = cnt >= lockAfter
	}
	return s.audit(ctx, tx, msp, sess.UserID, "auth.mfa_verify", "user", sess.UserID, audit.Failure, meta, d)
}

// completeMFA vermerkt die MFA in der Sitzung, setzt den Fehlerzähler
// zurück und gibt der Sitzung ein neues Token, wenn sie vorher nicht
// vollständig war.
func (s *Service) completeMFA(ctx context.Context, q *coredb.Queries, tx pgx.Tx, msp string, sess *Session,
	u coredb.GetUserForMFARow, method string, meta Meta) (*MFAResult, error) {
	sid, err := pgid.Parse(sess.ID)
	if err != nil {
		return nil, ErrUnauthenticated
	}
	if err := q.ResetLoginFailures(ctx, u.ID); err != nil {
		return nil, err
	}
	at, err := q.MarkSessionMFA(ctx, coredb.MarkSessionMFAParams{ID: sid, UserID: u.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	res := &MFAResult{Session: *sess}
	res.Session.MFAAt = &at.Time
	res.Session.HasMFA = true
	if sess.State != StateComplete {
		tok, digest, err := opaque.New(opaque.Session)
		if err != nil {
			return nil, err
		}
		n, err := q.RenewSessionDigest(ctx, coredb.RenewSessionDigestParams{ID: sid, UserID: u.ID, TokenDigest: digest})
		if err != nil {
			return nil, err
		}
		if n != 1 {
			return nil, ErrUnauthenticated
		}
		res.Token = tok
	}
	res.Session.State = stateOf(&res.Session)
	if err := s.audit(ctx, tx, msp, sess.UserID, "auth.mfa_verify", "session", sess.ID, audit.Success, meta,
		map[string]any{"method": method, "step_up": sess.State == StateComplete}); err != nil {
		return nil, err
	}
	return res, nil
}

// replaceRecoveryCodes löscht alle Codes des Benutzers und legt 10 neue an.
func (s *Service) replaceRecoveryCodes(ctx context.Context, q *coredb.Queries, uid pgtype.UUID) ([]string, error) {
	codes, err := recovery.Generate()
	if err != nil {
		return nil, err
	}
	digests := make([][]byte, 0, len(codes))
	for _, c := range codes {
		digests = append(digests, recovery.Digest(c))
	}
	if _, err := q.DeleteRecoveryCodes(ctx, uid); err != nil {
		return nil, err
	}
	if _, err := q.InsertRecoveryCodes(ctx, coredb.InsertRecoveryCodesParams{UserID: uid, Digests: digests}); err != nil {
		return nil, err
	}
	return codes, nil
}
