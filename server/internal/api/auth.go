package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/api/apigen"
	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/identity"
)

// SessionCookieName nutzt das __Host-Präfix: Der Browser akzeptiert das
// Cookie nur mit Secure, Path=/ und ohne Domain, also nie von einer
// Subdomain oder über HTTP gesetzt.
const SessionCookieName = "__Host-daemonica_session"

// sessionCookie baut das Set-Cookie für eine neue Sitzung.
func sessionCookie(token string, expires time.Time) string {
	c := &http.Cookie{
		Name: SessionCookieName, Value: token, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Expires: expires.UTC(),
	}
	return c.String()
}

// clearCookie löscht das Sitzungs-Cookie im Browser.
func clearCookie() string {
	c := &http.Cookie{
		Name: SessionCookieName, Value: "", Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: -1,
	}
	return c.String()
}

func (s *Server) identity() (*identity.Service, error) {
	if s.ident == nil {
		return nil, errors.New("api: Identity-Service nicht konfiguriert")
	}
	return s.ident, nil
}

func loginResponse(sess *identity.Session) apigen.LoginResponse {
	role := apigen.UserSummaryMspRole(sess.MSPRole)
	var rolePtr *apigen.UserSummaryMspRole
	if sess.MSPRole != "" {
		rolePtr = &role
	}
	id, _ := uuid.Parse(sess.ID)
	uid, _ := uuid.Parse(sess.UserID)
	return apigen.LoginResponse{
		State: apigen.LoginResponseState(sess.State),
		Session: apigen.SessionInfo{
			Id: id, CreatedAt: sess.CreatedAt, ExpiresAt: sess.ExpiresAt, IdleExpiresAt: sess.IdleExpiresAt,
			MfaVerifiedAt: sess.MFAAt,
			User: apigen.UserSummary{
				Id: uid, Login: sess.Login, DisplayName: sess.DisplayName,
				Kind: apigen.UserSummaryKind(sess.Kind), MspRole: rolePtr,
			},
		},
	}
}

func policyProblem(err error) error {
	var pe *identity.PolicyError
	if !errors.As(err, &pe) {
		return err
	}
	p := &Problem{Status: http.StatusUnprocessableEntity, Code: CodePasswordPolicy, Title: "Das Passwort erfüllt die Regeln nicht"}
	for _, v := range pe.Violations {
		msg, ok := passwordMessages[string(v)]
		if !ok {
			msg = "Regel verletzt"
		}
		p.Fields = append(p.Fields, FieldProblem{Field: "password", Message: msg})
	}
	return p
}

// GetSetupStatus meldet, ob die Ersteinrichtung offen ist.
func (s *Server) GetSetupStatus(ctx context.Context, _ apigen.GetSetupStatusRequestObject) (apigen.GetSetupStatusResponseObject, error) {
	ident, err := s.identity()
	if err != nil {
		return nil, err
	}
	open, err := ident.SetupRequired(ctx)
	if err != nil {
		return nil, err
	}
	return apigen.GetSetupStatus200JSONResponse{SetupRequired: open}, nil
}

// CompleteSetup legt den ersten Administrator an (D-06).
func (s *Server) CompleteSetup(ctx context.Context, req apigen.CompleteSetupRequestObject) (apigen.CompleteSetupResponseObject, error) {
	ident, err := s.identity()
	if err != nil {
		return nil, err
	}
	b := req.Body
	res, err := ident.CompleteSetup(ctx, identity.SetupInput{
		Code: b.SetupCode, MSPName: b.MspName, Login: b.Login, DisplayName: b.DisplayName, Password: b.Password,
	}, identity.MetaFrom(ctx))
	switch {
	case errors.Is(err, identity.ErrSetupClosed):
		return nil, errSetupClosed
	case errors.Is(err, identity.ErrSetupCode):
		return nil, errSetupCode
	case errors.Is(err, identity.ErrInvalidInput):
		return nil, errInvalidInput
	case err != nil:
		return nil, policyProblem(err)
	}
	cookie := sessionCookie(res.Token, res.Session.ExpiresAt)
	return apigen.CompleteSetup201JSONResponse{
		Body: loginResponse(&res.Session), Headers: apigen.CompleteSetup201ResponseHeaders{SetCookie: &cookie},
	}, nil
}

// Login meldet mit Benutzername und Passwort an.
func (s *Server) Login(ctx context.Context, req apigen.LoginRequestObject) (apigen.LoginResponseObject, error) {
	ident, err := s.identity()
	if err != nil {
		return nil, err
	}
	res, err := ident.Login(ctx, req.Body.Login, req.Body.Password, identity.MetaFrom(ctx))
	if errors.Is(err, identity.ErrInvalidCredentials) {
		return nil, errInvalidLogin
	}
	if err != nil {
		return nil, err
	}
	cookie := sessionCookie(res.Token, res.Session.ExpiresAt)
	return apigen.Login200JSONResponse{
		Body: loginResponse(&res.Session), Headers: apigen.Login200ResponseHeaders{SetCookie: &cookie},
	}, nil
}

