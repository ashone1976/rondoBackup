package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"rondobackup/internal/config"
	"rondobackup/internal/engine"
	"rondobackup/internal/platform"
	"rondobackup/internal/secret"
	"rondobackup/internal/sshsetup"
)

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// SaveStorage salva i dati della destinazione. Se cambiano host, utente o
// percorso, il repository va ricollegato.
func (a *App) SaveStorage(in config.Storage) error {
	in.Host = strings.TrimSpace(in.Host)
	in.User = strings.TrimSpace(in.User)
	in.Path = strings.TrimSpace(in.Path)
	if in.Port == 0 {
		in.Port = 23
	}
	if in.Compression == "" {
		in.Compression = "auto"
	}
	if err := in.Validate(); err != nil {
		return err
	}
	return a.Store.Update(func(c *config.Config) error {
		old := c.Storage
		if old.Host != in.Host || old.Port != in.Port {
			c.Storage.HostKeyFingerprint = ""
			_ = os.Remove(a.KnownHosts)
		}
		if old.Host != in.Host || old.User != in.User || old.Path != in.Path || old.Port != in.Port {
			c.Storage.Initialized = false
			c.Storage.RepoPasswordEnc = ""
		}
		c.Storage.Host, c.Storage.Port, c.Storage.User, c.Storage.Path = in.Host, in.Port, in.User, in.Path
		c.Storage.Compression = in.Compression
		c.Storage.LimitUploadKiB = in.LimitUploadKiB
		return nil
	})
}

// ProbeHostKey restituisce l'impronta della chiave del server da far confermare.
func (a *App) ProbeHostKey() (string, error) {
	s := a.Store.Get().Storage
	if s.Host == "" {
		return "", errors.New("imposta prima l'host")
	}
	fp, _, err := sshsetup.Fingerprint(s.Host, s.Port)
	return fp, err
}

// ConfirmHostKey fissa la chiave del server confermata dall'utente.
func (a *App) ConfirmHostKey(fp string) error {
	s := a.Store.Get().Storage
	if err := sshsetup.PinHostKey(a.KnownHosts, s.Host, s.Port, fp); err != nil {
		return err
	}
	_ = platform.RestrictFile(a.KnownHosts)
	return a.Store.Update(func(c *config.Config) error {
		c.Storage.HostKeyFingerprint = fp
		return nil
	})
}

// PublicKey crea (se serve) la chiave SSH del PC e restituisce la parte pubblica.
func (a *App) PublicKey() (string, error) {
	pub, err := sshsetup.EnsureKey(a.KeyFile, "rondobackup@"+a.Hostname)
	if err != nil {
		return "", err
	}
	if err := platform.RestrictFile(a.KeyFile); err != nil {
		a.Logger.Printf("permessi chiave: %v", err)
	}
	return pub, nil
}

// InstallKey installa la chiave pubblica sullo Storage Box con la password (non salvata).
func (a *App) InstallKey(password string) error {
	s := a.Store.Get().Storage
	if s.HostKeyFingerprint == "" {
		return errors.New("conferma prima l'impronta del server")
	}
	pub, err := a.PublicKey()
	if err != nil {
		return err
	}
	if err := sshsetup.InstallKey(s.Host, s.Port, s.User, password, a.KnownHosts, pub); err != nil {
		return err
	}
	if err := sshsetup.TestKey(s.Host, s.Port, s.User, a.KeyFile, a.KnownHosts); err != nil {
		return err
	}
	a.Logger.Printf("chiave SSH installata su %s@%s e accesso verificato", s.User, s.Host)
	return nil
}

// TestKey verifica l'accesso SSH con la chiave del PC.
func (a *App) TestKey() error {
	s := a.Store.Get().Storage
	if err := sshsetup.TestKey(s.Host, s.Port, s.User, a.KeyFile, a.KnownHosts); err != nil {
		return err
	}
	a.Logger.Printf("accesso SSH con chiave riuscito su %s@%s", s.User, s.Host)
	return nil
}

