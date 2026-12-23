// Package engine esegue restic, il motore di backup cifrato.
//
// restic cifra tutto lato client prima dell'invio: AES-256 in modalità CTR con
// autenticazione Poly1305-AES per ogni blob, chiave master casuale protetta
// da una chiave derivata con scrypt dalla password del repository. Il server
// (Storage Box) vede solo file opachi con nomi casuali.
package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"rondobackup/internal/config"
)

// Tag usato su tutti gli snapshot creati da RondoBackup.
const Tag = "rondobackup"

// Exit code di restic.
const (
	exitPartial   = 3  // backup creato ma alcuni file non leggibili
	exitNoRepo    = 10 // repository inesistente
	exitLocked    = 11 // repository bloccato
	exitWrongPass = 12 // password errata
)

// ErrNoRepo indica che nella destinazione non esiste un repository.
var ErrNoRepo = errors.New("nessun repository nella destinazione")

// ErrWrongPassword indica che la password del repository non è corretta.
var ErrWrongPassword = errors.New("password del repository errata")

// Restic incapsula le chiamate al binario restic.
type Restic struct {
	Bin        string // percorso di restic(.exe)
	SSHBin     string // percorso di ssh(.exe)
	KeyFile    string // chiave privata SSH
	KnownHosts string // file known_hosts con la chiave del server fissata
	CacheDir   string
	Storage    config.Storage
	Password   string
	Log        io.Writer
}

// Repo restituisce l'URL restic del repository.
func (r *Restic) Repo() string {
	return fmt.Sprintf("sftp:%s@%s:%s", r.Storage.User, r.Storage.Host, r.Storage.Path)
}

// sshCommand costruisce il comando ssh usato da restic per il trasporto SFTP.
// restic divide la stringa sugli spazi e sulle virgolette (ogni virgoletta
// chiude un argomento), quindi ogni argomento con spazi va racchiuso per intero
// tra virgolette e i percorsi usano "/" (accettato anche da OpenSSH per Windows).
// Le opzioni forzano: sola autenticazione a chiave, verifica rigorosa della
// chiave del server (nessun "trust on first use" silenzioso), algoritmi moderni.
func (r *Restic) sshCommand() string {
	q := func(s string) string { return `"` + filepath.ToSlash(s) + `"` }
	parts := []string{
		q(r.SSHBin),
		"-i", q(r.KeyFile),
		"-p", strconv.Itoa(r.Storage.Port),
		"-o", "BatchMode=yes",
		"-o", "IdentitiesOnly=yes",
		"-o", "PasswordAuthentication=no",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "ConnectTimeout=20",
		"-o", q("UserKnownHostsFile=" + r.KnownHosts),
		"-o", q("GlobalKnownHostsFile=" + r.KnownHosts),
		"-o", "ServerAliveInterval=60",
		"-o", "ServerAliveCountMax=240",
		"-o", "Ciphers=chacha20-poly1305@openssh.com,aes256-gcm@openssh.com",
		r.Storage.User + "@" + r.Storage.Host,
		"-s", "sftp",
	}
	return strings.Join(parts, " ")
}

func (r *Restic) command(ctx context.Context, args ...string) *exec.Cmd {
	// restic interpreta -o come lista CSV: il valore va racchiuso tra virgolette
	// (raddoppiando quelle interne) perché contiene virgole e virgolette.
	full := []string{"-r", r.Repo(), "-o", csvQuote("sftp.command=" + r.sshCommand())}
	if r.CacheDir != "" {
		full = append(full, "--cache-dir", r.CacheDir)
	}
	if r.Storage.LimitUploadKiB > 0 {
		full = append(full, "--limit-upload", strconv.Itoa(r.Storage.LimitUploadKiB))
	}
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, r.Bin, full...)
	// La password passa solo nell'ambiente del processo figlio, mai su riga di comando.
	cmd.Env = append(os.Environ(), "RESTIC_PASSWORD="+r.Password, "RESTIC_PROGRESS_FPS=1")
	cmd.Cancel = func() error { return interrupt(cmd) }
	cmd.WaitDelay = 30 * time.Second
	hideWindow(cmd)
	return cmd
}

