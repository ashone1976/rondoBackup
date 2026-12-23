// Package config gestisce la configurazione persistente di RondoBackup.
//
// Il file è cifrato per intero dal pacchetto secret (DPAPI su Windows). I
// segreti (password del repository, password SMTP) sono cifrati anche dentro
// la configurazione e qui compaiono solo come stringhe base64 opache.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"rondobackup/internal/secret"
)

// MaxDestinations è il numero massimo di destinazioni.
const MaxDestinations = 3

// MainID è l'ID della destinazione che esisteva prima che fossero più d'una.
const MainID = "main"

// Storage descrive una destinazione remota raggiunta via SFTP: uno Storage
// Box, un NAS o un altro server. Ognuna ha il suo repository, con la sua password.
type Storage struct {
	ID   string `json:"id"`
	Name string `json:"name"` // come la chiama l'utente, es. "NAS di casa"
	Host string `json:"host"` // es. u123456.your-storagebox.de
	Port int    `json:"port"` // 23 per lo Storage Box (SSH/SFTP)
	User string `json:"user"` // es. u123456 oppure u123456-sub1
	// Path è la cartella del repository sul server, es. /home/backup/pc-ufficio.
	// Per lo Storage Box i percorsi relativi partono dalla home del (sub)account.
	Path string `json:"path"`

	// RepoPasswordEnc è la password del repository restic, protetta con secret.Protect.
	RepoPasswordEnc string `json:"repo_password_enc,omitempty"`
	// Initialized indica che il repository remoto è stato creato o collegato.
	Initialized bool `json:"initialized"`
	// HostKeyFingerprint è l'impronta SHA256 della chiave del server, fissata al primo contatto.
	HostKeyFingerprint string `json:"host_key_fingerprint,omitempty"`
	// Compression: auto | max | off
	Compression string `json:"compression"`
	// LimitUploadKiB limita la banda in upload (0 = nessun limite).
	LimitUploadKiB int `json:"limit_upload_kib"`
}

// Schedule definisce quando eseguire un lavoro.
type Schedule struct {
	// Mode: manual | interval | daily | weekly
	Mode            string   `json:"mode"`
	IntervalMinutes int      `json:"interval_minutes,omitempty"`
	Times           []string `json:"times,omitempty"`    // "HH:MM", per daily e weekly
	Weekdays        []int    `json:"weekdays,omitempty"` // 0=domenica ... 6=sabato, per weekly
	// CatchUp esegue subito un'esecuzione persa (PC spento all'orario previsto).
	CatchUp bool `json:"catch_up"`
}

// Retention indica quante versioni (snapshot) mantenere.
type Retention struct {
	KeepLast    int `json:"keep_last"`
	KeepDaily   int `json:"keep_daily"`
	KeepWeekly  int `json:"keep_weekly"`
	KeepMonthly int `json:"keep_monthly"`
	KeepYearly  int `json:"keep_yearly"`
}

// IsZero indica che non è impostata alcuna regola di conservazione.
func (r Retention) IsZero() bool {
	return r.KeepLast == 0 && r.KeepDaily == 0 && r.KeepWeekly == 0 && r.KeepMonthly == 0 && r.KeepYearly == 0
}

// Job è un lavoro di backup: un insieme di cartelle con una pianificazione.
type Job struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Enabled  bool     `json:"enabled"`
	Paths    []string `json:"paths"`
	Excludes []string `json:"excludes"`
	// Destinations sono gli ID delle destinazioni in cui salvare.
	Destinations []string  `json:"destinations"`
	Schedule     Schedule  `json:"schedule"`
	Retention    Retention `json:"retention"`
	// UseVSS usa le Shadow Copy di Windows per salvare anche i file aperti
	// (richiede che RondoBackup sia avviato come amministratore).
	UseVSS bool `json:"use_vss"`
	// ExcludeCaches salta le cartelle marcate CACHEDIR.TAG.
	ExcludeCaches bool `json:"exclude_caches"`
	// ExcludeLargerThan esclude i file più grandi di questa dimensione (es. "4G"), vuoto = nessun limite.
	ExcludeLargerThan string `json:"exclude_larger_than,omitempty"`
}

// SMTP configura le notifiche via email.
type SMTP struct {
	Enabled     bool     `json:"enabled"`
	Host        string   `json:"host"`
	Port        int      `json:"port"`
	Security    string   `json:"security"` // starttls | tls
	Username    string   `json:"username"`
	PasswordEnc string   `json:"password_enc,omitempty"`
	From        string   `json:"from"`
	To          []string `json:"to"`
	// OnSuccess invia una mail anche quando il backup va a buon fine.
	OnSuccess bool `json:"on_success"`
	// OnWarning invia una mail quando alcuni file non sono stati letti.
	OnWarning bool `json:"on_warning"`
}

