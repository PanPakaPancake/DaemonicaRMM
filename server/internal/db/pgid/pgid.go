// Package pgid wandelt UUIDs zwischen Text und pgtype.UUID.
package pgid

import (
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
)

// Parse liest eine UUID in Textform. Ungültige Werte sind ein Fehler.
func Parse(s string) (pgtype.UUID, error) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		return pgtype.UUID{}, fmt.Errorf("ungültige UUID: %w", err)
	}
	return u, nil
}

// String liefert die Textform ("" für NULL).
func String(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	b := u.Bytes
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Text liefert pgtype.Text, NULL für "".
func Text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }
