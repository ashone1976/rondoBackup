package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rondobackup/internal/config"
	"rondobackup/internal/engine"
	"rondobackup/internal/vault"
)

const goodCode = "codice-giusto-1"

// segreti sono i valori veri che non devono mai comparire senza il codice.
var segreti = []string{"u999999", "PazientiVeri", "cartella-vera", "rondovault", "utente-vero@example.com", "smtp.vero", "SHA256:vera", "errore-vero", "repo-vero", "NasVero", "192.168.77.7"}

func lockedApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	setup, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	sec, _ := vault.NewSecret()
	enc, err := sealProtect(sec, goodCode)
	if err != nil {
		t.Fatal(err)
	}
	_ = setup.store.Update(func(c *config.Config) error {
		c.Destinations = []config.Storage{{ID: config.MainID, Name: "NasVero", Host: "u999999.your-storagebox.de", Port: 23, User: "u999999", Path: "repo-vero", Initialized: true, HostKeyFingerprint: "SHA256:vera", Compression: "auto"},
			{ID: "bbbb", Name: "NasVero 2", Host: "192.168.77.7", Port: 22, User: "u", Path: "p", Initialized: true, HostKeyFingerprint: "SHA256:vera", Compression: "auto"}}
		c.Jobs = []config.Job{{ID: "aaaa", Name: "PazientiVeri", Enabled: true, Destinations: []string{config.MainID, "bbbb"}, Paths: []string{"/cartella-vera"}, Schedule: config.Schedule{Mode: "manual"}}}
		c.SMTP = config.SMTP{Enabled: true, Host: "smtp.vero", To: []string{"utente-vero@example.com"}}
		c.Vault = config.Vault{Enabled: true, Destination: "bbbb", Path: "rondovault/x", Drive: "S", CacheMaxSize: "10G", KeyEnc: enc}
		return nil
	})
	setup.state.Jobs["aaaa"] = &config.JobState{LastRun: time.Now(), LastStatus: "error", LastMessage: "errore-vero",
		Dests: map[string]*config.DestRun{"bbbb": {LastStatus: "error", LastMessage: "errore-vero"}}}
	setup.state.Dests["bbbb"] = &config.DestState{LastCheckStatus: "error"}
	setup.saveStateLocked()
	setup.logger.Printf("PazientiVeri errore-vero")
	a, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.decoy.step = time.Millisecond
	return a
}

// dump raccoglie tutto ciò che l'interfaccia può leggere.
func dump(t *testing.T, a *App, code string) string {
	t.Helper()
	ctx := context.Background()
	st, run := a.State()
	s, msg := a.OverallStatus()
	snaps, err := a.Snapshots(ctx, config.MainID, "")
	if err != nil {
		t.Fatal(err)
	}
	var nodes []engine.Node
	for _, sn := range snaps {
		n, err := a.ListFiles(ctx, config.MainID, sn.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, n...)
	}
	log, _ := a.LogText()
	kit, _ := a.RecoveryKit(config.MainID)
	pub, _ := a.PublicKey()
	fp, _ := a.ProbeHostKey(config.MainID)
	vkit, _ := a.VaultKit(code)
	b, _ := json.Marshal([]any{a.Config(), st, run, s, msg, snaps, nodes, log, kit, pub, fp, vkit, a.DataDir(), a.VaultStatus(), a.ExistingPublicKey()})
	return string(b)
}

func logFile(a *App) string { return filepath.Join(a.dataDir, "logs", "rondobackup.log") }

func noLeak(t *testing.T, out string) {
	t.Helper()
	for _, x := range segreti {
		if strings.Contains(out, x) {
			t.Errorf("dato vero visibile: %q", x)
		}
	}
}

