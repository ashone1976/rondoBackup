// Package app coordina configurazione, motore di backup, pianificazione e notifiche.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"rondobackup/internal/config"
	"rondobackup/internal/engine"
	"rondobackup/internal/notify"
	"rondobackup/internal/platform"
	"rondobackup/internal/schedule"
	"rondobackup/internal/secret"
	"rondobackup/internal/sshsetup"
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
	Dest     string          `json:"dest"` // nome della destinazione, se ce n'è una
	Kind     string          `json:"kind"` // backup | check | prune | restore | move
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
	store   *config.Store
	dataDir string
	keyFile string
	logger  *log.Logger
	logOut  *secret.Log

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
	logFile, err := secret.OpenLog(filepath.Join(dataDir, "logs", "rondobackup.log"), 5<<20)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	a := &App{
		store:    store,
		dataDir:  dataDir,
		keyFile:  filepath.Join(dataDir, "ssh", "id_ed25519"),
		Hostname: host,
		Started:  time.Now(),
		logger:   log.New(logFile, "", log.LstdFlags),
		logOut:   logFile,
		state:    config.State{Jobs: map[string]*config.JobState{}, Dests: map[string]*config.DestState{}},
	}
	if err := config.ReadJSON(a.statePath(), &a.state); err == nil {
		a.migrateState()
		a.saveStateLocked() // riscrive cifrato lo stato in chiaro delle versioni precedenti
	}
	kh := a.knownHosts(config.MainID)
	if changed, err := sshsetup.HashKnownHosts(kh); err != nil {
		a.logger.Printf("known_hosts: %v", err)
	} else if changed {
		_ = platform.RestrictFile(kh)
	}
	if a.state.Jobs == nil {
		a.state.Jobs = map[string]*config.JobState{}
	}
	// Un'esecuzione rimasta "in corso" significa che l'app è stata chiusa a metà.
	for _, js := range a.state.Jobs {
		if js.LastStatus == "running" {
			js.LastStatus = "error"
			js.LastMessage = "interrotto (applicazione chiusa o PC spento durante il backup)"
		}
		for _, dr := range js.Dests {
			if dr.LastStatus == "running" {
				dr.LastStatus = "error"
				dr.LastMessage = "interrotto (applicazione chiusa o PC spento durante il backup)"
			}
		}
	}
	a.initView()
	return a, nil
}

// migrateState passa all'unica destinazione di prima le date della manutenzione.
func (a *App) migrateState() {
	st := &a.state
	if st.Dests == nil {
		st.Dests = map[string]*config.DestState{}
	}
	if !st.OldLastPrune.IsZero() || !st.OldLastCheck.IsZero() {
		if st.Dests[config.MainID] == nil {
			st.Dests[config.MainID] = &config.DestState{LastPrune: st.OldLastPrune, LastCheck: st.OldLastCheck, LastCheckStatus: st.OldLastCheckStatus}
		}
	}
	st.OldLastPrune, st.OldLastCheck, st.OldLastCheckStatus = time.Time{}, time.Time{}, ""
}

// knownHosts restituisce il file con la chiave del server fissata per una
// destinazione. Ognuna ha il suo: due server non si confondono mai.
func (a *App) knownHosts(destID string) string {
	name := "known_hosts"
	if destID != config.MainID {
		name += "-" + destID
	}
	return filepath.Join(a.dataDir, "ssh", name)
}

func (a *App) statePath() string { return filepath.Join(a.dataDir, "state.json") }

func (a *App) saveStateLocked() {
	if err := config.WriteJSON(a.statePath(), a.state); err != nil {
		a.logger.Printf("salvataggio stato: %v", err)
	}
}

// realState restituisce una copia dello stato.
func (a *App) realState() (config.State, *Run) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := config.State{Jobs: map[string]*config.JobState{}, Dests: map[string]*config.DestState{}}
	for k, v := range a.state.Jobs {
		st.Jobs[k] = v.Clone()
	}
	for k, v := range a.state.Dests {
		c := *v
		st.Dests[k] = &c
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
	for _, d := range c.Destinations {
		if d.Initialized {
			return nil
		}
	}
	return errNoDest
}

var errNoDest = errors.New("destinazione non ancora configurata")

// dest restituisce i dati di una destinazione.
func (a *App) dest(id string) (config.Storage, error) {
	c := a.store.Get()
	if d := c.Dest(id); d != nil {
		return *d, nil
	}
	return config.Storage{}, errors.New("destinazione inesistente")
}

