// RondoBackup: backup cifrati verso Hetzner Storage Box, con icona nella tray.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"rondobackup/internal/app"
	"rondobackup/internal/platform"
	"rondobackup/internal/tray"
	"rondobackup/internal/ui"
	"rondobackup/internal/update"
)

var version = "dev"

func main() {
	background := flag.Bool("background", false, "avvia senza aprire il pannello (usato all'avvio di Windows)")
	dataDir := flag.String("data", platform.DataDir(), "cartella dei dati di configurazione")
	replace := flag.Bool("replace", false, "attende la chiusura della copia precedente (riavvio come amministratore)")
	quit := flag.Bool("quit", false, "chiude in modo pulito la copia in esecuzione e termina")
	headless := flag.Bool("headless", false, "nessuna icona nella tray: stampa l'indirizzo del pannello (per server o test)")
	flag.Parse()

	if *quit {
		if !platform.SignalQuit() {
			os.Exit(1)
		}
		return
	}

	release, first := platform.SingleInstance()
	for i := 0; !first && *replace && i < 30; i++ {
		time.Sleep(500 * time.Millisecond)
		release, first = platform.SingleInstance()
	}
	if !first {
		fatal("RondoBackup è già in esecuzione: cerca l'icona dello scudo nella barra delle applicazioni.")
	}
	defer release()

	a, err := app.New(*dataDir)
	if err != nil {
		fatal("Avvio non riuscito: " + err.Error())
	}
	a.Logger.Printf("RondoBackup %s avviato (amministratore: %v)", version, platform.IsElevated())
	a.Version = version
	if exe, err := os.Executable(); err == nil {
		update.Cleanup(filepath.Dir(exe))
	}
	platform.SetInstalledVersion(version)
	if cfg := a.Store.Get(); cfg.Autostart {
		// Con l'avvio come amministratore ci pensa l'attività pianificata.
		if err := platform.SetAutostart(!cfg.AutostartAdmin); err != nil {
			a.Logger.Printf("avvio automatico: %v", err)
		}
	}

	iconPath := filepath.Join(*dataDir, "icon.png")
	if err := os.WriteFile(iconPath, tray.IconPNG(), 0o644); err == nil {
		_ = platform.RegisterNotifications(iconPath)
	}
	// Allo spegnimento di Windows: interrompe i backup e chiude l'unità cifrata
	// dopo aver caricato le modifiche.
	platform.OnShutdown("RondoBackup sta caricando le ultime modifiche dell'unità cifrata", func() {
		a.Logger.Printf("chiusura di Windows: blocco dell'unità cifrata")
		a.Cancel()
		_ = a.VaultLock()
	})

	srv, err := ui.Start(a)
	if err != nil {
		fatal("Pannello non avviato: " + err.Error())
	}
	open := func() {
		if err := platform.OpenURL(srv.URL()); err != nil {
			a.Logger.Printf("apertura browser: %v", err)
		}
	}
	openVault := func() {
		if err := platform.OpenURL(srv.VaultURL()); err != nil {
			a.Logger.Printf("apertura browser: %v", err)
		}
	}

	srv.Quit = func() { os.Exit(0) }
	a.Quit = func() { a.Cancel(); _ = a.VaultLock(); os.Exit(0) }
	stop := make(chan struct{})
	go a.Scheduler(stop)
	if version != "dev" {
		go a.UpdateLoop(stop)
	}

	if *headless {
		fmt.Println(srv.URL())
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		<-sig
		a.Cancel()
		_ = a.VaultLock()
		close(stop)
		return
	}
	// All'avvio si chiede il codice dell'unità cifrata, se configurata.
	if a.VaultStatus().Configured {
		go func() {
			time.Sleep(700 * time.Millisecond)
			openVault()
		}()
	} else if !*background {
		go func() {
			time.Sleep(700 * time.Millisecond)
			open()
		}()
	}
	srv.Quit = func() {
		a.Cancel()
		_ = a.VaultLock()
		tray.Quit()
	}
	a.Quit = srv.Quit
	platform.ListenQuit(func() {
		a.Logger.Printf("chiusura richiesta da un'altra istanza (installazione)")
		srv.Quit()
	})
	tray.Run(a, open, openVault, func() {
		close(stop)
		a.Logger.Printf("RondoBackup chiuso")
	})
}

func fatal(msg string) {
	platform.MessageBox("RondoBackup", msg)
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}