func TestLockedAndWrongCodeHideRealData(t *testing.T) {
	a := lockedApp(t)
	if a.View() != ViewLocked {
		t.Fatal("all'avvio deve essere bloccato")
	}
	noLeak(t, dump(t, a, ""))

	logBefore, _ := os.ReadFile(logFile(a))
	if err := a.VaultUnlock("sbagliato"); err != nil {
		t.Fatalf("il codice errato non deve dare errore: %v", err)
	}
	if a.View() != ViewDecoy {
		t.Fatal("vista finta attesa")
	}
	noLeak(t, dump(t, a, "sbagliato"))
	time.Sleep(100 * time.Millisecond)
	vs := a.VaultStatus()
	if vs.Mounted || vs.Busy != "" || vs.Error == "" || a.mount != nil || vs.Drive != "S" {
		t.Errorf("l'unità non deve risultare montata: %+v", vs)
	}
	if logAfter, _ := os.ReadFile(logFile(a)); string(logAfter) != string(logBefore) {
		t.Error("l'accesso finto ha lasciato tracce nel registro")
	}
	// Solo il codice usato per entrare è accettato, mai quello vero.
	if _, err := a.VaultKit(goodCode); err == nil {
		t.Error("la vista finta non deve riconoscere il codice vero")
	}
	if k, err := a.VaultKit("sbagliato"); err != nil || k == "" {
		t.Errorf("kit finto: %v", err)
	}
}

func TestDecoyNeverTouchesRealConfig(t *testing.T) {
	a := lockedApp(t)
	if err := a.VaultUnlock("sbagliato"); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(a.dataDir, "config.json")
	before, _ := os.ReadFile(cfgPath)
	jobs := a.Config().Jobs
	_ = a.UpdateConfig(func(c *config.Config) error { c.Jobs = nil; return nil })
	if len(a.Config().Jobs) != 0 || len(jobs) == 0 {
		t.Error("le modifiche finte devono vedersi")
	}
	_ = a.SaveStartup(false, false, config.Maintenance{})
	_, _ = a.SaveDestination(config.Storage{Name: "n", Host: "x", User: "y", Path: "z"})
	_ = a.VaultSettings(config.Vault{Destination: config.MainID, Path: "altro/pc", Drive: "T", CacheMaxSize: "5G"}, "sbagliato", true)
	_ = a.ConfirmHostKey(config.MainID, "SHA256:x")
	_, _ = a.CreateRepo(config.MainID)
	_ = a.ConnectRepo(config.MainID, "x")
	_ = a.InstallKey(config.MainID, "x")
	_ = a.TestKey(config.MainID)
	_ = a.SendMail("x", "y")
	if err := a.VaultChangeCode("sbagliato", "nuovo-codice"); err != nil {
		t.Error(err)
	}
	if err := a.VaultForget("nuovo-codice"); err != nil {
		t.Error(err)
	}
	if after, _ := os.ReadFile(cfgPath); string(after) != string(before) {
		t.Error("la configurazione vera è cambiata")
	}
	if j := a.store.Get().Jobs; len(j) != 1 || a.state.Jobs["aaaa"].LastMessage != "errore-vero" {
		t.Error("i dati veri sono cambiati")
	}
}

func TestRightCodeAfterWrongShowsReal(t *testing.T) {
	a := lockedApp(t)
	_ = a.VaultUnlock("sbagliato")
	time.Sleep(100 * time.Millisecond)
	if err := a.VaultLock(); err != nil || a.View() != ViewLocked {
		t.Fatal("blocco non riuscito")
	}
	if err := a.VaultUnlock(goodCode); err != nil {
		t.Fatal(err)
	}
	if a.View() != ViewReal || a.Config().Jobs[0].Name != "PazientiVeri" {
		t.Fatal("con il codice giusto servono i dati veri")
	}
	if a.state.VaultFails != 0 {
		t.Error("contatore non azzerato")
	}
	_ = a.VaultLock()
	noLeak(t, dump(t, a, ""))
}

func TestWithoutCodeNothingChanges(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if a.View() != ViewReal || a.VaultLock() != nil || a.View() != ViewReal {
		t.Error("senza codice l'app resta aperta")
	}
}

