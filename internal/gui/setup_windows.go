//go:build windows

package gui

import (
	"fmt"
	"os"
	"slices"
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
		u.runDialog(dlg)
	}
}

func destNames(ds []config.Storage) []string {
	names := []string{}
	for _, d := range ds {
		names = append(names, d.Name)
	}
	return names
}

// destIndex restituisce la posizione della destinazione con quell'ID, la prima
// se non c'è, -1 se l'elenco è vuoto.
func destIndex(ds []config.Storage, id string) int {
	i := slices.IndexFunc(ds, func(d config.Storage) bool { return d.ID == id })
	return max(i, min(0, len(ds)-1))
}

// ---------- Unità cifrata ----------

func (u *ui) vaultWidgets() []Widget {
	vs := u.a.VaultStatus()
	if !vs.Configured {
		return u.vaultCreateWidgets()
	}
	vc := u.a.Config().Vault
	var (
		state, info           *walk.Label
		msg                   *walk.Label
		oldC, newC, newC2     *walk.LineEdit
		setCode               *walk.LineEdit
		vDest                 *walk.ComboBox
		vCopy                 *walk.CheckBox
		vPath, vDrive, vCache *walk.LineEdit
		kitCode, forgetCode   *walk.LineEdit
		lastVS                app.VaultStatus
		loaded                bool
	)
	dests := u.a.Config().Destinations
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
		case st.Busy == "moving":
			s = "Copia sulla nuova destinazione in corso: l'avanzamento è nella Panoramica…"
		case st.Mounted:
			s = "Aperta in " + drive
			if st.Pending > 0 {
				s += fmt.Sprintf(" · %d file in caricamento", st.Pending)
			}
		}
		_ = state.SetText(s)
		lines := []string{"Destinazione: " + st.Destination + ", cartella " + st.Path, "Lettera: " + drive}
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
		i := vDest.CurrentIndex()
		if i < 0 {
			setMsg("Scegli la destinazione dell'unità.", true)
			return
		}
		in := config.Vault{Destination: dests[i].ID, Path: vPath.Text(), Drive: vDrive.Text(), CacheMaxSize: vCache.Text()}
		cp, code := vCopy.Checked(), setCode.Text()
		_ = setCode.SetText("")
		cur := u.a.Config().Vault
		moved := in.Destination != cur.Destination || strings.Trim(strings.TrimSpace(in.Path), "/") != cur.Path
		if moved && !cp && walk.MsgBox(u.mw, platform.AppName, "Senza copiare i file, nell'unità vedrai solo quelli che si trovano già nella nuova posizione.\n\nContinuare?", walk.MsgBoxYesNo|walk.MsgBoxIconWarning) != walk.DlgCmdYes {
			return
		}
		setMsg("Salvataggio in corso: l'unità si chiude e si riapre da sola…", false)
		u.async(setB, func() error { return u.a.VaultSettings(in, code, cp) }, func(err error) {
			if err != nil {
				setMsg(wrap(err.Error(), 95), true)
				return
			}
			if moved && cp {
				setMsg("Unità spostata. I file nella vecchia posizione sono rimasti: se non ti servono, cancellali dal server.", false)
			} else {
				setMsg("Impostazioni dell'unità salvate.", false)
			}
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
		u.card("Dove sta l'unità", nil, true, 0,
			u.note("L'unità sta su una destinazione alla volta. Per cambiarla, RondoBackup la chiude, copia i file già cifrati passando da questo PC e la riapre. La chiave e il codice non cambiano."),
			formRow("Destinazione", ComboBox{AssignTo: &vDest, Model: destNames(dests), CurrentIndex: destIndex(dests, vc.Destination), MinSize: Size{Width: 220}},
				CheckBox{AssignTo: &vCopy, Text: "copia lì anche i file", Checked: true}, HSpacer{}),
			formRow("Cartella remota", LineEdit{AssignTo: &vPath, Text: vc.Path}),
			formRow("Lettera e cache massima",
				LineEdit{AssignTo: &vDrive, Text: vc.Drive, MaxLength: 1, MaxSize: Size{Width: 40}},
				LineEdit{AssignTo: &vCache, Text: vc.CacheMaxSize, MaxSize: Size{Width: 80}},
				HSpacer{}),
			formRow("Codice", LineEdit{AssignTo: &setCode, PasswordMode: true}, setW),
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
		dest                            *walk.ComboBox
		msg                             *walk.Label
		createB                         *btn
		createW                         Widget

		rPath, rKey1, rKey2, rDrive, rCache, rCode, rCode2 *walk.LineEdit
		rDest                                              *walk.ComboBox
		rMsg                                               *walk.Label
		reconnectB                                         *btn
		reconnectW                                         Widget
	)
	fb, setMsg := feedback(&msg)
	rFb, setRMsg := feedback(&rMsg)
	dests := u.a.Config().Destinations
	createW, createB = u.button("Crea e sblocca", true, func() {
		i := dest.CurrentIndex()
		if i < 0 {
			setMsg("Scegli una destinazione: se non ce n'è, aggiungila nella pagina «Destinazioni».", true)
			return
		}
		if code.Text() != code2.Text() {
			setMsg("I due codici non coincidono.", true)
			return
		}
		in, k := config.Vault{Destination: dests[i].ID, Path: path.Text(), Drive: drive.Text(), CacheMaxSize: cache.Text()}, code.Text()
		var kit string
		setMsg("Creazione dell'unità…", false)
		u.async(createB, func() (err error) { kit, err = u.a.VaultCreate(in, k); return }, func(err error) {
			if err != nil {
				setMsg(wrap(err.Error(), 95), true)
				return
			}
			_ = code.SetText("")
			_ = code2.SetText("")
			u.showKit("Kit di recupero dell'unità", kit, "RondoBackup-kit-unita.txt")
			u.reopenSection()
		})
	})
	reconnectW, reconnectB = u.button("Ricollega e sblocca", true, func() {
		i := rDest.CurrentIndex()
		if i < 0 {
			setRMsg("Aggiungi prima la destinazione del kit nella pagina «Destinazioni», passi 1, 2 e 3.", true)
			return
		}
		if rCode.Text() != rCode2.Text() {
			setRMsg("I due codici non coincidono.", true)
			return
		}
		in := config.Vault{Destination: dests[i].ID, Path: rPath.Text(), Drive: rDrive.Text(), CacheMaxSize: rCache.Text()}
		k1, k2, c := rKey1.Text(), rKey2.Text(), rCode.Text()
		setRMsg("Controllo delle chiavi…", false)
		u.async(reconnectB, func() error { return u.a.VaultReconnect(in, k1, k2, c) }, func(err error) {
			if rMsg.IsDisposed() {
				return
			}
			if err != nil {
				setRMsg(wrap(err.Error(), 95), true)
				return
			}
			for _, e := range []*walk.LineEdit{rKey1, rKey2, rCode, rCode2} {
				_ = e.SetText("")
			}
			u.reopenSection()
		})
	})
	w := u.pageTitle("Unità cifrata")
	return append(w,
		u.card("", nil, true, 0,
			u.note("Una cartella di una delle tue destinazioni che compare come disco in Esplora risorse. I file vengono cifrati sul PC prima di partire, contenuto e nomi: sul server non arriva mai niente in chiaro. Serve WinFsp installato una volta (winfsp.dev)."),
		),
		u.card("Crea l'unità", nil, true, 0,
			formRow("Destinazione", ComboBox{AssignTo: &dest, Model: destNames(dests), CurrentIndex: destIndex(dests, ""), MinSize: Size{Width: 220}}, HSpacer{}),
			formRow("Cartella remota", LineEdit{AssignTo: &path, Text: "rondovault/" + strings.ToLower(u.a.Hostname)}),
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
		u.card("Ricollega un'unità esistente", nil, true, 0,
			u.note("Hai già un'unità, creata su un altro PC o prima di reinstallare questo? Prendi il foglio «Kit di recupero dell'unità cifrata», quello con due chiavi: ritrovi il disco con tutti i tuoi file. Sul server non cambia niente."),
			formRow("Destinazione", ComboBox{AssignTo: &rDest, Model: destNames(dests), CurrentIndex: destIndex(dests, ""), MinSize: Size{Width: 220}}, HSpacer{}),
			u.note("Deve avere lo stesso server e lo stesso utente scritti sul kit. Se manca, aggiungila nella pagina «Destinazioni»: bastano i passi 1, 2 e 3."),
			formRow("Cartella", LineEdit{AssignTo: &rPath, CueBanner: "come scritta sul kit, per esempio rondovault/pc"}),
			formRow("Chiave 1", LineEdit{AssignTo: &rKey1, Font: Font{Family: "Consolas", PointSize: 10}}),
			formRow("Chiave 2", LineEdit{AssignTo: &rKey2, Font: Font{Family: "Consolas", PointSize: 10}}),
			formRow("Lettera e cache massima",
				LineEdit{AssignTo: &rDrive, Text: "R", MaxLength: 1, MaxSize: Size{Width: 40}},
				LineEdit{AssignTo: &rCache, Text: "10G", MaxSize: Size{Width: 80}},
				HSpacer{}),
			formRow("Codice di sblocco", LineEdit{AssignTo: &rCode, PasswordMode: true, CueBanner: "almeno 8 caratteri"}),
			formRow("Ripeti il codice", LineEdit{AssignTo: &rCode2, PasswordMode: true}),
			u.note("Il codice vale per questo PC: puoi usare quello di prima o sceglierne uno nuovo."),
			buttonRow(reconnectW),
		),
		rFb,
	)
}

// ---------- Destinazioni ----------

// destUse dice a cosa serve una destinazione.
func destUse(c config.Config, id string) string {
	var use []string
	for _, j := range c.Jobs {
		if slices.Contains(j.Destinations, id) {
			use = append(use, "«"+j.Name+"»")
		}
	}
	text := "Nessun lavoro salva qui."
	if len(use) > 0 {
		text = "Salvano qui: " + strings.Join(use, ", ") + "."
	}
	if c.Vault.Enabled && c.Vault.Destination == id {
		text += " Ospita l'unità cifrata " + platform.VaultMountPoint(c.Vault.Drive)
	}
	return wrap(text, 95)
}

func (u *ui) storageWidgets() []Widget {
	var (
		sel                                        *walk.ComboBox
		name, host, user, rpath, pw, existing, pub *walk.LineEdit
		port, limit                                *walk.NumberEdit
		comp                                       *walk.ComboBox
		useLbl, fpLbl, repoLbl                     *walk.Label
		msg                                        *walk.Label
		probed                                     string
		filling                                    bool
		id                                         string // destinazione mostrata, "" se nuova
	)
	const newLabel = "Nuova destinazione"
	comps := []string{"auto", "max", "off"}
	// current restituisce la destinazione mostrata; per una nuova, dei valori di partenza.
	current := func() config.Storage {
		c := u.a.Config()
		if d := c.Dest(id); d != nil {
			return *d
		}
		return config.Storage{Port: 22, Path: "rondobackup/" + strings.ToLower(u.a.Hostname), Compression: "auto"}
	}
	list := func() ([]string, int) {
		names, at := []string{}, 0
		for i, d := range u.a.Config().Destinations {
			names = append(names, d.Name)
			if d.ID == id {
				at = i
			}
		}
		if id == "" {
			names = append(names, newLabel)
			at = len(names) - 1
		}
		return names, at
	}
	if ds := u.a.Config().Destinations; len(ds) > 0 {
		id = ds[0].ID
	}
	st := current()
	fb, setMsg := feedback(&msg)
	var addB, delB, saveB, probeB, confirmB, installB, testB, createB, connectB, kitB *btn
	var addW, delW, saveW, probeW, confirmW, installW, testW, createW, connectW, kitW Widget

	showFP := func() {
		cur := current().HostKeyFingerprint
		switch {
		case probed != "" && probed != cur:
			_ = fpLbl.SetText("Impronta letta: " + probed + "\r\nConfrontala con quella del server, poi conferma.")
		case cur != "":
			_ = fpLbl.SetText("Impronta confermata: " + cur)
		default:
			_ = fpLbl.SetText("Nessuna impronta confermata.")
		}
		confirmB.setEnabled(probed != "" && probed != cur)
	}
	showRepo := func() {
		if current().Initialized {
			_ = repoLbl.SetText("Repository collegato: la destinazione è pronta.")
		} else {
			_ = repoLbl.SetText("Nessun repository collegato.")
		}
	}
	// show aggiorna elenco, uso e bottoni; fill riempie anche i campi.
	show := func() {
		filling = true
		names, at := list()
		_ = sel.SetModel(names)
		_ = sel.SetCurrentIndex(at)
		filling = false
		c := u.a.Config()
		if id == "" {
			_ = useLbl.SetText("Compila i quattro passi qui sotto, poi scegli questa destinazione nei lavori.")
		} else {
			_ = useLbl.SetText(destUse(c, id))
		}
		addB.setEnabled(id != "" && len(c.Destinations) < config.MaxDestinations)
		for _, b := range []*btn{delB, installB, testB, createB, connectB, kitB} {
			b.setEnabled(id != "")
		}
		showFP()
		showRepo()
	}
	fill := func() {
		d := current()
		probed = ""
		_ = name.SetText(d.Name)
		_ = host.SetText(d.Host)
		_ = user.SetText(d.User)
		_ = rpath.SetText(d.Path)
		_ = port.SetValue(float64(d.Port))
		_ = limit.SetValue(float64(d.LimitUploadKiB))
		_ = comp.SetCurrentIndex(max(0, slices.Index(comps, d.Compression)))
		_ = pw.SetText("")
		_ = existing.SetText("")
		show()
	}
	selected := func() {
		if filling || sel == nil {
			return
		}
		ds := u.a.Config().Destinations
		if i := sel.CurrentIndex(); i >= 0 && i < len(ds) && ds[i].ID != id {
			id = ds[i].ID
			setMsg(" ", false)
			fill()
		}
	}
	// form legge i campi: va chiamata dal thread della finestra.
	form := func() config.Storage {
		return config.Storage{
			ID: id, Name: name.Text(), Host: host.Text(), Port: int(port.Value()), User: user.Text(), Path: rpath.Text(),
			Compression: comps[max(0, comp.CurrentIndex())], LimitUploadKiB: int(limit.Value()),
		}
	}
	// run esegue un'operazione sulla destinazione mostrata. Finché dura non se
	// ne può scegliere un'altra, così l'esito compare su quella giusta.
	run := func(b *btn, wait string, fn func(id string) error, done func()) {
		target := id
		if wait != "" {
			setMsg(wait, false)
		}
		sel.SetEnabled(false)
		addB.setEnabled(false)
		u.async(b, func() error { return fn(target) }, func(err error) {
			if sel.IsDisposed() {
				return
			}
			sel.SetEnabled(true)
			if err != nil {
				setMsg(wrap(err.Error(), 95), true)
				show()
				return
			}
			done()
			show()
		})
	}

	addW, addB = u.button("Aggiungi destinazione", true, func() {
		id = ""
		setMsg(" ", false)
		fill()
		name.SetFocus()
	})
	delW, delB = u.button("Togli", false, func() {
		if walk.MsgBox(u.mw, platform.AppName, "Togliere la destinazione «"+current().Name+"» da questo PC?\n\nI backup sul server restano, ma per rileggerli servirà il suo kit di recupero.", walk.MsgBoxYesNo|walk.MsgBoxIconWarning) != walk.DlgCmdYes {
			return
		}
		if err := u.a.RemoveDestination(id); err != nil {
			setMsg(wrap(err.Error(), 95), true)
			return
		}
		id = ""
		if ds := u.a.Config().Destinations; len(ds) > 0 {
			id = ds[0].ID
		}
		setMsg("Destinazione tolta.", false)
		fill()
	})
	saveW, saveB = u.button("Salva", true, func() {
		in := form()
		run(saveB, "", func(string) error {
			nid, err := u.a.SaveDestination(in)
			if err == nil {
				in.ID = nid
			}
			return err
		}, func() {
			id = in.ID
			setMsg("Dati di accesso salvati.", false)
		})
	})
	probeW, probeB = u.button("Leggi l'impronta", false, func() {
		in := form()
		var fp string
		run(probeB, "Lettura dell'impronta…", func(string) error {
			nid, err := u.a.SaveDestination(in)
			if err != nil {
				return err
			}
			in.ID = nid
			// Salvata anche se poi il server non risponde.
			u.wapp.Synchronize(func() { id = nid })
			fp, err = u.a.ProbeHostKey(nid)
			return err
		}, func() {
			id, probed = in.ID, fp
			setMsg(" ", false)
		})
	})
	confirmW, confirmB = u.button("Confermo, è corretta", true, func() {
		fp := probed
		run(confirmB, "", func(id string) error { return u.a.ConfirmHostKey(id, fp) }, func() {
			probed = ""
			setMsg("Impronta del server confermata.", false)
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
		_ = pw.SetText("")
		run(installB, "Installazione della chiave…", func(id string) error { return u.a.InstallKey(id, p) }, func() {
			setMsg("Chiave installata: il PC ora accede senza password.", false)
		})
	})
	testW, testB = u.button("Prova l'accesso", false, func() {
		run(testB, "Prova in corso…", func(id string) error {
			if err := u.a.TestKey(id); err != nil {
				return fmt.Errorf("accesso non riuscito: %w", err)
			}
			return nil
		}, func() { setMsg("Accesso riuscito.", false) })
	})
	copyW, _ := u.button("Copia", false, func() { _ = walk.Clipboard().SetText(pub.Text()) })
	showKit := func(destName, kit string) {
		u.showKit("Kit di recupero: "+destName, kit, "RondoBackup-kit-"+fileName(destName)+".txt")
	}
	createW, createB = u.button("Crea un nuovo repository", true, func() {
		if current().Initialized && walk.MsgBox(u.mw, platform.AppName, "C'è già un repository collegato. Crearne uno nuovo?", walk.MsgBoxYesNo|walk.MsgBoxIconWarning) != walk.DlgCmdYes {
			return
		}
		var kit string
		destName := current().Name
		run(createB, "Creazione del repository…", func(id string) error {
			if _, err := u.a.CreateRepo(id); err != nil {
				return err
			}
			var err error
			kit, err = u.a.RecoveryKit(id)
			return err
		}, func() {
			setMsg("Repository creato.", false)
			show()
			showKit(destName, kit)
		})
	})
	connectW, connectB = u.button("Collega", false, func() {
		p := existing.Text()
		if p == "" {
			setMsg("Inserisci la password del repository esistente.", true)
			return
		}
		_ = existing.SetText("")
		run(connectB, "Collegamento…", func(id string) error { return u.a.ConnectRepo(id, p) }, func() {
			setMsg(wrap("Repository collegato: i backup sono nella pagina «Ripristino». Se avevi anche l'unità cifrata, ricollegala dalla pagina «Unità cifrata» con il suo kit.", 95), false)
		})
	})
	kitW, kitB = u.button("Mostra il kit di recupero", false, func() {
		kit, err := u.a.RecoveryKit(id)
		if err != nil {
			setMsg(err.Error(), true)
			return
		}
		showKit(current().Name, kit)
	})
	u.pageInit = func() {
		show()
		loadPub()
	}

	names, at := list()
	w := u.pageTitle("Destinazioni")
	return append(w,
		u.card("", nil, true, 0,
			u.note(fmt.Sprintf("Fino a %d posti indipendenti dove salvare: uno Storage Box, un NAS in casa o remoto, un altro server con SSH. In ogni lavoro scegli quali usare.", config.MaxDestinations)),
			formRow("Destinazione", ComboBox{AssignTo: &sel, Model: names, CurrentIndex: at, OnCurrentIndexChanged: selected, MinSize: Size{Width: 220}}, addW, delW, HSpacer{}),
			Label{AssignTo: &useLbl, TextColor: u.th.muted},
		),
		fb,
		u.card("1. Dati di accesso", nil, true, 0,
			u.note("Meglio un utente dedicato a questo PC, con SSH/SFTP attivo: così non vede né cancella i backup degli altri. La porta è 23 per lo Storage Box, di solito 22 per NAS e server."),
			formRow("Nome", LineEdit{AssignTo: &name, Text: st.Name, CueBanner: "NAS di casa"}),
			formRow("Indirizzo", LineEdit{AssignTo: &host, Text: st.Host, CueBanner: "192.168.1.20 oppure u123456.your-storagebox.de"}),
			formRow("Porta e utente",
				NumberEdit{AssignTo: &port, Value: float64(st.Port), MinValue: 1, MaxValue: 65535, Decimals: 0, MaxSize: Size{Width: 70}},
				LineEdit{AssignTo: &user, Text: st.User, CueBanner: "utente"}),
			formRow("Cartella remota", LineEdit{AssignTo: &rpath, Text: st.Path, CueBanner: "rondobackup/pc"}),
			formRow("Compressione",
				ComboBox{AssignTo: &comp, Model: []string{"Automatica", "Massima", "Nessuna"}, CurrentIndex: max(0, slices.Index(comps, st.Compression))},
				Label{Text: "  Limite upload (KiB/s, 0 = nessuno)"},
				NumberEdit{AssignTo: &limit, Value: float64(st.LimitUploadKiB), MinValue: 0, MaxValue: 10000000, Decimals: 0, MaxSize: Size{Width: 90}},
				HSpacer{}),
			buttonRow(saveW),
		),
		u.card("2. Identità del server", nil, true, 0,
			u.note("Confronta l'impronta con quella del server: per lo Storage Box la pubblica Hetzner, per un NAS leggila la prima volta dalla rete di casa. Dopo la conferma, un server con una chiave diversa viene bloccato."),
			Label{AssignTo: &fpLbl},
			buttonRow(probeW, confirmW),
		),
		u.card("3. Chiave SSH del PC", nil, true, 0,
			u.note("Il PC accede con una chiave sua, la stessa per tutte le destinazioni. Inserisci una volta la password dell'utente per installarla: la password non viene salvata. Se il server non lo permette, copia la chiave pubblica e aggiungila tu."),
			formRow("Password dell'utente", LineEdit{AssignTo: &pw, PasswordMode: true}),
			buttonRow(installW, testW),
			formRow("Chiave pubblica", LineEdit{AssignTo: &pub, ReadOnly: true}, copyW),
		),
		u.card("4. Repository cifrato", nil, true, 0,
			u.note("Ogni destinazione ha un repository cifrato con una password sua, casuale, salvata su questo PC protetta da Windows. Stampa il kit di recupero di ognuna e conservalo lontano dal PC: senza, se perdi il PC, i backup non si aprono."),
			Label{AssignTo: &repoLbl, Font: Font{Family: fontBody, PointSize: 10, Bold: true}},
			buttonRow(createW, kitW),
			formRow("Repository esistente", LineEdit{AssignTo: &existing, PasswordMode: true, CueBanner: "password del repository"}, connectW),
		),
	)
}
