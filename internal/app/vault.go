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
	"rondobackup/internal/engine"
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
	Busy        string    `json:"busy"` // "", "mounting", "unmounting", "moving"
	Pending     int       `json:"pending"`
	Drive       string    `json:"drive"`
	Path        string    `json:"path"`
	Destination string    `json:"destination"` // nome della destinazione
	Fails       int       `json:"fails"`
	LockedUntil time.Time `json:"locked_until"`
	Error       string    `json:"error"`
	Rclone      string    `json:"rclone"`
}

// vaultStatus restituisce lo stato dell'unità cifrata.
func (a *App) vaultStatus() VaultStatus {
	cfg := a.store.Get()
	c := cfg.Vault
	a.mu.Lock()
	defer a.mu.Unlock()
	st := VaultStatus{
		Configured:  c.Enabled && c.KeyEnc != "",
		Mounted:     a.mount != nil && a.mount.Alive(),
		Busy:        a.vaultBusy,
		Pending:     a.vaultPending,
		Drive:       c.Drive,
		Path:        c.Path,
		Destination: cfg.DestName(c.Destination),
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

// rclone prepara rclone per la cartella path di una destinazione.
func (a *App) rclone(destID, path string) (*vault.Rclone, error) {
	bin := platform.FindRclone()
	if bin == "" {
		return nil, errors.New("rclone.exe non trovato accanto a RondoBackup.exe")
	}
	s, err := a.dest(destID)
	if err != nil {
		return nil, err
	}
	if s.HostKeyFingerprint == "" {
		return nil, fmt.Errorf("completa prima la destinazione «%s» (impronta del server e chiave SSH)", s.Name)
	}
	kh := a.knownHosts(destID)
	algos, err := sshsetup.PinnedAlgorithms(kh)
	if err != nil {
		return nil, err
	}
	return &vault.Rclone{
		Bin: bin,
		Remote: vault.Remote{Host: s.Host, Port: s.Port, User: s.User, Path: path,
			KeyFile: a.keyFile, KnownHosts: kh, HostKeyAlg: algos[0]},
		Log: a.logOut,
	}, nil
}

// vaultRclone prepara rclone per la cartella dell'unità cifrata.
func (a *App) vaultRclone() (*vault.Rclone, error) {
	v := a.store.Get().Vault
	return a.rclone(v.Destination, v.Path)
}

// cleanVault sistema e controlla destinazione, cartella, lettera e cache.
func cleanVault(cfg config.Config, v config.Vault) (config.Vault, error) {
	v.Path = strings.Trim(strings.TrimSpace(v.Path), "/")
	v.Drive = strings.ToUpper(strings.TrimSuffix(strings.TrimSpace(v.Drive), ":"))
	v.CacheMaxSize = strings.ToUpper(strings.TrimSpace(v.CacheMaxSize))
	d := cfg.Dest(v.Destination)
	if d == nil {
		return v, errors.New("scegli la destinazione dell'unità cifrata")
	}
	if v.Path == "" || strings.ContainsAny(v.Path, "\"'`$;|&<>\\\n\r:") {
		return v, errors.New("cartella remota non valida")
	}
	if v.Path == strings.Trim(d.Path, "/") {
		return v, fmt.Errorf("nella pagina «Destinazioni» questa cartella è indicata per i backup di «%s»: l'unità deve stare in una cartella diversa", d.Name)
	}
	if !driveRe.MatchString(v.Drive) {
		return v, errors.New("lettera di unità non valida (D-Z)")
	}
	if !sizeRe.MatchString(v.CacheMaxSize) {
		return v, errors.New("dimensione cache non valida (es. 10G)")
	}
	return v, nil
}

func setVault(c *config.Config, v config.Vault) {
	c.Vault.Destination, c.Vault.Path, c.Vault.Drive, c.Vault.CacheMaxSize = v.Destination, v.Path, v.Drive, v.CacheMaxSize
}

// vaultSettings cambia destinazione, cartella, lettera e cache dell'unità. Se
// è aperta la chiude dopo aver caricato le modifiche e poi la riapre. Con
// copyFiles copia prima i file nella nuova posizione; quelli vecchi restano
// dov'erano. Se qualcosa non riesce, l'unità resta com'era.
func (a *App) vaultSettings(v config.Vault, code string, copyFiles bool) error {
	sec, err := a.openSecret(code)
	if err != nil {
		return err
	}
	cfg := a.store.Get()
	cur := cfg.Vault
	moved := cur.Destination != v.Destination || cur.Path != v.Path
	if moved && copyFiles && cur.Destination == v.Destination &&
		(strings.HasPrefix(v.Path+"/", cur.Path+"/") || strings.HasPrefix(cur.Path+"/", v.Path+"/")) {
		return errors.New("la nuova cartella non può stare dentro quella attuale, né contenerla")
	}
	ctx := context.Background()
	var from, to *vault.Rclone
	if moved {
		// Prima di chiudere l'unità si controlla che la nuova posizione sia usabile.
		if to, err = a.rclone(v.Destination, v.Path); err != nil {
			return err
		}
		initCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		err = to.Init(initCtx, sec)
		cancel()
		if err != nil {
			return fmt.Errorf("%s: %w", cfg.DestName(v.Destination), err)
		}
	}
	if moved && copyFiles {
		if from, err = a.rclone(cur.Destination, cur.Path); err != nil {
			return err
		}
		c, ok := a.begin("move", config.Job{})
		if !ok {
			return ErrBusy
		}
		ctx = c
		defer a.end()
		a.mu.Lock()
		a.current.Dest = cfg.DestName(v.Destination)
		a.mu.Unlock()
		a.changed()
	}

	if err := a.vaultLock(); err != nil {
		return fmt.Errorf("l'unità non si è chiusa bene, non ho cambiato nulla: %w", err)
	}
	a.mu.Lock()
	if a.vaultBusy != "" || a.mount != nil {
		a.mu.Unlock()
		return errors.New("l'unità è in uso: riprova tra poco")
	}
	a.vaultBusy = "moving" // finché dura nessuno può montarla
	a.mu.Unlock()
	a.changed()

	if from != nil {
		a.logger.Printf("unità cifrata: copia da %s a %s", cfg.DestName(cur.Destination), cfg.DestName(v.Destination))
		err = from.CopyTo(ctx, to, func(p vault.CopyProgress) {
			a.mu.Lock()
			if a.current != nil {
				a.current.Progress = engine.Progress{Percent: p.Percent(), TotalFiles: p.TotalFiles, FilesDone: p.Files,
					TotalBytes: p.TotalBytes, BytesDone: p.Bytes, ETA: p.ETA}
			}
			a.mu.Unlock()
			a.changed()
		})
		if ctx.Err() != nil {
			err = errors.New("copia interrotta: l'unità resta dov'era, e la prossima volta la copia riprende da qui")
		}
	}
	if err == nil {
		err = a.store.Update(func(c *config.Config) error { setVault(c, v); return nil })
	}
	if err == nil {
		a.logger.Printf("unità cifrata: ora su %s, cartella %s, unità %s:", cfg.DestName(v.Destination), v.Path, v.Drive)
	} else {
		a.logger.Printf("unità cifrata: impostazioni non cambiate: %v", err)
	}
	a.mu.Lock()
	a.vaultBusy = ""
	real := a.view == ViewReal
	a.mu.Unlock()
	a.changed()
	if real {
		go a.mountWith(sec)
	} else {
		clear(sec[:])
	}
	return err
}

// vaultCreate crea l'unità cifrata protetta da code e la monta.
// Restituisce il kit di recupero.
func (a *App) vaultCreate(v config.Vault, code string) (string, error) {
	if err := vault.CheckCode(code); err != nil {
		return "", err
	}
	if a.vaultStatus().Configured {
		return "", errors.New("l'unità cifrata è già configurata")
	}
	rc, err := a.rclone(v.Destination, v.Path)
	if err != nil {
		return "", err
	}
	sec, err := vault.NewSecret()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// Con una chiave nuova i file già presenti resterebbero illeggibili.
	total, _, err := rc.Entries(ctx, sec)
	if err != nil {
		return "", err
	}
	if total > 0 {
		return "", errVaultFolderUsed
	}
	if err := rc.Init(ctx, sec); err != nil {
		return "", err
	}
	if err := a.saveVault(v, sec, code); err != nil {
		return "", err
	}
	a.logger.Printf("unità cifrata creata in %s", v.Path)
	kit := a.vaultKit(sec)
	go a.mountWith(sec)
	return kit, nil
}

var (
	errVaultFolderUsed = errors.New("in questa cartella ci sono già dei file: se è la tua unità usa «Ricollega un'unità esistente» con il suo kit, altrimenti scegli un'altra cartella")
	errVaultEmpty      = errors.New("in questa cartella non c'è nessuna unità: controlla destinazione e cartella sul kit dell'unità cifrata")
	errVaultKeys       = errors.New("le due chiavi non aprono i file di questa cartella: controlla che siano quelle del kit dell'unità cifrata, e che la cartella sia quella scritta lì")
)

// vaultReconnect ricollega un'unità che esiste già sul server, con le due
// chiavi del suo kit di recupero, e la monta. code è il nuovo codice di
// sblocco per questo PC. Sul server non cambia nulla.
func (a *App) vaultReconnect(v config.Vault, key1, key2, code string) error {
	if err := vault.CheckCode(code); err != nil {
		return err
	}
	if a.vaultStatus().Configured {
		return errors.New("l'unità cifrata è già configurata")
	}
	sec, err := vault.ParseSecret(key1, key2)
	if err != nil {
		return err
	}
	rc, err := a.rclone(v.Destination, v.Path)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	total, readable, err := rc.Entries(ctx, sec)
	switch {
	case err != nil:
		return err
	case total == 0:
		return errVaultEmpty
	case readable == 0:
		return errVaultKeys
	}
	if err := a.saveVault(v, sec, code); err != nil {
		return err
	}
	a.logger.Printf("unità cifrata ricollegata: %s", v.Path)
	go a.mountWith(sec)
	return nil
}

// saveVault salva la configurazione dell'unità, con la chiave protetta da code.
func (a *App) saveVault(v config.Vault, sec *vault.Secret, code string) error {
	enc, err := sealProtect(sec, code)
	if err != nil {
		return err
	}
	return a.store.Update(func(c *config.Config) error {
		setVault(c, v)
		c.Vault.Enabled = true
		c.Vault.KeyEnc = enc
		return nil
	})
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
		for b := a.vaultStatus().Busy; b == "unmounting" || b == "moving"; b = a.vaultStatus().Busy {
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
	rc, err := a.vaultRclone()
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
	var s config.Storage
	if d := cfg.Dest(cfg.Vault.Destination); d != nil {
		s = *d
	}
	var b strings.Builder
	fmt.Fprintf(&b, "RONDOBACKUP - KIT DI RECUPERO DELL'UNITÀ CIFRATA\n")
	fmt.Fprintf(&b, "Generato il %s sul PC %s\n\n", time.Now().Format("02/01/2006 15:04"), hostname)
	fmt.Fprintf(&b, "CONSERVARE STAMPATO IN UN LUOGO SICURO, LONTANO DAL PC.\n")
	fmt.Fprintf(&b, "Queste due chiavi aprono l'unità anche senza il codice e senza RondoBackup.\n\n")
	fmt.Fprintf(&b, "Destinazione: %s\nServer:     %s@%s porta %d\n", s.Name, s.User, s.Host, s.Port)
	fmt.Fprintf(&b, "Cartella:   %s\n", cfg.Vault.Path)
	fmt.Fprintf(&b, "Chiave 1 (password):  %s\n", p1)
	fmt.Fprintf(&b, "Chiave 2 (password2): %s\n\n", p2)
	fmt.Fprintf(&b, "Per riaverla come disco su un altro PC: in RondoBackup aggiungi la destinazione,\n")
	fmt.Fprintf(&b, "poi pagina «Unità cifrata», «Ricollega un'unità esistente».\n\n")
	fmt.Fprintf(&b, "Recupero con rclone (https://rclone.org) da qualsiasi PC:\n")
	fmt.Fprintf(&b, "  rclone config create box sftp host %s port %d user %s ask_password true\n", s.Host, s.Port, s.User)
	fmt.Fprintf(&b, "  rclone config create vault crypt remote=box:%s password=CHIAVE1 password2=CHIAVE2 filename_encoding=base32768 --obscure\n", cfg.Vault.Path)
	fmt.Fprintf(&b, "  rclone copy vault: C:\\Recupero\n")
	return b.String()
}
