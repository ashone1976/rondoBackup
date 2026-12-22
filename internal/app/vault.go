package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"rondobackup/internal/config"
	"rondobackup/internal/platform"
	"rondobackup/internal/secret"
	"rondobackup/internal/sshsetup"
	"rondobackup/internal/vault"
)

var (
	driveRe = regexp.MustCompile(`^[D-Zd-z]$`)
	sizeRe  = regexp.MustCompile(`^\d+[MGT]$`)
)

// vaultStatus descrive lo stato dell'unità cifrata.
type VaultStatus struct {
	Configured  bool      `json:"configured"`
	Mounted     bool      `json:"mounted"`
	Busy        string    `json:"busy"` // "", "mounting", "unmounting"
	Pending     int       `json:"pending"`
	Drive       string    `json:"drive"`
	Path        string    `json:"path"`
	Fails       int       `json:"fails"`
	LockedUntil time.Time `json:"locked_until"`
	Error       string    `json:"error"`
	Rclone      string    `json:"rclone"`
}

// vaultStatus restituisce lo stato dell'unità cifrata.
func (a *App) vaultStatus() VaultStatus {
	c := a.store.Get().Vault
	a.mu.Lock()
	defer a.mu.Unlock()
	st := VaultStatus{
		Configured:  c.Enabled && c.KeyEnc != "",
		Mounted:     a.mount != nil && a.mount.Alive(),
		Busy:        a.vaultBusy,
		Pending:     a.vaultPending,
		Drive:       c.Drive,
		Path:        c.Path,
		Fails:       a.state.VaultFails,
		LockedUntil: a.state.VaultLockedUntil,
		Error:       a.vaultErr,
		Rclone:      platform.FindRclone(),
	}
	if a.mount != nil && !a.mount.Alive() && st.Error == "" {
		st.Error = "l'unità si è chiusa inaspettatamente: sbloccala di nuovo"
	}
	return st
}

func (a *App) rclone() (*vault.Rclone, error) {
	bin := platform.FindRclone()
	if bin == "" {
		return nil, errors.New("rclone.exe non trovato accanto a RondoBackup.exe")
	}
	cfg := a.store.Get()
	s := cfg.Storage
	if s.HostKeyFingerprint == "" {
		return nil, errors.New("configura prima la destinazione (impronta del server e chiave SSH)")
	}
	algos, err := sshsetup.PinnedAlgorithms(a.knownHosts)
	if err != nil {
		return nil, err
	}
	return &vault.Rclone{
		Bin: bin,
		Remote: vault.Remote{Host: s.Host, Port: s.Port, User: s.User, Path: cfg.Vault.Path,
			KeyFile: a.keyFile, KnownHosts: a.knownHosts, HostKeyAlg: algos[0]},
		Log: a.logOut,
	}, nil
}

func validVaultSettings(cfg config.Config, path, drive, cacheSize string) (string, string, string, error) {
	path = strings.Trim(strings.TrimSpace(path), "/")
	drive = strings.ToUpper(strings.TrimSuffix(strings.TrimSpace(drive), ":"))
	cacheSize = strings.ToUpper(strings.TrimSpace(cacheSize))
	if path == "" || strings.ContainsAny(path, "\"'`$;|&<>\\\n\r:") {
		return "", "", "", errors.New("cartella remota non valida")
	}
	if path == strings.Trim(cfg.Storage.Path, "/") {
		return "", "", "", errors.New("usa una cartella diversa da quella dei backup")
	}
	if !driveRe.MatchString(drive) {
		return "", "", "", errors.New("lettera di unità non valida (D-Z)")
	}
	if !sizeRe.MatchString(cacheSize) {
		return "", "", "", errors.New("dimensione cache non valida (es. 10G)")
	}
	return path, drive, cacheSize, nil
}

