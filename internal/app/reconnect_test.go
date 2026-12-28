package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"rondobackup/internal/config"
	"rondobackup/internal/platform"
	"rondobackup/internal/vault"
)

// Un PC nuovo ritrova l'unità creata su un altro con le chiavi del kit.
func TestReconnectVaultOnNewPC(t *testing.T) {
	if platform.FindRclone() == "" {
		t.Skip("serve rclone")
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
	port, _ := sshServer(t, pub)
	root := t.TempDir()
	id, err := a.SaveDestination(config.Storage{Name: "Box", Host: "127.0.0.1", Port: port, User: "root", Path: filepath.Join(root, "repo")})
	if err != nil {
		t.Fatal(err)
	}
	fp, err := a.ProbeHostKey(id)
	if err == nil {
		err = a.ConfirmHostKey(id, fp)
	}
	if err != nil {
		t.Fatal(err)
	}

	// I file messi nell'unità dal vecchio PC.
	sec, _ := vault.NewSecret()
	k1, k2 := sec.Passwords()
	rel := filepath.Join(root, "rondovault", "vecchio")[1:]
	v := config.Vault{Destination: id, Path: "/" + rel, Drive: "R", CacheMaxSize: "1G"}
	src := t.TempDir()
	_ = os.WriteFile(filepath.Join(src, "lettera.txt"), []byte("ciao"), 0o600)
	_ = os.Mkdir(filepath.Join(src, "documenti"), 0o700)
	obscure := func(k string) string {
		cmd := exec.Command(platform.FindRclone(), "obscure", "--", k)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out[:len(out)-1])
	}
	cp := exec.Command(platform.FindRclone(), "copy", "--create-empty-src-dirs", src, ":crypt:")
	cp.Env = append(os.Environ(), "RCLONE_CONFIG="+os.DevNull, "RCLONE_CRYPT_REMOTE=/"+rel, "RCLONE_CRYPT_FILENAME_ENCODING=base32768",
		"RCLONE_CRYPT_PASSWORD="+obscure(k1), "RCLONE_CRYPT_PASSWORD2="+obscure(k2))
	if out, err := cp.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}

	// Creare un'unità nuova lì renderebbe illeggibili quei file.
	if _, err := a.vaultCreate(v, goodCode); !errors.Is(err, errVaultFolderUsed) {
		t.Errorf("creazione su una cartella piena: %v", err)
	}
	other, _ := vault.NewSecret()
	o1, o2 := other.Passwords()
	if err := a.vaultReconnect(v, o1, o2, goodCode); !errors.Is(err, errVaultKeys) {
		t.Errorf("chiavi di un'altra unità: %v", err)
	}
	empty := v
	empty.Path += "-inesistente"
	if err := a.vaultReconnect(empty, k1, k2, goodCode); !errors.Is(err, errVaultEmpty) {
		t.Errorf("cartella inesistente: %v", err)
	}
	if a.vaultStatus().Configured {
		t.Fatal("un tentativo fallito ha lasciato l'unità configurata")
	}
	if _, err := os.Stat("/" + rel + "-inesistente"); err == nil {
		t.Error("un tentativo fallito ha creato la cartella sul server")
	}

	if err := a.vaultReconnect(v, k1, k2, goodCode); err != nil {
		t.Fatal(err)
	}
	got, err := a.readSecret(goodCode)
	if err != nil || *got != *sec {
		t.Errorf("chiave salvata: %v", err)
	}
	for i := 0; i < 100 && a.vaultStatus().Busy != ""; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	_ = a.vaultLock()
	if b, _ := os.ReadDir("/" + rel); len(b) != 2 {
		t.Errorf("sul server ci sono %d elementi invece di 2", len(b))
	}
}