func TestDecoyBackupAndRestoreAreConsistent(t *testing.T) {
	a := lockedApp(t)
	_ = a.VaultUnlock("sbagliato")
	ctx := context.Background()
	id := a.Config().Jobs[0].ID
	before, _ := a.Snapshots(ctx, config.MainID, id)
	if len(before) < 10 {
		t.Fatalf("poche versioni: %d", len(before))
	}
	if err := a.RunJob(id); err != nil {
		t.Fatal(err)
	}
	snaps, _ := a.Snapshots(ctx, config.MainID, id)
	if len(snaps) != len(before)+1 {
		t.Errorf("versioni %d, attese %d", len(snaps), len(before)+1)
	}
	st, _ := a.State()
	if js := st.Jobs[id]; js.LastStatus != "ok" || js.LastSnapshot != snaps[0].ID {
		t.Errorf("stato %+v, versione %s", js, snaps[0].ID)
	}
	target := t.TempDir()
	if err := a.Restore(config.MainID, snaps[0].ID, target, nil); err != nil {
		t.Fatal(err)
	}
	var files, size int64
	_ = filepath.Walk(target, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			files++
			size += fi.Size()
		}
		return nil
	})
	if files == 0 || files != snaps[0].Summary.TotalFiles || size != snaps[0].Summary.TotalBytes {
		t.Errorf("ripristinati %d file (%d byte), elenco %+v", files, size, snaps[0].Summary)
	}
	log, _ := a.LogText()
	if !strings.Contains(log, snaps[0].ID) {
		t.Error("il backup manca dal registro")
	}
	// Interruzione.
	done := make(chan error)
	a.decoy.step = 20 * time.Millisecond
	go func() { done <- a.RunJob(id) }()
	time.Sleep(60 * time.Millisecond)
	if err := a.RunJob(id); !errors.Is(err, ErrBusy) {
		t.Errorf("atteso ErrBusy, ottenuto %v", err)
	}
	a.Cancel()
	if err := <-done; err == nil {
		t.Error("interruzione ignorata")
	}
}

func TestUnlockDelayGrows(t *testing.T) {
	if unlockDelay(2) != 0 || unlockDelay(3) != 2*time.Second || unlockDelay(50) != 20*time.Second {
		t.Error("ritardo inatteso", unlockDelay(3), unlockDelay(50))
	}
}

// Nessun file nella cartella dei dati deve contenere valori veri, neanche
// quelli lasciati in chiaro da una versione precedente.
func TestNothingReadableOnDisk(t *testing.T) {
	a := lockedApp(t)
	dir := a.dataDir
	cfg, st := a.store.Get(), a.state
	plain := func(name string, v any) {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plain("config.json", cfg)
	plain("state.json", st)
	_ = os.WriteFile(logFile(a), []byte("PazientiVeri vecchio\n"), 0o600)
	_ = os.WriteFile(logFile(a)+".1", []byte("PazientiVeri vecchissimo\n"), 0o600)
	_ = os.MkdirAll(filepath.Join(dir, "ssh"), 0o700)
	key, _ := randomKey("")
	_ = os.WriteFile(a.knownHosts(config.MainID), []byte("[u999999.your-storagebox.de]:23 "+key+"\n"), 0o600)

	b, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b.store.Get().Jobs[0].Name != "PazientiVeri" || b.state.Jobs["aaaa"].LastMessage != "errore-vero" {
		t.Error("dati persi nella conversione")
	}
	if log, _ := b.logOut.Text(); !strings.HasPrefix(log, "PazientiVeri vecchio\n") {
		t.Errorf("registro perso: %q", log)
	}
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			raw, _ := os.ReadFile(p)
			for _, x := range append(segreti, "PazientiVeri") {
				if strings.Contains(string(raw), x) {
					t.Errorf("%s contiene %q", filepath.Base(p), x)
				}
			}
		}
		return nil
	})
}
