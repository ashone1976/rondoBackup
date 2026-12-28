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

func TestParseSecret(t *testing.T) {
	s, _ := NewSecret()
	k1, k2 := s.Passwords()
	got, err := ParseSecret(" "+k1[:20]+" "+k1[20:]+"\r\n", k2)
	if err != nil || *got != *s {
		t.Fatalf("chiavi del kit non riconosciute: %v", err)
	}
	for _, bad := range []string{"", k1[1:], k1 + "A", "!" + k1[1:]} {
		if _, err := ParseSecret(k1, bad); err == nil {
			t.Errorf("accettata la chiave %q", bad)
		}
	}
}
