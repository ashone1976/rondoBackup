//go:build windows

package gui

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"
	"github.com/tailscale/win"

	"rondobackup/internal/app"
	"rondobackup/internal/config"
	"rondobackup/internal/platform"
)

// ---------- Registro ----------

func (u *ui) logWidgets() []Widget {
	var te *walk.TextEdit
	load := func() {
		if te == nil || te.IsDisposed() {
			return
		}
		data, err := u.a.LogText()
		text := ""
		if err != nil {
			text = "Il registro non è ancora disponibile: " + err.Error()
		} else {
			lines := strings.Split(strings.TrimRight(data, "\n"), "\n")
			if len(lines) > 400 {
				lines = lines[len(lines)-400:]
			}
			text = strings.Join(lines, "\r\n")
		}
		_ = te.SetText(text)
		n := len([]rune(text))
		te.SetTextSelection(n, n)
		te.SendMessage(win.EM_SCROLLCARET, 0, 0)
	}
	refreshBtn, _ := u.button("Aggiorna", true, load)
	// Il registro sul disco è cifrato: per mandarlo a qualcuno se ne salva una copia.
	copyBtn, _ := u.button("Salva una copia…", false, func() {
		fd := walk.FileDialog{Title: "Salva una copia leggibile del registro", Filter: "Testo (*.txt)|*.txt", FilePath: "RondoBackup-registro.txt"}
		if ok, _ := fd.ShowSave(u.mw); !ok || fd.FilePath == "" {
			return
		}
		data, err := u.a.LogText()
		if err == nil {
			err = os.WriteFile(fd.FilePath, []byte(data), 0o600)
		}
		if err != nil {
			u.errorBox(err)
		}
	})
	u.pageInit = load
	w := u.pageTitle("Registro")
	return append(w,
		u.card("", nil, true, 100,
			Label{Text: "Le ultime 400 righe, dalla più vecchia alla più recente.", TextColor: u.th.muted},
			TextEdit{
				AssignTo: &te, ReadOnly: true, VScroll: true, HScroll: true, StretchFactor: 100,
				Font: Font{Family: "Consolas", PointSize: 9},
			},
			buttonRow(refreshBtn, copyBtn),
		),
	)
}

// ---------- Lavori di backup ----------

type jobsPage struct {
	tv    *walk.TableView
	model *jobModel
	jobs  []config.Job
	empty *walk.Label
	edit  *btn
	run   *btn
	del   *btn
}

// scheduleText descrive la pianificazione in parole.
func scheduleText(s config.Schedule) string {
	days := []string{"dom", "lun", "mar", "mer", "gio", "ven", "sab"}
	switch s.Mode {
	case "manual":
		return "solo manuale"
	case "interval":
		if s.IntervalMinutes%60 == 0 {
			if s.IntervalMinutes == 60 {
				return "ogni ora"
			}
			return fmt.Sprintf("ogni %d ore", s.IntervalMinutes/60)
		}
		return fmt.Sprintf("ogni %d minuti", s.IntervalMinutes)
	case "daily":
		return "ogni giorno alle " + strings.Join(s.Times, ", ")
	case "weekly":
		var d []string
		for _, i := range s.Weekdays {
			if i >= 0 && i < 7 {
				d = append(d, days[i])
			}
		}
		return strings.Join(d, " ") + " alle " + strings.Join(s.Times, ", ")
	}
	return s.Mode
}

