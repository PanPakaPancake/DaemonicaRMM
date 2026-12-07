package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/api/apigen"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity"
)

// Fehlercodes der MFA-Endpunkte.
const (
	CodeMFAInvalid      = "mfa_invalid"
	CodeStepUpRequired  = "step_up_required"
	CodeMFANotEnrolled  = "mfa_not_enrolled"
	CodeMFAFactorExists = "mfa_factor_exists"
	CodeMFANoEnrollment = "mfa_no_enrollment"
)

// mfaProblem übersetzt Fehler des Identity-Moduls in feste Antworten.
// Unbekannte Fehler gehen unverändert weiter (500 ohne Details).
func mfaProblem(err error) error {
	switch {
	case errors.Is(err, identity.ErrMFAInvalid):
		return &Problem{Status: http.StatusUnauthorized, Code: CodeMFAInvalid, Title: "Code ungültig"}
	case errors.Is(err, identity.ErrStepUpRequired):
		return &Problem{Status: http.StatusForbidden, Code: CodeStepUpRequired, Title: "Bitte zweiten Faktor erneut bestätigen"}
	case errors.Is(err, identity.ErrMFANotEnrolled):
		return &Problem{Status: http.StatusConflict, Code: CodeMFANotEnrolled, Title: "Kein zweiter Faktor eingerichtet"}
	case errors.Is(err, identity.ErrTOTPExists):
		return &Problem{Status: http.StatusConflict, Code: CodeMFAFactorExists, Title: "TOTP ist bereits eingerichtet"}
	case errors.Is(err, identity.ErrNoEnrollment):
		return &Problem{Status: http.StatusConflict, Code: CodeMFANoEnrollment, Title: "Keine offene Einrichtung; bitte neu starten"}
	case errors.Is(err, identity.ErrUnauthenticated):
		return errUnauthenticated
	case errors.Is(err, identity.ErrNotFound):
		return errNotFound
	case errors.Is(err, identity.ErrInvalidInput):
		return errInvalidInput
	}
	return err
}

func (s *Server) sessionAndIdentity(ctx context.Context) (*identity.Service, *identity.Session, error) {
	ident, err := s.identity()
	if err != nil {
		return nil, nil, err
	}
	sess := identity.SessionFrom(ctx)
	if sess == nil {
		return nil, nil, errUnauthenticated
	}
	return ident, sess, nil
}

func mfaResult(res *identity.MFAResult) apigen.MfaResult {
	lr := loginResponse(&res.Session)
	out := apigen.MfaResult{State: apigen.MfaResultState(lr.State), Session: lr.Session}
	if len(res.RecoveryCodes) > 0 {
		codes := append([]string(nil), res.RecoveryCodes...)
		out.RecoveryCodes = &codes
	}
	if res.RecoveryCodesRemaining != nil {
		n := int32(min(max(*res.RecoveryCodesRemaining, 0), 10)) // #nosec G115 -- auf 0..10 begrenzt
		out.RecoveryCodesRemaining = &n
	}
	return out
}

func mfaCookie(res *identity.MFAResult) *string {
	if res.Token == "" {
		return nil
	}
	c := sessionCookie(res.Token, res.Session.ExpiresAt)
	return &c
}

// GetMfaStatus liefert die eigenen Faktoren.
func (s *Server) GetMfaStatus(ctx context.Context, _ apigen.GetMfaStatusRequestObject) (apigen.GetMfaStatusResponseObject, error) {
	ident, sess, err := s.sessionAndIdentity(ctx)
	if err != nil {
		return nil, err
	}
	st, err := ident.MFAStatus(ctx, sess)
	if err != nil {
		return nil, mfaProblem(err)
	}
	return apigen.GetMfaStatus200JSONResponse{
		Required: st.Required, Totp: st.TOTP, StepUpUntil: st.StepUpUntil,
		RecoveryCodesRemaining: int32(min(max(st.RecoveryCodesRemaining, 0), 10)), // #nosec G115 -- auf 0..10 begrenzt
	}, nil
}