// Maintenance configura i controlli periodici del repository.
type Maintenance struct {
	// PruneEveryDays: ogni quanti giorni liberare spazio dalle versioni scadute.
	PruneEveryDays int `json:"prune_every_days"`
	// CheckEveryDays: ogni quanti giorni verificare l'integrità del repository.
	CheckEveryDays int `json:"check_every_days"`
	// CheckReadDataPercent: percentuale di dati da rileggere e verificare a ogni controllo.
	CheckReadDataPercent int `json:"check_read_data_percent"`
}

// Vault configura l'unità di rete cifrata, che sta su una sola destinazione.
type Vault struct {
	Enabled      bool   `json:"enabled"`
	Destination  string `json:"destination"`    // ID della destinazione
	Path         string `json:"path"`           // cartella remota, es. rondovault/pc
	Drive        string `json:"drive"`          // lettera di unità, es. "R"
	CacheMaxSize string `json:"cache_max_size"` // es. "10G"
	// KeyEnc è la chiave della cartella cifrata con il codice (Argon2id +
	// AES-GCM) e poi con DPAPI.
	KeyEnc string `json:"key_enc,omitempty"`
}

// Config è la configurazione completa.
type Config struct {
	Version      int       `json:"version"`
	Destinations []Storage `json:"destinations"`
	// OldStorage è l'unica destinazione delle versioni fino alla 0.4: migrate
	// la sposta in Destinations.
	OldStorage  *Storage    `json:"storage,omitempty"`
	Jobs        []Job       `json:"jobs"`
	SMTP        SMTP        `json:"smtp"`
	Maintenance Maintenance `json:"maintenance"`
	Autostart   bool        `json:"autostart"`
	// AutostartAdmin avvia RondoBackup come amministratore tramite un'attività
	// pianificata (necessario per VSS) invece che dalla chiave Run.
	AutostartAdmin bool  `json:"autostart_admin"`
	Vault          Vault `json:"vault"`
	// UIStyle è lo stile della finestra su Windows: moderno, barra, classico.
	UIStyle string `json:"ui_style,omitempty"`
}

// Default restituisce una configurazione iniziale sensata.
func Default() *Config {
	return &Config{
		Version: 2,
		SMTP:    SMTP{Port: 587, Security: "starttls", OnWarning: true},
		Maintenance: Maintenance{
			PruneEveryDays:       7,
			CheckEveryDays:       30,
			CheckReadDataPercent: 5,
		},
		Autostart: true,
		Vault:     Vault{Drive: "R", CacheMaxSize: "10G"},
	}
}

var (
	hostRe = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$`)
	userRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	timeRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	idRe   = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	sizeRe = regexp.MustCompile(`^\d+[KMGT]?$`)
)

// Validate controlla i campi di una destinazione.
func (s Storage) Validate() error {
	if !hostRe.MatchString(s.Host) {
		return errors.New("host non valido")
	}
	if !userRe.MatchString(s.User) {
		return errors.New("utente non valido")
	}
	if s.Port < 1 || s.Port > 65535 {
		return errors.New("porta non valida")
	}
	if s.Path == "" || strings.ContainsAny(s.Path, "\"'`$;|&<>\n\r") {
		return errors.New("percorso remoto non valido")
	}
	switch s.Compression {
	case "auto", "max", "off":
	default:
		return errors.New("compressione non valida (auto, max, off)")
	}
	return nil
}

// Validate controlla un lavoro di backup.
func (j Job) Validate() error {
	if !idRe.MatchString(j.ID) {
		return errors.New("id lavoro non valido")
	}
	if strings.TrimSpace(j.Name) == "" {
		return errors.New("il nome del lavoro è obbligatorio")
	}
	if len(j.Paths) == 0 {
		return errors.New("seleziona almeno una cartella da salvare")
	}
	for _, p := range j.Paths {
		if !filepath.IsAbs(p) {
			return fmt.Errorf("il percorso %q non è assoluto", p)
		}
	}
	if j.ExcludeLargerThan != "" && !sizeRe.MatchString(j.ExcludeLargerThan) {
		return errors.New("dimensione massima non valida (es. 500M, 4G)")
	}
	switch j.Schedule.Mode {
	case "manual":
	case "interval":
		if j.Schedule.IntervalMinutes < 5 {
			return errors.New("l'intervallo minimo è di 5 minuti")
		}
	case "daily", "weekly":
		if len(j.Schedule.Times) == 0 {
			return errors.New("indica almeno un orario")
		}
		for _, t := range j.Schedule.Times {
			if !timeRe.MatchString(t) {
				return fmt.Errorf("orario %q non valido (HH:MM)", t)
			}
		}
		if j.Schedule.Mode == "weekly" {
			if len(j.Schedule.Weekdays) == 0 {
				return errors.New("indica almeno un giorno della settimana")
			}
			for _, d := range j.Schedule.Weekdays {
				if d < 0 || d > 6 {
					return errors.New("giorno della settimana non valido")
				}
			}
		}
	default:
		return errors.New("modalità di pianificazione non valida")
	}
	r := j.Retention
	if r.KeepLast < 0 || r.KeepDaily < 0 || r.KeepWeekly < 0 || r.KeepMonthly < 0 || r.KeepYearly < 0 {
		return errors.New("i valori di conservazione non possono essere negativi")
	}
	return nil
}

