package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"rondobackup/internal/config"
	"rondobackup/internal/engine"
	"rondobackup/internal/platform"
	"rondobackup/internal/schedule"
	"rondobackup/internal/secret"
	"rondobackup/internal/vault"
)

// decoy è il RondoBackup finto che si vede senza il codice giusto: lavori,
// versioni, registro e destinazione inventati ma coerenti tra loro. Vive solo
// in memoria. Non ha riferimenti ad App né alla configurazione vera, quindi
// non può mostrarla né modificarla; sul disco scrive solo quando si chiede un
// ripristino, e sono file inventati.
type decoy struct {
	hostname     string
	onChange     func()
	pubKey       string
	repoPassword string
	hostKey      string
	files        []decoyFile

	mu        sync.Mutex
	cfg       config.Config
	code      string // codice con cui si è entrati
	fails     int
	until     time.Time
	since     map[string]time.Time // lavoro → da quando calcolare le esecuzioni
	runs      []decoyRun
	lastCheck time.Time
	lastPrune time.Time
	extraLog  []logLine
	current   *Run
	vaultBusy bool
	vaultErr  string
	entered   int // cambia a ogni ingresso: ferma il montaggio dell'ingresso prima
	step      time.Duration
}

type decoyRun struct {
	job  string
	t    time.Time
	dur  time.Duration
	fail string
}

type logLine struct {
	t    time.Time
	text string
}

func newDecoy(hostname string, onChange func()) *decoy {
	now := time.Now()
	home, err := os.UserHomeDir()
	if err != nil {
		home = filepath.Dir(platform.DataDir())
	}
	docs, desk := filepath.Join(home, "Documents"), filepath.Join(home, "Desktop")
	d := &decoy{hostname: hostname, onChange: onChange, files: decoyFiles(docs, desk, now), step: 150 * time.Millisecond}
	d.repoPassword, _ = secret.RandomPassword()
	d.pubKey, _ = randomKey("rondobackup@" + hostname)
	_, d.hostKey = randomKey("")

	c := *config.Default()
	// Un NAS in una rete di casa: un indirizzo che non porta a nessun server vero.
	c.Destinations = []config.Storage{{ID: config.MainID, Name: "NAS", Host: "192.168.1.50", Port: 22, User: "backup", Path: "backup/pc",
		Initialized: true, HostKeyFingerprint: d.hostKey, Compression: "auto"}}
	dests := []string{config.MainID}
	keep := config.Retention{KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6}
	c.Jobs = []config.Job{
		{ID: "3f0c9a51d27e", Name: "Documenti", Enabled: true, Destinations: dests, Paths: []string{docs}, Excludes: []string{"*.tmp"}, ExcludeCaches: true,
			Schedule: config.Schedule{Mode: "daily", Times: []string{"12:30"}, CatchUp: true}, Retention: keep},
		{ID: "b84e6612c0fa", Name: "Desktop", Enabled: true, Destinations: dests, Paths: []string{desk}, ExcludeCaches: true,
			Schedule: config.Schedule{Mode: "weekly", Times: []string{"18:00"}, Weekdays: []int{0}, CatchUp: true}, Retention: keep},
	}
	c.Vault = config.Vault{Enabled: true, Destination: config.MainID, Path: "unita/pc", Drive: "R", CacheMaxSize: "10G"}
	d.cfg = c
	start := now.AddDate(0, 0, -170)
	d.since = map[string]time.Time{c.Jobs[0].ID: start, c.Jobs[1].ID: start}
	d.lastPrune = clock(now.AddDate(0, 0, -3), 13, 4)
	d.lastCheck = clock(now.AddDate(0, 0, -11), 12, 47)
	return d
}

// randomKey crea una chiave SSH pubblica a caso, con la sua impronta.
func randomKey(comment string) (line, fingerprint string) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", ""
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", ""
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " " + comment, ssh.FingerprintSHA256(k)
}

func clock(day time.Time, h, m int) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, day.Location())
}

