//go:build windows

package gui

import (
	"fmt"
	"os"
	"strings"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"

	"rondobackup/internal/app"
	"rondobackup/internal/config"
	"rondobackup/internal/platform"
)

// async esegue fn fuori dal thread della finestra e poi done sul thread della
// finestra, disattivando il bottone nel frattempo.
func (u *ui) async(b *btn, fn func() error, done func(error)) {
	if b != nil {
		b.setEnabled(false)
	}
	go func() {
		err := fn()
		u.wapp.Synchronize(func() {
			if b != nil {
				b.setEnabled(true)
			}
			done(err)
		})
	}()
}

// reopenSection ricrea la pagina aperta (per esempio quando l'unità passa da
// "da creare" a "creata" e la pagina cambia forma).
func (u *ui) reopenSection() {
	sec := u.curSec
	if sec == nil {
		return
	}
	u.curSec = nil
	u.openSection(sec)
}

// showKit mostra un kit di recupero con la possibilità di salvarlo su file.
func (u *ui) showKit(title, kit, fileName string) {
	var dlg *walk.Dialog
	var okBtn *walk.PushButton
	text := strings.ReplaceAll(kit, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\n", "\r\n")
	_ = Dialog{
		AssignTo: &dlg, Title: title, Icon: u.logoIcon,
		Font:          Font{Family: fontBody, PointSize: 10},
		DefaultButton: &okBtn,
		MinSize:       Size{Width: 640, Height: 520},
		Layout:        VBox{Margins: Margins{Left: 24, Top: 18, Right: 24, Bottom: 16}, Spacing: 10},
		Children: []Widget{
			Label{Text: title + ".", Font: Font{Family: fontHeavy, PointSize: 20}, TextColor: rondoNotte},
			Label{Text: wrap("Stampalo o salvalo su una chiavetta, adesso, e conservalo lontano dal PC. Contiene la chiave: senza, i file non sono recuperabili da nessuno. Poi non lasciarne copie sul PC.", 90)},
			TextEdit{Text: text, ReadOnly: true, VScroll: true, Font: Font{Family: "Consolas", PointSize: 9}, StretchFactor: 100},
			Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
				PushButton{Text: "Salva come file…", OnClicked: func() {
					fd := walk.FileDialog{Title: "Salva il kit di recupero", Filter: "Testo (*.txt)|*.txt", FilePath: fileName}
					if ok, _ := fd.ShowSave(dlg); ok && fd.FilePath != "" {
						p := fd.FilePath
						if !strings.HasSuffix(strings.ToLower(p), ".txt") {
							p += ".txt"
						}
						if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
							walk.MsgBox(dlg, platform.AppName, err.Error(), walk.MsgBoxOK|walk.MsgBoxIconError)
						}
					}
				}},
				PushButton{Text: "Copia", OnClicked: func() { _ = walk.Clipboard().SetText(text) }},
				HSpacer{},
				PushButton{AssignTo: &okBtn, Text: "L'ho conservato", OnClicked: func() { dlg.Accept() }},
			}},
		},
	}.Create(u.mw)
	if dlg != nil {
		dlg.Run()
	}
}

// ---------- Unità cifrata ----------