// Store carica e salva la configurazione su disco in modo atomico.
type Store struct {
	mu   sync.Mutex
	path string
	cfg  *Config
}

// Open apre (o crea) il file di configurazione.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	data, plain, err := secret.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.cfg = Default()
		return s, s.saveLocked()
	case err != nil:
		return nil, fmt.Errorf("configurazione non leggibile (%s): %w", path, err)
	}
	cfg := Default()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("configurazione danneggiata (%s): %w", path, err)
	}
	s.cfg = cfg
	if migrated := cfg.migrate(); plain || migrated {
		// File in chiaro o nel formato di una versione precedente: si riscrive.
		return s, s.saveLocked()
	}
	return s, nil
}

// Get restituisce una copia profonda della configurazione.
func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.cfg)
}

// Update applica fn a una copia della configurazione e la salva.
func (s *Store) Update(fn func(c *Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := clone(s.cfg)
	if err := fn(&c); err != nil {
		return err
	}
	s.cfg = &c
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	return WriteJSON(s.path, s.cfg)
}

func clone(c *Config) Config {
	data, _ := json.Marshal(c)
	var out Config
	_ = json.Unmarshal(data, &out)
	return out
}

// WriteJSON scrive v in path come JSON cifrato, in modo atomico.
func WriteJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return secret.WriteFile(path, data)
}

// ReadJSON legge un file scritto con WriteJSON o, delle versioni precedenti, in chiaro.
func ReadJSON(path string, v any) error {
	data, _, err := secret.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// JobState è lo stato runtime di un lavoro, salvato separatamente.
type JobState struct {
	LastRun      time.Time `json:"last_run"`
	LastSuccess  time.Time `json:"last_success"`
	LastStatus   string    `json:"last_status"` // ok | warning | error | running
	LastMessage  string    `json:"last_message"`
	LastSnapshot string    `json:"last_snapshot"`
	LastAdded    int64     `json:"last_added_bytes"`
	LastDuration float64   `json:"last_duration_sec"`
	// Dests è l'esito in ogni destinazione; i campi qui sopra li riassumono.
	Dests map[string]*DestRun `json:"dests,omitempty"`
}

// DestRun è l'ultimo esito di un lavoro in una destinazione.
type DestRun struct {
	LastRun      time.Time `json:"last_run"`
	LastSuccess  time.Time `json:"last_success"`
	LastStatus   string    `json:"last_status"`
	LastMessage  string    `json:"last_message"`
	LastSnapshot string    `json:"last_snapshot"`
	LastAdded    int64     `json:"last_added_bytes"`
}

// Clone restituisce una copia indipendente.
func (j *JobState) Clone() *JobState {
	c := *j
	c.Dests = map[string]*DestRun{}
	for k, v := range j.Dests {
		d := *v
		c.Dests[k] = &d
	}
	return &c
}

// DestState è lo stato della manutenzione di una destinazione.
type DestState struct {
	LastPrune       time.Time `json:"last_prune"`
	LastCheck       time.Time `json:"last_check"`
	LastCheckStatus string    `json:"last_check_status"`
	// RetryAfter rimanda la manutenzione automatica se la destinazione non
	// risponde o la pulizia non riesce.
	RetryAfter time.Time `json:"retry_after,omitzero"`
}

// State raccoglie lo stato di lavori e manutenzione.
type State struct {
	Jobs  map[string]*JobState  `json:"jobs"`
	Dests map[string]*DestState `json:"dests"`
	// Manutenzione dell'unica destinazione delle versioni fino alla 0.4.
	OldLastPrune       time.Time `json:"last_prune,omitzero"`
	OldLastCheck       time.Time `json:"last_check,omitzero"`
	OldLastCheckStatus string    `json:"last_check_status,omitempty"`
	// Tentativi di sblocco errati consecutivi e blocco temporaneo.
	VaultFails       int       `json:"vault_fails"`
	VaultLockedUntil time.Time `json:"vault_locked_until"`
}
