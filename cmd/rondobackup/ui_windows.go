//go:build windows

package main

import (
	"rondobackup/internal/app"
	"rondobackup/internal/gui"
	"rondobackup/internal/ui"
)

// runUI avvia la finestra nativa con l'icona nella tray (bloccante).
func runUI(a *app.App, srv *ui.Server, background bool, onExit func()) {
	gui.Run(a, gui.Options{
		WebTab:       func(tab string) { openURL(a, srv.TabURL(tab)) },
		ShowWindow:   !background && !a.VaultStatus().Configured,
		AskVaultCode: a.VaultStatus().Configured,
		OnExit:       onExit,
	})
}

func quitUI() { gui.Quit() }