// enter prepara la vista finta. Con un codice, simula anche l'apertura
// dell'unità, che dopo qualche secondo non riesce: non viene montato nulla.
// Da real prende solo ciò che si vede già da fuori: lettera, stile, avvio come amministratore.
func (d *decoy) enter(code string, real config.Config) {
	d.mu.Lock()
	d.cfg.UIStyle = real.UIStyle
	d.cfg.AutostartAdmin = real.AutostartAdmin
	if real.Vault.Drive != "" {
		d.cfg.Vault.Drive = real.Vault.Drive
	}
	d.cfg.Vault.Enabled = true
	d.code, d.fails, d.until = code, 0, time.Time{}
	d.mu.Unlock()
	if code != "" {
		d.fakeMount()
	}
}

func (d *decoy) fakeMount() {
	d.mu.Lock()
	d.entered++
	n := d.entered
	d.vaultBusy, d.vaultErr = true, ""
	d.mu.Unlock()
	go func() {
		time.Sleep(45 * d.step) // circa 7 secondi
		d.mu.Lock()
		if d.entered != n {
			d.mu.Unlock()
			return
		}
		p := platform.VaultMountPoint(d.cfg.Vault.Drive)
		d.vaultBusy = false
		d.vaultErr = fmt.Sprintf("montaggio fallito (WinFsp è installato? la lettera %s è libera?)", p)
		d.logLocked("unità cifrata: %s", d.vaultErr)
		d.mu.Unlock()
		d.onChange()
	}()
}

func (d *decoy) pause() { time.Sleep(5 * d.step) }

func (d *decoy) unreachable(id string) error {
	c := d.config()
	s := c.Dest(id)
	if s == nil {
		return errors.New("destinazione inesistente")
	}
	time.Sleep(30 * d.step)
	return fmt.Errorf("dial tcp %s:%d: i/o timeout", s.Host, s.Port)
}

func (d *decoy) logLocked(format string, v ...any) {
	now := time.Now()
	d.extraLog = append(d.extraLog, logLine{now, now.Format("2006/01/02 15:04:05 ") + fmt.Sprintf(format, v...)})
}

func (d *decoy) logf(format string, v ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.logLocked(format, v...)
}

// ---- configurazione ----

func cloneConfig(c config.Config) config.Config {
	c.Destinations = append([]config.Storage(nil), c.Destinations...)
	c.Jobs = append([]config.Job(nil), c.Jobs...)
	c.SMTP.To = append([]string(nil), c.SMTP.To...)
	return c
}

func (d *decoy) config() config.Config {
	d.mu.Lock()
	defer d.mu.Unlock()
	return cloneConfig(d.cfg)
}

func (d *decoy) updateConfig(fn func(c *config.Config) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	d.advance(now)
	c := cloneConfig(d.cfg)
	if err := fn(&c); err != nil {
		return err
	}
	old := map[string]string{}
	key := func(j config.Job) string { return fmt.Sprintf("%v %+v", j.Enabled, j.Schedule) }
	for _, j := range d.cfg.Jobs {
		old[j.ID] = key(j)
	}
	for _, j := range c.Jobs {
		if old[j.ID] != key(j) {
			d.since[j.ID] = now
		}
	}
	d.cfg = c
	return nil
}

func (d *decoy) job(id string) *config.Job {
	for i := range d.cfg.Jobs {
		if d.cfg.Jobs[i].ID == id {
			return &d.cfg.Jobs[i]
		}
	}
	return nil
}

// ---- esecuzioni ----

// hash dà un numero stabile per variare durate e identificativi.
func hash(parts ...any) [32]byte { return sha256.Sum256([]byte(fmt.Sprintln(parts...))) }

const decoyRunFail = "restic terminato con codice 1: Fatal: unable to save snapshot: connection lost"

// advance aggiunge le esecuzioni pianificate fino a now.
func (d *decoy) advance(now time.Time) {
	for _, j := range d.cfg.Jobs {
		if !j.Enabled {
			continue
		}
		for {
			n := schedule.Next(j.Schedule, d.since[j.ID])
			if n.IsZero() || n.After(now) {
				break
			}
			d.since[j.ID] = n
			h := hash(j.ID, n.Unix())
			r := decoyRun{job: j.ID, t: n.Add(time.Duration(h[0]%28) * time.Second), dur: time.Duration(6+h[1]%14) * time.Second}
			if !d.works(j) {
				r.fail = decoyRunFail
			}
			d.runs = append(d.runs, r)
		}
	}
	sort.SliceStable(d.runs, func(i, k int) bool { return d.runs[i].t.Before(d.runs[k].t) })
}