func (u *ui) jobsWidgets() []Widget {
	p := &jobsPage{model: &jobModel{badge: u.th.ident}}
	selected := func() *config.Job {
		if p.tv == nil {
			return nil
		}
		i := p.tv.CurrentIndex()
		if i < 0 || i >= len(p.jobs) {
			return nil
		}
		j := p.jobs[i]
		return &j
	}
	load := func() {
		if p.tv == nil || p.tv.IsDisposed() {
			return
		}
		cfg := u.a.Config()
		state, _ := u.a.State()
		p.jobs = cfg.Jobs
		rows := make([]jobRow, 0, len(cfg.Jobs))
		for _, j := range cfg.Jobs {
			r := jobRow{id: j.ID, name: j.Name, enabled: j.Enabled}
			if js := state.Jobs[j.ID]; js != nil {
				r.statusCode = js.LastStatus
			}
			r.status = fmt.Sprintf("%d cartell%s", len(j.Paths), map[bool]string{true: "a", false: "e"}[len(j.Paths) == 1])
			r.added = strings.Join(cfg.DestNames(j.Destinations), ", ")
			r.last = scheduleText(j.Schedule)
			if !j.Enabled {
				r.next = "disattivato"
			} else {
				r.next = "attivo"
			}
			rows = append(rows, r)
		}
		if !sameRows(p.model.rows, rows) {
			cur := p.tv.CurrentIndex()
			p.model.rows = rows
			p.model.PublishRowsReset()
			if cur >= 0 && cur < len(rows) {
				_ = p.tv.SetCurrentIndex(cur)
			}
		}
		p.empty.SetVisible(len(rows) == 0)
		has := selected() != nil
		p.edit.setEnabled(has)
		p.del.setEnabled(has)
		p.run.setEnabled(has && !u.a.Busy())
	}
	editSel := func() {
		if j := selected(); j != nil {
			u.editJob(j)
		}
	}
	newBtn, _ := u.button("Nuovo lavoro", true, func() { u.editJob(nil) })
	editW, edit := u.button("Modifica", false, editSel)
	runW, run := u.button("Esegui ora", false, func() {
		if j := selected(); j != nil {
			u.runJob(j.ID)
		}
	})
	delW, del := u.button("Elimina", false, func() {
		j := selected()
		if j == nil {
			return
		}
		if walk.MsgBox(u.mw, platform.AppName, "Eliminare il lavoro «"+j.Name+"»?\n\nLe versioni già salvate restano nelle destinazioni e si possono ancora ripristinare.", walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != win.IDYES {
			return
		}
		err := u.a.UpdateConfig(func(c *config.Config) error {
			for i := range c.Jobs {
				if c.Jobs[i].ID == j.ID {
					c.Jobs = append(c.Jobs[:i], c.Jobs[i+1:]...)
					return nil
				}
			}
			return nil
		})
		if err != nil {
			u.errorBox(err)
		}
	})
	p.edit, p.run, p.del = edit, run, del
	u.pageRefresh = load
	u.pageInit = load

	w := u.pageTitle("Lavori di backup")
	return append(w,
		u.card("", nil, true, 100,
			u.note("Ogni lavoro salva alcune cartelle con la sua pianificazione, nelle destinazioni che scegli tu."),
			Label{AssignTo: &p.empty, Visible: false, Text: "Non c'è ancora nessun lavoro: crea il primo con «Nuovo lavoro»."},
			TableView{
				AssignTo: &p.tv, Model: p.model, AlternatingRowBG: true, StretchFactor: 100, MinSize: Size{Height: 180},
				Columns: append(badgeColumn(u.th.ident), []TableViewColumn{
					{Title: "Lavoro", Width: 150},
					{Title: "Cartelle", Width: 75},
					{Title: "Pianificazione", Width: 165},
					{Title: "Stato", Width: 70},
					{Title: "Dove salva", Width: 150},
				}...),
				StyleCell: func(s *walk.CellStyle) {
					if p.model.badge && s.Col() == 0 && s.Row() < len(p.model.rows) {
						paintBadge(s, p.model.rows[s.Row()], s.Row()+1)
					}
				},
				OnCurrentIndexChanged: load,
				OnItemActivated:       editSel,
			},
			buttonRow(newBtn, editW, runW, delW),
		),
	)
}

// runJob avvia subito un lavoro, come «Esegui ora» nella Panoramica.
func (u *ui) runJob(id string) {
	if u.a.Busy() {
		u.errorBox(app.ErrBusy)
		return
	}
	if err := u.a.Ready(); err != nil {
		u.errorBox(err)
		return
	}
	go func() {
		if err := u.a.RunJob(id); err != nil {
			u.a.Logf("esecuzione manuale %s: %v", id, err)
		}
	}()
}

func newJobID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}

