package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/api/apigen"
)

// Stabile Fehlercodes (Feld "code" im Problem-Objekt). Clients dürfen sich auf
// diese Werte verlassen; Titel und Details sind dagegen nur für Menschen.
const (
	CodeNotFound         = "not_found"
	CodeMethodNotAllowed = "method_not_allowed"
	CodeInvalidRequest   = "invalid_request"
	CodeUnauthenticated  = "unauthenticated"
	CodePayloadTooLarge  = "payload_too_large"
	CodeInternal         = "internal_error"
)

// Grenzen aus dem Problem-Schema in api/openapi.yaml.
const (
	maxTitleLen      = 200
	maxDetailLen     = 2000
	maxFieldLen      = 200
	maxFieldMsgLen   = 500
	maxFieldErrCount = 100
)

// problem beschreibt eine Fehlerantwort nach RFC 9457. Das Wire-Format ist der
// generierte Typ apigen.Problem, damit es nicht von Hand dupliziert wird.
type problem struct {
	Status int
	Code   string
	Title  string
	Detail string
	Errors []apigen.FieldError
}

// writeProblem schreibt eine Fehlerantwort ohne Zusatzangaben.
func writeProblem(w http.ResponseWriter, r *http.Request, status int, code, title string) {
	writeProblemFull(w, r, problem{Status: status, Code: code, Title: title})
}

// writeProblemFull schreibt eine vollständige Fehlerantwort. Alle Texte werden
// gekürzt und von Steuerzeichen befreit, damit auch Fehlermeldungen von
// Bibliotheken (die Teile der Anfrage enthalten können) dem Schema genügen.
func writeProblemFull(w http.ResponseWriter, r *http.Request, p problem) {
	// Das Schema erlaubt nur Fehlerstatus 400..599.
	if p.Status < 400 || p.Status > 599 {
		p.Status = http.StatusInternalServerError
	}
	body := apigen.Problem{
		Type:   "about:blank",
		Status: int32(p.Status), // #nosec G115 -- oben auf 400..599 begrenzt
		Title:  clean(p.Title, maxTitleLen, false),
	}
	if p.Code != "" {
		body.Code = &p.Code
	}
	if p.Detail != "" {
		d := clean(p.Detail, maxDetailLen, true)
		body.Detail = &d
	}
	if id := RequestIDFrom(r.Context()); id != "" {
		body.RequestId = &id
	}
	if len(p.Errors) > 0 {
		errs := make([]apigen.FieldError, 0, min(len(p.Errors), maxFieldErrCount))
		for _, e := range p.Errors[:min(len(p.Errors), maxFieldErrCount)] {
			errs = append(errs, apigen.FieldError{
				Field:   clean(e.Field, maxFieldLen, false),
				Message: clean(e.Message, maxFieldMsgLen, false),
			})
		}
		body.Errors = &errs
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(body)
}

// clean entfernt Steuerzeichen (bei Details sind Tab und Zeilenumbruch
// erlaubt), ersetzt ungültiges UTF-8 und kürzt auf max Zeichen.
func clean(s string, max int, allowNewlines bool) string {
	s = strings.ToValidUTF8(s, "�")
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= max {
			break
		}
		if r < 0x20 || r == 0x7f {
			if allowNewlines && (r == '\t' || r == '\n') {
				b.WriteRune(r)
				n++
			}
			continue
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}