// Logout beendet die aktuelle Sitzung.
func (s *Server) Logout(ctx context.Context, _ apigen.LogoutRequestObject) (apigen.LogoutResponseObject, error) {
	ident, err := s.identity()
	if err != nil {
		return nil, err
	}
	sess := identity.SessionFrom(ctx)
	if sess == nil {
		return nil, errUnauthenticated
	}
	if err := ident.Logout(ctx, sess, identity.MetaFrom(ctx)); err != nil {
		return nil, err
	}
	c := clearCookie()
	return apigen.Logout204Response{Headers: apigen.Logout204ResponseHeaders{SetCookie: &c}}, nil
}

// GetCurrentSession liefert die aktuelle Sitzung.
func (s *Server) GetCurrentSession(ctx context.Context, _ apigen.GetCurrentSessionRequestObject) (apigen.GetCurrentSessionResponseObject, error) {
	sess := identity.SessionFrom(ctx)
	if sess == nil {
		return nil, errUnauthenticated
	}
	return apigen.GetCurrentSession200JSONResponse(loginResponse(sess)), nil
}

// ListMySessions liefert die eigenen Sitzungen.
func (s *Server) ListMySessions(ctx context.Context, _ apigen.ListMySessionsRequestObject) (apigen.ListMySessionsResponseObject, error) {
	ident, err := s.identity()
	if err != nil {
		return nil, err
	}
	sess := identity.SessionFrom(ctx)
	if sess == nil {
		return nil, errUnauthenticated
	}
	items, err := ident.ListSessions(ctx, sess)
	if err != nil {
		return nil, err
	}
	out := apigen.ListMySessions200JSONResponse{Items: make([]apigen.SessionListItem, 0, len(items))}
	for _, it := range items {
		id, _ := uuid.Parse(it.ID)
		e := apigen.SessionListItem{
			Id: id, CreatedAt: it.CreatedAt, LastSeenAt: it.LastSeenAt, ExpiresAt: it.ExpiresAt,
			Active: it.Active, Current: it.Current,
		}
		if it.Client != "" {
			c := it.Client
			e.Client = &c
		}
		if it.RevokeReason != "" {
			r := apigen.SessionListItemRevokeReason(it.RevokeReason)
			e.RevokeReason = &r
		}
		out.Items = append(out.Items, e)
	}
	return out, nil
}

// RevokeMySession beendet eine eigene Sitzung.
func (s *Server) RevokeMySession(ctx context.Context, req apigen.RevokeMySessionRequestObject) (apigen.RevokeMySessionResponseObject, error) {
	ident, err := s.identity()
	if err != nil {
		return nil, err
	}
	sess := identity.SessionFrom(ctx)
	if sess == nil {
		return nil, errUnauthenticated
	}
	err = ident.RevokeSession(ctx, sess, req.SessionId.String(), identity.MetaFrom(ctx))
	if errors.Is(err, identity.ErrNotFound) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	return apigen.RevokeMySession204Response{}, nil
}

// RevokeOtherSessions beendet alle anderen eigenen Sitzungen.
func (s *Server) RevokeOtherSessions(ctx context.Context, _ apigen.RevokeOtherSessionsRequestObject) (apigen.RevokeOtherSessionsResponseObject, error) {
	ident, err := s.identity()
	if err != nil {
		return nil, err
	}
	sess := identity.SessionFrom(ctx)
	if sess == nil {
		return nil, errUnauthenticated
	}
	n, err := ident.RevokeOtherSessions(ctx, sess, identity.MetaFrom(ctx))
	if err != nil {
		return nil, err
	}
	return apigen.RevokeOtherSessions200JSONResponse{Revoked: int32(min(n, 10000))}, nil // #nosec G115 -- auf 10000 begrenzt
}

// ChangePassword ändert das eigene Passwort.
func (s *Server) ChangePassword(ctx context.Context, req apigen.ChangePasswordRequestObject) (apigen.ChangePasswordResponseObject, error) {
	ident, err := s.identity()
	if err != nil {
		return nil, err
	}
	sess := identity.SessionFrom(ctx)
	if sess == nil {
		return nil, errUnauthenticated
	}
	err = ident.ChangePassword(ctx, sess, req.Body.CurrentPassword, req.Body.NewPassword, identity.MetaFrom(ctx))
	if errors.Is(err, identity.ErrInvalidCredentials) {
		return nil, &Problem{Status: http.StatusForbidden, Code: CodeLoginFailed, Title: "Aktuelles Passwort falsch"}
	}
	if err != nil {
		return nil, policyProblem(err)
	}
	return apigen.ChangePassword204Response{}, nil
}
