package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.3.0", "v0.2.1", true},
		{"v0.2.1", "v0.3.0", false},
		{"v0.3.0", "v0.3.0", false},
		{"v0.10.0", "v0.9.9", true},
		{"v0.3.0", "dev", true},
		{"v0.3.0-rc1", "v0.2.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s,%s)=%v", c.a, c.b, got)
		}
	}
}

func TestVerifySumsRejectsWrongKey(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	sums := []byte("abc123  RondoBackup-v1.0.0-windows-amd64.zip\n")
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums))
	if _, err := VerifySums(sums, []byte(sig), "RondoBackup-v1.0.0-windows-amd64.zip"); err == nil {
		t.Fatal("una firma con un'altra chiave doveva essere rifiutata")
	}
}

// Verifica opzionale con una release firmata vera (RB_TEST_SUMS=percorso di SHA256SUMS).
func TestVerifyRealSignature(t *testing.T) {
	p := os.Getenv("RB_TEST_SUMS")
	if p == "" {
		t.Skip("RB_TEST_SUMS non impostata")
	}
	sums, _ := os.ReadFile(p)
	sig, _ := os.ReadFile(p + ".sig")
	if _, err := VerifySums(sums, sig, "RondoBackup-v1.0.0-windows-amd64.zip"); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifySums(append(sums, ' '), sig, "RondoBackup-v1.0.0-windows-amd64.zip"); err == nil {
		t.Fatal("SHA256SUMS modificato doveva essere rifiutato")
	}
}
