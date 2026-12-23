// Package ui espone il pannello di controllo su 127.0.0.1.
//
// Il pannello è protetto da un token casuale a 256 bit, consegnato al browser
// solo tramite il link aperto dalla tray e conservato in un cookie HttpOnly
// SameSite=Strict. Ogni chiamata API richiede anche un'intestazione
// personalizzata (protezione CSRF) e un header Host corretto (protezione da
// DNS rebinding).
package ui

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"rondobackup/internal/app"
	"rondobackup/internal/config"
	"rondobackup/internal/platform"
	"rondobackup/internal/schedule"
	"rondobackup/internal/secret"
)

//go:embed web
var webFS embed.FS

const cookieName = "rb_session"

// Server è il pannello web locale.
type Server struct {
	App   *app.App
	token string
	addr  string
	ln    net.Listener
	// Quit chiude l'applicazione (usato dal riavvio come amministratore).
	Quit func()
}

// Start avvia il server su una porta casuale di 127.0.0.1.
func Start(a *app.App) (*Server, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	errLog = a.Logf
	s := &Server{App: a, token: base64.RawURLEncoding.EncodeToString(b), ln: ln, addr: ln.Addr().String()}
	srv := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	return s, nil
}

// URL restituisce il link (con token) da aprire nel browser.
func (s *Server) URL() string {
	return "http://" + s.addr + "/login?t=" + s.token
}

// VaultURL apre il pannello direttamente sulla pagina dell'unità cifrata.
func (s *Server) VaultURL() string { return s.URL() + "&next=vault" }

// TabURL apre il pannello su una pagina precisa (es. "jobs", "restore").
func (s *Server) TabURL(tab string) string { return s.URL() + "&next=" + tab }

var panelTabs = map[string]bool{"home": true, "jobs": true, "restore": true, "vault": true, "storage": true, "mail": true, "settings": true, "log": true}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(static))

	mux.HandleFunc("GET /login", s.login)
	mux.Handle("/", s.page(files))

	api := http.NewServeMux()
	api.HandleFunc("GET /api/status", s.status)
	api.HandleFunc("POST /api/storage", s.saveStorage)
	api.HandleFunc("POST /api/storage/pubkey", s.pubkey)
	api.HandleFunc("DELETE /api/storage/{id}", s.removeStorage)
	api.HandleFunc("POST /api/storage/{id}/probe", s.probe)
	api.HandleFunc("POST /api/storage/{id}/confirm", s.confirm)
	api.HandleFunc("POST /api/storage/{id}/install", s.install)
	api.HandleFunc("POST /api/storage/{id}/test", s.testKey)
	api.HandleFunc("POST /api/repo/{id}/create", s.createRepo)
	api.HandleFunc("POST /api/repo/{id}/connect", s.connectRepo)
	api.HandleFunc("GET /api/repo/{id}/kit", s.kit)
	api.HandleFunc("POST /api/jobs", s.saveJob)
	api.HandleFunc("DELETE /api/jobs/{id}", s.deleteJob)
	api.HandleFunc("POST /api/jobs/{id}/run", s.runJob)
	api.HandleFunc("POST /api/cancel", s.cancel)
	api.HandleFunc("POST /api/maintenance/{kind}", s.maintenance)
	api.HandleFunc("GET /api/snapshots", s.snapshots)
	api.HandleFunc("GET /api/ls", s.ls)
	api.HandleFunc("POST /api/restore", s.restore)
	api.HandleFunc("GET /api/fs", s.browse)
	api.HandleFunc("POST /api/smtp", s.saveSMTP)
	api.HandleFunc("POST /api/smtp/test", s.testSMTP)
	api.HandleFunc("POST /api/settings", s.saveSettings)
	api.HandleFunc("GET /api/log", s.logTail)
	api.HandleFunc("POST /api/open-folder", s.openFolder)
	api.HandleFunc("POST /api/relaunch-admin", s.relaunchAdmin)
	api.HandleFunc("POST /api/vault/create", s.vaultCreate)
	api.HandleFunc("POST /api/vault/unlock", s.vaultUnlock)
	api.HandleFunc("POST /api/vault/lock", s.vaultLock)
	api.HandleFunc("POST /api/vault/change-code", s.vaultChangeCode)
	api.HandleFunc("POST /api/vault/kit", s.vaultKit)
	api.HandleFunc("POST /api/vault/open", s.vaultOpen)
	api.HandleFunc("POST /api/vault/forget", s.vaultForget)
	api.HandleFunc("POST /api/vault/settings", s.vaultSettings)
	api.HandleFunc("POST /api/update/check", s.updateCheck)
	api.HandleFunc("POST /api/update/install", s.updateInstall)
	mux.Handle("/api/", s.guard(api))
	return s.secureHeaders(mux)
}

func (s *Server) secureHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.addr {
			http.Error(w, "host non valido", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) authed(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.token)) == 1
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("t")), []byte(s.token)) != 1 {
		http.Error(w, "link non valido: apri il pannello dall'icona di RondoBackup", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	target := "/"
	if next := r.URL.Query().Get("next"); panelTabs[next] {
		target = "/#" + next
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) page(files http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authed(r) {
			http.Error(w, "accesso negato: apri il pannello dall'icona di RondoBackup nella barra delle applicazioni", http.StatusForbidden)
			return
		}
		files.ServeHTTP(w, r)
	})
}

func (s *Server) guard(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authed(r) || r.Header.Get("X-RondoBackup") != "1" {
			http.Error(w, "accesso negato", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// errLog riceve gli errori mostrati nel pannello, così finiscono anche nel registro.
var errLog func(format string, a ...any)

func writeErr(w http.ResponseWriter, err error) {
	if errLog != nil {
		errLog("pannello: %v", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func readBody(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("richiesta non valida: %w", err)
	}
	return nil
}

func ok(w http.ResponseWriter) { writeJSON(w, map[string]bool{"ok": true}) }

// ---- stato ----

type jobView struct {
	config.Job
	State   *config.JobState `json:"state"`
	NextRun *time.Time       `json:"next_run"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	a := s.App
	cfg := a.Config()
	st, run := a.State()
	var jobs []jobView
	for _, j := range cfg.Jobs {
		jv := jobView{Job: j, State: st.Jobs[j.ID]}
		if j.Enabled && j.Schedule.Mode != "manual" {
			ref := a.Started
			if jv.State != nil && !jv.State.LastRun.IsZero() {
				ref = jv.State.LastRun
			}
			if n := schedule.Next(j.Schedule, ref); !n.IsZero() {
				jv.NextRun = &n
			}
		}
		jobs = append(jobs, jv)
	}
	if cfg.Destinations == nil { // il pannello si aspetta una lista, non null
		cfg.Destinations = []config.Storage{}
	}
	for i := range cfg.Destinations {
		cfg.Destinations[i].RepoPasswordEnc = ""
	}
	smtp := cfg.SMTP
	hasSMTPPw := smtp.PasswordEnc != ""
	smtp.PasswordEnc = ""
	ready := ""
	if err := a.Ready(); err != nil {
		ready = err.Error()
	}
	overall, msg := a.OverallStatus()
	writeJSON(w, map[string]any{
		"hostname":          a.Hostname,
		"destinations":      cfg.Destinations,
		"max_destinations":  config.MaxDestinations,
		"smtp":              smtp,
		"smtp_has_password": hasSMTPPw,
		"maintenance":       cfg.Maintenance,
		"autostart":         cfg.Autostart,
		"autostart_admin":   cfg.AutostartAdmin,
		"jobs":              jobs,
		"run":               run,
		"state":             map[string]any{"dests": st.Dests},
		"ready_error":       ready,
		"elevated":          platform.IsElevated(),
		"restic":            platform.FindRestic(),
		"ssh":               platform.FindSSH(),
		"public_key":        a.ExistingPublicKey(),
		"overall":           overall,
		"overall_msg":       msg,
		"data_dir":          a.DataDir(),
		"vault":             a.VaultStatus(),
		"update":            a.UpdateStatus(),
		"vault_config":      map[string]string{"destination": cfg.Vault.Destination, "path": cfg.Vault.Path, "drive": cfg.Vault.Drive, "cache_max_size": cfg.Vault.CacheMaxSize},
	})
}

// ---- destinazione ----

func (s *Server) saveStorage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		Host           string `json:"host"`
		Port           int    `json:"port"`
		User           string `json:"user"`
		Path           string `json:"path"`
		Compression    string `json:"compression"`
		LimitUploadKiB int    `json:"limit_upload_kib"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	id, err := s.App.SaveDestination(config.Storage{ID: in.ID, Name: in.Name, Host: in.Host, Port: in.Port, User: in.User, Path: in.Path, Compression: in.Compression, LimitUploadKiB: in.LimitUploadKiB})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]string{"id": id})
}

func (s *Server) removeStorage(w http.ResponseWriter, r *http.Request) {
	if err := s.App.RemoveDestination(r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) probe(w http.ResponseWriter, r *http.Request) {
	fp, err := s.App.ProbeHostKey(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]string{"fingerprint": fp})
}

func (s *Server) confirm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Fingerprint string `json:"fingerprint"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.ConfirmHostKey(r.PathValue("id"), in.Fingerprint); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) pubkey(w http.ResponseWriter, r *http.Request) {
	pub, err := s.App.PublicKey()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]string{"public_key": pub})
}

func (s *Server) install(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.InstallKey(r.PathValue("id"), in.Password); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) testKey(w http.ResponseWriter, r *http.Request) {
	if err := s.App.TestKey(r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) createRepo(w http.ResponseWriter, r *http.Request) {
	if _, err := s.App.CreateRepo(r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	kit, err := s.App.RecoveryKit(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]string{"kit": kit})
}

func (s *Server) connectRepo(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.ConnectRepo(r.PathValue("id"), in.Password); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) kit(w http.ResponseWriter, r *http.Request) {
	kit, err := s.App.RecoveryKit(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="RondoBackup-kit-di-recupero.txt"`)
	io.WriteString(w, strings.ReplaceAll(kit, "\n", "\r\n"))
}

// ---- lavori ----

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}