func cleanLines(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// editJob apre la finestra per creare (j == nil) o modificare un lavoro.
func (u *ui) editJob(orig *config.Job) {
	j := config.Job{
		Enabled: true, ExcludeCaches: true,
		Schedule:  config.Schedule{Mode: "daily", Times: []string{"12:30"}, CatchUp: true},
		Retention: config.Retention{KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 12, KeepYearly: 3},
	}
	cfg := u.a.Config()
	if len(cfg.Destinations) == 0 {
		u.errorBox(errors.New("aggiungi prima una destinazione, nella pagina «Destinazioni»"))
		return
	}
	j.Destinations = []string{cfg.Destinations[0].ID}
	title := "Nuovo lavoro"
	if orig != nil {
		j = *orig
		title = "Modifica lavoro"
	}
	paths := append([]string(nil), j.Paths...)

	var (
		dlg                         *walk.Dialog
		name, times, maxSize        *walk.LineEdit
		enabled, caches, catch, vss *walk.CheckBox
		pathList                    *walk.ListBox
		excludes                    *walk.TextEdit
		mode, unit                  *walk.ComboBox
		every                       *walk.NumberEdit
		keep                        [5]*walk.NumberEdit
		wd                          [7]*walk.CheckBox
		errLbl                      *walk.Label
		okBtn, cancelBtn            *walk.PushButton
	)
	modes := []string{"manual", "interval", "daily", "weekly"}
	modeIdx := 2
	for i, m := range modes {
		if m == j.Schedule.Mode {
			modeIdx = i
		}
	}
	im := j.Schedule.IntervalMinutes
	if im == 0 {
		im = 240
	}
	everyVal, unitIdx := float64(im), 1
	if im%60 == 0 {
		everyVal, unitIdx = float64(im/60), 0
	}
	updateMode := func() {
		m := mode.CurrentIndex()
		every.SetEnabled(m == 1)
		unit.SetEnabled(m == 1)
		times.SetEnabled(m >= 2)
		for _, c := range wd {
			c.SetEnabled(m == 3)
		}
		catch.SetEnabled(m >= 2)
	}
	dayNames := []string{"Lun", "Mar", "Mer", "Gio", "Ven", "Sab", "Dom"}
	dayIdx := []int{1, 2, 3, 4, 5, 6, 0}
	var dayBoxes []Widget
	for i := range dayNames {
		checked := false
		for _, d := range j.Schedule.Weekdays {
			if d == dayIdx[i] {
				checked = true
			}
		}
		dayBoxes = append(dayBoxes, CheckBox{AssignTo: &wd[i], Text: dayNames[i], Checked: checked})
	}
	dayBoxes = append(dayBoxes, HSpacer{})
	keepLabels := []string{"Ultime", "Giornaliere", "Settimanali", "Mensili", "Annuali"}
	keepVals := []int{j.Retention.KeepLast, j.Retention.KeepDaily, j.Retention.KeepWeekly, j.Retention.KeepMonthly, j.Retention.KeepYearly}
	var keepW []Widget
	for i := range keepLabels {
		keepW = append(keepW, Composite{Layout: VBox{MarginsZero: true, Spacing: 2}, Children: []Widget{
			Label{Text: keepLabels[i]},
			NumberEdit{AssignTo: &keep[i], Value: float64(keepVals[i]), MinValue: 0, MaxValue: 9999, Decimals: 0, MinSize: Size{Width: 80}},
		}})
	}
	keepW = append(keepW, HSpacer{})

	// Dove salvare: una casella per destinazione.
	destCB := make([]*walk.CheckBox, len(cfg.Destinations))
	var destBoxes []Widget
	for i, d := range cfg.Destinations {
		text := d.Name
		if !d.Initialized {
			text += " (da completare in «Destinazioni»)"
		}
		destBoxes = append(destBoxes, left(CheckBox{AssignTo: &destCB[i], Text: text, Checked: slices.Contains(j.Destinations, d.ID)}))
	}

	section := func(t string) Widget {
		return Label{Text: t, Font: Font{Family: fontBody, PointSize: 12, Bold: true}, TextColor: rondoNotte}
	}
	vssNote := "Attenzione: VSS funziona solo se RondoBackup è avviato come amministratore. Altrimenti i file aperti vengono saltati e segnalati nel registro."
	if platform.IsElevated() {
		vssNote = "RondoBackup è avviato come amministratore: VSS è disponibile."
	}

	save := func() {
		nj := j
		if nj.ID == "" {
			nj.ID = newJobID()
		}
		nj.Name = strings.TrimSpace(name.Text())
		nj.Enabled = enabled.Checked()
		nj.Paths = cleanLines(paths)
		nj.Excludes = cleanLines(strings.Split(strings.ReplaceAll(excludes.Text(), "\r", ""), "\n"))
		nj.ExcludeCaches = caches.Checked()
		nj.ExcludeLargerThan = strings.ToUpper(strings.TrimSpace(maxSize.Text()))
		nj.Schedule = config.Schedule{Mode: modes[mode.CurrentIndex()], CatchUp: catch.Checked()}
		switch nj.Schedule.Mode {
		case "interval":
			mult := 60
			if unit.CurrentIndex() == 1 {
				mult = 1
			}
			nj.Schedule.IntervalMinutes = int(every.Value()) * mult
		case "daily", "weekly":
			nj.Schedule.Times = cleanLines(strings.Split(times.Text(), ","))
			if nj.Schedule.Mode == "weekly" {
				for i, c := range wd {
					if c.Checked() {
						nj.Schedule.Weekdays = append(nj.Schedule.Weekdays, dayIdx[i])
					}
				}
			}
		}
		nj.Retention = config.Retention{
			KeepLast: int(keep[0].Value()), KeepDaily: int(keep[1].Value()), KeepWeekly: int(keep[2].Value()),
			KeepMonthly: int(keep[3].Value()), KeepYearly: int(keep[4].Value()),
		}
		nj.UseVSS = vss.Checked()
		nj.Destinations = nil
		for i, cb := range destCB {
			if cb.Checked() {
				nj.Destinations = append(nj.Destinations, cfg.Destinations[i].ID)
			}
		}
		err := u.a.UpdateConfig(func(c *config.Config) error { return c.PutJob(nj) })
		if err != nil {
			_ = errLbl.SetText(err.Error())
			return
		}
		dlg.Accept()
	}

	err := Dialog{
		AssignTo: &dlg, Title: title, Icon: u.logoIcon,
		Font:          Font{Family: fontBody, PointSize: 10},
		DefaultButton: &okBtn, CancelButton: &cancelBtn,
		MinSize: Size{Width: 640, Height: 640}, Size: Size{Width: 680, Height: 760},
		Layout: VBox{MarginsZero: true, SpacingZero: true},
		Children: []Widget{
			ScrollView{
				HorizontalFixed: true,
				Layout:          VBox{Margins: Margins{Left: 24, Top: 18, Right: 24, Bottom: 12}, Spacing: 8},
				Children: []Widget{
					Label{Text: title + ".", Font: Font{Family: fontHeavy, PointSize: 20}, TextColor: rondoNotte},
					Label{Text: "Nome"},
					LineEdit{AssignTo: &name, Text: j.Name, CueBanner: "es. Documenti e foto"},
					left(CheckBox{AssignTo: &enabled, Text: "Attivo (si esegue secondo la pianificazione)", Checked: j.Enabled}),

					section("Cartelle da salvare"),
					ListBox{AssignTo: &pathList, Model: paths, MinSize: Size{Height: 90}},
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
						PushButton{Text: "Aggiungi cartella…", OnClicked: func() {
							fd := walk.FileDialog{Title: "Scegli una cartella da salvare"}
							if ok, _ := fd.ShowBrowseFolder(dlg); ok && fd.FilePath != "" {
								paths = append(paths, fd.FilePath)
								_ = pathList.SetModel(paths)
							}
						}},
						PushButton{Text: "Rimuovi", OnClicked: func() {
							if i := pathList.CurrentIndex(); i >= 0 && i < len(paths) {
								paths = append(paths[:i], paths[i+1:]...)
								_ = pathList.SetModel(paths)
							}
						}},
						HSpacer{},
					}},

					section("Dove salvare"),
					Composite{Layout: VBox{MarginsZero: true, Spacing: 4}, Children: destBoxes},
					Label{Text: wrap("Ogni destinazione tiene una copia completa e indipendente: se una non risponde, il backup va avanti sulle altre.", 90), TextColor: rondoTesto},

					section("Esclusioni"),
					Label{Text: wrap("Uno schema per riga, per esempio *.tmp, node_modules o C:\\Users\\*\\AppData\\Local\\Temp", 90), TextColor: rondoTesto},
					TextEdit{AssignTo: &excludes, Text: strings.Join(j.Excludes, "\r\n"), VScroll: true, MinSize: Size{Height: 70}, Font: Font{Family: "Consolas", PointSize: 9}},
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
						CheckBox{AssignTo: &caches, Text: "Salta le cartelle di cache", Checked: j.ExcludeCaches},
						HSpacer{},
						Label{Text: "Salta i file più grandi di"},
						LineEdit{AssignTo: &maxSize, Text: j.ExcludeLargerThan, CueBanner: "es. 4G", MaxSize: Size{Width: 70}},
					}},

					section("Pianificazione"),
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
						ComboBox{AssignTo: &mode, Model: []string{"Solo manuale", "Ogni N ore o minuti", "Ogni giorno", "Giorni della settimana"}, CurrentIndex: modeIdx, OnCurrentIndexChanged: func() { updateMode() }},
						Label{Text: "  ogni"},
						NumberEdit{AssignTo: &every, Value: everyVal, MinValue: 1, MaxValue: 10000, Decimals: 0, MaxSize: Size{Width: 70}},
						ComboBox{AssignTo: &unit, Model: []string{"ore", "minuti"}, CurrentIndex: unitIdx},
						HSpacer{},
					}},
					Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
						Label{Text: "Orari, separati da virgola"},
						LineEdit{AssignTo: &times, Text: strings.Join(j.Schedule.Times, ", "), CueBanner: "12:30, 21:00"},
					}},
					Composite{Layout: HBox{MarginsZero: true}, Children: dayBoxes},
					left(CheckBox{AssignTo: &catch, Text: "Se il PC era spento all'orario previsto, esegui appena possibile", Checked: j.Schedule.CatchUp}),

					section("Versioni da conservare"),
					Composite{Layout: HBox{MarginsZero: true}, Children: keepW},
					Label{Text: "Lascia tutto a 0 per conservare ogni versione per sempre.", TextColor: rondoTesto},

					section("File aperti"),
					left(CheckBox{AssignTo: &vss, Text: "Usa le copie shadow di Windows (VSS) per salvare anche i file aperti", Checked: j.UseVSS}),
					Label{Text: wrap(vssNote, 90), TextColor: rondoTesto},
				},
			},
			Composite{
				Background: SolidColorBrush{Color: rondoMenta},
				Layout:     HBox{Margins: Margins{Left: 24, Top: 10, Right: 24, Bottom: 10}},
				Children: []Widget{
					Label{AssignTo: &errLbl, TextColor: walk.RGB(0xA0, 0x10, 0x10)},
					HSpacer{},
					PushButton{AssignTo: &okBtn, Text: "Salva lavoro", OnClicked: save},
					PushButton{AssignTo: &cancelBtn, Text: "Annulla", OnClicked: func() { dlg.Cancel() }},
				},
			},
		},
	}.Create(u.mw)
	if err != nil {
		u.errorBox(err)
		return
	}
	updateMode()
	name.SetFocus()
	u.runDialog(dlg)
	u.refresh()
}

// buttonRow mette dei bottoni in fila, allineati a sinistra.
func buttonRow(bs ...Widget) Widget {
	return Composite{
		MaxSize:  Size{Width: 100000, Height: 44},
		Layout:   HBox{MarginsZero: true, Spacing: 10},
		Children: append(bs, HSpacer{}),
	}
}

// left allinea un controllo a sinistra.
func left(w Widget) Widget {
	return Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{w, HSpacer{}}}
}
