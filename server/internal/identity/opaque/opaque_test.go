package opaque

import (
	"bytes"
	"strings"
	"testing"
)

func TestNewParse(t *testing.T) {
	for _, k := range []Kind{Session, APIToken, Access, OneTime} {
		tok, d, err := New(k)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(tok, "drmm_"+string(k)+"_") || len(tok) != 5+3+1+43 {
			t.Fatalf("format %q", tok)
		}
		got, err := Parse(tok, k)
		if err != nil || !bytes.Equal(got, d) {
			t.Fatalf("parse: %v", err)
		}
		// Wrong kind is rejected (session ID is not an API token).
		for _, other := range []Kind{Session, APIToken, Access, OneTime} {
			if other != k {
				if _, err := Parse(tok, other); err == nil {
					t.Errorf("%s accepted as %s", k, other)
				}
			}
		}
	}
	a, _, _ := New(Session)
	b, _, _ := New(Session)
	if a == b {
		t.Fatal("not random")
	}
}

func TestParseRejects(t *testing.T) {
	tok, _, _ := New(APIToken)
	for _, bad := range []string{"", "drmm_pat_", tok + "A", tok[:len(tok)-1], strings.Replace(tok, "drmm", "DRMM", 1),
		"drmm_xyz_" + tok[9:], tok[:20] + "+" + tok[21:], " " + tok, tok + "\n"} {
		if _, err := Parse(bad, APIToken); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
