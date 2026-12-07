package recovery

import (
	"bytes"
	"strings"
	"testing"
)

func TestGenerate(t *testing.T) {
	codes, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != Count {
		t.Fatalf("got %d codes", len(codes))
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != codeChars+codeChars/group-1 || strings.Count(c, "-") != 4 {
			t.Fatalf("bad format %q", c)
		}
		if Normalize(c) == "" || seen[c] {
			t.Fatalf("invalid or duplicate %q", c)
		}
		seen[c] = true
	}
}

func TestNormalizeAndDigest(t *testing.T) {
	codes, _ := Generate()
	c := codes[0]
	variants := []string{c, strings.ToLower(c), strings.ReplaceAll(c, "-", ""), strings.ReplaceAll(c, "-", " ")}
	want := Digest(c)
	if want == nil {
		t.Fatal("nil digest")
	}
	for _, v := range variants {
		if !bytes.Equal(Digest(v), want) {
			t.Errorf("%q differs", v)
		}
	}
	if Normalize("OIL11-00000-00000-00000-00000") != "01111"+strings.Repeat("0", 20) {
		t.Errorf("Crockford mapping: %q", Normalize("OIL11-00000-00000-00000-00000"))
	}
	for _, bad := range []string{"", "ABCDE", c + "X", strings.Repeat("A", 100), "UUUUU-UUUUU-UUUUU-UUUUU-UUUUU", "ÄBCDE-ABCDE-ABCDE-ABCDE-ABCDE"} {
		if Digest(bad) != nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if bytes.Equal(Digest(codes[0]), Digest(codes[1])) {
		t.Fatal("different codes, same digest")
	}
}