func csvQuote(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// RunError descrive un errore di restic con il suo output.
type RunError struct {
	Code   int
	Stderr string
}

func (e *RunError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if len(msg) > 2000 {
		msg = "..." + msg[len(msg)-2000:]
	}
	return fmt.Sprintf("restic terminato con codice %d: %s", e.Code, msg)
}

func classify(err error, stderr string) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		switch ee.ExitCode() {
		case exitNoRepo:
			return ErrNoRepo
		case exitWrongPass:
			return ErrWrongPassword
		}
		return &RunError{Code: ee.ExitCode(), Stderr: stderr}
	}
	return err
}

func (r *Restic) logf(format string, a ...any) {
	if r.Log != nil {
		fmt.Fprintf(r.Log, time.Now().Format("2006-01-02 15:04:05 ")+format+"\n", a...)
	}
}

// run esegue restic e restituisce stdout.
func (r *Restic) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := r.command(ctx, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	r.logf("restic %s", strings.Join(args, " "))
	err := cmd.Run()
	if err != nil {
		r.logf("errore: %v\n%s", err, stderr.String())
		return stdout.Bytes(), classify(err, stderr.String())
	}
	return stdout.Bytes(), nil
}

// Version restituisce la versione di restic installata.
func (r *Restic) Version(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, r.Bin, "version")
	hideWindow(cmd)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// Exists verifica se nella destinazione esiste già un repository e se la
// password è corretta.
func (r *Restic) Exists(ctx context.Context) error {
	_, err := r.run(ctx, "cat", "config")
	return err
}

// Init crea un nuovo repository (formato v2, con compressione).
func (r *Restic) Init(ctx context.Context) error {
	_, err := r.run(ctx, "init", "--repository-version", "2")
	return err
}

// Unlock rimuove eventuali lock rimasti da esecuzioni interrotte.
func (r *Restic) Unlock(ctx context.Context) error {
	_, err := r.run(ctx, "unlock")
	return err
}

// Progress è lo stato di avanzamento di un backup.
type Progress struct {
	Percent    float64 `json:"percent"`
	TotalFiles int64   `json:"total_files"`
	FilesDone  int64   `json:"files_done"`
	TotalBytes int64   `json:"total_bytes"`
	BytesDone  int64   `json:"bytes_done"`
	Current    string  `json:"current"`
	ETA        int64   `json:"eta_sec"`
}

// Summary è il riepilogo finale di un backup.
type Summary struct {
	SnapshotID      string   `json:"snapshot_id"`
	FilesNew        int64    `json:"files_new"`
	FilesChanged    int64    `json:"files_changed"`
	FilesUnchanged  int64    `json:"files_unmodified"`
	DataAdded       int64    `json:"data_added"`
	DataAddedPacked int64    `json:"data_added_packed"`
	TotalFiles      int64    `json:"total_files_processed"`
	TotalBytes      int64    `json:"total_bytes_processed"`
	Duration        float64  `json:"total_duration"`
	Warnings        []string `json:"-"`
	Partial         bool     `json:"-"`
}

type backupMsg struct {
	MessageType string `json:"message_type"`
	// status
	PercentDone      float64  `json:"percent_done"`
	TotalFiles       int64    `json:"total_files"`
	FilesDone        int64    `json:"files_done"`
	TotalBytes       int64    `json:"total_bytes"`
	BytesDone        int64    `json:"bytes_done"`
	CurrentFiles     []string `json:"current_files"`
	SecondsRemaining int64    `json:"seconds_remaining"`
	// error
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	During string `json:"during"`
	Item   string `json:"item"`
}

// BackupOptions sono le opzioni di un singolo backup.
type BackupOptions struct {
	Job      config.Job
	Hostname string
	VSS      bool // usare effettivamente VSS (già verificati i privilegi)
}

