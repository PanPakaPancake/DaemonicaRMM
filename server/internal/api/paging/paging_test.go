package paging

import (
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"
)

type pos struct {
	Created time.Time `json:"c"`
	ID      string    `json:"i"`
}

// Muster des Parameters Cursor im Vertrag.
var cursorPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func TestRoundTrip(t *testing.T) {
	in := pos{Created: time.Date(2026, 12, 6, 10, 0, 0, 123, time.UTC), ID: "0193a1b2-0000-7000-8000-000000000001"}
	s, err := Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	if !cursorPattern.MatchString(s) || len(s) > MaxCursorLen {
		t.Fatalf("Cursor %q passt nicht zum Vertrag", s)
	}
	out, err := Decode[pos](s)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Created.Equal(in.Created) || out.ID != in.ID {
		t.Fatalf("%+v != %+v", out, in)
	}
}

func TestDecodeRejectsInvalid(t *testing.T) {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	cases := map[string]string{
		"leer":             "",
		"kein base64":      "!!!",
		"mit Padding":      base64.URLEncoding.EncodeToString([]byte(`{"v":1,"p":{"i":"ab"}}`)),
		"Standard-base64":  stdOnly(t),
		"kein JSON":        enc("hallo"),
		"falsche Version":  enc(`{"v":2,"p":{"i":"a"}}`),
		"ohne Version":     enc(`{"p":{"i":"a"}}`),
		"unbekanntes Feld": enc(`{"v":1,"p":{"i":"a"},"tenant_id":"x"}`),
		"Feld in Position": enc(`{"v":1,"p":{"i":"a","x":1}}`),
		"Restdaten":        enc(`{"v":1,"p":{"i":"a"}}{}`),
		"falscher Typ":     enc(`{"v":1,"p":{"i":5}}`),
		"Zeilenumbruch":    "eyJ2I\njoxfQ",
		"zu lang":          strings.Repeat("A", MaxCursorLen+1),
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode[pos](c); !errors.Is(err, ErrInvalidCursor) {
				t.Fatalf("erwartet ErrInvalidCursor, bekam %v", err)
			}
		})
	}
}

// stdOnly liefert einen gültigen Cursor-Inhalt in Standard-base64, der '+'
// oder '/' enthält und damit kein base64url ist.
func stdOnly(t *testing.T) string {
	t.Helper()
	for i := range 200 {
		s := base64.RawStdEncoding.EncodeToString([]byte(`{"v":1,"p":{"i":"` + strings.Repeat("~", i) + `"}}`))
		if strings.ContainsAny(s, "+/") {
			return s
		}
	}
	t.Fatal("kein Testwert gefunden")
	return ""
}

func TestEncodeRejectsOversizedPosition(t *testing.T) {
	if _, err := Encode(pos{ID: strings.Repeat("x", 400)}); err == nil {
		t.Fatal("überlanger Cursor wurde erzeugt")
	}
}

func TestLimit(t *testing.T) {
	v := func(i int32) *int32 { return &i }
	cases := []struct {
		in   *int32
		want int
	}{{nil, DefaultLimit}, {v(0), DefaultLimit}, {v(-5), DefaultLimit}, {v(1), 1}, {v(200), 200}, {v(201), MaxLimit}}
	for _, c := range cases {
		if got := Limit(c.in); got != c.want {
			t.Errorf("Limit(%v) = %d, erwartet %d", c.in, got, c.want)
		}
	}
}

func FuzzDecode(f *testing.F) {
	s, _ := Encode(pos{ID: "a"})
	f.Add(s)
	f.Add("")
	f.Add("eyJ2IjoxfQ")
	f.Fuzz(func(t *testing.T, s string) {
		if _, err := Decode[pos](s); err == nil && (len(s) > MaxCursorLen || !cursorPattern.MatchString(s)) {
			t.Fatalf("Cursor außerhalb des Vertrags akzeptiert: %q", s)
		}
	})
}
