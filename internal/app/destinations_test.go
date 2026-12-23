package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rondobackup/internal/config"
	"rondobackup/internal/platform"
	"rondobackup/internal/secret"
	"rondobackup/internal/vault"
)

// Una configurazione della 0.4 deve continuare a funzionare senza rifare nulla.
func TestMigrationFromSingleDestination(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	check := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	old := `{"version":1,"storage":{"host":"u1.your-storagebox.de","port":23,"user":"u1","path":"rb/pc","repo_password_enc":"PW","initialized":true,"host_key_fingerprint":"SHA256:x","compression":"max","limit_upload_kib":5},
		"jobs":[{"id":"aa","name":"Doc","enabled":true,"paths":["/d"],"schedule":{"mode":"manual"}}],
		"vault":{"enabled":true,"path":"rondovault/pc","drive":"R","cache_max_size":"10G","key_enc":"K"}}`
	state := fmt.Sprintf(`{"jobs":{"aa":{"last_status":"ok","last_snapshot":"abc"}},"last_prune":%q,"last_check":%q,"last_check_status":"ok"}`, check.Format(time.RFC3339), check.Format(time.RFC3339))
	for n, s := range map[string]string{"config.json": old, "state.json": state} {
		if err := secret.WriteFile(filepath.Join(dir, n), []byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ { // la seconda volta rilegge il formato nuovo
		a, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}
		c := a.store.Get()
		if len(c.Destinations) != 1 || c.OldStorage != nil {
			t.Fatalf("destinazioni: %+v", c.Destinations)
		}
		want := config.Storage{ID: config.MainID, Name: "Storage Box", Host: "u1.your-storagebox.de", Port: 23, User: "u1", Path: "rb/pc",
			RepoPasswordEnc: "PW", Initialized: true, HostKeyFingerprint: "SHA256:x", Compression: "max", LimitUploadKiB: 5}
		if c.Destinations[0] != want {
			t.Errorf("destinazione cambiata: %+v", c.Destinations[0])
		}
		if j := c.Jobs[0]; len(j.Destinations) != 1 || j.Destinations[0] != config.MainID {
			t.Errorf("lavoro senza destinazione: %+v", j)
		}
		if v := c.Vault; v.Destination != config.MainID || v.KeyEnc != "K" || v.Path != "rondovault/pc" {
			t.Errorf("unità: %+v", v)
		}
		if ds := a.state.Dests[config.MainID]; ds == nil || !ds.LastCheck.Equal(check) || ds.LastCheckStatus != "ok" {
			t.Errorf("stato: %+v", ds)
		}
		if a.knownHosts(config.MainID) != filepath.Join(dir, "ssh", "known_hosts") {
			t.Error("la chiave del server già confermata andrebbe persa")
		}
	}
}

func TestDestinationRules(t *testing.T) {
	c := config.Default()
	put := func(name, host, path string) (string, error) {
		id, _, err := c.PutDestination(config.Storage{Name: name, Host: host, User: "u", Port: 22, Path: path})
		return id, err
	}
	job := config.Job{ID: "j1", Name: "Doc", Paths: []string{t.TempDir()}, Schedule: config.Schedule{Mode: "manual"}}
	if c.PutJob(job) == nil {
		t.Error("lavoro accettato senza destinazioni")
	}
	a, err := put("A", "h1", "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := put("a", "h2", "p"); err == nil {
		t.Error("nome doppio accettato")
	}
	if _, err := put("B", "H1", "p/"); err == nil {
		t.Error("stessa cartella dello stesso server accettata")
	}
	b, err := put("B", "h1", "altra")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := put("C", "h3", "p"); err != nil {
		t.Fatal(err)
	}
	if _, err := put("D", "h4", "p"); err == nil {
		t.Error("quarta destinazione accettata")
	}
	if c.PutJob(job) == nil {
		t.Error("lavoro senza destinazione accettato")
	}
	job.Destinations = []string{b, "inesistente", a, b}
	if err := c.PutJob(job); err != nil || strings.Join(c.Jobs[0].Destinations, ",") != a+","+b {
		t.Errorf("destinazioni del lavoro: %v %v", c.Jobs, err)
	}
	if c.RemoveDestination(b) == nil {
		t.Error("tolta una destinazione ancora usata")
	}
	// Cambiare solo il nome non scollega il repository; cambiare server sì.
	d := c.Dest(a)
	d.Initialized, d.RepoPasswordEnc, d.HostKeyFingerprint = true, "x", "y"
	in := *d
	in.Name = "Nuovo nome"
	if _, ch, err := c.PutDestination(in); err != nil || ch || !c.Dest(a).Initialized {
		t.Error("il nuovo nome ha scollegato il repository", err)
	}
	in.Host = "h9"
	if _, ch, err := c.PutDestination(in); err != nil || !ch || c.Dest(a).Initialized || c.Dest(a).HostKeyFingerprint != "" {
		t.Error("con un server diverso va rifatta la verifica", err)
	}
}

// sshServer avvia un sshd locale che accetta la chiave pubLine.
func sshServer(t *testing.T, pubLine string) (port int, stop func()) {
	t.Helper()
	sshd := "/usr/sbin/sshd"
	if _, err := os.Stat(sshd); err != nil || os.Getuid() != 0 {
		t.Skip("serve sshd, come root")
	}
	_ = os.MkdirAll("/run/sshd", 0o755)
	dir := t.TempDir()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port = l.Addr().(*net.TCPAddr).Port
	l.Close()
	key := filepath.Join(dir, "host")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	auth := filepath.Join(dir, "auth")
	_ = os.WriteFile(auth, []byte(pubLine+"\n"), 0o600)
	cfg := filepath.Join(dir, "cfg")
	_ = os.WriteFile(cfg, fmt.Appendf(nil, "Port %d\nListenAddress 127.0.0.1\nHostKey %s\nAuthorizedKeysFile %s\nPermitRootLogin yes\nStrictModes no\nUsePAM no\nPidFile none\nSubsystem sftp internal-sftp\n", port, key, auth), 0o600)
	cmd := exec.Command(sshd, "-D", "-f", cfg)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop = func() {
		if !stopped {
			stopped = true
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	for i := 0; i < 50; i++ {
		if c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			c.Close()
			return port, stop
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("sshd non parte")
	return 0, nil
}

// addDest configura una destinazione come farebbe l'utente, passo per passo.
func addDest(t *testing.T, a *App, name string, port int, path string) string {
	t.Helper()
	id, err := a.SaveDestination(config.Storage{Name: name, Host: "127.0.0.1", Port: port, User: "root", Path: path})
	if err != nil {
		t.Fatal(err)
	}
	fp, err := a.ProbeHostKey(id)
	if err == nil {
		err = a.ConfirmHostKey(id, fp)
	}
	if err == nil {
		_, err = a.CreateRepo(id)
	}
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func twoServers(t *testing.T) (a *App, d1, d2, root1, root2 string, stop2 func()) {
	t.Helper()
	if platform.FindRestic() == "" || platform.FindSSH() == "" {
		t.Skip("servono restic e ssh")
	}
	t.Setenv("HOME", t.TempDir())
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pub, err := a.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	p1, _ := sshServer(t, pub)
	p2, stop2 := sshServer(t, pub)
	root1, root2 = t.TempDir(), t.TempDir()
	d1 = addDest(t, a, "Box", p1, filepath.Join(root1, "repo"))
	d2 = addDest(t, a, "NAS", p2, filepath.Join(root2, "repo"))
	return a, d1, d2, root1, root2, stop2
}

func TestBackupToTwoDestinations(t *testing.T) {
	a, d1, d2, _, _, stop2 := twoServers(t)
	src := t.TempDir()
	_ = os.WriteFile(filepath.Join(src, "nota.txt"), []byte("ciao"), 0o600)
	add := func(id string, dests ...string) {
		if err := a.UpdateConfig(func(c *config.Config) error {
			return c.PutJob(config.Job{ID: id, Name: "Lavoro " + id, Enabled: true, Paths: []string{src}, Destinations: dests, Schedule: config.Schedule{Mode: "manual"}, Retention: config.Retention{KeepLast: 3}})
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("both", d1, d2)
	add("nas", d2)
	ctx := context.Background()
	count := func(dest, job string) int {
		s, err := a.Snapshots(ctx, dest, job)
		if err != nil {
			t.Fatal(err)
		}
		return len(s)
	}
	for _, j := range []string{"both", "nas"} {
		if err := a.RunJob(j); err != nil {
			t.Fatal(err)
		}
	}
	if count(d1, "both") != 1 || count(d2, "both") != 1 || count(d1, "nas") != 0 || count(d2, "nas") != 1 {
		t.Error("versioni nelle destinazioni sbagliate")
	}
	c := a.Config()
	if c.Dest(d1).RepoPasswordEnc == c.Dest(d2).RepoPasswordEnc {
		t.Error("i repository devono avere password diverse")
	}
	snaps, _ := a.Snapshots(ctx, d2, "both")
	target := t.TempDir()
	if err := a.Restore(d2, snaps[0].ID, target, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(target, src, "nota.txt")); string(b) != "ciao" {
		t.Errorf("ripristino dalla seconda destinazione: %q", b)
	}
	if err := a.Maintenance("check"); err != nil {
		t.Error(err)
	}

	// Il NAS si spegne: la copia sull'altra destinazione va avanti lo stesso.
	stop2()
	if err := a.RunJob("both"); err == nil {
		t.Error("manca l'errore sul NAS")
	}
	if count(d1, "both") != 2 {
		t.Error("il NAS spento ha fermato anche l'altra copia")
	}
	st, _ := a.State()
	js := st.Jobs["both"]
	if js.LastStatus != "error" || js.Dests[d1].LastStatus != "ok" || js.Dests[d2].LastStatus != "error" || !strings.Contains(js.LastMessage, "Box: riuscito") {
		b, _ := json.Marshal(js)
		t.Errorf("stato: %s", b)
	}
	if s, msg := a.OverallStatus(); s != StatusError || msg != "Errore nel lavoro Lavoro both su NAS" {
		t.Errorf("avviso: %q", msg)
	}
	// La manutenzione automatica su una destinazione spenta si rimanda, senza
	// segnarla come danneggiata.
	if err := a.maintenance("check", []string{d2}, true); err != nil {
		t.Error(err)
	}
	if ds := a.state.Dests[d2]; ds.LastCheckStatus != "ok" || ds.RetryAfter.Before(time.Now()) {
		t.Errorf("manutenzione: %+v", ds)
	}
}

func TestMoveVaultToAnotherDestination(t *testing.T) {
	if platform.FindRclone() == "" {
		t.Skip("serve rclone")
	}
	a, d1, d2, root1, root2, stop2 := twoServers(t)
	// L'unità esiste già sulla prima destinazione, con un file dentro.
	sec, _ := vault.NewSecret()
	enc, err := sealProtect(sec, goodCode)
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(root1, "v")
	_ = a.UpdateConfig(func(c *config.Config) error {
		c.Vault = config.Vault{Enabled: true, Destination: d1, Path: old, Drive: "R", CacheMaxSize: "1G", KeyEnc: enc}
		return nil
	})
	_ = os.MkdirAll(filepath.Join(old, "sotto"), 0o700)
	_ = os.WriteFile(filepath.Join(old, "sotto", "cifrato"), []byte("dati"), 0o600)

	move := func(dest, path, code string, cp bool) error {
		return a.vaultSettings(config.Vault{Destination: dest, Path: path, Drive: "S", CacheMaxSize: "2G"}, code, cp)
	}
	new := filepath.Join(root2, "v")
	if move(d2, new, "sbagliato", true) == nil || a.store.Get().Vault.Destination != d1 {
		t.Fatal("spostata con il codice sbagliato")
	}
	if move(d1, old+"/dentro", goodCode, true) == nil {
		t.Error("copia dentro sé stessa accettata")
	}
	if err := move(d2, new, goodCode, true); err != nil {
		t.Fatal(err)
	}
	if v := a.store.Get().Vault; v.Destination != d2 || v.Path != new || v.Drive != "S" || v.KeyEnc != enc {
		t.Errorf("unità: %+v", v)
	}
	for _, p := range []string{old, new} {
		if b, _ := os.ReadFile(filepath.Join(p, "sotto", "cifrato")); string(b) != "dati" {
			t.Errorf("manca il file in %s", p)
		}
	}
	if a.RemoveDestination(d2) == nil {
		t.Error("tolta la destinazione dell'unità")
	}
	for i := 0; i < 100 && a.vaultStatus().Busy != ""; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	_ = a.vaultLock()
	// Se la nuova destinazione non risponde, resta tutto com'era.
	_ = a.UpdateConfig(func(c *config.Config) error { c.Vault.Destination, c.Vault.Path = d1, old; return nil })
	stop2()
	if move(d2, new, goodCode, true) == nil || a.store.Get().Vault.Destination != d1 {
		t.Error("spostata su una destinazione spenta")
	}
	_ = a.vaultLock()
}
