package sshsetup

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestHashedKnownHostsStillPins(t *testing.T) {
	newKey := func() ssh.PublicKey {
		pub, _, _ := ed25519.GenerateKey(rand.Reader)
		k, _ := ssh.NewPublicKey(pub)
		return k
	}
	key := newKey()
	p := filepath.Join(t.TempDir(), "known_hosts")
	const addr = "u1.example.com:23"
	_ = os.WriteFile(p, []byte(knownhosts.Line([]string{addr}, key)+"\n"), 0o600)
	if ch, err := HashKnownHosts(p); err != nil || !ch {
		t.Fatal(ch, err)
	}
	if ch, _ := HashKnownHosts(p); ch {
		t.Error("la seconda volta non deve cambiare nulla")
	}
	if raw, _ := os.ReadFile(p); strings.Contains(string(raw), "example") {
		t.Error("indirizzo ancora in chiaro")
	}
	cb, err := knownhosts.New(p)
	if err != nil {
		t.Fatal(err)
	}
	remote := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 23}
	if err := cb(addr, remote, key); err != nil {
		t.Error("chiave giusta rifiutata:", err)
	}
	if cb(addr, remote, newKey()) == nil {
		t.Error("chiave sbagliata accettata")
	}
	if a, err := PinnedAlgorithms(p); err != nil || a[0] != ssh.KeyAlgoED25519 {
		t.Error(a, err)
	}
	if bin, err := exec.LookPath("ssh-keygen"); err == nil {
		if out, err := exec.Command(bin, "-F", "[u1.example.com]:23", "-f", p).CombinedOutput(); err != nil {
			t.Errorf("OpenSSH non trova il server: %v %s", err, out)
		}
	}
}