func (s *Server) saveJob(w http.ResponseWriter, r *http.Request) {
	var j config.Job
	if err := readBody(r, &j); err != nil {
		writeErr(w, err)
		return
	}
	if j.ID == "" {
		j.ID = newID()
	}
	j.Paths = cleanList(j.Paths)
	j.Excludes = cleanList(j.Excludes)
	err := s.App.UpdateConfig(func(c *config.Config) error { return c.PutJob(j) })
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]string{"id": j.ID})
}

func cleanList(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (s *Server) deleteJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.App.UpdateConfig(func(c *config.Config) error {
		for i := range c.Jobs {
			if c.Jobs[i].ID == id {
				c.Jobs = append(c.Jobs[:i], c.Jobs[i+1:]...)
				return nil
			}
		}
		return errors.New("lavoro inesistente")
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) runJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.App.Busy() {
		writeErr(w, app.ErrBusy)
		return
	}
	if err := s.App.Ready(); err != nil {
		writeErr(w, err)
		return
	}
	go func() {
		if err := s.App.RunJob(id); err != nil {
			s.App.Logf("esecuzione manuale %s: %v", id, err)
		}
	}()
	ok(w)
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	s.App.Cancel()
	ok(w)
}

func (s *Server) maintenance(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if kind != "prune" && kind != "check" {
		writeErr(w, errors.New("operazione sconosciuta"))
		return
	}
	if s.App.Busy() {
		writeErr(w, app.ErrBusy)
		return
	}
	go s.App.Maintenance(kind)
	ok(w)
}

// ---- ripristino ----

func (s *Server) snapshots(w http.ResponseWriter, r *http.Request) {
	snaps, err := s.App.Snapshots(r.Context(), r.URL.Query().Get("dest"), r.URL.Query().Get("job"))
	if err != nil {
		writeErr(w, err)
		return
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].Time.After(snaps[j].Time) })
	writeJSON(w, snaps)
}

