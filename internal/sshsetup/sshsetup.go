// Package sshsetup prepara l'accesso SSH allo Storage Box: genera la chiave
// Ed25519 del PC, fissa la chiave del server (known_hosts) e installa la
// chiave pubblica sullo Storage Box usando la password una sola volta.
package sshsetup

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// EnsureKey crea la coppia di chiavi Ed25519 se non esiste e restituisce la
// chiave pubblica in formato authorized_keys.
func EnsureKey(privPath, comment string) (string, error) {
	if data, err := os.ReadFile(privPath); err == nil {
		signer, err := ssh.ParsePrivateKey(data)
		if err != nil {
			return "", fmt.Errorf("chiave esistente non leggibile: %w", err)
		}
		return authorizedLine(signer.PublicKey(), comment), nil
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(privPath), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(privPath, pem.EncodeToMemory(block), 0o600); err != nil {
		return "", err
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", err
	}
	line := authorizedLine(sshPub, comment)
	if err := os.WriteFile(privPath+".pub", []byte(line+"\n"), 0o644); err != nil {
		return "", err
	}
	return line, nil
}

func authorizedLine(k ssh.PublicKey, comment string) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " " + comment
}

// Fingerprint si collega al server e restituisce l'impronta SHA256 della sua
// chiave, senza autenticarsi. Serve a mostrarla all'utente per conferma.
func Fingerprint(host string, port int) (fp string, line string, err error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	cfg := &ssh.ClientConfig{
		User: "fingerprint-probe",
		Auth: []ssh.AuthMethod{},
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			fp = ssh.FingerprintSHA256(key)
			line = knownhosts.Line([]string{knownhosts.Normalize(addr)}, key)
			return errors.New("probe")
		},
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256},
		Timeout:           15 * time.Second,
	}
	c, dialErr := ssh.Dial("tcp", addr, cfg)
	if c != nil {
		c.Close()
	}
	if fp == "" {
		return "", "", fmt.Errorf("impossibile contattare %s: %v", addr, dialErr)
	}
	return fp, line, nil
}

// PinHostKey scrive known_hosts con la sola chiave del server attesa,
// verificando che l'impronta corrisponda a quella confermata dall'utente.
func PinHostKey(knownHostsPath, host string, port int, expectedFP string) error {
	fp, line, err := Fingerprint(host, port)
	if err != nil {
		return err
	}
	if fp != expectedFP {
		return fmt.Errorf("ATTENZIONE: la chiave del server è cambiata (%s invece di %s). Possibile attacco man-in-the-middle", fp, expectedFP)
	}
	if err := os.MkdirAll(filepath.Dir(knownHostsPath), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(knownHostsPath, []byte(line+"\n"), 0o600); err != nil {
		return err
	}
	_, err = HashKnownHosts(knownHostsPath)
	return err
}

// HashKnownHosts sostituisce i nomi dei server in known_hosts con la loro
// impronta (formato |1|… di OpenSSH), così il file non rivela l'indirizzo.
// ssh, rclone e il pacchetto knownhosts la verificano normalmente. changed dice
// se il file è stato riscritto.
func HashKnownHosts(path string) (changed bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		hosts, rest, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || strings.HasPrefix(hosts, "|") || strings.HasPrefix(hosts, "#") || strings.HasPrefix(hosts, "@") {
			out = append(out, line)
			continue
		}
		changed = true
		// Una riga con impronta contiene un solo nome.
		for _, h := range strings.Split(hosts, ",") {
			out = append(out, knownhosts.HashHostname(h)+" "+rest)
		}
	}
	if !changed {
		return false, nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(out, "\n")+"\n"), 0o600); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, path)
}

func clientConfig(user string, auth ssh.AuthMethod, knownHostsPath string) (*ssh.ClientConfig, error) {
	cb, err := knownhosts.New(knownHostsPath)
	if err != nil {
		return nil, fmt.Errorf("chiave del server non ancora confermata: %w", err)
	}
	algos, err := PinnedAlgorithms(knownHostsPath)
	if err != nil {
		return nil, err
	}
	return &ssh.ClientConfig{
		User:            user,
		Auth:            []ssh.AuthMethod{auth},
		HostKeyCallback: cb,
		// Il server offre più tipi di chiave (RSA, ECDSA, Ed25519): bisogna
		// chiedere proprio il tipo fissato in known_hosts, altrimenti il
		// server presenta un'altra chiave e la verifica fallisce.
		HostKeyAlgorithms: algos,
		Timeout:           20 * time.Second,
	}, nil
}

// PinnedAlgorithms restituisce gli algoritmi di firma corrispondenti alle
// chiavi del server presenti in known_hosts.
func PinnedAlgorithms(knownHostsPath string) ([]string, error) {
	data, err := os.ReadFile(knownHostsPath)
	if err != nil {
		return nil, err
	}
	var algos []string
	for len(data) > 0 {
		_, _, key, _, rest, err := ssh.ParseKnownHosts(data)
		if err != nil {
			break
		}
		data = rest
		switch t := key.Type(); t {
		case ssh.KeyAlgoRSA:
			algos = append(algos, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
		default:
			algos = append(algos, t)
		}
	}
	if len(algos) == 0 {
		return nil, errors.New("nessuna chiave del server in known_hosts: ripeti la conferma dell'impronta")
	}
	return algos, nil
}

// InstallKey installa la chiave pubblica sullo Storage Box con il comando
// "install-ssh-key" di Hetzner, autenticandosi con la password (che non viene
// salvata). Dopo questo passo l'accesso avviene solo con la chiave.
func InstallKey(host string, port int, user, password, knownHostsPath, pubLine string) error {
	cfg, err := clientConfig(user, ssh.Password(password), knownHostsPath)
	if err != nil {
		return err
	}
	c, err := ssh.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)), cfg)
	if err != nil {
		return fmt.Errorf("accesso con password fallito (verifica che SSH sia attivo sullo Storage Box): %w", err)
	}
	defer c.Close()
	s, err := c.NewSession()
	if err != nil {
		return err
	}
	defer s.Close()
	s.Stdin = strings.NewReader(pubLine + "\n")
	var out bytes.Buffer
	s.Stdout = &out
	s.Stderr = &out
	if err := s.Run("install-ssh-key"); err != nil {
		return fmt.Errorf("install-ssh-key fallito: %v %s", err, strings.TrimSpace(out.String()))
	}
	return nil
}

// TestKey verifica che l'accesso con la chiave funzioni.
func TestKey(host string, port int, user, privPath, knownHostsPath string) error {
	data, err := os.ReadFile(privPath)
	if err != nil {
		return err
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return err
	}
	cfg, err := clientConfig(user, ssh.PublicKeys(signer), knownHostsPath)
	if err != nil {
		return err
	}
	c, err := ssh.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)), cfg)
	if err != nil {
		return fmt.Errorf("accesso con chiave fallito: %w", err)
	}
	return c.Close()
}