// works dice se un backup del lavoro riesce: solo con cartelle e
// destinazioni inventate dall'inizio.
func (d *decoy) works(j config.Job) bool {
	for _, id := range j.Destinations {
		if s := d.cfg.Dest(id); s == nil || !s.Initialized {
			return false
		}
	}
	return d.known(j)
}

// known dice se per le cartelle del lavoro esistono file inventati.
func (d *decoy) known(j config.Job) bool {
	for _, p := range j.Paths {
		found := false
		for _, f := range d.files {
			found = found || under(f.path, snapPath(p))
		}
		if !found {
			return false
		}
	}
	return true
}

func (d *decoy) state() (config.State, *Run) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.advance(time.Now())
	st := config.State{Jobs: map[string]*config.JobState{}, Dests: map[string]*config.DestState{
		config.MainID: {LastPrune: d.lastPrune, LastCheck: d.lastCheck, LastCheckStatus: "ok"},
	}}
	for _, r := range d.runs {
		js := st.Jobs[r.job]
		if js == nil {
			js = &config.JobState{}
			st.Jobs[r.job] = js
		}
		js.LastRun, js.LastDuration = r.t, r.dur.Seconds()
		if r.fail != "" {
			js.LastStatus, js.LastMessage = "error", r.fail
			continue
		}
		js.LastStatus, js.LastMessage = "ok", ""
		js.LastSuccess, js.LastSnapshot, js.LastAdded = r.t.Add(r.dur), runID(r), runAdded(r)
	}
	if d.current == nil {
		return st, nil
	}
	run := *d.current
	return st, &run
}

func runID(r decoyRun) string {
	h := hash(r.job, r.t.UnixNano())
	return hex.EncodeToString(h[:])
}

func runAdded(r decoyRun) int64 {
	h := hash("added", r.job, r.t.UnixNano())
	return 900 + int64(h[0])*9 + int64(h[1])
}

func (d *decoy) busy() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.current != nil
}

func (d *decoy) cancel() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current != nil {
		d.current.cancel()
	}
}

func (d *decoy) overallStatus() (Status, string) {
	st, run := d.state()
	if run != nil {
		return StatusRunning, run.Title()
	}
	for _, j := range d.config().Jobs {
		if js := st.Jobs[j.ID]; j.Enabled && js != nil && js.LastStatus == "error" {
			return StatusError, "Errore nel lavoro " + j.Name
		}
	}
	return StatusIdle, "Backup aggiornati"
}

// simulate mostra un'operazione in corso per il numero di passi indicato.
func (d *decoy) simulate(kind, id, name string, files []decoyFile, steps int) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.mu.Lock()
	if d.current != nil {
		d.mu.Unlock()
		return ErrBusy
	}
	d.current = &Run{JobID: id, JobName: name, Dest: d.cfg.DestName(config.MainID), Kind: kind, Started: time.Now(), cancel: cancel}
	d.mu.Unlock()
	d.onChange()
	defer func() {
		d.mu.Lock()
		d.current = nil
		d.mu.Unlock()
		d.onChange()
	}()
	var total int64
	for _, f := range files {
		total += int64(len(f.data))
	}
	for i := 1; i <= steps; i++ {
		select {
		case <-ctx.Done():
			return errors.New("interrotto dall'utente")
		case <-time.After(d.step):
		}
		p := engine.Progress{Percent: float64(i) / float64(steps) * 100}
		if len(files) > 0 {
			n := len(files) * i / steps
			p.TotalFiles, p.FilesDone, p.TotalBytes = int64(len(files)), int64(n), total
			for _, f := range files[:n] {
				p.BytesDone += int64(len(f.data))
			}
			p.Current = filepath.FromSlash(files[max(0, n-1)].disk)
		}
		d.mu.Lock()
		d.current.Progress = p
		d.mu.Unlock()
		d.onChange()
	}
	return nil
}