// BeginTotpEnrollment startet die TOTP-Einrichtung.
func (s *Server) BeginTotpEnrollment(ctx context.Context, _ apigen.BeginTotpEnrollmentRequestObject) (apigen.BeginTotpEnrollmentResponseObject, error) {
	ident, sess, err := s.sessionAndIdentity(ctx)
	if err != nil {
		return nil, err
	}
	en, err := ident.BeginTOTP(ctx, sess, identity.MetaFrom(ctx))
	if err != nil {
		return nil, mfaProblem(err)
	}
	return apigen.BeginTotpEnrollment201JSONResponse{
		Secret: en.Secret, OtpauthUri: en.URI, ExpiresInSeconds: int32(identity.TOTPEnrollmentTTL.Seconds()),
	}, nil
}

// ConfirmTotpEnrollment schließt die TOTP-Einrichtung ab.
func (s *Server) ConfirmTotpEnrollment(ctx context.Context, req apigen.ConfirmTotpEnrollmentRequestObject) (apigen.ConfirmTotpEnrollmentResponseObject, error) {
	ident, sess, err := s.sessionAndIdentity(ctx)
	if err != nil {
		return nil, err
	}
	res, err := ident.ConfirmTOTP(ctx, sess, req.Body.Code, identity.MetaFrom(ctx))
	if err != nil {
		return nil, mfaProblem(err)
	}
	return apigen.ConfirmTotpEnrollment200JSONResponse{
		Body: mfaResult(res), Headers: apigen.ConfirmTotpEnrollment200ResponseHeaders{SetCookie: mfaCookie(res)},
	}, nil
}

// VerifyMfa bestätigt den zweiten Faktor (nach der Anmeldung oder Step-up).
func (s *Server) VerifyMfa(ctx context.Context, req apigen.VerifyMfaRequestObject) (apigen.VerifyMfaResponseObject, error) {
	ident, sess, err := s.sessionAndIdentity(ctx)
	if err != nil {
		return nil, err
	}
	var code, rc string
	if req.Body.TotpCode != nil {
		code = *req.Body.TotpCode
	}
	if req.Body.RecoveryCode != nil {
		rc = *req.Body.RecoveryCode
	}
	res, err := ident.VerifyMFA(ctx, sess, code, rc, identity.MetaFrom(ctx))
	if err != nil {
		return nil, mfaProblem(err)
	}
	return apigen.VerifyMfa200JSONResponse{
		Body: mfaResult(res), Headers: apigen.VerifyMfa200ResponseHeaders{SetCookie: mfaCookie(res)},
	}, nil
}

// RemoveTotp entfernt TOTP.
func (s *Server) RemoveTotp(ctx context.Context, _ apigen.RemoveTotpRequestObject) (apigen.RemoveTotpResponseObject, error) {
	ident, sess, err := s.sessionAndIdentity(ctx)
	if err != nil {
		return nil, err
	}
	if err := ident.RemoveTOTP(ctx, sess, identity.MetaFrom(ctx)); err != nil {
		return nil, mfaProblem(err)
	}
	return apigen.RemoveTotp204Response{}, nil
}

// RegenerateRecoveryCodes erzeugt neue Wiederherstellungscodes.
func (s *Server) RegenerateRecoveryCodes(ctx context.Context, _ apigen.RegenerateRecoveryCodesRequestObject) (apigen.RegenerateRecoveryCodesResponseObject, error) {
	ident, sess, err := s.sessionAndIdentity(ctx)
	if err != nil {
		return nil, err
	}
	codes, err := ident.RegenerateRecoveryCodes(ctx, sess, identity.MetaFrom(ctx))
	if err != nil {
		return nil, mfaProblem(err)
	}
	return apigen.RegenerateRecoveryCodes200JSONResponse{Codes: codes}, nil
}