// Backup esegue il backup di un lavoro, inviando l'avanzamento su progress.
func (r *Restic) Backup(ctx context.Context, opt BackupOptions, progress func(Progress)) (*Summary, error) {
	j := opt.Job
	args := []string{"backup", "--json",
		"--tag", Tag, "--tag", "job:" + j.ID,
		"--compression", r.Storage.Compression,
	}
	if opt.Hostname != "" {
		args = append(args, "--host", opt.Hostname)
	}
	if opt.VSS {
		args = append(args, "--use-fs-snapshot")
	}
	if j.ExcludeCaches {
		args = append(args, "--exclude-caches")
	}
	if j.ExcludeLargerThan != "" {
		args = append(args, "--exclude-larger-than", j.ExcludeLargerThan)
	}
	for _, e := range j.Excludes {
		if e = strings.TrimSpace(e); e != "" {
			args = append(args, "--iexclude", e)
		}
	}
	args = append(args, "--")
	args = append(args, j.Paths...)

	cmd := r.command(ctx, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	r.logf("restic backup lavoro %q (%s)", j.Name, strings.Join(j.Paths, ", "))
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	sum := &Summary{}
	var mu sync.Mutex
	addWarning := func(m backupMsg) {
		w := fmt.Sprintf("%s: %s", m.Item, m.Error.Message)
		mu.Lock()
		if len(sum.Warnings) < 50 {
			sum.Warnings = append(sum.Warnings, w)
		}
		mu.Unlock()
		r.logf("avviso: %s", w)
	}
	// Con --json restic scrive gli errori sui singoli file su stderr, come JSON.
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		sc := bufio.NewScanner(stderrPipe)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var m backupMsg
			if json.Unmarshal(sc.Bytes(), &m) == nil && m.MessageType == "error" {
				addWarning(m)
				continue
			}
			mu.Lock()
			if stderr.Len() < 64*1024 {
				stderr.Write(sc.Bytes())
				stderr.WriteByte('\n')
			}
			mu.Unlock()
		}
	}()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		var m backupMsg
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		switch m.MessageType {
		case "status":
			if progress != nil {
				p := Progress{Percent: m.PercentDone * 100, TotalFiles: m.TotalFiles, FilesDone: m.FilesDone,
					TotalBytes: m.TotalBytes, BytesDone: m.BytesDone, ETA: m.SecondsRemaining}
				if len(m.CurrentFiles) > 0 {
					p.Current = m.CurrentFiles[0]
				}
				progress(p)
			}
		case "error":
			addWarning(m)
		case "summary":
			_ = json.Unmarshal(line, sum)
		}
	}
	<-stderrDone
	err = cmd.Wait()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == exitPartial {
			if len(sum.Warnings) == 0 && stderr.Len() > 0 {
				sum.Warnings = append(sum.Warnings, strings.TrimSpace(stderr.String()))
				r.logf("avvisi restic: %s", stderr.String())
			}
			sum.Partial = true
			r.logf("backup completato con avvisi: snapshot %s", sum.SnapshotID)
			return sum, nil
		}
		r.logf("backup fallito: %v\n%s", err, stderr.String())
		return sum, classify(err, stderr.String())
	}
	r.logf("backup completato: snapshot %s, aggiunti %d byte", sum.SnapshotID, sum.DataAdded)
	return sum, nil
}

// Forget applica la politica di conservazione a un lavoro.
func (r *Restic) Forget(ctx context.Context, jobID string, ret config.Retention, prune bool) error {
	if ret.IsZero() {
		return nil
	}
	args := []string{"forget", "--tag", "job:" + jobID, "--group-by", "host,tags"}
	add := func(flag string, n int) {
		if n > 0 {
			args = append(args, flag, strconv.Itoa(n))
		}
	}
	add("--keep-last", ret.KeepLast)
	add("--keep-daily", ret.KeepDaily)
	add("--keep-weekly", ret.KeepWeekly)
	add("--keep-monthly", ret.KeepMonthly)
	add("--keep-yearly", ret.KeepYearly)
	if prune {
		args = append(args, "--prune")
	}
	_, err := r.run(ctx, args...)
	return err
}

// Prune libera lo spazio occupato da dati non più referenziati.
func (r *Restic) Prune(ctx context.Context) error {
	_, err := r.run(ctx, "prune")
	return err
}

// Check verifica l'integrità del repository rileggendo una parte dei dati.
func (r *Restic) Check(ctx context.Context, readDataPercent int) error {
	args := []string{"check"}
	if readDataPercent > 0 {
		args = append(args, fmt.Sprintf("--read-data-subset=%d%%", readDataPercent))
	}
	_, err := r.run(ctx, args...)
	return err
}

