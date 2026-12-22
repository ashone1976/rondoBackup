// Package app coordina configurazione, motore di backup, pianificazione e notifiche.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"rondobackup/internal/config"
	"rondobackup/internal/engine"
	"rondobackup/internal/notify"
	"rondobackup/internal/platform"
	"rondobackup/internal/schedule"
	"rondobackup/internal/secret"
	"rondobackup/internal/update"
	"rondobackup/internal/vault"
)

// Status complessivo mostrato nella tray.
type Status int

const (
	StatusIdle Status = iota
	StatusRunning
	StatusError
	StatusSetup // configurazione incompleta
)

// Run descrive l'operazione in corso.
type Run struct {
	JobID    string          `json:"job_id"`
	JobName  string          `json:"job_name"`
	Kind     string          `json:"kind"` // backup | check | prune | restore
	Started  time.Time       `json:"started"`
	Progress engine.Progress `json:"progress"`
	cancel   context.CancelFunc
}

// App è il cuore dell'applicazione.
type App struct {
	Hostname string
	Started  time.Time

	// Dati veri: non esportati, così interfaccia e pannello possono leggerli
	// solo con i metodi di view.go, che controllano prima il codice.
	store      *config.Store
	dataDir    string
	keyFile    string
	knownHosts string
	logger     *log.Logger
	logOut     io.Writer

	view  View   // protetto da mu
	decoy *decoy // quello che si vede quando view non è ViewReal

	mu      sync.Mutex
	state   config.State
	current *Run
	// OnChange viene chiamata quando cambia lo stato (per aggiornare la tray).
	OnChange func(Status, string)
	opMu     sync.Mutex // serializza le operazioni sul repository

	// Unità cifrata (protetti da mu).
	mount        *vault.Mount
	vaultBusy    string
	vaultPending int
	vaultErr     string

	// Aggiornamenti (protetti da mu).
	Version    string
	Quit       func()
	updRel     *update.Release
	updChecked time.Time
	updErr     string
	updBusy    bool
}

// New crea l'applicazione usando la cartella dati indicata.
func New(dataDir string) (*App, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "logs"), 0o700); err != nil {
		return nil, err
	}
	store, err := config.Open(filepath.Join(dataDir, "config.json"))
	if err != nil {
		return nil, err
	}
	logFile, err := openLog(filepath.Join(dataDir, "logs", "rondobackup.log"))
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	a := &App{
		store:      store,
		dataDir:    dataDir,
		keyFile:    filepath.Join(dataDir, "ssh", "id_ed25519"),
		knownHosts: filepath.Join(dataDir, "ssh", "known_hosts"),
		Hostname:   host,
		Started:    time.Now(),
		logger:     log.New(logFile, "", log.LstdFlags),
		logOut:     logFile,
		state:      config.State{Jobs: map[string]*config.JobState{}},
	}
	_ = readJSON(a.statePath(), &a.state)
	if a.state.Jobs == nil {
		a.state.Jobs = map[string]*config.JobState{}
	}
	// Un'esecuzione rimasta "in corso" significa che l'app è stata chiusa a metà.
	for _, js := range a.state.Jobs {
		if js.LastStatus == "running" {
			js.LastStatus = "error"
			js.LastMessage = "interrotto (applicazione chiusa o PC spento durante il backup)"
		}
	}
	a.initView()
	return a, nil
}

// openLog apre il file di log, ruotandolo oltre i 5 MB.
func openLog(path string) (*os.File, error) {
	if st, err := os.Stat(path); err == nil && st.Size() > 5<<20 {
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}

// logPath restituisce il percorso del log.
func (a *App) logPath() string { return filepath.Join(a.dataDir, "logs", "rondobackup.log") }

func (a *App) statePath() string { return filepath.Join(a.dataDir, "state.json") }

func (a *App) saveStateLocked() {
	if err := config.WriteJSONAtomic(a.statePath(), a.state); err != nil {
		a.logger.Printf("salvataggio stato: %v", err)
	}
}

// realState restituisce una copia dello stato.
func (a *App) realState() (config.State, *Run) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := config.State{Jobs: map[string]*config.JobState{}, LastPrune: a.state.LastPrune, LastCheck: a.state.LastCheck, LastCheckStatus: a.state.LastCheckStatus}
	for k, v := range a.state.Jobs {
		c := *v
		st.Jobs[k] = &c
	}
	var run *Run
	if a.current != nil {
		r := *a.current
		run = &r
	}
	return st, run
}

