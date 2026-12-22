// Package tray gestisce l'icona nella barra delle applicazioni.
package tray

import (
	"embed"
	"runtime"
	"sync"

	"fyne.io/systray"

	"rondobackup/internal/app"
	"rondobackup/internal/platform"
)

//go:embed icons
var icons embed.FS

func icon(name string) []byte {
	ext := ".png"
	if runtime.GOOS == "windows" {
		ext = ".ico"
	}
	b, _ := icons.ReadFile("icons/" + name + ext)
	return b
}

// Run avvia la tray (bloccante, va chiamata dal goroutine principale).
// openPanel apre il pannello nel browser; onExit viene chiamata all'uscita.
func Run(a *app.App, openPanel, openVault func(), onExit func()) {
	systray.Run(func() { onReady(a, openPanel, openVault) }, onExit)
}

func onReady(a *app.App, openPanel, openVault func()) {
	systray.SetIcon(icon("setup"))
	systray.SetTitle("")
	systray.SetTooltip(platform.AppName)
	systray.SetOnTapped(openPanel)

	mOpen := systray.AddMenuItem("Apri RondoBackup", "Apri il pannello di controllo")
	mStatus := systray.AddMenuItem("…", "")
	mStatus.Disable()
	systray.AddSeparator()
	mRunAll := systray.AddMenuItem("Esegui tutti i backup ora", "")
	mCancel := systray.AddMenuItem("Interrompi operazione in corso", "")
	mCancel.Disable()
	systray.AddSeparator()
	mUnlock := systray.AddMenuItem("Sblocca unità cifrata…", "Inserisci il codice per montare l'unità")
	mLock := systray.AddMenuItem("Blocca unità cifrata", "Carica le modifiche e smonta l'unità")
	mUnlock.Hide()
	mLock.Hide()
	systray.AddSeparator()
	mLog := systray.AddMenuItem("Apri cartella registro", "")
	mQuit := systray.AddMenuItem("Esci", "Chiudi RondoBackup (i backup pianificati non verranno eseguiti)")

	show := func(m *systray.MenuItem, on bool) {
		if on {
			m.Show()
		} else {
			m.Hide()
		}
	}
	var mu sync.Mutex
	last := app.Status(-1)
	update := func(s app.Status, msg string) {
		mu.Lock()
		defer mu.Unlock()
		if s != last {
			name := map[app.Status]string{app.StatusIdle: "ok", app.StatusRunning: "run", app.StatusError: "error", app.StatusSetup: "setup"}[s]
			systray.SetIcon(icon(name))
			last = s
			if s == app.StatusRunning {
				mCancel.Enable()
			} else {
				mCancel.Disable()
			}
		}
		systray.SetTooltip(platform.AppName + " – " + msg)
		mStatus.SetTitle(msg)
		for _, m := range []*systray.MenuItem{mRunAll, mCancel} {
			show(m, a.View() != app.ViewLocked)
		}
		show(mLog, a.LogDir() != "")
		vs := a.VaultStatus()
		switch {
		case !vs.Configured:
			mUnlock.Hide()
			mLock.Hide()
		case vs.Mounted || vs.Busy != "":
			mUnlock.Hide()
			mLock.Show()
		default:
			mUnlock.Show()
			mLock.Hide()
		}
	}
	a.OnChange = update
	update(a.OverallStatus())

	go func() {
		for {
			select {
			case <-mOpen.ClickedCh:
				openPanel()
			case <-mRunAll.ClickedCh:
				go a.RunAll()
			case <-mCancel.ClickedCh:
				a.Cancel()
			case <-mUnlock.ClickedCh:
				openVault()
			case <-mLock.ClickedCh:
				go a.VaultLock()
			case <-mLog.ClickedCh:
				if dir := a.LogDir(); dir != "" {
					_ = platform.OpenFolder(dir)
				}
			case <-mQuit.ClickedCh:
				mQuit.Disable()
				go func() {
					// Prima di uscire carica le modifiche e smonta l'unità cifrata.
					a.Shutdown()
					systray.Quit()
				}()
			}
		}
	}()
}

// Quit chiude la tray e l'applicazione.
func Quit() { systray.Quit() }

// IconPNG restituisce l'icona dell'app in PNG (per le notifiche).
func IconPNG() []byte {
	b, _ := icons.ReadFile("icons/run.png")
	return b
}

// IconICO restituisce un'icona di stato (ok, run, error, setup) in formato .ico.
func IconICO(name string) []byte {
	b, _ := icons.ReadFile("icons/" + name + ".ico")
	return b
}

// IconPNGNamed restituisce un'icona di stato (ok, run, error, setup) in PNG.
func IconPNGNamed(name string) []byte {
	b, _ := icons.ReadFile("icons/" + name + ".png")
	return b
}