// CreateRepo genera una password casuale a 256 bit e crea il repository.
// Restituisce la password, da mostrare una sola volta nel kit di recupero.
func (a *App) CreateRepo() (string, error) {
	return a.connectRepo("", true)
}

// ConnectRepo collega un repository esistente con la sua password.
func (a *App) ConnectRepo(password string) error {
	if strings.TrimSpace(password) == "" {
		return errors.New("inserisci la password del repository")
	}
	_, err := a.connectRepo(password, false)
	return err
}

func (a *App) connectRepo(password string, create bool) (string, error) {
	if a.Busy() {
		return "", ErrBusy
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	s := a.Store.Get().Storage
	if s.HostKeyFingerprint == "" {
		return "", errors.New("conferma prima l'impronta del server")
	}
	if err := a.TestKey(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if create {
		var err error
		if password, err = secret.RandomPassword(); err != nil {
			return "", err
		}
	}
	r, err := a.resticWith(s, password)
	if err != nil {
		return "", err
	}
	err = r.Exists(ctx)
	switch {
	case create && err == nil:
		return "", errors.New("in questa cartella esiste già un repository: usa \"Collega repository esistente\" con la sua password")
	case create && errors.Is(err, engine.ErrNoRepo):
		if err := r.Init(ctx); err != nil {
			return "", err
		}
	case create && errors.Is(err, engine.ErrWrongPassword):
		return "", errors.New("in questa cartella esiste già un repository: usa \"Collega repository esistente\" con la sua password")
	case err != nil:
		if errors.Is(err, engine.ErrNoRepo) {
			return "", errors.New("nessun repository in questa cartella: usa \"Crea nuovo repository\"")
		}
		return "", err
	}
	enc, err := secret.Protect(password)
	if err != nil {
		return "", err
	}
	err = a.Store.Update(func(c *config.Config) error {
		c.Storage.RepoPasswordEnc = enc
		c.Storage.Initialized = true
		return nil
	})
	a.Logger.Printf("repository collegato: %s (nuovo=%v)", r.Repo(), create)
	a.changed()
	return password, err
}

// RevealPassword restituisce la password del repository (per il kit di recupero).
func (a *App) RevealPassword() (string, error) {
	return secret.Unprotect(a.Store.Get().Storage.RepoPasswordEnc)
}

// RecoveryKit restituisce il testo del kit di recupero da stampare.
func (a *App) RecoveryKit() (string, error) {
	pw, err := a.RevealPassword()
	if err != nil {
		return "", err
	}
	s := a.Store.Get().Storage
	var b strings.Builder
	fmt.Fprintf(&b, "RONDOBACKUP - KIT DI RECUPERO\n")
	fmt.Fprintf(&b, "Generato il %s sul PC %s\n\n", time.Now().Format("02/01/2006 15:04"), a.Hostname)
	fmt.Fprintf(&b, "CONSERVARE STAMPATO IN UN LUOGO SICURO, LONTANO DAL PC.\n")
	fmt.Fprintf(&b, "Senza questa password i backup NON sono recuperabili da nessuno, nemmeno da Hetzner.\n\n")
	fmt.Fprintf(&b, "Repository restic:  sftp:%s@%s:%s\n", s.User, s.Host, s.Path)
	fmt.Fprintf(&b, "Porta SSH:          %d\n", s.Port)
	fmt.Fprintf(&b, "Impronta server:    %s\n", s.HostKeyFingerprint)
	fmt.Fprintf(&b, "Password repository: %s\n\n", pw)
	fmt.Fprintf(&b, "Recupero da un altro PC (anche senza RondoBackup):\n")
	fmt.Fprintf(&b, "  1. installare restic (https://restic.net)\n")
	fmt.Fprintf(&b, "  2. restic -r sftp:%s@%s:%s -o sftp.command=\"ssh -p %d %s@%s -s sftp\" snapshots\n", s.User, s.Host, s.Path, s.Port, s.User, s.Host)
	fmt.Fprintf(&b, "  3. restic ... restore latest --target C:\\Ripristino\n")
	fmt.Fprintf(&b, "  L'accesso SSH può avvenire con la password dello Storage Box o con una nuova chiave.\n")
	return b.String(), nil
}
