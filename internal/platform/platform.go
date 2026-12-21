// Package platform raccoglie le funzioni dipendenti dal sistema operativo.
package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// AppName è il nome dell'applicazione.
const AppName = "RondoBackup"

// DataDir restituisce la cartella dei dati (es. %APPDATA%\RondoBackup).
func DataDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, AppName)
}

// CacheDir restituisce la cartella della cache di restic.
func CacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return filepath.Join(DataDir(), "cache")
	}
	return filepath.Join(dir, AppName, "restic-cache")
}

// FindRestic cerca restic accanto all'eseguibile, nella cartella dati o nel PATH.
func FindRestic() string {
	name := "restic"
	if runtime.GOOS == "windows" {
		name = "restic.exe"
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), name))
	}
	candidates = append(candidates, filepath.Join(DataDir(), "bin", name))
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

// FindRclone cerca rclone accanto all'eseguibile, nella cartella dati o nel PATH.
func FindRclone() string {
	name := "rclone"
	if runtime.GOOS == "windows" {
		name = "rclone.exe"
	}
	if exe, err := os.Executable(); err == nil {
		if p := filepath.Join(filepath.Dir(exe), name); fileExists(p) {
			return p
		}
	}
	if p := filepath.Join(DataDir(), "bin", name); fileExists(p) {
		return p
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// VaultMountPoint restituisce il punto di montaggio dell'unità cifrata:
// la lettera di unità su Windows, ~/RondoVault altrove.
func VaultMountPoint(drive string) string {
	if runtime.GOOS == "windows" {
		return drive + ":"
	}
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, "RondoVault")
	_ = os.MkdirAll(p, 0o700)
	return p
}

// VaultCacheDir restituisce la cartella della cache dell'unità cifrata.
func VaultCacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return filepath.Join(DataDir(), "vault-cache")
	}
	return filepath.Join(dir, AppName, "vault-cache")
}

// FindSSH cerca il client OpenSSH (su Windows è incluso nel sistema).
func FindSSH() string {
	if runtime.GOOS == "windows" {
		sys := filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH", "ssh.exe")
		if _, err := os.Stat(sys); err == nil {
			return sys
		}
	}
	if p, err := exec.LookPath("ssh"); err == nil {
		return p
	}
	return ""
}