// vaultSettings cambia cartella remota, lettera e cache (a unità bloccata),
// per esempio dopo aver spostato i file su un sub-account.
func (a *App) vaultSettings(path, drive, cacheSize string) error {
	st := a.vaultStatus()
	if st.Mounted || st.Busy != "" {
		return errors.New("blocca prima l'unità")
	}
	a.logger.Printf("unità cifrata: impostazioni cambiate (cartella %s, unità %s:)", path, drive)
	return a.store.Update(func(c *config.Config) error {
		c.Vault.Path, c.Vault.Drive, c.Vault.CacheMaxSize = path, drive, cacheSize
		return nil
	})
}

// vaultCreate crea l'unità cifrata protetta da code e la monta.
// Restituisce il kit di recupero.
func (a *App) vaultCreate(path, drive, cacheSize, code string) (string, error) {
	path, drive, cacheSize, err := validVaultSettings(a.store.Get(), path, drive, cacheSize)
	if err != nil {
		return "", err
	}
	if err := vault.CheckCode(code); err != nil {
		return "", err
	}
	if a.vaultStatus().Configured {
		return "", errors.New("l'unità cifrata è già configurata")
	}
	if err := a.store.Update(func(c *config.Config) error {
		c.Vault.Path, c.Vault.Drive, c.Vault.CacheMaxSize = path, drive, cacheSize
		return nil
	}); err != nil {
		return "", err
	}
	rc, err := a.rclone()
	if err != nil {
		return "", err
	}
	sec, err := vault.NewSecret()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := rc.Init(ctx, sec); err != nil {
		return "", err
	}
	enc, err := sealProtect(sec, code)
	if err != nil {
		return "", err
	}
	if err := a.store.Update(func(c *config.Config) error {
		c.Vault.Enabled = true
		c.Vault.KeyEnc = enc
		return nil
	}); err != nil {
		return "", err
	}
	a.logger.Printf("unità cifrata creata in %s", path)
	kit := a.vaultKit(sec)
	go a.mountWith(sec)
	return kit, nil
}

func sealProtect(sec *vault.Secret, code string) (string, error) {
	blob, err := vault.Seal(sec, code)
	if err != nil {
		return "", err
	}
	return secret.Protect(base64.StdEncoding.EncodeToString(blob))
}

// readSecret decifra la chiave della cartella con il codice.
func (a *App) readSecret(code string) (*vault.Secret, error) {
	c := a.store.Get().Vault
	if c.KeyEnc == "" {
		return nil, errors.New("unità cifrata non configurata")
	}
	b64, err := secret.Unprotect(c.KeyEnc)
	if err != nil {
		return nil, err
	}
	blob, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, err
	}
	return vault.Open(blob, code)
}

// failLimit conta un codice errato e, dal terzo, blocca i tentativi per un
// tempo crescente. Restituisce l'errore da mostrare.
func failLimit(fails *int, until *time.Time) error {
	*fails++
	if *fails < 3 {
		return errors.New("codice errato")
	}
	d := 30 * time.Second << min(*fails-3, 5) // 30 s, 1 min, 2 min ... fino a 16 min
	*until = time.Now().Add(d)
	return fmt.Errorf("codice errato (%d tentativi): sblocco disabilitato per %s", *fails, d)
}

func stillLimited(until time.Time) error {
	if time.Now().Before(until) {
		return fmt.Errorf("troppi tentativi errati: riprova tra %s", time.Until(until).Round(time.Second))
	}
	return nil
}

