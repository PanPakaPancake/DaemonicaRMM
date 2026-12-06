package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDBUsageAndMissingEnv(t *testing.T) {
	var out, errOut bytes.Buffer
	none := func(string) string { return "" }
	if err := runDB(context.Background(), nil, &out, &errOut, none); !errors.Is(err, errUsage) {
		t.Fatalf("ohne Unterbefehl: %v", err)
	}
	if !strings.Contains(errOut.String(), "db migrate") {
		t.Fatal("Hilfetext fehlt")
	}
	for _, args := range [][]string{{"migrate"}, {"bootstrap"}, {"check"}, {"ctx-key", "list"}} {
		err := runDB(context.Background(), args, &out, &errOut, none)
		if err == nil || !strings.Contains(err.Error(), "ist nicht gesetzt") {
			t.Fatalf("%v: fehlende Verbindungsdaten nicht erkannt: %v", args, err)
		}
	}
	if err := runDB(context.Background(), []string{"ctx-key", "add", "-id", "k2"}, &out, &errOut, none); err == nil {
		t.Fatal("ctx-key add ohne -out akzeptiert")
	}
	if err := runDB(context.Background(), []string{"unbekannt"}, &out, &errOut, none); !errors.Is(err, errUsage) {
		t.Fatalf("unbekannter Unterbefehl: %v", err)
	}
}
