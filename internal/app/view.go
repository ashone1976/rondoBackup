package app

import (
	"context"
	"errors"
	"os"
	"strings"

	"rondobackup/internal/config"
	"rondobackup/internal/engine"
	"rondobackup/internal/platform"
)

// View dice cosa possono vedere la finestra, la tray e il pannello.
//
// I metodi esportati di questo file sono l'unica strada per arrivare ai dati:
// mostrano quelli veri solo in ViewReal, altrimenti quelli finti del tipo
// decoy. Pianificazione, email e chiusura usano direttamente i metodi interni
// e lavorano sempre sui dati veri, qualunque sia la vista.
type View int

const (
	// ViewReal: codice giusto, oppure nessun codice impostato.
	ViewReal View = iota
	// ViewLocked: codice non ancora inserito.
	ViewLocked
	// ViewDecoy: inserito un codice sbagliato.
	ViewDecoy
)

func (a *App) initView() {
	a.decoy = newDecoy(a.Hostname, a.changed)
	if v := a.store.Get().Vault; v.Enabled && v.KeyEnc != "" {
		a.view = ViewLocked
		a.decoy.enter("", a.store.Get())
	}
}

// View restituisce la vista attuale.
func (a *App) View() View {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.view
}

// fake restituisce i dati finti se non si possono mostrare quelli veri.
func (a *App) fake() *decoy {
	if a.View() == ViewReal {
		return nil
	}
	return a.decoy
}

// toast mostra una notifica di Windows. I dettagli compaiono solo in ViewReal;
// le email partono comunque.
func (a *App) toast(title, msg string) error {
	switch a.View() {
	case ViewReal:
		return platform.Notify(title, msg)
	case ViewLocked:
		return platform.Notify(platform.AppName, "C'è un avviso da leggere: apri RondoBackup con il tuo codice.")
	}
	return nil
}

// ---- Azioni di sistema, sempre sui dati veri ----

// Logf scrive nel registro vero; nella vista finta, in quello finto.
func (a *App) Logf(format string, v ...any) {
	if d := a.fake(); d != nil && a.View() == ViewDecoy {
		d.logf(format, v...)
		return
	}
	a.logger.Printf(format, v...)
}

// SysLogf scrive sempre nel registro vero (avvio, chiusura, aggiornamenti).
func (a *App) SysLogf(format string, v ...any) { a.logger.Printf(format, v...) }

// Shutdown interrompe le operazioni vere e chiude l'unità cifrata prima di uscire.
func (a *App) Shutdown() {
	a.cancelRun()
	_ = a.vaultLock()
}

// ApplyAutostart allinea l'avvio automatico di Windows alla configurazione.
func (a *App) ApplyAutostart() {
	if cfg := a.store.Get(); cfg.Autostart {
		// Con l'avvio come amministratore ci pensa l'attività pianificata.
		if err := platform.SetAutostart(!cfg.AutostartAdmin); err != nil {
			a.logger.Printf("avvio automatico: %v", err)
		}
	}
}

// ---- Dati e comandi per l'interfaccia ----

// Config restituisce la configurazione da mostrare.
func (a *App) Config() config.Config {
	if d := a.fake(); d != nil {
		return d.config()
	}
	return a.store.Get()
}

// UpdateConfig modifica la configurazione mostrata.
func (a *App) UpdateConfig(fn func(c *config.Config) error) error {
	if d := a.fake(); d != nil {
		return d.updateConfig(fn)
	}
	return a.store.Update(fn)
}

// SaveStartup salva avvio automatico e manutenzione.
func (a *App) SaveStartup(autostart, admin bool, m config.Maintenance) error {
	set := func(c *config.Config) error {
		c.Autostart, c.AutostartAdmin, c.Maintenance = autostart, admin, m
		return nil
	}
	if d := a.fake(); d != nil {
		return d.updateConfig(set)
	}
	cur := a.store.Get()
	task := autostart && admin
	if task != (cur.Autostart && cur.AutostartAdmin) {
		if err := platform.SetAdminTask(task); err != nil {
			return err
		}
	}
	if err := platform.SetAutostart(autostart && !task); err != nil {
		return err
	}
	return a.store.Update(set)
}

// State restituisce lo stato dei lavori e l'operazione in corso.
func (a *App) State() (config.State, *Run) {
	if d := a.fake(); d != nil {
		return d.state()
	}
	return a.realState()
}

// Ready indica se si possono eseguire backup.
func (a *App) Ready() error {
	if a.fake() != nil {
		return nil
	}
	return a.ready()
}

// Busy indica se è in corso un'operazione.
func (a *App) Busy() bool {
	if d := a.fake(); d != nil {
		return d.busy()
	}
	return a.busy()
}

// Cancel interrompe l'operazione in corso.
func (a *App) Cancel() {
	if d := a.fake(); d != nil {
		d.cancel()
		return
	}
	a.cancelRun()
}