// ready indica se la configurazione permette di eseguire backup.
func (a *App) ready() error {
	c := a.store.Get()
	if platform.FindRestic() == "" {
		return errors.New("restic non trovato: mettere restic.exe accanto a RondoBackup.exe")
	}
	if platform.FindSSH() == "" {
		return errors.New("client OpenSSH non trovato (Impostazioni > App > Funzionalità facoltative > Client OpenSSH)")
	}
	if !c.Storage.Initialized {
		return errors.New("destinazione non ancora configurata")
	}
	return nil
}

// restic costruisce il motore con la configurazione corrente.
func (a *App) restic() (*engine.Restic, error) {
	c := a.store.Get()
	pw, err := secret.Unprotect(c.Storage.RepoPasswordEnc)
	if err != nil {
		return nil, fmt.Errorf("password del repository: %w", err)
	}
	return a.resticWith(c.Storage, pw)
}

func (a *App) resticWith(s config.Storage, password string) (*engine.Restic, error) {
	bin := platform.FindRestic()
	if bin == "" {
		return nil, errors.New("restic non trovato: mettere restic.exe accanto a RondoBackup.exe")
	}
	sshBin := platform.FindSSH()
	if sshBin == "" {
		return nil, errors.New("client OpenSSH non trovato")
	}
	return &engine.Restic{
		Bin: bin, SSHBin: sshBin, KeyFile: a.keyFile, KnownHosts: a.knownHosts,
		CacheDir: platform.CacheDir(), Storage: s, Password: password, Log: a.logOut,
	}, nil
}

// overallStatus calcola lo stato da mostrare nella tray.
func (a *App) overallStatus() (Status, string) {
	if a.ready() != nil {
		return StatusSetup, "Configurazione da completare"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current != nil {
		return StatusRunning, fmt.Sprintf("%s: %s (%.0f%%)", kindLabel(a.current.Kind), a.current.JobName, a.current.Progress.Percent)
	}
	cfg := a.store.Get()
	for _, j := range cfg.Jobs {
		if js := a.state.Jobs[j.ID]; j.Enabled && js != nil && js.LastStatus == "error" {
			return StatusError, "Errore nel lavoro " + j.Name
		}
	}
	if a.state.LastCheckStatus == "error" {
		return StatusError, "Controllo integrità fallito"
	}
	if a.mount != nil {
		return StatusIdle, "Backup aggiornati · unità cifrata sbloccata"
	}
	return StatusIdle, "Backup aggiornati"
}

func kindLabel(k string) string {
	switch k {
	case "check":
		return "Verifica"
	case "prune":
		return "Pulizia"
	case "restore":
		return "Ripristino"
	}
	return "Backup"
}

func (a *App) changed() {
	if a.OnChange != nil {
		s, msg := a.overallStatus()
		a.OnChange(s, msg)
	}
}

// busy indica se è in corso un'operazione.
func (a *App) busy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.current != nil
}

// cancelRun interrompe l'operazione in corso.
func (a *App) cancelRun() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current != nil && a.current.cancel != nil {
		a.current.cancel()
	}
}