func (u *ui) vaultWidgets() []Widget {
	vs := u.a.VaultStatus()
	if !vs.Configured {
		return u.vaultCreateWidgets()
	}
	vc := u.a.Store.Get().Vault
	var (
		state, info           *walk.Label
		msg                   *walk.Label
		oldC, newC, newC2     *walk.LineEdit
		vPath, vDrive, vCache *walk.LineEdit
		kitCode, forgetCode   *walk.LineEdit
		lastVS                app.VaultStatus
		loaded                bool
	)
	fb, setMsg := feedback(&msg)
	unlockW, unlockB := u.button("Sblocca…", true, u.askVaultCode)
	openW, openB := u.button("Apri in Esplora risorse", false, u.openVaultDrive)
	lockW, lockB := u.button("Blocca", false, u.vaultButton)
	show := func() {
		if state == nil || state.IsDisposed() {
			return
		}
		st := u.a.VaultStatus()
		if !st.Configured {
			u.reopenSection()
			return
		}
		if loaded && st == lastVS {
			return
		}
		loaded, lastVS = true, st
		drive := platform.VaultMountPoint(st.Drive)
		s := "Bloccata"
		switch {
		case st.Busy == "mounting":
			s = "Apertura in corso…"
		case st.Busy == "unmounting":
			s = fmt.Sprintf("Caricamento e chiusura in corso (%d file in attesa)…", st.Pending)
		case st.Mounted:
			s = "Aperta in " + drive
			if st.Pending > 0 {
				s += fmt.Sprintf(" · %d file in caricamento", st.Pending)
			}
		}
		_ = state.SetText(s)
		lines := []string{"Cartella sullo Storage Box: " + st.Path, "Lettera: " + drive}
		if st.Error != "" {
			lines = append(lines, "Ultimo problema: "+st.Error)
		}
		_ = info.SetText(strings.Join(lines, "\r\n"))
		unlockB.setEnabled(!st.Mounted && st.Busy == "")
		openB.setEnabled(st.Mounted)
		lockB.setEnabled(st.Mounted && st.Busy == "")
	}
	var changeB, setB, kitB, forgetB *btn
	var changeW, setW, kitW, forgetW Widget
	changeW, changeB = u.button("Cambia codice", false, func() {
		if newC.Text() != newC2.Text() {
			setMsg("I due nuovi codici non coincidono.", true)
			return
		}
		o, n := oldC.Text(), newC.Text()
		u.async(changeB, func() error { return u.a.VaultChangeCode(o, n) }, func(err error) {
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			for _, e := range []*walk.LineEdit{oldC, newC, newC2} {
				_ = e.SetText("")
			}
			setMsg("Codice cambiato.", false)
		})
	})
	setW, setB = u.button("Salva", false, func() {
		p, d, c := strings.TrimSpace(vPath.Text()), strings.ToUpper(strings.TrimSpace(vDrive.Text())), strings.TrimSpace(vCache.Text())
		u.async(setB, func() error { return u.a.VaultSettings(p, d, c) }, func(err error) {
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			setMsg("Impostazioni dell'unità salvate.", false)
			loaded = false
			show()
		})
	})
	kitW, kitB = u.button("Mostra il kit", false, func() {
		c := kitCode.Text()
		var kit string
		u.async(kitB, func() (err error) { kit, err = u.a.VaultKit(c); return }, func(err error) {
			_ = kitCode.SetText("")
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			setMsg(" ", false)
			u.showKit("Kit di recupero dell'unità", kit, "RondoBackup-kit-unita.txt")
		})
	})
	forgetW, forgetB = u.button("Scollega da questo PC", false, func() {
		if walk.MsgBox(u.mw, platform.AppName, "Scollegare l'unità da questo PC?\n\nI file sul server restano, ma per ricollegarla servirà il kit di recupero.", walk.MsgBoxYesNo|walk.MsgBoxIconWarning) != walk.DlgCmdYes {
			return
		}
		c := forgetCode.Text()
		u.async(forgetB, func() error { return u.a.VaultForget(c) }, func(err error) {
			_ = forgetCode.SetText("")
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			u.reopenSection()
		})
	})
	u.pageInit, u.pageRefresh = show, show

	w := u.pageTitle("Unità cifrata " + platform.VaultMountPoint(vc.Drive))
	return append(w,
		u.card("", nil, true, 0,
			Label{AssignTo: &state, Font: Font{Family: fontBody, PointSize: 14, Bold: true}, TextColor: u.th.text},
			Label{AssignTo: &info, TextColor: u.th.muted},
			buttonRow(unlockW, openW, lockW),
		),
		fb,
		u.card("Cambia codice", nil, true, 0,
			formRow("Codice attuale", LineEdit{AssignTo: &oldC, PasswordMode: true}),
			formRow("Nuovo codice", LineEdit{AssignTo: &newC, PasswordMode: true, CueBanner: "almeno 8 caratteri"}),
			formRow("Ripeti il nuovo", LineEdit{AssignTo: &newC2, PasswordMode: true}),
			buttonRow(changeW),
		),
		u.card("Cartella remota, lettera e cache", nil, true, 0,
			u.note("Da cambiare solo con l'unità bloccata, per esempio dopo aver spostato i file su un altro sub-account. La chiave non cambia."),
			formRow("Cartella sullo Storage Box", LineEdit{AssignTo: &vPath, Text: vc.Path}),
			formRow("Lettera e cache massima",
				LineEdit{AssignTo: &vDrive, Text: vc.Drive, MaxLength: 1, MaxSize: Size{Width: 40}},
				LineEdit{AssignTo: &vCache, Text: vc.CacheMaxSize, MaxSize: Size{Width: 80}},
				HSpacer{}),
			buttonRow(setW),
		),
		u.card("Kit di recupero dell'unità", nil, true, 0,
			formRow("Codice", LineEdit{AssignTo: &kitCode, PasswordMode: true}, kitW),
		),
		u.card("Scollega da questo PC", nil, true, 0,
			u.note("Rimuove la chiave da questo PC. I file sul server restano e si possono ricollegare solo con il kit di recupero."),
			formRow("Codice", LineEdit{AssignTo: &forgetCode, PasswordMode: true}, forgetW),
		),
	)
}

