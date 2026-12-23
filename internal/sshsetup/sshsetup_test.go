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

// La chiave si aggiunge una volta sola, senza toccare quelle che ci sono già.
func TestInstallScriptKeepsOtherKeys(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("serve sh")
	}
	home := t.TempDir()
	f := filepath.Join(home, ".ssh", "authorized_keys")
	run := func(key string) {
		cmd := exec.Command(sh, "-c", installScript)
		cmd.Env = append(os.Environ(), "HOME="+home)
		cmd.Stdin = strings.NewReader(key + "\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	run("ssh-ed25519 AAA uno")
	_ = os.WriteFile(f, []byte("ssh-ed25519 AAA uno\nssh-rsa BBB altra"), 0o600) // senza a capo finale
	run("ssh-ed25519 CCC due")
	run("ssh-ed25519 CCC due")
	if b, _ := os.ReadFile(f); string(b) != "ssh-ed25519 AAA uno\nssh-rsa BBB altra\nssh-ed25519 CCC due\n" {
		t.Errorf("authorized_keys: %q", b)
	}
}
