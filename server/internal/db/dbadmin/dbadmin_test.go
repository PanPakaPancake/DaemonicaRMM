package dbadmin

import (
	"regexp"
	"testing"
)

func TestScramVerifierFormat(t *testing.T) {
	v, err := scramVerifier("ein-langes-test-passwort")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`^SCRAM-SHA-256\$4096:[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+$`)
	if !re.MatchString(v) {
		t.Fatalf("unerwartetes Format: %s", v)
	}
	v2, _ := scramVerifier("ein-langes-test-passwort")
	if v == v2 {
		t.Fatal("Salt wird nicht zufällig erzeugt")
	}
}
