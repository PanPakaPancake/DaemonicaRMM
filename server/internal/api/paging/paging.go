// Package paging setzt die Listenkonvention der API um (Cursor-Seiten,
// docs/architecture/API_CONVENTIONS.md).
//
// Ein Cursor ist für Clients undurchsichtig: base64url (ohne Padding) eines
// kleinen JSON-Objekts mit Versionsfeld. Er ist bewusst NICHT signiert und
// gibt keine Berechtigung: Jede Abfrage läuft weiterhin mit dem Mandanten-
// kontext der Anmeldung und unter RLS. Ein manipulierter Cursor kann deshalb
// nur Einträge überspringen, die der Aufrufer ohnehin sehen darf. Er darf keine
// Geheimnisse und keine Mandanten-IDs enthalten.
package paging

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

const (
	// DefaultLimit und MaxLimit entsprechen dem Parameter Limit im Vertrag.
	DefaultLimit = 50
	MaxLimit     = 200
	// MaxCursorLen entspricht maxLength des Parameters Cursor im Vertrag.
	MaxCursorLen = 512

	cursorVersion = 1
)

// cursorChars entspricht dem pattern des Parameters Cursor im Vertrag.
var cursorChars = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ErrInvalidCursor meldet einen beschädigten, fremden oder veralteten Cursor.
var ErrInvalidCursor = errors.New("ungültiger cursor")

// Limit liefert die effektive Seitengröße. Der Validator hat den Wert bereits
// gegen den Vertrag geprüft; Limit begrenzt trotzdem selbst (Verteidigung in
// der Tiefe, z. B. bei internen Aufrufern).
func Limit(requested *int32) int {
	if requested == nil || *requested < 1 {
		return DefaultLimit
	}
	if *requested > MaxLimit {
		return MaxLimit
	}
	return int(*requested)
}

type envelope[T any] struct {
	V   int `json:"v"`
	Pos T   `json:"p"`
}

// Encode erzeugt einen Cursor für die Position pos (z. B. Sortierschlüssel und
// ID des letzten Eintrags der Seite).
func Encode[T any](pos T) (string, error) {
	b, err := json.Marshal(envelope[T]{V: cursorVersion, Pos: pos})
	if err != nil {
		return "", fmt.Errorf("cursor kodieren: %w", err)
	}
	s := base64.RawURLEncoding.EncodeToString(b)
	if len(s) > MaxCursorLen {
		return "", fmt.Errorf("cursor zu lang (%d Zeichen)", len(s))
	}
	return s, nil
}

// Decode liest einen Cursor. Unbekannte Felder, falsche Version, Restdaten
// und Überlänge führen zu ErrInvalidCursor.
func Decode[T any](s string) (T, error) {
	var zero T
	// Zeichen selbst prüfen: encoding/base64 überspringt \r und \n stillschweigend.
	if s == "" || len(s) > MaxCursorLen || !cursorChars.MatchString(s) {
		return zero, ErrInvalidCursor
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil {
		return zero, ErrInvalidCursor
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var env envelope[T]
	if err := dec.Decode(&env); err != nil || dec.More() {
		return zero, ErrInvalidCursor
	}
	if env.V != cursorVersion {
		return zero, ErrInvalidCursor
	}
	return env.Pos, nil
}