func (s *Server) ls(w http.ResponseWriter, r *http.Request) {
	snap := r.URL.Query().Get("snap")
	if !isHex(snap) {
		writeErr(w, errors.New("snapshot non valido"))
		return
	}
	nodes, err := s.App.ListFiles(r.Context(), r.URL.Query().Get("dest"), snap, r.URL.Query().Get("dir"))
	if err != nil {
		writeErr(w, err)
		return
	}
	sort.Slice(nodes, func(i, j int) bool {
		if (nodes[i].Type == "dir") != (nodes[j].Type == "dir") {
			return nodes[i].Type == "dir"
		}
		return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
	})
	writeJSON(w, nodes)
}

func isHex(s string) bool {
	if len(s) < 8 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

func (s *Server) restore(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Dest     string   `json:"dest"`
		Snapshot string   `json:"snapshot"`
		Target   string   `json:"target"`
		Includes []string `json:"includes"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if !isHex(in.Snapshot) {
		writeErr(w, errors.New("snapshot non valido"))
		return
	}
	if !filepath.IsAbs(in.Target) {
		writeErr(w, errors.New("la cartella di destinazione deve essere un percorso assoluto"))
		return
	}
	if s.App.Busy() {
		writeErr(w, app.ErrBusy)
		return
	}
	go func() {
		if err := s.App.Restore(in.Dest, in.Snapshot, in.Target, cleanList(in.Includes)); err != nil {
			s.App.Logf("ripristino fallito: %v", err)
		} else {
			s.App.Logf("ripristino completato in %s", in.Target)
		}
	}()
	ok(w)
}

// ---- selezione cartelle ----

type fsEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func (s *Server) browse(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	var out []fsEntry
	if p == "" {
		if runtime.GOOS == "windows" {
			for c := 'A'; c <= 'Z'; c++ {
				d := string(c) + `:\`
				if _, err := os.Stat(d); err == nil {
					out = append(out, fsEntry{Name: d, Path: d})
				}
			}
			if home, err := os.UserHomeDir(); err == nil {
				out = append([]fsEntry{{Name: "Cartella utente (" + home + ")", Path: home}}, out...)
			}
		} else {
			out = append(out, fsEntry{Name: "/", Path: "/"})
			if home, err := os.UserHomeDir(); err == nil {
				out = append(out, fsEntry{Name: home, Path: home})
			}
		}
		writeJSON(w, map[string]any{"path": "", "parent": "", "entries": out})
		return
	}
	if !filepath.IsAbs(p) {
		writeErr(w, errors.New("percorso non valido"))
		return
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		writeErr(w, err)
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, fsEntry{Name: e.Name(), Path: filepath.Join(p, e.Name())})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	parent := filepath.Dir(filepath.Clean(p))
	if parent == filepath.Clean(p) {
		parent = ""
	}
	writeJSON(w, map[string]any{"path": p, "parent": parent, "entries": out})
}

// ---- email e impostazioni ----

func (s *Server) saveSMTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		config.SMTP
		Password string `json:"password"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if in.Security != "tls" && in.Security != "starttls" {
		writeErr(w, errors.New("sicurezza deve essere tls o starttls"))
		return
	}
	in.To = cleanList(in.To)
	err := s.App.UpdateConfig(func(c *config.Config) error {
		enc := c.SMTP.PasswordEnc
		if in.Password != "" {
			var err error
			if enc, err = secret.Protect(in.Password); err != nil {
				return err
			}
		}
		c.SMTP = in.SMTP
		c.SMTP.PasswordEnc = enc
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) testSMTP(w http.ResponseWriter, r *http.Request) {
	err := s.App.SendMail("[RondoBackup] Email di prova da "+s.App.Hostname,
		"Se leggi questo messaggio, le notifiche di RondoBackup funzionano.\n")
	if err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Autostart      bool               `json:"autostart"`
		AutostartAdmin bool               `json:"autostart_admin"`
		Maintenance    config.Maintenance `json:"maintenance"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	m := in.Maintenance
	if m.CheckReadDataPercent < 0 || m.CheckReadDataPercent > 100 || m.PruneEveryDays < 0 || m.CheckEveryDays < 0 {
		writeErr(w, errors.New("valori di manutenzione non validi"))
		return
	}
	err := s.App.SaveStartup(in.Autostart, in.AutostartAdmin, m)
	if err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) logTail(w http.ResponseWriter, r *http.Request) {
	data, err := s.App.LogText()
	if err != nil {
		writeErr(w, err)
		return
	}
	lines := strings.Split(data, "\n")
	if len(lines) > 400 {
		lines = lines[len(lines)-400:]
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, strings.Join(lines, "\n"))
}

func (s *Server) openFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Which string `json:"which"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	dir := s.App.DataDir()
	if dir == "" {
		writeErr(w, errors.New("cartella non disponibile"))
		return
	}
	if err := platform.OpenFolder(dir); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) relaunchAdmin(w http.ResponseWriter, r *http.Request) {
	if s.App.Busy() {
		writeErr(w, app.ErrBusy)
		return
	}
	if err := platform.RelaunchElevated(); err != nil {
		writeErr(w, fmt.Errorf("riavvio annullato o non riuscito: %w", err))
		return
	}
	ok(w)
	if s.Quit != nil {
		go func() {
			time.Sleep(300 * time.Millisecond)
			s.Quit()
		}()
	}
}

// ---- unità cifrata ----

func (s *Server) vaultCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Destination  string `json:"destination"`
		Path         string `json:"path"`
		Drive        string `json:"drive"`
		CacheMaxSize string `json:"cache_max_size"`
		Code         string `json:"code"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	kit, err := s.App.VaultCreate(config.Vault{Destination: in.Destination, Path: in.Path, Drive: in.Drive, CacheMaxSize: in.CacheMaxSize}, in.Code)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]string{"kit": kit})
}

func (s *Server) vaultUnlock(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.VaultUnlock(in.Code); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) vaultLock(w http.ResponseWriter, r *http.Request) {
	go s.App.VaultLock()
	ok(w)
}

func (s *Server) vaultChangeCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.VaultChangeCode(in.Old, in.New); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) vaultKit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	kit, err := s.App.VaultKit(in.Code)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]string{"kit": kit})
}

func (s *Server) vaultOpen(w http.ResponseWriter, r *http.Request) {
	st := s.App.VaultStatus()
	if !st.Mounted {
		writeErr(w, errors.New("unità non sbloccata"))
		return
	}
	if err := platform.OpenFolder(platform.VaultMountPoint(st.Drive) + string(os.PathSeparator)); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) vaultForget(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.VaultForget(in.Code); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) vaultSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Destination  string `json:"destination"`
		Path         string `json:"path"`
		Drive        string `json:"drive"`
		CacheMaxSize string `json:"cache_max_size"`
		Code         string `json:"code"`
		CopyFiles    bool   `json:"copy_files"`
	}
	if err := readBody(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.App.VaultSettings(config.Vault{Destination: in.Destination, Path: in.Path, Drive: in.Drive, CacheMaxSize: in.CacheMaxSize}, in.Code, in.CopyFiles); err != nil {
		writeErr(w, err)
		return
	}
	ok(w)
}

func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	if err := s.App.CheckUpdate(); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, s.App.UpdateStatus())
}

func (s *Server) updateInstall(w http.ResponseWriter, r *http.Request) {
	if s.App.Busy() {
		writeErr(w, app.ErrBusy)
		return
	}
	go func() {
		if err := s.App.InstallUpdate(); err != nil {
			s.App.Logf("installazione aggiornamento: %v", err)
		}
	}()
	ok(w)
}