func (u *ui) vaultCreateWidgets() []Widget {
	var (
		path, drive, cache, code, code2 *walk.LineEdit
		msg                             *walk.Label
		createB                         *btn
		createW                         Widget
	)
	fb, setMsg := feedback(&msg)
	createW, createB = u.button("Crea e sblocca", true, func() {
		if code.Text() != code2.Text() {
			setMsg("I due codici non coincidono.", true)
			return
		}
		p, d, c, k := strings.TrimSpace(path.Text()), strings.ToUpper(strings.TrimSpace(drive.Text())), strings.TrimSpace(cache.Text()), code.Text()
		var kit string
		setMsg("Creazione dell'unità…", false)
		u.async(createB, func() (err error) { kit, err = u.a.VaultCreate(p, d, c, k); return }, func(err error) {
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			_ = code.SetText("")
			_ = code2.SetText("")
			u.showKit("Kit di recupero dell'unità", kit, "RondoBackup-kit-unita.txt")
			u.reopenSection()
		})
	})
	w := u.pageTitle("Unità cifrata")
	return append(w,
		u.card("", nil, true, 0,
			u.note("Una cartella dello Storage Box che compare come disco in Esplora risorse. I file vengono cifrati sul PC prima di partire, contenuto e nomi: sul server non arriva mai niente in chiaro. Serve WinFsp installato una volta (winfsp.dev)."),
		),
		u.card("Crea l'unità", nil, true, 0,
			formRow("Cartella sullo Storage Box", LineEdit{AssignTo: &path, Text: "rondovault/" + strings.ToLower(u.a.Hostname)}),
			formRow("Lettera e cache massima",
				LineEdit{AssignTo: &drive, Text: "R", MaxLength: 1, MaxSize: Size{Width: 40}},
				LineEdit{AssignTo: &cache, Text: "10G", MaxSize: Size{Width: 80}},
				HSpacer{}),
			formRow("Codice di sblocco", LineEdit{AssignTo: &code, PasswordMode: true, CueBanner: "almeno 8 caratteri"}),
			formRow("Ripeti il codice", LineEdit{AssignTo: &code2, PasswordMode: true}),
			u.note("Il codice protegge la chiave salvata su questo PC. La chiave vera è casuale e finisce nel kit di recupero: se dimentichi il codice, solo il kit permette di riaprire i file."),
			buttonRow(createW),
		),
		fb,
	)
}

// ---------- Destinazione ----------