// OverallStatus calcola lo stato da mostrare nella tray.
func (a *App) OverallStatus() (Status, string) {
	switch a.View() {
	case ViewDecoy:
		return a.decoy.overallStatus()
	case ViewLocked:
		// Solo lo stato generale, senza nomi di lavori o errori.
		st, _ := a.overallStatus()
		return st, map[Status]string{
			StatusIdle: "Bloccato · backup aggiornati", StatusRunning: "Bloccato · backup in corso",
			StatusError: "Bloccato · c'è un avviso da leggere", StatusSetup: "Bloccato",
		}[st]
	}
	return a.overallStatus()
}

// RunJob esegue il backup di un lavoro (bloccante).
func (a *App) RunJob(id string) error {
	if d := a.fake(); d != nil {
		return d.runJob(id)
	}
	return a.runJob(id)
}

// RunAll esegue tutti i lavori attivi (bloccante). Se nel frattempo l'app
// viene bloccata, i lavori rimasti si completano lo stesso.
func (a *App) RunAll() {
	run, logf, jobs := a.runJob, a.SysLogf, a.Config().Jobs
	if d := a.fake(); d != nil {
		run, logf, jobs = d.runJob, d.logf, d.config().Jobs
	}
	for _, j := range jobs {
		if j.Enabled {
			if err := run(j.ID); err != nil {
				logf("esecuzione di tutti i lavori %q: %v", j.Name, err)
			}
		}
	}
}

// Maintenance esegue pulizia (prune) o verifica (check) in tutte le destinazioni.
func (a *App) Maintenance(kind string) error {
	if d := a.fake(); d != nil {
		return d.maintenance(kind)
	}
	return a.maintenance(kind, nil, false)
}

// Snapshots elenca le versioni salvate in una destinazione, di un lavoro o di tutti ("").
func (a *App) Snapshots(ctx context.Context, destID, jobID string) ([]engine.Snapshot, error) {
	if d := a.fake(); d != nil {
		return d.snapshots(destID, jobID)
	}
	r, err := a.restic(destID)
	if err != nil {
		return nil, err
	}
	return r.Snapshots(ctx, jobID)
}

// ListFiles elenca il contenuto di una cartella di una versione.
func (a *App) ListFiles(ctx context.Context, destID, snapshotID, dir string) ([]engine.Node, error) {
	if d := a.fake(); d != nil {
		return d.list(snapshotID, dir)
	}
	r, err := a.restic(destID)
	if err != nil {
		return nil, err
	}
	return r.List(ctx, snapshotID, dir)
}

// Restore ripristina file da una versione di una destinazione (bloccante).
func (a *App) Restore(destID, snapshotID, target string, includes []string) error {
	if d := a.fake(); d != nil {
		return d.restore(snapshotID, target, includes)
	}
	return a.restore(destID, snapshotID, target, includes)
}

// LogText restituisce il registro da mostrare.
func (a *App) LogText() (string, error) {
	if d := a.fake(); d != nil {
		return d.logText(), nil
	}
	return a.logOut.Text()
}

// DataDir restituisce la cartella dell'app, "" se non si può mostrare.
func (a *App) DataDir() string {
	if a.fake() != nil {
		return ""
	}
	return a.dataDir
}

// SendMail invia una mail; dalla vista finta non parte nulla.
func (a *App) SendMail(subject, body string) error {
	if d := a.fake(); d != nil {
		return d.sendMail()
	}
	return a.sendMail(subject, body)
}

// ---- Unità cifrata ----

// VaultStatus restituisce lo stato dell'unità cifrata.
func (a *App) VaultStatus() VaultStatus {
	switch a.View() {
	case ViewDecoy:
		return a.decoy.vaultStatus()
	case ViewLocked:
		return VaultStatus{Configured: true, Drive: a.store.Get().Vault.Drive}
	}
	return a.vaultStatus()
}

// VaultLock nasconde i dati e chiude l'unità: per rientrare serve il codice.
func (a *App) VaultLock() error {
	a.mu.Lock()
	wasReal := a.view == ViewReal
	if v := a.store.Get().Vault; v.Enabled && v.KeyEnc != "" {
		a.view = ViewLocked
	}
	a.mu.Unlock()
	a.changed()
	if !wasReal {
		return nil
	}
	return a.vaultLock()
}

// VaultSettings cambia destinazione, cartella, lettera e cache dell'unità
// (richiede il codice). Con copyFiles copia i file nella nuova posizione.
func (a *App) VaultSettings(v config.Vault, code string, copyFiles bool) error {
	v, err := cleanVault(a.Config(), v)
	if err != nil {
		return err
	}
	if d := a.fake(); d != nil {
		return d.vaultSettings(v, code)
	}
	return a.vaultSettings(v, code, copyFiles)
}

