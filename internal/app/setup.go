package app

import (
	"context"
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

// saveDestination aggiunge (ID vuoto) o modifica una destinazione e ne
// restituisce l'ID.
func (a *App) saveDestination(in config.Storage) (string, error) {
	var id string
	err := a.store.Update(func(c *config.Config) error {
		newID, serverChanged, err := c.PutDestination(in)
		if err != nil {
			return err
		}
		id = newID
		if serverChanged {
			_ = os.Remove(a.knownHosts(id))
		}
		return nil
	})
	if err == nil {
		a.changed()
	}
	return id, err
}

// removeDestination toglie una destinazione da questo PC; i dati sul server restano.
func (a *App) removeDestination(id string) error {
	if a.busy() {
		return ErrBusy
	}
	name := ""
	if err := a.store.Update(func(c *config.Config) error {
		name = c.DestName(id)
		return c.RemoveDestination(id)
	}); err != nil {
		return err
	}
	_ = os.Remove(a.knownHosts(id))
	a.mu.Lock()
	delete(a.state.Dests, id)
	for _, js := range a.state.Jobs {
		delete(js.Dests, id)
	}
	a.saveStateLocked()
	a.mu.Unlock()
	a.logger.Printf("destinazione %q tolta", name)
	a.changed()
	return nil
}

// probeHostKey restituisce l'impronta della chiave del server da far confermare.
func (a *App) probeHostKey(id string) (string, error) {
	s, err := a.dest(id)
	if err != nil {
		return "", err
	}
	fp, _, err := sshsetup.Fingerprint(s.Host, s.Port)
	return fp, err
}

// confirmHostKey fissa la chiave del server confermata dall'utente.
func (a *App) confirmHostKey(id, fp string) error {
	s, err := a.dest(id)
	if err != nil {
		return err
	}
	kh := a.knownHosts(id)
	if err := sshsetup.PinHostKey(kh, s.Host, s.Port, fp); err != nil {
		return err
	}
	_ = platform.RestrictFile(kh)
	return a.updateDest(id, func(d *config.Storage) { d.HostKeyFingerprint = fp })
}

func (a *App) updateDest(id string, fn func(*config.Storage)) error {
	return a.store.Update(func(c *config.Config) error {
		d := c.Dest(id)
		if d == nil {
			return errors.New("destinazione inesistente")
		}
		fn(d)
		return nil
	})
}

// publicKey crea (se serve) la chiave SSH del PC e restituisce la parte pubblica.
func (a *App) publicKey() (string, error) {
	pub, err := sshsetup.EnsureKey(a.keyFile, "rondobackup@"+a.Hostname)
	if err != nil {
		return "", err
	}
	if err := platform.RestrictFile(a.keyFile); err != nil {
		a.logger.Printf("permessi chiave: %v", err)
	}
	return pub, nil
}

// installKey installa la chiave pubblica sul server con la password (non salvata).
func (a *App) installKey(id, password string) error {
	s, err := a.dest(id)
	if err != nil {
		return err
	}
	if s.HostKeyFingerprint == "" {
		return errors.New("conferma prima l'impronta del server")
	}
	pub, err := a.publicKey()
	if err != nil {
		return err
	}
	if err := sshsetup.InstallKey(s.Host, s.Port, s.User, password, a.knownHosts(id), pub); err != nil {
		return err
	}
	if err := sshsetup.TestKey(s.Host, s.Port, s.User, a.keyFile, a.knownHosts(id)); err != nil {
		return fmt.Errorf("la chiave è stata copiata ma il server non la accetta: %w", err)
	}
	a.logger.Printf("chiave SSH installata su %s@%s e accesso verificato", s.User, s.Host)
	return nil
}

// testKey verifica l'accesso SSH con la chiave del PC.
func (a *App) testKey(id string) error {
	s, err := a.dest(id)
	if err != nil {
		return err
	}
	if s.HostKeyFingerprint == "" {
		return errors.New("conferma prima l'impronta del server")
	}
	if _, err := a.publicKey(); err != nil {
		return err
	}
	if err := sshsetup.TestKey(s.Host, s.Port, s.User, a.keyFile, a.knownHosts(id)); err != nil {
		return err
	}
	a.logger.Printf("accesso SSH con chiave riuscito su %s@%s", s.User, s.Host)
	return nil
}

// createRepo genera una password casuale a 256 bit e crea il repository.
// Restituisce la password, da mostrare una sola volta nel kit di recupero.
func (a *App) createRepo(id string) (string, error) {
	return a.connectRepo(id, "", true)
}

// connectExisting collega un repository esistente con la sua password.
func (a *App) connectExisting(id, password string) error {
	if strings.TrimSpace(password) == "" {
		return errors.New("inserisci la password del repository")
	}
	_, err := a.connectRepo(id, password, false)
	return err
}

func (a *App) connectRepo(id, password string, create bool) (string, error) {
	if a.busy() {
		return "", ErrBusy
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	s, err := a.dest(id)
	if err != nil {
		return "", err
	}
	if err := a.testKey(id); err != nil {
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
	err = a.updateDest(id, func(d *config.Storage) { d.RepoPasswordEnc, d.Initialized = enc, true })
	a.logger.Printf("repository collegato: %s (nuovo=%v)", r.Repo(), create)
	a.changed()
	return password, err
}

// revealPassword restituisce la password del repository (per il kit di recupero).
func (a *App) revealPassword(id string) (string, error) {
	d, err := a.dest(id)
	if err != nil {
		return "", err
	}
	if !d.Initialized {
		return "", errors.New("prima crea o collega il repository di questa destinazione")
	}
	return secret.Unprotect(d.RepoPasswordEnc)
}

// recoveryKit restituisce il testo del kit di recupero di una destinazione.
func (a *App) recoveryKit(id string) (string, error) {
	pw, err := a.revealPassword(id)
	if err != nil {
		return "", err
	}
	d, err := a.dest(id)
	return kitText(d, a.Hostname, pw), err
}

func kitText(s config.Storage, hostname, pw string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "RONDOBACKUP - KIT DI RECUPERO\n")
	fmt.Fprintf(&b, "Generato il %s sul PC %s\n\n", time.Now().Format("02/01/2006 15:04"), hostname)
	fmt.Fprintf(&b, "CONSERVARE STAMPATO IN UN LUOGO SICURO, LONTANO DAL PC.\n")
	fmt.Fprintf(&b, "Senza questa password i backup NON sono recuperabili da nessuno, nemmeno da chi gestisce il server.\n\n")
	fmt.Fprintf(&b, "Destinazione:       %s\n", s.Name)
	fmt.Fprintf(&b, "Repository restic:  sftp:%s@%s:%s\n", s.User, s.Host, s.Path)
	fmt.Fprintf(&b, "Porta SSH:          %d\n", s.Port)
	fmt.Fprintf(&b, "Impronta server:    %s\n", s.HostKeyFingerprint)
	fmt.Fprintf(&b, "Password repository: %s\n\n", pw)
	fmt.Fprintf(&b, "Recupero da un altro PC (anche senza RondoBackup):\n")
	fmt.Fprintf(&b, "  1. installare restic (https://restic.net)\n")
	fmt.Fprintf(&b, "  2. restic -r sftp:%s@%s:%s -o sftp.command=\"ssh -p %d %s@%s -s sftp\" snapshots\n", s.User, s.Host, s.Path, s.Port, s.User, s.Host)
	fmt.Fprintf(&b, "  3. restic ... restore latest --target C:\\Ripristino\n")
	fmt.Fprintf(&b, "  L'accesso SSH può avvenire con la password del server o con una nuova chiave.\n")
	return b.String()
}
