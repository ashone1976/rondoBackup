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