func (u *ui) storageWidgets() []Widget {
	st := u.a.Store.Get().Storage
	if st.Port == 0 {
		st.Port = 23
	}
	compIdx := map[string]int{"auto": 0, "max": 1, "off": 2}[st.Compression]
	var (
		host, user, rpath, pw, existing, pub *walk.LineEdit
		port, limit                          *walk.NumberEdit
		comp                                 *walk.ComboBox
		fpLbl, repoLbl                       *walk.Label
		msg                                  *walk.Label
		probed                               string
	)
	fb, setMsg := feedback(&msg)
	saveStorage := func() error {
		return u.a.SaveStorage(config.Storage{
			Host: strings.TrimSpace(host.Text()), Port: int(port.Value()), User: strings.TrimSpace(user.Text()),
			Path: strings.TrimSpace(rpath.Text()), Compression: []string{"auto", "max", "off"}[max(0, comp.CurrentIndex())],
			LimitUploadKiB: int(limit.Value()),
		})
	}
	var saveB, probeB, confirmB, installB, testB, createB, connectB *btn
	var saveW, probeW, confirmW, installW, testW, createW, connectW Widget
	saveW, saveB = u.button("Salva", true, func() {
		u.async(saveB, saveStorage, func(err error) {
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			setMsg("Dati di accesso salvati.", false)
		})
	})
	showFP := func() {
		cur := u.a.Store.Get().Storage.HostKeyFingerprint
		switch {
		case probed != "" && probed != cur:
			_ = fpLbl.SetText("Impronta letta: " + probed + "\r\nConfrontala con quella pubblicata da Hetzner, poi conferma.")
		case cur != "":
			_ = fpLbl.SetText("Impronta confermata: " + cur)
		default:
			_ = fpLbl.SetText("Nessuna impronta confermata.")
		}
		confirmB.setEnabled(probed != "" && probed != cur)
	}
	probeW, probeB = u.button("Leggi l'impronta", false, func() {
		var fp string
		u.async(probeB, func() (err error) {
			if err = saveStorage(); err != nil {
				return err
			}
			fp, err = u.a.ProbeHostKey()
			return
		}, func(err error) {
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			probed = fp
			setMsg(" ", false)
			showFP()
		})
	})
	confirmW, confirmB = u.button("Confermo, è corretta", true, func() {
		fp := probed
		u.async(confirmB, func() error { return u.a.ConfirmHostKey(fp) }, func(err error) {
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			probed = ""
			setMsg("Impronta del server confermata.", false)
			showFP()
		})
	})
	loadPub := func() {
		go func() {
			p, err := u.a.PublicKey()
			u.wapp.Synchronize(func() {
				if pub == nil || pub.IsDisposed() {
					return
				}
				if err != nil {
					_ = pub.SetText("")
					return
				}
				_ = pub.SetText(p)
			})
		}()
	}
	installW, installB = u.button("Installa la chiave", true, func() {
		p := pw.Text()
		setMsg("Installazione della chiave…", false)
		u.async(installB, func() error { return u.a.InstallKey(p) }, func(err error) {
			_ = pw.SetText("")
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			setMsg("Chiave installata: il PC ora accede senza password.", false)
			loadPub()
		})
	})
	testW, testB = u.button("Prova l'accesso", false, func() {
		setMsg("Prova in corso…", false)
		u.async(testB, u.a.TestKey, func(err error) {
			if err != nil {
				setMsg("Accesso non riuscito: "+err.Error(), true)
				return
			}
			setMsg("Accesso riuscito.", false)
		})
	})
	copyW, _ := u.button("Copia", false, func() { _ = walk.Clipboard().SetText(pub.Text()) })
	showRepo := func() {
		if u.a.Store.Get().Storage.Initialized {
			_ = repoLbl.SetText("Repository collegato.")
		} else {
			_ = repoLbl.SetText("Nessun repository collegato.")
		}
	}
	createW, createB = u.button("Crea un nuovo repository", true, func() {
		if u.a.Store.Get().Storage.Initialized && walk.MsgBox(u.mw, platform.AppName, "C'è già un repository collegato. Crearne uno nuovo?", walk.MsgBoxYesNo|walk.MsgBoxIconWarning) != walk.DlgCmdYes {
			return
		}
		var kit string
		setMsg("Creazione del repository…", false)
		u.async(createB, func() error {
			if _, err := u.a.CreateRepo(); err != nil {
				return err
			}
			var err error
			kit, err = u.a.RecoveryKit()
			return err
		}, func(err error) {
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			setMsg("Repository creato.", false)
			showRepo()
			u.showKit("Kit di recupero del repository", kit, "RondoBackup-kit-di-recupero.txt")
		})
	})
	connectW, connectB = u.button("Collega", false, func() {
		p := existing.Text()
		if p == "" {
			setMsg("Inserisci la password del repository esistente.", true)
			return
		}
		u.async(connectB, func() error { return u.a.ConnectRepo(p) }, func(err error) {
			_ = existing.SetText("")
			if err != nil {
				setMsg(err.Error(), true)
				return
			}
			setMsg("Repository collegato.", false)
			showRepo()
		})
	})
	kitW, _ := u.button("Mostra il kit di recupero", false, func() {
		kit, err := u.a.RecoveryKit()
		if err != nil {
			setMsg(err.Error(), true)
			return
		}
		u.showKit("Kit di recupero del repository", kit, "RondoBackup-kit-di-recupero.txt")
	})
	u.pageInit = func() {
		showFP()
		showRepo()
		loadPub()
	}

	w := u.pageTitle("Destinazione")
	return append(w,
		fb,
		u.card("1. Dati di accesso allo Storage Box", nil, true, 0,
			u.note("Consigliato: un sub-account dedicato a questo PC, con SSH attivo. Così questo PC non vede né cancella i backup degli altri."),
			formRow("Host", LineEdit{AssignTo: &host, Text: st.Host, CueBanner: "u123456.your-storagebox.de"}),
			formRow("Porta e utente",
				NumberEdit{AssignTo: &port, Value: float64(st.Port), MinValue: 1, MaxValue: 65535, Decimals: 0, MaxSize: Size{Width: 70}},
				LineEdit{AssignTo: &user, Text: st.User, CueBanner: "u123456-sub1"}),
			formRow("Cartella remota", LineEdit{AssignTo: &rpath, Text: st.Path, CueBanner: "rondobackup/pc"}),
			formRow("Compressione",
				ComboBox{AssignTo: &comp, Model: []string{"Automatica", "Massima", "Nessuna"}, CurrentIndex: compIdx},
				Label{Text: "  Limite upload (KiB/s, 0 = nessuno)"},
				NumberEdit{AssignTo: &limit, Value: float64(st.LimitUploadKiB), MinValue: 0, MaxValue: 10000000, Decimals: 0, MaxSize: Size{Width: 90}},
				HSpacer{}),
			buttonRow(saveW),
		),
		u.card("2. Identità del server", nil, true, 0,
			u.note("Confronta l'impronta con quella pubblicata da Hetzner per lo Storage Box. Dopo la conferma, ogni connessione a un server con una chiave diversa viene bloccata."),
			Label{AssignTo: &fpLbl},
			buttonRow(probeW, confirmW),
		),
		u.card("3. Chiave SSH del PC", nil, true, 0,
			u.note("Il PC accede con una chiave sua. Inserisci una volta la password dello Storage Box o del sub-account per installarla: la password non viene salvata."),
			formRow("Password Storage Box", LineEdit{AssignTo: &pw, PasswordMode: true}),
			buttonRow(installW, testW),
			formRow("Chiave pubblica", LineEdit{AssignTo: &pub, ReadOnly: true}, copyW),
		),
		u.card("4. Repository cifrato", nil, true, 0,
			u.note("Il repository è cifrato con una password casuale, salvata su questo PC protetta da Windows. Il kit di recupero va stampato e conservato lontano dal PC: senza, se perdi il PC, i backup non si aprono."),
			Label{AssignTo: &repoLbl, Font: Font{Family: fontBody, PointSize: 10, Bold: true}},
			buttonRow(createW, kitW),
			formRow("Repository esistente", LineEdit{AssignTo: &existing, PasswordMode: true, CueBanner: "password del repository"}, connectW),
		),
	)
}