// restic costruisce il motore per il repository di una destinazione.
func (a *App) restic(destID string) (*engine.Restic, error) {
	d, err := a.dest(destID)
	if err != nil {
		return nil, err
	}
	if !d.Initialized {
		return nil, errNoDest
	}
	pw, err := secret.Unprotect(d.RepoPasswordEnc)
	if err != nil {
		return nil, fmt.Errorf("password del repository: %w", err)
	}
	return a.resticWith(d, pw)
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
		Bin: bin, SSHBin: sshBin, KeyFile: a.keyFile, KnownHosts: a.knownHosts(s.ID),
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
		return StatusRunning, a.current.Title()
	}
	cfg := a.store.Get()
	for _, j := range cfg.Jobs {
		if js := a.state.Jobs[j.ID]; j.Enabled && js != nil && js.LastStatus == "error" {
			return StatusError, "Errore nel lavoro " + j.Name + FailedDests(cfg, js)
		}
	}
	for _, d := range cfg.Destinations {
		if ds := a.state.Dests[d.ID]; ds != nil && ds.LastCheckStatus == "error" {
			return StatusError, "Controllo integrità fallito: " + d.Name
		}
	}
	if a.mount != nil {
		return StatusIdle, "Backup aggiornati · unità cifrata sbloccata"
	}
	return StatusIdle, "Backup aggiornati"
}

// FailedDests restituisce " su NAS" se il lavoro ha più destinazioni e solo
// alcune non sono riuscite, altrimenti "".
func FailedDests(cfg config.Config, js *config.JobState) string {
	var results []destResult
	for _, d := range cfg.Destinations {
		if dr := js.Dests[d.ID]; dr != nil {
			results = append(results, destResult{name: d.Name, status: dr.LastStatus})
		}
	}
	return failedOn(results)
}

// Title descrive l'operazione, per esempio "Backup: Documenti su NAS (40%)".
func (r *Run) Title() string {
	s := kindLabel(r.Kind)
	if r.JobName != "" {
		s += ": " + r.JobName
	}
	if r.Dest != "" {
		prep := " su "
		switch r.Kind {
		case "restore":
			prep = " da "
		case "move":
			prep = " verso "
		}
		s += prep + r.Dest
	}
	return fmt.Sprintf("%s (%.0f%%)", s, r.Progress.Percent)
}