func (d *decoy) runJob(id string) error {
	d.mu.Lock()
	var job config.Job
	if j := d.job(id); j != nil {
		job = *j
	}
	known := d.works(job)
	d.mu.Unlock()
	if job.ID == "" {
		return errors.New("lavoro inesistente")
	}
	start := time.Now()
	var files []decoyFile
	if known {
		files = d.filesFor(job, start)
	}
	err := d.simulate("backup", id, job.Name, files, 40)
	if errors.Is(err, ErrBusy) {
		return err
	}
	if err == nil && !known {
		err = errors.New(decoyRunFail)
	}
	r := decoyRun{job: id, t: start, dur: time.Since(start)}
	if err != nil {
		r.fail = err.Error()
	}
	d.mu.Lock()
	d.runs = append(d.runs, r)
	// Come nell'app vera, la prossima esecuzione si conta da questa.
	d.since[id] = start
	d.mu.Unlock()
	d.onChange()
	return err
}

func (d *decoy) maintenance(kind string) error {
	if err := d.simulate(kind, "", "repository", nil, 50); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if kind == "prune" {
		d.lastPrune = time.Now()
	} else {
		d.lastCheck = time.Now()
	}
	d.logLocked("restic %s", kind)
	return nil
}

// ---- versioni e file ----

// snapPath trasforma un percorso del disco nel formato usato nelle versioni:
// C:\Users\x diventa /C/Users/x.
func snapPath(p string) string {
	p = filepath.ToSlash(p)
	if len(p) > 1 && p[1] == ':' {
		p = "/" + p[:1] + p[2:]
	}
	return path.Clean(p)
}

func under(p, dir string) bool {
	dir = strings.TrimSuffix(dir, "/")
	return p == dir || strings.HasPrefix(p, dir+"/")
}

func (d *decoy) filesFor(j config.Job, at time.Time) []decoyFile {
	var out []decoyFile
	for _, f := range d.files {
		for _, p := range j.Paths {
			if under(f.path, snapPath(p)) && !f.mtime.After(at) {
				out = append(out, f)
				break
			}
		}
	}
	return out
}

// kept applica la conservazione: le versioni degli ultimi 7 giorni, poi una
// per settimana e una per mese.
func (d *decoy) kept(now time.Time) []decoyRun {
	d.advance(now)
	seen := map[string]bool{}
	var out []decoyRun
	for i := len(d.runs) - 1; i >= 0; i-- {
		r := d.runs[i]
		if r.fail != "" {
			continue
		}
		age := now.Sub(r.t)
		y, w := r.t.ISOWeek()
		k := r.job + r.t.Format(" 2006-01")
		if age < 24*time.Hour {
			k = r.job + r.t.String()
		} else if age < 7*24*time.Hour {
			k = r.job + r.t.Format(" 2006-01-02")
		} else if age < 35*24*time.Hour {
			k = fmt.Sprint(r.job, y, "w", w)
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, r)
		}
	}
	return out
}

func (d *decoy) snapshots(destID, jobID string) ([]engine.Snapshot, error) {
	d.pause()
	d.mu.Lock()
	defer d.mu.Unlock()
	if s := d.cfg.Dest(destID); s == nil || !s.Initialized {
		return nil, errNoDest
	}
	var out []engine.Snapshot
	for _, r := range d.kept(time.Now()) {
		j := d.job(r.job)
		if j == nil || (jobID != "" && jobID != r.job) {
			continue
		}
		id := runID(r)
		s := engine.Snapshot{ID: id, ShortID: id[:8], Time: r.t, Hostname: d.hostname, Paths: j.Paths, Tags: []string{engine.Tag, "job:" + r.job}}
		s.Summary = &engine.SnapshotSummary{DataAdded: runAdded(r)}
		for _, f := range d.filesFor(*j, r.t) {
			s.Summary.TotalFiles++
			s.Summary.TotalBytes += int64(len(f.data))
		}
		out = append(out, s)
	}
	return out, nil
}

func (d *decoy) snapshotFiles(id string) ([]decoyFile, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, r := range d.kept(time.Now()) {
		if j := d.job(r.job); j != nil && runID(r) == id {
			return d.filesFor(*j, r.t), nil
		}
	}
	return nil, errors.New("restic terminato con codice 1: Fatal: no matching ID found")
}

