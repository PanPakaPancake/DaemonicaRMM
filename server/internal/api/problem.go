package api

import (
	"fmt"
	"net/http"
)

// Problem ist ein fachlicher Fehler, den der HTTP-Rahmen als
// application/problem+json (RFC 9457) ausgibt. Titel und Felder sind feste
// Texte; sie enthalten nie vom Client gesendete Werte.
type Problem struct {
	Status int
	Code   string
	Title  string
	Fields []FieldProblem
}

// FieldProblem ist ein feldbezogener Fehler.
type FieldProblem struct {
	Field   string
	Message string
}

func (p *Problem) Error() string { return fmt.Sprintf("%d %s", p.Status, p.Code) }

// Fehlercodes der Anmeldung.
const (
	CodeUnauthenticated = "unauthenticated"
	CodeLoginFailed     = "invalid_credentials"
	CodeSetupClosed     = "setup_closed"
	CodeSetupCode       = "setup_code_invalid"
	CodePasswordPolicy  = "password_policy"
	CodeInvalidRequest  = "invalid_request"
	CodeNotFound        = "not_found"
	CodeMFARequired     = "mfa_required"
	CodeForbidden       = "forbidden"
)

var (
	errUnauthenticated = &Problem{Status: http.StatusUnauthorized, Code: CodeUnauthenticated, Title: "Anmeldung erforderlich"}
	errInvalidLogin    = &Problem{Status: http.StatusUnauthorized, Code: CodeLoginFailed, Title: "Benutzername oder Passwort falsch"}
	errSetupClosed     = &Problem{Status: http.StatusConflict, Code: CodeSetupClosed, Title: "Die Einrichtung ist bereits abgeschlossen"}
	errSetupCode       = &Problem{Status: http.StatusForbidden, Code: CodeSetupCode, Title: "Einrichtungscode ungültig oder abgelaufen"}
	errInvalidInput    = &Problem{Status: http.StatusBadRequest, Code: CodeInvalidRequest, Title: "Ungültige Anfrage"}
	errNotFound        = &Problem{Status: http.StatusNotFound, Code: CodeNotFound, Title: "Nicht gefunden"}
)

// passwordMessages erklärt Regelverstöße (D-13) ohne das Passwort zu nennen.
var passwordMessages = map[string]string{
	"too_short":    "mindestens 15 Zeichen",
	"too_long":     "höchstens 256 Zeichen",
	"invalid_utf8": "ungültige Zeichenkodierung",
	"control_char": "keine Steuerzeichen (z. B. Tabulator) erlaubt",
	"trivial":      "zu leicht zu erraten (Wiederholungen oder Zeichenfolgen)",
	"context_word": "darf Benutzername, Namen oder Produktnamen nicht enthalten",
	"common":       "steht auf der Liste häufig genutzter Passwörter",
}