// openSecret verifica il codice per le operazioni sull'unità ad app già
// aperta (cambio codice, kit), con blocco progressivo dopo gli errori.
func (a *App) openSecret(code string) (*vault.Secret, error) {
	a.mu.Lock()
	err := stillLimited(a.state.VaultLockedUntil)
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	sec, err := a.readSecret(code)
	a.mu.Lock()
	defer a.mu.Unlock()
	if errors.Is(err, vault.ErrWrongCode) {
		err = failLimit(&a.state.VaultFails, &a.state.VaultLockedUntil)
		a.saveStateLocked()
		a.logger.Printf("unità cifrata: %v", err)
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	a.resetFailsLocked()
	return sec, nil
}

func (a *App) resetFailsLocked() {
	a.state.VaultFails = 0
	a.state.VaultLockedUntil = time.Time{}
	a.saveStateLocked()
}

// unlockDelay rallenta la verifica dopo molti codici errati. Vale allo stesso
// modo per il codice giusto, quindi non dice nulla a chi sta provando.
func unlockDelay(fails int) time.Duration {
	if fails < 3 {
		return 0
	}
	return min(time.Second<<min(fails-2, 5), 20*time.Second)
}

// VaultUnlock apre RondoBackup con il codice. Con quello giusto si vedono i
// dati veri e l'unità viene montata (in background); con uno sbagliato si apre
// la vista finta, senza segnalarlo e senza scrivere nulla nel registro.
func (a *App) VaultUnlock(code string) error {
	st := a.VaultStatus()
	if !st.Configured && a.store.Get().Vault.KeyEnc == "" {
		return errors.New("unità cifrata non configurata")
	}
	if st.Mounted || st.Busy != "" {
		return errors.New("unità già sbloccata o in elaborazione")
	}
	a.mu.Lock()
	delay := unlockDelay(a.state.VaultFails)
	a.mu.Unlock()
	time.Sleep(delay)
	sec, err := a.readSecret(code)
	if errors.Is(err, vault.ErrWrongCode) {
		a.mu.Lock()
		a.state.VaultFails++
		a.saveStateLocked()
		a.view = ViewDecoy
		a.mu.Unlock()
		a.decoy.enter(code, a.store.Get())
		a.changed()
		return nil
	}
	if err != nil {
		return err
	}
	a.mu.Lock()
	if n := a.state.VaultFails; n > 0 {
		a.logger.Printf("codici errati inseriti prima di questo accesso: %d", n)
	}
	a.resetFailsLocked()
	a.view = ViewReal
	a.mu.Unlock()
	a.changed()
	go func() {
		// Se il blocco precedente sta ancora caricando le modifiche, si aspetta.
		for a.vaultStatus().Busy == "unmounting" {
			time.Sleep(500 * time.Millisecond)
		}
		if a.View() == ViewReal {
			a.mountWith(sec)
		}
	}()
	return nil
}

func (a *App) mountWith(sec *vault.Secret) {
	a.mu.Lock()
	if a.vaultBusy != "" || (a.mount != nil && a.mount.Alive()) {
		a.mu.Unlock()
		return
	}
	a.vaultBusy, a.vaultErr = "mounting", ""
	a.mu.Unlock()
	a.changed()

	var m *vault.Mount
	rc, err := a.rclone()
	if err == nil {
		c := a.store.Get().Vault
		m, err = rc.Mount(sec, vault.MountOptions{
			Point: platform.VaultMountPoint(c.Drive), CacheDir: platform.VaultCacheDir(),
			CacheMaxSize: c.CacheMaxSize, VolumeName: "RondoVault",
		})
	}
	for i := range sec {
		sec[i] = 0
	}
	a.mu.Lock()
	a.vaultBusy = ""
	if err != nil {
		a.vaultErr = err.Error()
		a.logger.Printf("unità cifrata: %v", err)
	} else {
		a.mount = m
		go func() {
			<-m.Done()
			a.mu.Lock()
			unexpected := a.mount == m && a.vaultBusy == ""
			a.mu.Unlock()
			if unexpected {
				a.logger.Printf("unità cifrata chiusa inaspettatamente: %s", m.Output())
				_ = a.toast("Unità cifrata chiusa", "L'unità si è chiusa inaspettatamente: aprila di nuovo dal pannello.")
				a.changed()
			}
		}()
	}
	a.mu.Unlock()
	a.changed()
	// Bloccata mentre si stava montando: si richiude subito.
	if a.View() != ViewReal {
		_ = a.vaultLock()
	}
}

// vaultLock carica le modifiche in sospeso, smonta l'unità e cancella la cache.
func (a *App) vaultLock() error {
	a.mu.Lock()
	m := a.mount
	if m == nil || a.vaultBusy != "" {
		a.mu.Unlock()
		return nil
	}
	a.vaultBusy = "unmounting"
	a.mu.Unlock()
	a.changed()
	err := m.Unmount(15*time.Minute, func(n int) {
		a.mu.Lock()
		a.vaultPending = n
		a.mu.Unlock()
		a.changed()
	})
	a.mu.Lock()
	a.mount, a.vaultBusy, a.vaultPending = nil, "", 0
	a.vaultErr = ""
	if err != nil {
		a.vaultErr = err.Error()
	}
	a.mu.Unlock()
	if err != nil {
		a.logger.Printf("unità cifrata: %v", err)
	} else {
		a.logger.Printf("unità cifrata smontata, cache locale cancellata")
	}
	a.changed()
	return err
}

// vaultChangeCode cambia il codice di sblocco (la chiave della cartella non cambia).
func (a *App) vaultChangeCode(oldCode, newCode string) error {
	if err := vault.CheckCode(newCode); err != nil {
		return err
	}
	sec, err := a.openSecret(oldCode)
	if err != nil {
		return err
	}
	enc, err := sealProtect(sec, newCode)
	if err != nil {
		return err
	}
	a.logger.Printf("unità cifrata: codice cambiato")
	return a.store.Update(func(c *config.Config) error {
		c.Vault.KeyEnc = enc
		return nil
	})
}

// vaultKitFor restituisce il kit di recupero (richiede il codice).
func (a *App) vaultKitFor(code string) (string, error) {
	sec, err := a.openSecret(code)
	if err != nil {
		return "", err
	}
	return a.vaultKit(sec), nil
}

// vaultForget rimuove la configurazione locale dell'unità (i file sul server restano).
func (a *App) vaultForget(code string) error {
	if _, err := a.openSecret(code); err != nil {
		return err
	}
	_ = a.vaultLock()
	return a.store.Update(func(c *config.Config) error {
		c.Vault.Enabled = false
		c.Vault.KeyEnc = ""
		return nil
	})
}

func (a *App) vaultKit(sec *vault.Secret) string {
	return vaultKitText(a.store.Get(), a.Hostname, sec)
}

func vaultKitText(cfg config.Config, hostname string, sec *vault.Secret) string {
	p1, p2 := sec.Passwords()
	s := cfg.Storage
	var b strings.Builder
	fmt.Fprintf(&b, "RONDOBACKUP - KIT DI RECUPERO DELL'UNITÀ CIFRATA\n")
	fmt.Fprintf(&b, "Generato il %s sul PC %s\n\n", time.Now().Format("02/01/2006 15:04"), hostname)
	fmt.Fprintf(&b, "CONSERVARE STAMPATO IN UN LUOGO SICURO, LONTANO DAL PC.\n")
	fmt.Fprintf(&b, "Queste due chiavi aprono l'unità anche senza il codice e senza RondoBackup.\n\n")
	fmt.Fprintf(&b, "Server:     %s@%s porta %d\n", s.User, s.Host, s.Port)
	fmt.Fprintf(&b, "Cartella:   %s\n", cfg.Vault.Path)
	fmt.Fprintf(&b, "Chiave 1 (password):  %s\n", p1)
	fmt.Fprintf(&b, "Chiave 2 (password2): %s\n\n", p2)
	fmt.Fprintf(&b, "Recupero con rclone (https://rclone.org) da qualsiasi PC:\n")
	fmt.Fprintf(&b, "  rclone config create box sftp host %s port %d user %s ask_password true\n", s.Host, s.Port, s.User)
	fmt.Fprintf(&b, "  rclone config create vault crypt remote box:%s password CHIAVE1 password2 CHIAVE2 filename_encoding base32768 --obscure\n", cfg.Vault.Path)
	fmt.Fprintf(&b, "  rclone copy vault: C:\\Recupero\n")
	return b.String()
}