func kindLabel(k string) string {
	switch k {
	case "move":
		return "Copia dell'unità cifrata"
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

// runJob esegue il backup di un lavoro in tutte le sue destinazioni (bloccante).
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
	// Restano solo gli esiti delle destinazioni ancora scelte.
	for id := range js.Dests {
		if !slices.Contains(job.Destinations, id) {
			delete(js.Dests, id)
		}
	}
	a.saveStateLocked()
	a.mu.Unlock()
	a.changed()

	// Le destinazioni sono indipendenti: se una non risponde si passa alla successiva.
	start := time.Now()
	var results []destResult
	for _, id := range job.Destinations {
		if ctx.Err() != nil {
			break
		}
		results = append(results, a.runJobTo(ctx, *job, js, id, cfg.DestName(id)))
	}

	status, msg := summarize(results)
	if len(results) < len(job.Destinations) {
		status, msg = "error", "interrotto dall'utente"
	}
	a.mu.Lock()
	js.LastDuration = time.Since(start).Seconds()
	js.LastStatus, js.LastMessage = status, msg
	js.LastAdded = 0
	saved := false
	for _, r := range results {
		if r.sum != nil && r.sum.SnapshotID != "" {
			if !saved {
				js.LastSnapshot, saved = r.sum.SnapshotID, true
			}
			js.LastAdded += r.sum.DataAdded
			js.LastSuccess = time.Now()
		}
	}
	a.saveStateLocked()
	a.mu.Unlock()

	a.notifyResult(cfg, *job, status, msg, results, time.Since(start))
	if status == "error" {
		return errors.New(msg)
	}
	return nil
}

// destResult è l'esito di un lavoro in una destinazione.
type destResult struct {
	name        string
	status, msg string // status: ok | warning | error
	sum         *engine.Summary
}

// runJobTo esegue il backup di un lavoro in una destinazione e ne salva l'esito.
func (a *App) runJobTo(ctx context.Context, job config.Job, js *config.JobState, destID, name string) destResult {
	start := time.Now()
	a.mu.Lock()
	if js.Dests == nil {
		js.Dests = map[string]*config.DestRun{}
	}
	dr := js.Dests[destID]
	if dr == nil {
		dr = &config.DestRun{}
		js.Dests[destID] = dr
	}
	dr.LastRun, dr.LastStatus, dr.LastMessage = start, "running", ""
	if a.current != nil {
		a.current.Dest, a.current.Progress = name, engine.Progress{}
	}
	a.saveStateLocked()
	a.mu.Unlock()
	a.changed()

	sum, err := a.doBackup(ctx, job, destID)
	res := destResult{name: name, status: "ok", sum: sum}
	switch {
	case err != nil:
		res.status, res.msg = "error", err.Error()
		if errors.Is(ctx.Err(), context.Canceled) {
			res.msg = "interrotto dall'utente"
		}
		a.logger.Printf("lavoro %q su %s: %s", job.Name, name, res.msg)
	case sum.Partial:
		res.status = "warning"
		res.msg = fmt.Sprintf("%d file non letti (es. %s)", len(sum.Warnings), strings.Join(first(sum.Warnings, 3), "; "))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	dr.LastStatus, dr.LastMessage = res.status, res.msg
	if sum != nil && sum.SnapshotID != "" {
		dr.LastSnapshot, dr.LastAdded, dr.LastSuccess = sum.SnapshotID, sum.DataAdded, time.Now()
	}
	a.saveStateLocked()
	return res
}

// summarize riunisce gli esiti: vale il peggiore, e se le destinazioni sono
// più d'una il messaggio dice com'è andata in ognuna.
func summarize(results []destResult) (status, msg string) {
	if len(results) == 0 {
		return "error", "nessuna destinazione scelta per questo lavoro"
	}
	if len(results) == 1 {
		return results[0].status, results[0].msg
	}
	rank := map[string]int{"ok": 0, "warning": 1, "error": 2}
	status = "ok"
	var parts []string
	for _, r := range results {
		if rank[r.status] > rank[status] {
			status = r.status
		}
		m := r.msg
		if r.status == "ok" {
			m = "riuscito"
		}
		parts = append(parts, r.name+": "+m)
	}
	if status == "ok" {
		return status, ""
	}
	return status, strings.Join(parts, "\n")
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

func (a *App) doBackup(ctx context.Context, job config.Job, destID string) (*engine.Summary, error) {
	r, err := a.restic(destID)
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

func (a *App) notifyResult(cfg config.Config, job config.Job, status, msg string, results []destResult, dur time.Duration) {
	// Se una parte delle copie è riuscita, si dice subito dove manca.
	failed := failedOn(results)
	switch status {
	case "error":
		_ = a.toast("Backup fallito"+failed+": "+job.Name, first1(msg, 180))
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
	label := labels[status]
	if status == "error" {
		label += failed
	}
	subject := fmt.Sprintf("[RondoBackup] %s – backup %s, PC %s", job.Name, label, a.Hostname)
	var b strings.Builder
	fmt.Fprintf(&b, "Lavoro: %s\nPC: %s\nEsito: %s\nData: %s\nDurata: %s\n", job.Name, a.Hostname, label,
		time.Now().Format("02/01/2006 15:04"), dur.Round(time.Second))
	if len(results) == 0 {
		fmt.Fprintf(&b, "\nDettagli:\n%s\n", msg)
	}
	for _, r := range results {
		fmt.Fprintf(&b, "\n--- %s: %s ---\n", r.name, labels[r.status])
		if r.msg != "" {
			fmt.Fprintf(&b, "%s\n", r.msg)
		}
		if sum := r.sum; sum != nil && sum.SnapshotID != "" {
			fmt.Fprintf(&b, "Snapshot: %s\nFile nuovi: %d, modificati: %d, invariati: %d\nDati aggiunti: %s\n",
				sum.SnapshotID, sum.FilesNew, sum.FilesChanged, sum.FilesUnchanged, HumanBytes(sum.DataAdded))
			if len(sum.Warnings) > 0 {
				fmt.Fprintf(&b, "File non letti:\n- %s\n", strings.Join(sum.Warnings, "\n- "))
			}
		}
	}
	if len(results) > 0 && len(results) < len(job.Destinations) {
		fmt.Fprintf(&b, "\n%s\n", msg)
	}
	fmt.Fprintf(&b, "\nIl registro completo è in RondoBackup, sezione Registro.\n")
	a.sendMail(subject, b.String())
}

// failedOn restituisce " su NAS" se il lavoro ha più destinazioni e solo
// alcune non sono riuscite, altrimenti "".
func failedOn(results []destResult) string {
	var bad []string
	for _, r := range results {
		if r.status == "error" {
			bad = append(bad, r.name)
		}
	}
	if len(bad) == 0 || len(bad) == len(results) {
		return ""
	}
	return " su " + strings.Join(bad, " e ")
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

// maintenanceRetry è dopo quanto si riprova la manutenzione automatica se la
// destinazione non risponde o la pulizia non riesce.
const maintenanceRetry = 6 * time.Hour

// maintenance esegue pulizia (prune) o verifica (check) nelle destinazioni
// indicate, tutte quelle pronte se ids è vuoto. scheduled dice che è partita
// da sola: in quel caso una destinazione spenta non è un errore, si riprova.
func (a *App) maintenance(kind string, ids []string, scheduled bool) error {
	if err := a.ready(); err != nil {
		return err
	}
	cfg := a.store.Get()
	if len(ids) == 0 {
		for _, d := range cfg.Destinations {
			if d.Initialized {
				ids = append(ids, d.ID)
			}
		}
	}
	ctx, ok := a.begin(kind, config.Job{Name: "repository"})
	if !ok {
		return ErrBusy
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	defer a.end()
	var errs []error
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if err := a.maintainDest(ctx, cfg, kind, id, scheduled); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", cfg.DestName(id), err))
		}
	}
	return errors.Join(errs...)
}

func (a *App) maintainDest(ctx context.Context, cfg config.Config, kind, id string, scheduled bool) error {
	name := cfg.DestName(id)
	a.mu.Lock()
	if a.current != nil {
		a.current.Dest = name
	}
	a.mu.Unlock()
	a.changed()
	if d := cfg.Dest(id); d != nil {
		if err := sshsetup.Reachable(d.Host, d.Port); err != nil {
			if scheduled {
				a.logger.Printf("%s rimandata: %s non risponde (%v)", strings.ToLower(kindLabel(kind)), name, err)
				a.mu.Lock()
				a.destStateLocked(id).RetryAfter = time.Now().Add(maintenanceRetry)
				a.saveStateLocked()
				a.mu.Unlock()
				return nil
			}
			_ = a.toast(kindLabel(kind)+" non eseguita", name+" non risponde: controlla che sia acceso e collegato.")
			return err
		}
	}
	r, err := a.restic(id)
	if err == nil {
		_ = r.Unlock(ctx)
		if kind == "prune" {
			err = r.Prune(ctx)
		} else {
			err = r.Check(ctx, cfg.Maintenance.CheckReadDataPercent)
		}
	}
	if ctx.Err() != nil {
		return errors.New("interrotto dall'utente")
	}
	a.mu.Lock()
	ds := a.destStateLocked(id)
	ds.RetryAfter = time.Time{}
	switch {
	case kind == "check":
		ds.LastCheck, ds.LastCheckStatus = time.Now(), "ok"
		if err != nil {
			ds.LastCheckStatus = "error"
		}
	case err == nil:
		ds.LastPrune = time.Now()
	default:
		ds.RetryAfter = time.Now().Add(maintenanceRetry)
	}
	a.saveStateLocked()
	a.mu.Unlock()
	if err != nil {
		_ = a.toast(kindLabel(kind)+" fallita: "+name, first1(err.Error(), 180))
		if cfg.SMTP.Enabled {
			a.sendMail(fmt.Sprintf("[RondoBackup] %s FALLITA su %s, PC %s", kindLabel(kind), name, a.Hostname),
				fmt.Sprintf("Operazione: %s\nDestinazione: %s\nPC: %s\nErrore:\n%s\n", kindLabel(kind), name, a.Hostname, err))
		}
	}
	return err
}

// destStateLocked restituisce lo stato di una destinazione, creandolo se manca.
func (a *App) destStateLocked(id string) *config.DestState {
	ds := a.state.Dests[id]
	if ds == nil {
		ds = &config.DestState{}
		a.state.Dests[id] = ds
	}
	return ds
}

// restore ripristina file da uno snapshot di una destinazione (bloccante).
func (a *App) restore(destID, snapshotID, target string, includes []string) error {
	ctx, ok := a.begin("restore", config.Job{Name: snapshotID})
	if !ok {
		return ErrBusy
	}
	a.opMu.Lock()
	defer a.opMu.Unlock()
	defer a.end()
	cfg := a.store.Get()
	a.mu.Lock()
	a.current.Dest = cfg.DestName(destID)
	a.mu.Unlock()
	a.changed()
	r, err := a.restic(destID)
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
	for _, d := range cfg.Destinations {
		if !d.Initialized {
			continue
		}
		a.mu.Lock()
		ds := a.destStateLocked(d.ID)
		if ds.LastPrune.IsZero() || ds.LastCheck.IsZero() {
			// Prima esecuzione: si parte a contare da ora.
			if ds.LastPrune.IsZero() {
				ds.LastPrune = now
			}
			if ds.LastCheck.IsZero() {
				ds.LastCheck = now
			}
			a.saveStateLocked()
		}
		st := *ds
		a.mu.Unlock()
		if now.Before(st.RetryAfter) {
			continue
		}
		if m.PruneEveryDays > 0 && now.Sub(st.LastPrune) > time.Duration(m.PruneEveryDays)*24*time.Hour {
			_ = a.maintenance("prune", []string{d.ID}, true)
			return
		}
		if m.CheckEveryDays > 0 && now.Sub(st.LastCheck) > time.Duration(m.CheckEveryDays)*24*time.Hour {
			_ = a.maintenance("check", []string{d.ID}, true)
			return
		}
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