func (d *decoy) list(id, dir string) ([]engine.Node, error) {
	files, err := d.snapshotFiles(id)
	if err != nil {
		return nil, err
	}
	time.Sleep(3 * d.step)
	dir = strings.TrimSuffix(filepath.ToSlash(dir), "/")
	seen := map[string]int{}
	var out []engine.Node
	for _, f := range files {
		rest, ok := strings.CutPrefix(f.path, dir+"/")
		if !ok {
			continue
		}
		name, _, isDir := strings.Cut(rest, "/")
		if i, ok := seen[name]; ok {
			if f.mtime.After(out[i].MTime) {
				out[i].MTime = f.mtime
			}
			continue
		}
		seen[name] = len(out)
		n := engine.Node{Name: name, Type: "file", Path: dir + "/" + name, Size: int64(len(f.data)), MTime: f.mtime}
		if isDir {
			n.Type, n.Size = "dir", 0
		}
		out = append(out, n)
	}
	return out, nil
}

// restore scrive davvero i file inventati nella cartella scelta, nella stessa
// struttura che userebbe restic.
func (d *decoy) restore(id, target string, includes []string) error {
	files, err := d.snapshotFiles(id)
	if err != nil {
		return err
	}
	if len(includes) > 0 {
		var sel []decoyFile
		for _, f := range files {
			for _, inc := range includes {
				if under(f.path, inc) {
					sel = append(sel, f)
					break
				}
			}
		}
		files = sel
	}
	if err := d.simulate("restore", "", id, files, 25); err != nil {
		return err
	}
	for _, f := range files {
		p := filepath.Join(target, filepath.FromSlash(f.path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, f.data, 0o644); err != nil {
			return err
		}
		_ = os.Chtimes(p, f.mtime, f.mtime)
	}
	return nil
}

// ---- registro ----

// logText ricostruisce il registro dalle esecuzioni, con le stesse righe che
// scrive l'app vera.
func (d *decoy) logText() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	d.advance(now)
	lines := append([]logLine(nil), d.extraLog...)
	for _, r := range d.runs {
		j := d.job(r.job)
		if j == nil || now.Sub(r.t) > 30*24*time.Hour {
			continue
		}
		app := func(off time.Duration, s string) {
			t := r.t.Add(off)
			lines = append(lines, logLine{t, t.Format("2006/01/02 15:04:05 ") + s})
		}
		eng := func(off time.Duration, s string) {
			t := r.t.Add(off)
			lines = append(lines, logLine{t, t.Format("2006-01-02 15:04:05 ") + s})
		}
		app(0, "avvio pianificato: "+j.Name)
		eng(0, "restic unlock")
		eng(2*time.Second, fmt.Sprintf("restic backup lavoro %q (%s)", j.Name, strings.Join(j.Paths, ", ")))
		if r.fail != "" {
			eng(r.dur, "backup fallito: "+r.fail)
			continue
		}
		eng(r.dur, fmt.Sprintf("backup completato: snapshot %s, aggiunti %d byte", runID(r), runAdded(r)))
		eng(r.dur, fmt.Sprintf("restic forget --tag job:%s --group-by host,tags --keep-daily %d --keep-weekly %d --keep-monthly %d",
			j.ID, j.Retention.KeepDaily, j.Retention.KeepWeekly, j.Retention.KeepMonthly))
	}
	sort.SliceStable(lines, func(i, k int) bool { return lines[i].t.Before(lines[k].t) })
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.text + "\n")
	}
	return b.String()
}

// ---- unità cifrata ----

func (d *decoy) vaultStatus() VaultStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	v := d.cfg.Vault
	st := VaultStatus{Configured: v.Enabled, Drive: v.Drive, Path: v.Path, Destination: d.cfg.DestName(v.Destination), Error: d.vaultErr, Rclone: platform.FindRclone()}
	if d.vaultBusy {
		st.Busy = "mounting"
	}
	return st
}

// checkCode accetta solo il codice con cui si è entrati, come farebbe l'app vera.
func (d *decoy) checkCode(code string) error {
	d.pause()
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := stillLimited(d.until); err != nil {
		return err
	}
	if code != d.code {
		return failLimit(&d.fails, &d.until)
	}
	d.fails, d.until = 0, time.Time{}
	return nil
}