// begin registra l'inizio di un'operazione, se nessun'altra è in corso.
func (a *App) begin(kind string, job config.Job) (context.Context, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current != nil {
		return nil, false
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.current = &Run{JobID: job.ID, JobName: job.Name, Kind: kind, Started: time.Now(), cancel: cancel}
	return ctx, true
}

func (a *App) end() {
	a.mu.Lock()
	if a.current != nil && a.current.cancel != nil {
		a.current.cancel()
	}
	a.current = nil
	a.mu.Unlock()
	a.changed()
}

// ErrBusy indica che un'altra operazione è in corso.
var ErrBusy = errors.New("un'altra operazione è già in corso")

// runJob esegue il backup di un lavoro (bloccante).
func (a *App) runJob(jobID string) error {
	cfg := a.store.Get()
	var job *config.Job
	for i := range cfg.Jobs {
		if cfg.Jobs[i].ID == jobID {
			job = &cfg.Jobs[i]
		}
	}
	if job == nil {
		return errors.New("lavoro inesistente")
	}
	if err := a.ready(); err != nil {
		return err
	}
	ctx, ok := a.begin("backup", *job)
	if !ok {
		return ErrBusy
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	defer a.end()

	a.mu.Lock()
	js := a.state.Jobs[job.ID]
	if js == nil {
		js = &config.JobState{}
		a.state.Jobs[job.ID] = js
	}
	js.LastRun = time.Now()
	js.LastStatus = "running"
	js.LastMessage = ""
	a.saveStateLocked()
	a.mu.Unlock()
	a.changed()

	start := time.Now()
	sum, err := a.doBackup(ctx, *job)

	a.mu.Lock()
	js.LastDuration = time.Since(start).Seconds()
	status, msg := "ok", ""
	switch {
	case err != nil:
		status, msg = "error", err.Error()
		if errors.Is(ctx.Err(), context.Canceled) {
			msg = "interrotto dall'utente"
		}
	case sum.Partial:
		status = "warning"
		msg = fmt.Sprintf("%d file non letti (es. %s)", len(sum.Warnings), strings.Join(first(sum.Warnings, 3), "; "))
	}
	js.LastStatus, js.LastMessage = status, msg
	if sum != nil && sum.SnapshotID != "" {
		js.LastSnapshot = sum.SnapshotID
		js.LastAdded = sum.DataAdded
		js.LastSuccess = time.Now()
	}
	a.saveStateLocked()
	a.mu.Unlock()

	a.notifyResult(cfg, *job, status, msg, sum, time.Since(start))
	return err
}

func first1(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func first(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (a *App) doBackup(ctx context.Context, job config.Job) (*engine.Summary, error) {
	r, err := a.restic()
	if err != nil {
		return nil, err
	}
	_ = r.Unlock(ctx)
	useVSS := job.UseVSS && platform.IsElevated()
	if job.UseVSS && !useVSS {
		a.logger.Printf("VSS richiesto per %q ma l'app non è avviata come amministratore: backup senza VSS", job.Name)
	}
	sum, err := r.Backup(ctx, engine.BackupOptions{Job: job, Hostname: a.Hostname, VSS: useVSS}, func(p engine.Progress) {
		a.mu.Lock()
		if a.current != nil {
			a.current.Progress = p
		}
		a.mu.Unlock()
		a.changed()
	})
	if err != nil {
		return sum, err
	}
	// Conservazione: rimuove le versioni scadute di questo lavoro.
	if !job.Retention.IsZero() {
		if ferr := r.Forget(ctx, job.ID, job.Retention, false); ferr != nil {
			a.logger.Printf("forget %q: %v", job.Name, ferr)
		}
	}
	return sum, nil
}

func (a *App) notifyResult(cfg config.Config, job config.Job, status, msg string, sum *engine.Summary, dur time.Duration) {
	switch status {
	case "error":
		_ = a.toast("Backup fallito: "+job.Name, first1(msg, 180))
	case "warning":
		_ = a.toast("Backup con avvisi: "+job.Name, first1(msg, 180))
	}
	s := cfg.SMTP
	if !s.Enabled {
		return
	}
	send := status == "error" || (status == "warning" && s.OnWarning) || (status == "ok" && s.OnSuccess)
	if !send {
		return
	}
	labels := map[string]string{"ok": "completato", "warning": "completato con avvisi", "error": "FALLITO"}
	subject := fmt.Sprintf("[RondoBackup] %s – backup %s su %s", job.Name, labels[status], a.Hostname)
	var b strings.Builder
	fmt.Fprintf(&b, "Lavoro: %s\nPC: %s\nEsito: %s\nData: %s\nDurata: %s\n", job.Name, a.Hostname, labels[status],
		time.Now().Format("02/01/2006 15:04"), dur.Round(time.Second))
	if msg != "" {
		fmt.Fprintf(&b, "\nDettagli:\n%s\n", msg)
	}
	if sum != nil && sum.SnapshotID != "" {
		fmt.Fprintf(&b, "\nSnapshot: %s\nFile nuovi: %d, modificati: %d, invariati: %d\nDati aggiunti: %s\n",
			sum.SnapshotID, sum.FilesNew, sum.FilesChanged, sum.FilesUnchanged, HumanBytes(sum.DataAdded))
		if len(sum.Warnings) > 0 {
			fmt.Fprintf(&b, "\nFile non letti:\n- %s\n", strings.Join(sum.Warnings, "\n- "))
		}
	}
	fmt.Fprintf(&b, "\nLog completo sul PC: %s\n", a.logPath())
	a.sendMail(subject, b.String())
}

// sendMail invia una mail (gli errori finiscono nel log).
func (a *App) sendMail(subject, body string) error {
	s := a.store.Get().SMTP
	pw := ""
	if s.PasswordEnc != "" {
		var err error
		if pw, err = secret.Unprotect(s.PasswordEnc); err != nil {
			a.logger.Printf("password SMTP: %v", err)
			return err
		}
	}
	if err := notify.Send(s, pw, subject, body); err != nil {
		a.logger.Printf("invio email fallito: %v", err)
		return err
	}
	a.logger.Printf("email inviata: %s", subject)
	return nil
}

// maintenance esegue pulizia (prune) o verifica (check) del repository.
func (a *App) maintenance(kind string) error {
	if err := a.ready(); err != nil {
		return err
	}
	ctx, ok := a.begin(kind, config.Job{Name: "repository"})
	if !ok {
		return ErrBusy
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	defer a.end()
	a.changed()
	cfg := a.store.Get()
	r, err := a.restic()
	if err == nil {
		_ = r.Unlock(ctx)
		if kind == "prune" {
			err = r.Prune(ctx)
		} else {
			err = r.Check(ctx, cfg.Maintenance.CheckReadDataPercent)
		}
	}
	a.mu.Lock()
	if kind == "prune" {
		if err == nil {
			a.state.LastPrune = time.Now()
		}
	} else {
		a.state.LastCheck = time.Now()
		a.state.LastCheckStatus = "ok"
		if err != nil {
			a.state.LastCheckStatus = "error"
		}
	}
	a.saveStateLocked()
	a.mu.Unlock()
	if err != nil {
		_ = a.toast(kindLabel(kind)+" del repository fallita", first1(err.Error(), 180))
	}
	if err != nil && cfg.SMTP.Enabled {
		a.sendMail(fmt.Sprintf("[RondoBackup] %s del repository FALLITA su %s", kindLabel(kind), a.Hostname),
			fmt.Sprintf("Operazione: %s\nPC: %s\nErrore:\n%s\n", kindLabel(kind), a.Hostname, err))
	}
	return err
}

// restore ripristina file da uno snapshot (bloccante).
func (a *App) restore(snapshotID, target string, includes []string) error {
	ctx, ok := a.begin("restore", config.Job{Name: snapshotID})
	if !ok {
		return ErrBusy
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	defer a.end()
	a.changed()
	r, err := a.restic()
	if err != nil {
		return err
	}
	return r.Restore(ctx, snapshotID, target, includes, true)
}

// Scheduler controlla ogni 30 secondi se ci sono lavori da eseguire.
func (a *App) Scheduler(stop <-chan struct{}) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	a.tick()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			a.tick()
		}
	}
}

func (a *App) tick() {
	if a.ready() != nil || a.busy() {
		return
	}
	now := time.Now()
	cfg := a.store.Get()
	for _, j := range cfg.Jobs {
		if !j.Enabled || j.Schedule.Mode == "manual" {
			continue
		}
		a.mu.Lock()
		var last time.Time
		if js := a.state.Jobs[j.ID]; js != nil {
			last = js.LastRun
		}
		a.mu.Unlock()
		if schedule.Due(j.Schedule, last, a.Started, now) {
			a.logger.Printf("avvio pianificato: %s", j.Name)
			if err := a.runJob(j.ID); err != nil {
				a.logger.Printf("lavoro %q: %v", j.Name, err)
			}
			return // un lavoro per tick; il prossimo al giro successivo
		}
		// Esecuzione persa e recupero disabilitato: si salta all'occorrenza successiva.
		ref := last
		if ref.IsZero() {
			ref = a.Started
		}
		if n := schedule.Next(j.Schedule, ref); !n.IsZero() && now.After(n) {
			a.mu.Lock()
			js := a.state.Jobs[j.ID]
			if js == nil {
				js = &config.JobState{}
				a.state.Jobs[j.ID] = js
			}
			skipped := schedule.Skip(j.Schedule, ref, now)
			js.LastRun = skipped
			a.saveStateLocked()
			a.mu.Unlock()
			a.logger.Printf("lavoro %q: esecuzione persa delle %s saltata", j.Name, n.Format("02/01 15:04"))
		}
	}
	// Manutenzione periodica, solo quando non ci sono backup in coda.
	m := cfg.Maintenance
	a.mu.Lock()
	lastPrune, lastCheck := a.state.LastPrune, a.state.LastCheck
	a.mu.Unlock()
	if lastPrune.IsZero() || lastCheck.IsZero() {
		// Prima esecuzione: si parte a contare da ora.
		a.mu.Lock()
		if a.state.LastPrune.IsZero() {
			a.state.LastPrune = now
		}
		if a.state.LastCheck.IsZero() {
			a.state.LastCheck = now
		}
		a.saveStateLocked()
		a.mu.Unlock()
		return
	}
	if m.PruneEveryDays > 0 && now.Sub(lastPrune) > time.Duration(m.PruneEveryDays)*24*time.Hour {
		_ = a.maintenance("prune")
		return
	}
	if m.CheckEveryDays > 0 && now.Sub(lastCheck) > time.Duration(m.CheckEveryDays)*24*time.Hour {
		_ = a.maintenance("check")
	}
}

// HumanBytes formatta una dimensione in byte.
func HumanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
