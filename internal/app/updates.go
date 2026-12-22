package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"rondobackup/internal/platform"
	"rondobackup/internal/update"
)

// UpdateStatus descrive lo stato degli aggiornamenti.
type UpdateStatus struct {
	Current   string    `json:"current"`
	Available string    `json:"available"`
	Notes     string    `json:"notes"`
	URL       string    `json:"url"`
	Checked   time.Time `json:"checked"`
	Error     string    `json:"error"`
	Busy      bool      `json:"busy"`
}

// UpdateStatus restituisce lo stato degli aggiornamenti.
func (a *App) UpdateStatus() UpdateStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := UpdateStatus{Current: a.Version, Checked: a.updChecked, Error: a.updErr, Busy: a.updBusy}
	if a.updRel != nil && update.Newer(a.updRel.Version, a.Version) {
		st.Available, st.Notes, st.URL = a.updRel.Version, a.updRel.Notes, a.updRel.URL
	}
	return st
}

// CheckUpdate controlla se c'è una nuova versione su GitHub.
func (a *App) CheckUpdate() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	rel, err := update.Latest(ctx)
	a.mu.Lock()
	a.updChecked = time.Now()
	if err != nil {
		a.updErr = err.Error()
		a.mu.Unlock()
		return err
	}
	a.updErr = ""
	isNew := update.Newer(rel.Version, a.Version) && (a.updRel == nil || a.updRel.Version != rel.Version)
	a.updRel = rel
	a.mu.Unlock()
	if isNew {
		a.logger.Printf("aggiornamento disponibile: %s", rel.Version)
		_ = platform.Notify("Aggiornamento disponibile", "RondoBackup "+rel.Version+": installalo da Impostazioni nel pannello.")
		a.changed()
	}
	return nil
}

// UpdateLoop controlla gli aggiornamenti un minuto dopo l'avvio e poi ogni 12 ore.
func (a *App) UpdateLoop(stop <-chan struct{}) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if err := a.CheckUpdate(); err != nil {
				a.logger.Printf("controllo aggiornamenti: %v", err)
			}
			t.Reset(12 * time.Hour)
		}
	}
}

// InstallUpdate scarica la nuova versione, ne verifica la firma, chiude
// l'unità cifrata, sostituisce gli eseguibili e riavvia l'app.
func (a *App) InstallUpdate() error {
	a.mu.Lock()
	rel := a.updRel
	if a.updBusy {
		a.mu.Unlock()
		return errors.New("aggiornamento già in corso")
	}
	if rel == nil || !update.Newer(rel.Version, a.Version) {
		a.mu.Unlock()
		return errors.New("nessun aggiornamento disponibile")
	}
	a.updBusy = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.updBusy = false
		a.mu.Unlock()
	}()
	if a.busy() {
		return ErrBusy
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	installDir := filepath.Dir(exe)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	a.logger.Printf("download aggiornamento %s", rel.Version)
	newDir, err := update.Download(ctx, rel, filepath.Join(filepath.Dir(platform.CacheDir()), "update"))
	if err != nil {
		a.setUpdErr(err)
		return err
	}
	a.logger.Printf("firma e hash di %s verificati", rel.Version)
	if err := a.vaultLock(); err != nil {
		a.logger.Printf("aggiornamento: %v", err)
	}
	if err := update.Apply(newDir, installDir); err != nil {
		a.setUpdErr(err)
		return err
	}
	a.logger.Printf("aggiornato a %s, riavvio", rel.Version)
	cmd := exec.Command(exe, "--replace")
	if err := cmd.Start(); err != nil {
		return err
	}
	if a.Quit != nil {
		go a.Quit()
	}
	return nil
}

func (a *App) setUpdErr(err error) {
	a.mu.Lock()
	a.updErr = err.Error()
	a.mu.Unlock()
	a.logger.Printf("aggiornamento: %v", err)
}