func (d *decoy) vaultSettings(v config.Vault, code string) error {
	if err := d.checkCode(code); err != nil {
		return err
	}
	c := d.config()
	if s := c.Dest(v.Destination); s == nil || !s.Initialized {
		return d.unreachable(v.Destination)
	}
	if err := d.updateConfig(func(c *config.Config) error { setVault(c, v); return nil }); err != nil {
		return err
	}
	d.fakeMount()
	return nil
}

func (d *decoy) secret() *vault.Secret {
	var sec vault.Secret
	// Ricavato dalla password finta: il kit resta uguale se lo si riapre.
	a, b := hash("k1", d.repoPassword), hash("k2", d.repoPassword)
	copy(sec[:32], a[:])
	copy(sec[32:], b[:])
	return &sec
}

func (d *decoy) kit() (string, error) {
	return vaultKitText(d.config(), d.hostname, d.secret()), nil
}

// vaultReconnect accetta solo il kit finto, sulla cartella finta.
func (d *decoy) vaultReconnect(v config.Vault, key1, key2, code string) error {
	if err := vault.CheckCode(code); err != nil {
		return err
	}
	sec, err := vault.ParseSecret(key1, key2)
	if err != nil {
		return err
	}
	c := d.config()
	if s := c.Dest(v.Destination); s == nil || !s.Initialized {
		return d.unreachable(v.Destination)
	}
	d.pause()
	if v.Destination != c.Vault.Destination || v.Path != c.Vault.Path {
		return errVaultEmpty
	}
	if *sec != *d.secret() {
		return errVaultKeys
	}
	return d.vaultEnable(v, code)
}

func (d *decoy) vaultEnable(v config.Vault, code string) error {
	if err := d.updateConfig(func(c *config.Config) error { setVault(c, v); return nil }); err != nil {
		return err
	}
	d.mu.Lock()
	d.cfg.Vault.Enabled = true
	d.code = code
	d.mu.Unlock()
	d.fakeMount()
	return nil
}

func (d *decoy) vaultCreate(v config.Vault, code string) (string, error) {
	if err := vault.CheckCode(code); err != nil {
		return "", err
	}
	d.pause()
	if c := d.config(); v.Destination == c.Vault.Destination && v.Path == c.Vault.Path {
		return "", errVaultFolderUsed
	}
	if err := d.vaultEnable(v, code); err != nil {
		return "", err
	}
	return d.kit()
}

func (d *decoy) vaultChangeCode(oldCode, newCode string) error {
	if err := vault.CheckCode(newCode); err != nil {
		return err
	}
	if err := d.checkCode(oldCode); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.code = newCode
	d.logLocked("unità cifrata: codice cambiato")
	return nil
}

func (d *decoy) vaultKit(code string) (string, error) {
	if err := d.checkCode(code); err != nil {
		return "", err
	}
	return d.kit()
}

func (d *decoy) vaultForget(code string) error {
	if err := d.checkCode(code); err != nil {
		return err
	}
	return d.updateConfig(func(c *config.Config) error { c.Vault.Enabled = false; return nil })
}

// ---- destinazione ed email: da qui non parte nessuna connessione ----

func (d *decoy) saveDestination(in config.Storage) (string, error) {
	var id string
	err := d.updateConfig(func(c *config.Config) (err error) {
		id, _, err = c.PutDestination(in)
		return err
	})
	return id, err
}

func (d *decoy) probeHostKey(id string) (string, error) {
	c := d.config()
	if s := c.Dest(id); s == nil || s.HostKeyFingerprint != d.hostKey {
		return "", d.unreachable(id)
	}
	d.pause()
	return d.hostKey, nil
}

func (d *decoy) testKey(id string) error {
	c := d.config()
	if s := c.Dest(id); s == nil || !s.Initialized {
		return d.unreachable(id)
	}
	d.pause()
	return nil
}

func (d *decoy) recoveryKit(id string) (string, error) {
	c := d.config()
	s := c.Dest(id)
	if s == nil || !s.Initialized {
		return "", errors.New("prima crea o collega il repository di questa destinazione")
	}
	return kitText(*s, d.hostname, d.repoPassword), nil
}

func (d *decoy) sendMail() error {
	m := d.config().SMTP
	if m.Host == "" {
		return errors.New("server SMTP non configurato")
	}
	time.Sleep(30 * d.step)
	return fmt.Errorf("dial tcp: lookup %s: i/o timeout", m.Host)
}
