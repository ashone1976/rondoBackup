//go:build !windows

package main

import (
	"time"

	"rondobackup/internal/app"
	"rondobackup/internal/tray"
	"rondobackup/internal/ui"
)

// runUI avvia l'icona nella tray e apre il pannello web (bloccante).
func runUI(a *app.App, srv *ui.Server, background bool, onExit func()) {
	open := func() { openURL(a, srv.URL()) }
	openVault := func() { openURL(a, srv.VaultURL()) }
	// All'avvio si chiede il codice dell'unità cifrata, se configurata.
	if a.VaultStatus().Configured {
		go func() { time.Sleep(700 * time.Millisecond); openVault() }()
	} else if !background {
		go func() { time.Sleep(700 * time.Millisecond); open() }()
	}
	tray.Run(a, open, openVault, onExit)
}

func quitUI() { tray.Quit() }
