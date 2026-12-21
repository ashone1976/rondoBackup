// Package update scarica e installa le nuove versioni pubblicate su GitHub.
//
// Ogni release contiene SHA256SUMS (hash dello zip) e SHA256SUMS.sig, la firma
// Ed25519 di SHA256SUMS. La chiave pubblica è incorporata nell'eseguibile: una
// release non firmata o manomessa viene rifiutata.
package update

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Repo è il repository GitHub delle release.
const Repo = "ashone1976/rondoBackup"

// PublicKey è la chiave pubblica Ed25519 che firma le release.
const PublicKey = "CgQgcmx4IxLptY6+SQSKaXhJMMkHwPgtsnSG2iPG0ZU="

// Release descrive una versione disponibile.
type Release struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	URL     string `json:"url"`
	zipURL  string
	sumsURL string
	sigURL  string
	zipName string
}

var client = &http.Client{Timeout: 10 * time.Minute}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "RondoBackup-updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return resp, nil
}

// Latest restituisce l'ultima release pubblicata.
func Latest(ctx context.Context) (*Release, error) {
	url := "https://api.github.com/repos/" + Repo + "/releases/latest"
	// Solo per i test: la firma viene verificata comunque con la chiave incorporata.
	if u := os.Getenv("RONDOBACKUP_UPDATE_URL"); u != "" {
		url = u
	}
	resp, err := get(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("controllo aggiornamenti: %w", err)
	}
	defer resp.Body.Close()
	var gr struct {
		TagName string `json:"tag_name"`
		Body    string `json:"body"`
		HTMLURL string `json:"html_url"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&gr); err != nil {
		return nil, err
	}
	r := &Release{Version: gr.TagName, Notes: gr.Body, URL: gr.HTMLURL}
	for _, a := range gr.Assets {
		switch {
		case a.Name == "SHA256SUMS":
			r.sumsURL = a.URL
		case a.Name == "SHA256SUMS.sig":
			r.sigURL = a.URL
		case strings.HasSuffix(a.Name, "-windows-amd64.zip"):
			r.zipURL, r.zipName = a.URL, a.Name
		}
	}
	if r.zipURL == "" || r.sumsURL == "" || r.sigURL == "" {
		return nil, errors.New("la release " + r.Version + " non è firmata o è incompleta")
	}
	return r, nil
}

// Newer indica se la versione a è successiva a b (formato vX.Y.Z).
func Newer(a, b string) bool {
	pa, pb := parse(a), parse(b)
	if pa == nil {
		return false
	}
	if pb == nil {
		return true // versione di sviluppo
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parse(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		return nil // pre-release o build locale: non confrontabile
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}

// VerifySums controlla la firma di SHA256SUMS e restituisce l'hash atteso per name.
func VerifySums(sums, sig []byte, name string) (string, error) {
	pub, err := base64.StdEncoding.DecodeString(PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return "", errors.New("chiave pubblica di aggiornamento non valida")
	}
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil {
		return "", errors.New("firma non leggibile")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), sums, s) {
		return "", errors.New("FIRMA NON VALIDA: aggiornamento rifiutato")
	}
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", errors.New(name + " non presente in SHA256SUMS")
}

func fetch(ctx context.Context, url string, max int64) ([]byte, error) {
	resp, err := get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

// Download scarica lo zip della release, verifica firma e hash e lo estrae
// in dir. Restituisce la cartella con i nuovi eseguibili.
func Download(ctx context.Context, r *Release, dir string) (string, error) {
	sums, err := fetch(ctx, r.sumsURL, 64<<10)
	if err != nil {
		return "", err
	}
	sig, err := fetch(ctx, r.sigURL, 4<<10)
	if err != nil {
		return "", err
	}
	want, err := VerifySums(sums, sig, r.zipName)
	if err != nil {
		return "", err
	}
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	zipPath := filepath.Join(dir, r.zipName)
	resp, err := get(ctx, r.zipURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	f, err := os.Create(zipPath)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 1<<30)); err != nil {
		f.Close()
		return "", err
	}
	f.Close()
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return "", fmt.Errorf("hash dello zip errato (%s invece di %s): aggiornamento rifiutato", got, want)
	}
	out := filepath.Join(dir, "files")
	if err := unzipFlat(zipPath, out); err != nil {
		return "", err
	}
	for _, n := range []string{"RondoBackup.exe", "restic.exe", "rclone.exe"} {
		if _, err := os.Stat(filepath.Join(out, n)); err != nil {
			return "", fmt.Errorf("%s mancante nell'aggiornamento", n)
		}
	}
	return out, nil
}

// unzipFlat estrae solo i file di primo livello della cartella principale dello zip.
func unzipFlat(zipPath, out string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := filepath.Base(filepath.FromSlash(f.Name))
		if name == "." || name == ".." || strings.ContainsAny(name, `/\:`) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		w, err := os.OpenFile(filepath.Join(out, name), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(w, io.LimitReader(rc, 1<<30))
		rc.Close()
		w.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Apply sostituisce gli eseguibili in installDir con quelli in newDir.
// Su Windows un eseguibile in uso può essere rinominato ma non sovrascritto:
// i vecchi file diventano *.old e vengono cancellati al riavvio successivo.
func Apply(newDir, installDir string) error {
	names := []string{"restic.exe", "rclone.exe", "disinstalla.ps1", "installa.ps1", "RondoBackup.exe"}
	var done []string
	for _, n := range names {
		src := filepath.Join(newDir, n)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		dst := filepath.Join(installDir, n)
		old := dst + ".old"
		_ = os.Remove(old)
		if _, err := os.Stat(dst); err == nil {
			if err := os.Rename(dst, old); err != nil {
				rollback(installDir, done)
				return fmt.Errorf("%s in uso: %w", n, err)
			}
		}
		if err := copyFile(src, dst); err != nil {
			_ = os.Rename(old, dst)
			rollback(installDir, done)
			return err
		}
		done = append(done, n)
	}
	return nil
}

func rollback(dir string, names []string) {
	for _, n := range names {
		dst := filepath.Join(dir, n)
		_ = os.Remove(dst)
		_ = os.Rename(dst+".old", dst)
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Cleanup cancella i file *.old lasciati da un aggiornamento precedente.
func Cleanup(installDir string) {
	matches, _ := filepath.Glob(filepath.Join(installDir, "*.old"))
	for _, m := range matches {
		_ = os.Remove(m)
	}
}