// Snapshot è una versione salvata.
type Snapshot struct {
	ID       string           `json:"id"`
	ShortID  string           `json:"short_id"`
	Time     time.Time        `json:"time"`
	Hostname string           `json:"hostname"`
	Paths    []string         `json:"paths"`
	Tags     []string         `json:"tags"`
	Summary  *SnapshotSummary `json:"summary,omitempty"`
}

// SnapshotSummary è il riepilogo di una versione.
type SnapshotSummary struct {
	DataAdded  int64 `json:"data_added"`
	TotalFiles int64 `json:"total_files_processed"`
	TotalBytes int64 `json:"total_bytes_processed"`
}

// Snapshots elenca gli snapshot, opzionalmente filtrati per lavoro.
func (r *Restic) Snapshots(ctx context.Context, jobID string) ([]Snapshot, error) {
	args := []string{"snapshots", "--json", "--tag", Tag}
	if jobID != "" {
		args = []string{"snapshots", "--json", "--tag", "job:" + jobID}
	}
	out, err := r.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var snaps []Snapshot
	if err := json.Unmarshal(out, &snaps); err != nil {
		return nil, err
	}
	return snaps, nil
}

// Node è un elemento (file o cartella) dentro uno snapshot.
type Node struct {
	Name  string    `json:"name"`
	Type  string    `json:"type"`
	Path  string    `json:"path"`
	Size  int64     `json:"size"`
	MTime time.Time `json:"mtime"`
}

// List elenca il contenuto diretto di una o più cartelle in uno snapshot.
func (r *Restic) List(ctx context.Context, snapshotID string, dirs ...string) ([]Node, error) {
	args := []string{"ls", "--json", snapshotID}
	wanted := map[string]bool{}
	for _, d := range dirs {
		d = snapshotDir(d)
		wanted[d] = true
		args = append(args, d)
	}
	out, err := r.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var nodes []Node
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for sc.Scan() {
		var n struct {
			Node
			StructType string `json:"struct_type"`
		}
		if json.Unmarshal(sc.Bytes(), &n) != nil || n.StructType != "node" {
			continue
		}
		// restic elenca anche le cartelle richieste, non solo il contenuto.
		if wanted[path.Dir(n.Path)] {
			nodes = append(nodes, n.Node)
		}
	}
	return nodes, sc.Err()
}

// snapshotDir converte una cartella nel formato richiesto da "restic ls":
// assoluta e con "/", anche su Windows ("/C/Users"). La radice è "/", mai "".
func snapshotDir(dir string) string {
	return "/" + strings.Trim(filepath.ToSlash(dir), "/")
}

// includePattern trasforma il percorso esatto di un elemento in un filtro
// --include. restic interpreta i filtri come modelli: senza protezione
// "foto [1]" non troverebbe la cartella e "doc[2].txt" ripristinerebbe "doc2.txt".
func includePattern(p string) string {
	return globEscaper.Replace(p)
}

var globEscaper = strings.NewReplacer("[", "[[]", "*", "[*]", "?", "[?]")

// restorePart è una singola esecuzione di "restic restore": la cartella base
// dello snapshot e gli elementi da ripristinare, relativi a quella cartella.
type restorePart struct {
	base     string // "/" oppure "/C/Users/ale"
	includes []string
}

