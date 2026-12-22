//go:build windows

package gui

import (
	"errors"
	"strings"
	"time"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"

	"rondobackup/internal/app"
	"rondobackup/internal/config"
	"rondobackup/internal/platform"
	"rondobackup/internal/secret"
)

// formRow è una riga etichetta + controllo, con l'etichetta di larghezza fissa
// così i campi restano allineati.
func formRow(label string, w ...Widget) Widget {
	return Composite{Layout: HBox{MarginsZero: true, Spacing: 10}, Children: append([]Widget{
		Label{Text: label, MinSize: Size{Width: 150}, MaxSize: Size{Width: 150}},
	}, w...)}
}

// note è un testo secondario sotto un controllo.
func (u *ui) note(text string) Widget {
	return Label{Text: wrap(text, 95), TextColor: u.th.muted}
}

// wrap va a capo tra le parole prima di n caratteri: le etichette di Windows
// non lo fanno da sole e allargherebbero la finestra.
func wrap(text string, n int) string {
	var out []string
	for _, para := range strings.Split(text, "\n") {
		line := ""
		for _, w := range strings.Fields(para) {
			if line != "" && len([]rune(line))+1+len([]rune(w)) > n {
				out = append(out, line)
				line = w
			} else if line == "" {
				line = w
			} else {
				line += " " + w
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\r\n")
}

// feedback crea l'etichetta per esiti ed errori di una scheda.
func feedback(lbl **walk.Label) (Widget, func(string, bool)) {
	set := func(text string, isErr bool) {
		l := *lbl
		if l == nil || l.IsDisposed() {
			return
		}
		_ = l.SetText(text)
		if isErr {
			l.SetTextColor(walk.RGB(0xA0, 0x10, 0x10))
		} else {
			l.SetTextColor(rondoBosco)
		}
	}
	return Label{AssignTo: lbl, Text: " "}, set
}

// ---------- Notifiche email ----------

func (u *ui) mailWidgets() []Widget {
	m := u.a.Store.Get().SMTP
	if m.Port == 0 {
		m.Port = 587
	}
	if m.Security == "" {
		m.Security = "starttls"
	}
	var (
		enabled, onWarn, onOK       *walk.CheckBox
		host, user, pass, from, dst *walk.LineEdit
		port                        *walk.NumberEdit
		sec                         *walk.ComboBox
		msg                         *walk.Label
	)
	secIdx := 0
	if m.Security == "tls" {
		secIdx = 1
	}
	pwCue := "(nessuna)"
	if m.PasswordEnc != "" {
		pwCue = "(invariata)"
	}
	fb, setMsg := feedback(&msg)
	read := func() config.SMTP {
		s := config.SMTP{
			Enabled: enabled.Checked(), Host: strings.TrimSpace(host.Text()), Port: int(port.Value()),
			Security: []string{"starttls", "tls"}[max(0, sec.CurrentIndex())],
			Username: strings.TrimSpace(user.Text()), From: strings.TrimSpace(from.Text()),
			To: cleanLines(strings.Split(dst.Text(), ",")), OnSuccess: onOK.Checked(), OnWarning: onWarn.Checked(),
		}
		return s
	}
	save := func() error {
		in := read()
		if in.Enabled && (in.Host == "" || len(in.To) == 0) {
			return errors.New("per inviare le email servono almeno il server SMTP e un destinatario")
		}
		pw := pass.Text()
		return u.a.Store.Update(func(c *config.Config) error {
			enc := c.SMTP.PasswordEnc
			if pw != "" {
				var err error
				if enc, err = secret.Protect(pw); err != nil {
					return err
				}
			}
			c.SMTP = in
			c.SMTP.PasswordEnc = enc
			return nil
		})
	}
	saveW, _ := u.button("Salva", true, func() {
		if err := save(); err != nil {
			setMsg(err.Error(), true)
			return
		}
		_ = pass.SetText("")
		pass.SetCueBanner("(invariata)")
		setMsg("Impostazioni email salvate.", false)
	})
	var testB *btn
	testW, testB := u.button("Invia email di prova", false, func() {
		if err := save(); err != nil {
			setMsg(err.Error(), true)
			return
		}
		testB.setEnabled(false)
		setMsg("Invio in corso…", false)
		go func() {
			err := u.a.SendMail("[RondoBackup] Email di prova da "+u.a.Hostname,
				"Se leggi questo messaggio, le notifiche di RondoBackup funzionano.\n")
			u.wapp.Synchronize(func() {
				testB.setEnabled(true)
				if err != nil {
					setMsg("Invio non riuscito: "+err.Error(), true)
				} else {
					setMsg("Email di prova inviata: controlla la casella dei destinatari.", false)
				}
			})
		}()
	})

	w := u.pageTitle("Notifiche email")
	return append(w,
		u.card("", nil, true, 0,
			u.note("RondoBackup ti scrive quando un backup non riesce. Puoi chiedere un'email anche negli altri casi."),
			left(CheckBox{AssignTo: &enabled, Text: "Invia email", Checked: m.Enabled}),
		),
		u.card("Server di posta", nil, true, 0,
			formRow("Server SMTP", LineEdit{AssignTo: &host, Text: m.Host, CueBanner: "smtp.office365.com"}),
			formRow("Porta e sicurezza",
				NumberEdit{AssignTo: &port, Value: float64(m.Port), MinValue: 1, MaxValue: 65535, Decimals: 0, MaxSize: Size{Width: 80}},
				ComboBox{AssignTo: &sec, Model: []string{"STARTTLS (di solito porta 587)", "TLS (di solito porta 465)"}, CurrentIndex: secIdx},
				HSpacer{},
			),
			formRow("Utente", LineEdit{AssignTo: &user, Text: m.Username}),
			formRow("Password", LineEdit{AssignTo: &pass, PasswordMode: true, CueBanner: pwCue}),
		),
		u.card("Messaggi", nil, true, 0,
			formRow("Mittente", LineEdit{AssignTo: &from, Text: m.From, CueBanner: "backup@tuodominio.it"}),
			formRow("Destinatari", LineEdit{AssignTo: &dst, Text: strings.Join(m.To, ", "), CueBanner: "separati da virgola"}),
			u.note("Gli errori arrivano sempre. In più:"),
			left(CheckBox{AssignTo: &onWarn, Text: "i backup completati ma con file non letti", Checked: m.OnWarning}),
			left(CheckBox{AssignTo: &onOK, Text: "anche i backup riusciti", Checked: m.OnSuccess}),
		),
		buttonRow(saveW, testW),
		fb,
		VSpacer{},
	)
}

// ---------- Impostazioni ----------

func (u *ui) settingsWidgets() []Widget {
	cfg := u.a.Store.Get()
	elevated := platform.IsElevated()
	var (
		auto, autoAdmin     *walk.CheckBox
		prune, check, pct   *walk.NumberEdit
		msg, updMsg         *walk.Label
		updInfo             *walk.Label
		updNotes            *walk.Label
		installB, checkB    *btn
		installW, checkW    Widget
		lastUpd             app.UpdateStatus
		updLoaded, checking bool
	)
	fb, setMsg := feedback(&msg)
	updFb, setUpd := feedback(&updMsg)
	adminNote := ""
	if !elevated {
		adminNote = "Per attivare o disattivare l'avvio come amministratore, prima usa «Riavvia come amministratore» qui sotto."
	}

	saveW, _ := u.button("Salva", true, func() {
		m := config.Maintenance{PruneEveryDays: int(prune.Value()), CheckEveryDays: int(check.Value()), CheckReadDataPercent: int(pct.Value())}
		a, adm := auto.Checked(), autoAdmin.Checked()
		cur := u.a.Store.Get()
		admin := a && adm
		if admin != (cur.Autostart && cur.AutostartAdmin) {
			if err := platform.SetAdminTask(admin); err != nil {
				setMsg(err.Error(), true)
				return
			}
		}
		if err := platform.SetAutostart(a && !admin); err != nil {
			setMsg(err.Error(), true)
			return
		}
		err := u.a.Store.Update(func(c *config.Config) error {
			c.Autostart, c.AutostartAdmin, c.Maintenance = a, adm, m
			return nil
		})
		if err != nil {
			setMsg(err.Error(), true)
			return
		}
		setMsg("Impostazioni salvate.", false)
	})

	showUpd := func() {
		if updInfo == nil || updInfo.IsDisposed() {
			return
		}
		st := u.a.UpdateStatus()
		if updLoaded && st == lastUpd {
			return
		}
		updLoaded, lastUpd = true, st
		checked := "mai"
		if !st.Checked.IsZero() {
			checked = When(st.Checked, time.Now())
		}
		avail := "nessun aggiornamento"
		if st.Available != "" {
			avail = st.Available
		}
		_ = updInfo.SetText("Versione installata: " + st.Current + "\r\nUltimo controllo: " + checked + "\r\nDisponibile: " + avail)
		notes := ""
		if st.Available != "" {
			notes = st.Notes
			if len([]rune(notes)) > 800 {
				notes = string([]rune(notes)[:800]) + "…"
			}
		}
		_ = updNotes.SetText(wrap(notes, 95))
		installB.setEnabled(st.Available != "" && !st.Busy)
		if st.Error != "" {
			setUpd(st.Error, true)
		}
	}
	checkW, checkB = u.button("Controlla aggiornamenti", false, func() {
		if checking {
			return
		}
		checking = true
		checkB.setEnabled(false)
		setUpd("Controllo in corso…", false)
		go func() {
			err := u.a.CheckUpdate()
			u.wapp.Synchronize(func() {
				checking = false
				checkB.setEnabled(true)
				updLoaded = false
				if err != nil {
					setUpd(err.Error(), true)
				} else if u.a.UpdateStatus().Available == "" {
					setUpd("Hai già la versione più recente.", false)
				} else {
					setUpd(" ", false)
				}
				showUpd()
			})
		}()
	})
	installW, installB = u.button("Installa l'aggiornamento", true, u.installUpdate)
	dataW, _ := u.button("Apri la cartella dei dati", false, func() {
		if err := platform.OpenFolder(u.a.DataDir); err != nil {
			u.errorBox(err)
		}
	})
	adminW, _ := u.button("Riavvia come amministratore", false, func() {
		if u.a.Busy() {
			u.errorBox(app.ErrBusy)
			return
		}
		if err := platform.RelaunchElevated(); err != nil {
			u.errorBox(errors.New("riavvio annullato o non riuscito: " + err.Error()))
			return
		}
		go func() {
			time.Sleep(300 * time.Millisecond)
			Quit()
		}()
	})
	sysRows := []Widget{
		formRow("PC", Label{Text: u.a.Hostname}),
		formRow("Amministratore", Label{Text: map[bool]string{true: "sì (VSS disponibile)", false: "no (VSS non disponibile)"}[elevated]}),
		formRow("restic", Label{Text: orMissing(platform.FindRestic())}),
		formRow("OpenSSH", Label{Text: orMissing(platform.FindSSH())}),
		formRow("Dati dell'app", Label{Text: u.a.DataDir}),
	}
	sysButtons := []Widget{dataW}
	if !elevated {
		sysButtons = append(sysButtons, adminW)
	}
	u.pageInit = showUpd
	u.pageRefresh = showUpd

	w := u.pageTitle("Impostazioni")
	return append(w,
		u.card("Avvio", nil, true, 0,
			left(CheckBox{AssignTo: &auto, Text: "Avvia RondoBackup all'accesso a Windows", Checked: cfg.Autostart}),
			left(CheckBox{AssignTo: &autoAdmin, Text: "…come amministratore, così VSS può salvare anche i file aperti", Checked: cfg.AutostartAdmin, Enabled: elevated}),
			u.note(adminNote),
		),
		u.card("Manutenzione del repository", nil, true, 0,
			formRow("Libera spazio ogni", NumberEdit{AssignTo: &prune, Value: float64(cfg.Maintenance.PruneEveryDays), MinValue: 0, MaxValue: 365, Decimals: 0, MaxSize: Size{Width: 70}}, Label{Text: "giorni"}, HSpacer{}),
			formRow("Verifica integrità ogni", NumberEdit{AssignTo: &check, Value: float64(cfg.Maintenance.CheckEveryDays), MinValue: 0, MaxValue: 365, Decimals: 0, MaxSize: Size{Width: 70}}, Label{Text: "giorni, rileggendo il"},
				NumberEdit{AssignTo: &pct, Value: float64(cfg.Maintenance.CheckReadDataPercent), MinValue: 0, MaxValue: 100, Decimals: 0, MaxSize: Size{Width: 60}}, Label{Text: "% dei dati"}, HSpacer{}),
			u.note("0 giorni disattiva l'operazione automatica."),
		),
		buttonRow(saveW),
		fb,
		u.card("Versione e aggiornamenti", nil, true, 0,
			Label{AssignTo: &updInfo},
			Label{AssignTo: &updNotes, TextColor: u.th.muted},
			buttonRow(checkW, installW),
			updFb,
			u.note("Gli aggiornamenti arrivano dalle release su GitHub e si installano solo se la firma digitale è valida. Prima di installare, l'unità cifrata viene chiusa dopo aver caricato le modifiche."),
		),
		u.card("Sistema", nil, true, 0, append(sysRows, buttonRow(sysButtons...))...),
	)
}

func orMissing(s string) string {
	if s == "" {
		return "non trovato"
	}
	return s
}
