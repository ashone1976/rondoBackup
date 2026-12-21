package vault

import (
	"bytes"
	"errors"
	"testing"
)

func TestSealOpen(t *testing.T) {
	s, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	blob, err := Seal(s, "codice-giusto")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Open(blob, "codice-giusto")
	if err != nil || !bytes.Equal(got[:], s[:]) {
		t.Fatalf("apertura con codice giusto: %v", err)
	}
	if _, err := Open(blob, "codice-sbagliato"); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("atteso ErrWrongCode, ottenuto %v", err)
	}
	if bytes.Contains(blob, s[:16]) {
		t.Fatal("la chiave compare in chiaro nel blob")
	}
}