// Restore ripristina uno snapshot (o parte di esso) nella cartella target,
// mantenendo la struttura completa (target/C/Users/...).
//
// Le cartelle che contengono quelle salvate (per esempio C e C\Users) non fanno
// parte del backup: restic però ne ripristinerebbe anche i permessi, e con
// quelli di C:\Users un utente normale non può più impostarne la data, quindi
// l'intero ripristino terminerebbe con un errore. Per questo si parte dalla
// cartella che contiene gli elementi salvati e le superiori sono create vuote.
func (r *Restic) Restore(ctx context.Context, snapshotID, target string, includes []string, verify bool) error {
	parts, err := r.planRestore(ctx, snapshotID, includes)
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range parts {
		args := []string{"restore", snapshotID + ":" + p.base, "--target", filepath.Join(target, filepath.FromSlash(p.base))}
		for _, inc := range p.includes {
			args = append(args, "--include", includePattern(inc))
		}
		if verify {
			args = append(args, "--verify")
		}
		if _, err := r.run(ctx, args...); err != nil {
			// Un errore in una cartella non impedisce di ripristinare le altre.
			errs = append(errs, err)
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(errs...)
}

// planRestore legge dallo snapshot le cartelle salvate e ne ricava le
// esecuzioni necessarie.
func (r *Restic) planRestore(ctx context.Context, snapshotID string, includes []string) ([]restorePart, error) {
	out, err := r.run(ctx, "snapshots", "--json", snapshotID)
	if err != nil {
		return nil, err
	}
	var snaps []Snapshot
	if err := json.Unmarshal(out, &snaps); err != nil {
		return nil, err
	}
	if len(snaps) != 1 {
		return nil, fmt.Errorf("versione %s non trovata", snapshotID)
	}
	above := foldersAbove(snaps[0].Paths)
	nodes, err := r.List(ctx, snapshotID, above...)
	if err != nil {
		return nil, err
	}
	var items []string
	for _, n := range nodes {
		if !slices.Contains(above, n.Path) {
			items = append(items, n.Path)
		}
	}
	return splitRestore(items, includes)
}

// foldersAbove restituisce le cartelle dello snapshot che contengono i percorsi
// salvati senza farne parte. La radice "/" c'è sempre.
func foldersAbove(paths []string) []string {
	var roots []string
	for _, p := range paths {
		// restic salva "C:\Users" come "/C/Users".
		p = strings.ReplaceAll(p, `\`, "/")
		if len(p) >= 2 && p[1] == ':' {
			p = p[:1] + p[2:]
		}
		roots = append(roots, path.Clean("/"+p))
	}
	above := []string{"/"}
	for _, root := range roots {
		for d := path.Dir(root); d != "/"; d = path.Dir(d) {
			// Una cartella dentro un altro percorso salvato fa parte del backup.
			saved := slices.ContainsFunc(roots, func(o string) bool { return inside(d, o) })
			if !saved && !slices.Contains(above, d) {
				above = append(above, d)
			}
		}
	}
	slices.Sort(above)
	return above
}

// inside indica se p è dir o si trova dentro dir.
func inside(p, dir string) bool {
	return dir == "/" || p == dir || strings.HasPrefix(p, dir+"/")
}

// splitRestore raggruppa per cartella base gli elementi da ripristinare. items
// sono gli elementi salvati; senza includes si ripristinano tutti.
func splitRestore(items, includes []string) ([]restorePart, error) {
	if len(includes) == 0 {
		includes = []string{"/"}
	}
	byBase := map[string][]string{}
	add := func(item, p string) {
		base := path.Dir(item)
		rel := "/" + strings.TrimPrefix(strings.TrimPrefix(p, base), "/")
		if !slices.Contains(byBase[base], rel) {
			byBase[base] = append(byBase[base], rel)
		}
	}
	for _, inc := range includes {
		inc = snapshotDir(inc)
		found := false
		for _, it := range items {
			switch {
			case inside(it, inc): // scelta una cartella superiore, o l'elemento stesso
				add(it, it)
				found = true
			case inside(inc, it):
				add(it, inc)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("%s non è presente in questa versione", inc)
		}
	}
	var parts []restorePart
	for base, incs := range byBase {
		slices.Sort(incs)
		parts = append(parts, restorePart{base, incs})
	}
	slices.SortFunc(parts, func(a, b restorePart) int { return strings.Compare(a.base, b.base) })
	return parts, nil
}

// Stats restituisce la dimensione dei dati salvati (dopo deduplica e compressione).
func (r *Restic) Stats(ctx context.Context) (int64, error) {
	out, err := r.run(ctx, "stats", "--json", "--mode", "raw-data")
	if err != nil {
		return 0, err
	}
	var s struct {
		TotalSize int64 `json:"total_size"`
	}
	err = json.Unmarshal(out, &s)
	return s.TotalSize, err
}

// ChangePassword aggiunge una nuova chiave con newPassword e rimuove quella corrente.
func (r *Restic) ChangePassword(ctx context.Context, newPassword string) error {
	f, err := os.CreateTemp("", "rb-pw-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(newPassword); err != nil {
		f.Close()
		return err
	}
	f.Close()
	_, err = r.run(ctx, "key", "passwd", "--new-password-file", f.Name())
	return err
}