// VaultCreate crea l'unità cifrata e restituisce il kit di recupero.
func (a *App) VaultCreate(v config.Vault, code string) (string, error) {
	v, err := cleanVault(a.Config(), v)
	if err != nil {
		return "", err
	}
	if d := a.fake(); d != nil {
		return d.vaultCreate(v, code)
	}
	return a.vaultCreate(v, code)
}

// VaultReconnect ricollega un'unità esistente con le chiavi del suo kit.
func (a *App) VaultReconnect(v config.Vault, key1, key2, code string) error {
	v, err := cleanVault(a.Config(), v)
	if err != nil {
		return err
	}
	if d := a.fake(); d != nil {
		return d.vaultReconnect(v, key1, key2, code)
	}
	return a.vaultReconnect(v, key1, key2, code)
}

// VaultChangeCode cambia il codice di sblocco.
func (a *App) VaultChangeCode(oldCode, newCode string) error {
	if d := a.fake(); d != nil {
		return d.vaultChangeCode(oldCode, newCode)
	}
	return a.vaultChangeCode(oldCode, newCode)
}

// VaultKit restituisce il kit di recupero dell'unità (richiede il codice).
func (a *App) VaultKit(code string) (string, error) {
	if d := a.fake(); d != nil {
		return d.vaultKit(code)
	}
	return a.vaultKitFor(code)
}

// VaultForget scollega l'unità da questo PC.
func (a *App) VaultForget(code string) error {
	if d := a.fake(); d != nil {
		return d.vaultForget(code)
	}
	return a.vaultForget(code)
}

// ---- Destinazioni ----

// SaveDestination aggiunge (ID vuoto) o modifica una destinazione e ne
// restituisce l'ID.
func (a *App) SaveDestination(in config.Storage) (string, error) {
	if d := a.fake(); d != nil {
		return d.saveDestination(in)
	}
	return a.saveDestination(in)
}

// RemoveDestination toglie una destinazione da questo PC.
func (a *App) RemoveDestination(id string) error {
	if d := a.fake(); d != nil {
		return d.updateConfig(func(c *config.Config) error { return c.RemoveDestination(id) })
	}
	return a.removeDestination(id)
}

// ProbeHostKey legge l'impronta del server da far confermare.
func (a *App) ProbeHostKey(id string) (string, error) {
	if d := a.fake(); d != nil {
		return d.probeHostKey(id)
	}
	return a.probeHostKey(id)
}

// ConfirmHostKey fissa l'impronta confermata dall'utente.
func (a *App) ConfirmHostKey(id, fp string) error {
	if d := a.fake(); d != nil {
		return d.updateConfig(func(c *config.Config) error {
			if s := c.Dest(id); s != nil {
				s.HostKeyFingerprint = fp
			}
			return nil
		})
	}
	return a.confirmHostKey(id, fp)
}

// PublicKey restituisce la chiave SSH pubblica del PC, creandola se serve.
func (a *App) PublicKey() (string, error) {
	if d := a.fake(); d != nil {
		return d.pubKey, nil
	}
	return a.publicKey()
}

// ExistingPublicKey restituisce la chiave pubblica se esiste già, altrimenti "".
func (a *App) ExistingPublicKey() string {
	if d := a.fake(); d != nil {
		return d.pubKey
	}
	data, _ := os.ReadFile(a.keyFile + ".pub")
	return strings.TrimSpace(string(data))
}

// InstallKey installa la chiave SSH con la password (non salvata).
func (a *App) InstallKey(id, password string) error {
	if d := a.fake(); d != nil {
		return d.unreachable(id)
	}
	return a.installKey(id, password)
}

// TestKey verifica l'accesso SSH con la chiave del PC.
func (a *App) TestKey(id string) error {
	if d := a.fake(); d != nil {
		return d.testKey(id)
	}
	return a.testKey(id)
}

// CreateRepo crea il repository di una destinazione.
func (a *App) CreateRepo(id string) (string, error) {
	if d := a.fake(); d != nil {
		if err := d.testKey(id); err != nil {
			return "", err
		}
		return "", errors.New("in questa cartella esiste già un repository: usa \"Collega repository esistente\" con la sua password")
	}
	return a.createRepo(id)
}

// ConnectRepo collega un repository esistente con la sua password.
func (a *App) ConnectRepo(id, password string) error {
	if d := a.fake(); d != nil {
		if err := d.testKey(id); err != nil {
			return err
		}
		return engine.ErrWrongPassword
	}
	return a.connectExisting(id, password)
}

// RecoveryKit restituisce il kit di recupero di una destinazione.
func (a *App) RecoveryKit(id string) (string, error) {
	if d := a.fake(); d != nil {
		return d.recoveryKit(id)
	}
	return a.recoveryKit(id)
}
