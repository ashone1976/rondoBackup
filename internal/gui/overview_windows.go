//go:build windows

package gui

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"

	"rondobackup/internal/app"
	"rondobackup/internal/config"
	"rondobackup/internal/platform"
	"rondobackup/internal/schedule"
)

type jobRow struct {
	id, name, status, last, next, added string
	statusCode                          string
	enabled                             bool
}

type jobModel struct {
	walk.TableModelBase
	rows []jobRow
	// badge: prima colonna con il tondo numerato, come nel cerchio (stile Rondo).
	badge bool
}

func (m *jobModel) RowCount() int { return len(m.rows) }
func (m *jobModel) Value(row, col int) interface{} {
	r := m.rows[row]
	if m.badge {
		if col == 0 {
			return ""
		}
		col--
	}
	switch col {
	case 0:
		return r.name
	case 1:
		return r.status
	case 2:
		return r.last
	case 3:
		return r.next
	}
	return r.added
}

type overview struct {
	statusImg *walk.ImageView
	statusLbl *walk.Label
	dial      *dial
	bandLine1 *walk.Label
	bandLine2 *walk.Label
	setupLbl  *walk.Label

	updBox *walk.Composite
	updLbl *walk.Label

	vaultBox  *walk.Composite
	vaultLbl  *walk.Label
	vaultBtn  *walk.PushButton
	vaultOpen *walk.PushButton

	runBox    *walk.Composite
	runTitle  *walk.Label
	runBar    *walk.ProgressBar
	runDetail *walk.Label

	jobs     *walk.TableView
	model    *jobModel
	runBtn   *walk.PushButton
	runAll   *walk.PushButton
	emptyLbl *walk.Label

	repoLbl  *walk.Label
	checkBtn *walk.PushButton
	pruneBtn *walk.PushButton
}

func (u *ui) overviewWidgets() []Widget {
	o := &u.ov
	o.model = &jobModel{badge: u.th.ident}
	var w []Widget
	if u.th.ident {
		w = []Widget{u.bandWidgets()}
	} else {
		w = append(u.pageTitle("Panoramica"), u.statusCard())
	}
	return append(w,
		u.card("Aggiornamento disponibile", &o.updBox, false, 0,
			Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
				Label{AssignTo: &o.updLbl},
				HSpacer{},
				PushButton{Text: "Installa…", OnClicked: u.installUpdate},
			}},
		),

		u.card("Unità cifrata", &o.vaultBox, false, 0,
			// Altezza fissa: il bottone compare e scompare senza essere tagliato.
			Composite{MinSize: Size{Height: 40}, Layout: HBox{MarginsZero: true}, Children: []Widget{
				Label{AssignTo: &o.vaultLbl},
				HSpacer{},
				PushButton{AssignTo: &o.vaultOpen, Text: "Apri", OnClicked: u.openVaultDrive},
				PushButton{AssignTo: &o.vaultBtn, Text: "Sblocca…", OnClicked: u.vaultButton},
			}},
		),

		u.card("Operazione in corso", &o.runBox, false, 0,
			Label{AssignTo: &o.runTitle, Font: Font{Family: "Segoe UI", PointSize: 9, Bold: true}},
			ProgressBar{AssignTo: &o.runBar, MinValue: 0, MaxValue: 1000},
			Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
				Label{AssignTo: &o.runDetail, EllipsisMode: EllipsisPath},
				PushButton{Text: "Interrompi", OnClicked: u.a.Cancel},
			}},
		),

		u.card("Lavori di backup", nil, true, 100,
			Label{AssignTo: &o.emptyLbl, Visible: false, Text: "Nessun lavoro configurato: crealo nella sezione «Lavori di backup»."},
			TableView{
				AssignTo:         &o.jobs,
				MinSize:          Size{Height: 170},
				Model:            o.model,
				AlternatingRowBG: true,
				Columns: append(badgeColumn(u.th.ident), []TableViewColumn{
					{Title: "Lavoro", Width: 200},
					{Title: "Ultimo esito", Width: 140},
					{Title: "Ultimo backup", Width: 110},
					{Title: "Prossimo", Width: 120},
					{Title: "Dati aggiunti", Width: 100},
				}...),
				StyleCell: func(s *walk.CellStyle) {
					if s.Row() >= len(o.model.rows) {
						return
					}
					col := s.Col()
					if o.model.badge {
						if col == 0 {
							paintBadge(s, o.model.rows[s.Row()], s.Row()+1)
							return
						}
						col--
					}
					if col != 1 {
						return
					}
					switch o.model.rows[s.Row()].statusCode {
					case "error":
						s.TextColor = walk.RGB(0xC0, 0x20, 0x20)
					case "warning":
						s.TextColor = walk.RGB(0xA0, 0x60, 0x00)
					case "ok":
						s.TextColor = walk.RGB(0x10, 0x80, 0x30)
					}
				},
				OnCurrentIndexChanged: func() { u.refreshButtons() },
				OnItemActivated:       u.runSelected,
			},
			Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
				PushButton{AssignTo: &o.runBtn, Text: "Esegui ora", OnClicked: u.runSelected},
				PushButton{AssignTo: &o.runAll, Text: "Esegui tutti", OnClicked: u.runAll},
				HSpacer{},
			}},
		),

		u.card("Repository", nil, true, 0,
			Label{AssignTo: &o.repoLbl},
			Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
				PushButton{AssignTo: &o.checkBtn, Text: "Verifica integrità ora", OnClicked: func() { u.maintenance("check") }},
				PushButton{AssignTo: &o.pruneBtn, Text: "Libera spazio ora", OnClicked: func() { u.maintenance("prune") }},
				HSpacer{},
			}},
		),
	)
}

func (u *ui) statusCard() Widget {
	o := &u.ov
	return u.card("", nil, true, 0,
		Composite{Layout: HBox{MarginsZero: true, Spacing: 10}, Children: []Widget{
			ImageView{AssignTo: &o.statusImg, MinSize: Size{Width: 32, Height: 32}, MaxSize: Size{Width: 32, Height: 32}, Mode: ImageViewModeShrink},
			Composite{Layout: VBox{MarginsZero: true, Spacing: 2}, Children: []Widget{
				Label{AssignTo: &o.statusLbl, Font: Font{Family: "Segoe UI Semibold", PointSize: 12}},
				Label{AssignTo: &o.setupLbl, Visible: false, TextColor: walk.RGB(0xA0, 0x50, 0x00)},
			}},
			HSpacer{},
		}},
	)
}

func (u *ui) refreshOverview(st app.Status, msg string) {
	o := &u.ov
	if o.statusLbl == nil || o.statusLbl.IsDisposed() {
		return
	}
	now := time.Now()
	if ic := u.icons[st]; ic != nil && o.statusImg != nil {
		_ = o.statusImg.SetImage(ic)
	}
	if o.dial == nil {
		_ = o.statusLbl.SetText(msg)
	}
	if err := u.a.Ready(); err != nil {
		_ = o.setupLbl.SetText("Da completare: " + err.Error())
		o.setupLbl.SetVisible(true)
	} else {
		o.setupLbl.SetVisible(false)
	}

	us := u.a.UpdateStatus()
	if us.Available != "" && !us.Busy {
		_ = o.updLbl.SetText(fmt.Sprintf("È disponibile RondoBackup %s (installata: %s).", us.Available, us.Current))
		o.updBox.SetVisible(true)
	} else {
		o.updBox.SetVisible(false)
	}

	vs := u.a.VaultStatus()
	o.vaultBox.SetVisible(vs.Configured)
	if vs.Configured {
		drive := platform.VaultMountPoint(vs.Drive)
		var text, btn string
		switch {
		case vs.Busy == "mounting":
			text, btn = "Montaggio dell'unità "+drive+" in corso…", ""
		case vs.Busy == "unmounting":
			text, btn = "Caricamento delle modifiche e chiusura dell'unità…", ""
		case vs.Busy == "moving":
			text, btn = "Copia dell'unità sulla nuova destinazione…", ""
		case vs.Mounted:
			text, btn = "Unità "+drive+" sbloccata, su "+vs.Destination, "Blocca"
			if vs.Pending > 0 {
				text += fmt.Sprintf(" · %d file in caricamento", vs.Pending)
			}
		case !vs.LockedUntil.IsZero() && vs.LockedUntil.After(now):
			text, btn = "Bloccata: troppi codici errati, riprova tra "+Duration(vs.LockedUntil.Sub(now)), ""
		default:
			text, btn = "Unità bloccata", "Sblocca…"
		}
		if vs.Error != "" && !vs.Mounted && vs.Busy == "" {
			text += " · " + vs.Error
		}
		_ = o.vaultLbl.SetText(text)
		o.vaultBtn.SetVisible(btn != "")
		_ = o.vaultBtn.SetText(btn)
		o.vaultOpen.SetVisible(vs.Mounted)
	}

	state, run := u.a.State()
	o.runBox.SetVisible(run != nil)
	if run != nil {
		_ = o.runTitle.SetText(run.Title())
		o.runBar.SetValue(int(run.Progress.Percent * 10))
		p := run.Progress
		detail := "Avviato " + When(run.Started, now)
		if p.TotalFiles > 0 {
			detail = fmt.Sprintf("%d di %d file · %s di %s", p.FilesDone, p.TotalFiles, Bytes(p.BytesDone), Bytes(p.TotalBytes))
			if p.ETA > 0 {
				detail += " · mancano " + Duration(time.Duration(p.ETA)*time.Second)
			}
		}
		if p.Current != "" {
			detail += " · " + p.Current
		}
		_ = o.runDetail.SetText(detail)
	}

	cfg := u.a.Config()
	rows := make([]jobRow, 0, len(cfg.Jobs))
	var codes, names []string
	var lastOK, nextT time.Time
	var nextName string
	for _, j := range cfg.Jobs {
		r := jobRow{id: j.ID, name: j.Name, enabled: j.Enabled}
		js := state.Jobs[j.ID]
		if js != nil {
			r.statusCode = js.LastStatus
			r.status = StatusLabel(js.LastStatus) + app.FailedDests(cfg, js)
			r.last = When(js.LastRun, now)
			if js.LastStatus != "error" && js.LastSnapshot != "" {
				r.added = Bytes(js.LastAdded)
			}
		} else {
			r.status, r.last = StatusLabel(""), "mai"
		}
		switch {
		case !j.Enabled:
			r.next = "disattivato"
		case j.Schedule.Mode == "manual":
			r.next = "manuale"
		default:
			ref := u.a.Started
			if js != nil && !js.LastRun.IsZero() {
				ref = js.LastRun
			}
			if n := schedule.Next(j.Schedule, ref); !n.IsZero() {
				if nextT.IsZero() || n.Before(nextT) {
					nextT, nextName = n, j.Name
				}
				if n.Before(now) {
					r.next = "appena possibile"
				} else {
					r.next = When(n, now)
				}
			}
		}
		if run != nil && run.JobID == j.ID {
			r.status, r.statusCode = "In corso", "running"
		}
		if js != nil && js.LastSuccess.After(lastOK) {
			lastOK = js.LastSuccess
		}
		if j.Enabled {
			codes, names = append(codes, r.statusCode), append(names, strconv.Itoa(len(rows)+1))
		}
		rows = append(rows, r)
	}
	if o.dial != nil {
		o.dial.set(codes, names, run != nil)
		_ = o.statusLbl.SetText(bandHeadline(st))
		line1 := "Nessun backup completato finora"
		if !lastOK.IsZero() {
			line1 = "Ultimo backup riuscito " + When(lastOK, now)
		}
		line2 := ""
		switch {
		case st == app.StatusError || st == app.StatusRunning:
			line2 = msg
		case !nextT.IsZero() && nextT.After(now):
			line2 = "Prossimo: " + nextName + ", " + When(nextT, now)
		case !nextT.IsZero():
			line2 = "Prossimo: " + nextName + ", appena possibile"
		}
		_ = o.bandLine1.SetText(line1)
		_ = o.bandLine2.SetText(line2)
	}
	if !sameRows(o.model.rows, rows) {
		sel := o.jobs.CurrentIndex()
		o.model.rows = rows
		o.model.PublishRowsReset()
		if sel >= 0 && sel < len(rows) {
			_ = o.jobs.SetCurrentIndex(sel)
		} else if len(rows) > 0 {
			_ = o.jobs.SetCurrentIndex(0)
		}
	}
	o.emptyLbl.SetVisible(len(rows) == 0)
	o.jobs.SetVisible(len(rows) > 0)

	_ = o.repoLbl.SetText(repoText(cfg, state, now))
	u.refreshButtons()
}

func sameRows(a, b []jobRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func repoText(cfg config.Config, st config.State, now time.Time) string {
	if len(cfg.Destinations) == 0 {
		return "Nessuna destinazione: aggiungi la prima nella pagina «Destinazioni»."
	}
	var lines []string
	for _, d := range cfg.Destinations {
		lines = append(lines, fmt.Sprintf("%s · %s@%s:%s", d.Name, d.User, d.Host, d.Path))
		if !d.Initialized {
			lines = append(lines, "     da completare nella pagina «Destinazioni»")
			continue
		}
		ds := st.Dests[d.ID]
		if ds == nil {
			ds = &config.DestState{}
		}
		check := When(ds.LastCheck, now)
		switch ds.LastCheckStatus {
		case "ok":
			check += " (riuscita)"
		case "error":
			check += " (FALLITA)"
		}
		lines = append(lines, "     verifica integrità: "+check+" · pulizia: "+When(ds.LastPrune, now))
	}
	return strings.Join(lines, "\r\n")
}

func (u *ui) refreshButtons() {
	o := &u.ov
	busy := u.a.Busy()
	ready := u.a.Ready() == nil
	o.runBtn.SetEnabled(ready && !busy && o.jobs.CurrentIndex() >= 0)
	o.runAll.SetEnabled(ready && !busy && len(o.model.rows) > 0)
	o.checkBtn.SetEnabled(ready && !busy)
	o.pruneBtn.SetEnabled(ready && !busy)
}

func (u *ui) runSelected() {
	i := u.ov.jobs.CurrentIndex()
	if i < 0 || i >= len(u.ov.model.rows) {
		return
	}
	if u.a.Busy() {
		u.errorBox(app.ErrBusy)
		return
	}
	if err := u.a.Ready(); err != nil {
		u.errorBox(err)
		return
	}
	id := u.ov.model.rows[i].id
	go func() {
		if err := u.a.RunJob(id); err != nil {
			u.a.Logf("esecuzione manuale %s: %v", id, err)
		}
	}()
	u.refreshButtons()
}

func (u *ui) maintenance(kind string) {
	if u.a.Busy() {
		u.errorBox(app.ErrBusy)
		return
	}
	if kind == "prune" && walk.MsgBox(u.mw, platform.AppName, "La pulizia elimina dal server i dati delle versioni che non vanno più conservate, in tutte le destinazioni. Può richiedere diversi minuti.\n\nProcedere?", walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
		return
	}
	go func() { _ = u.a.Maintenance(kind) }()
}

func (u *ui) vaultButton() {
	vs := u.a.VaultStatus()
	if vs.Mounted {
		if vs.Pending > 0 && walk.MsgBox(u.mw, platform.AppName, fmt.Sprintf("%d file sono ancora in caricamento: verranno caricati prima di chiudere l'unità.\n\nBloccare l'unità?", vs.Pending), walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
			return
		}
		go u.a.VaultLock()
		return
	}
	u.askVaultCode()
}

func (u *ui) openVaultDrive() {
	vs := u.a.VaultStatus()
	if !vs.Mounted {
		u.errorBox(errors.New("unità non sbloccata"))
		return
	}
	if err := platform.OpenFolder(platform.VaultMountPoint(vs.Drive) + string(os.PathSeparator)); err != nil {
		u.errorBox(err)
	}
}

func (u *ui) installUpdate() {
	us := u.a.UpdateStatus()
	msg := fmt.Sprintf("Installare RondoBackup %s?\n\nL'unità cifrata verrà bloccata dopo aver caricato le modifiche, poi l'app si riavvierà da sola.", us.Available)
	if walk.MsgBox(u.mw, platform.AppName, msg, walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
		return
	}
	go func() {
		if err := u.a.InstallUpdate(); err != nil {
			u.wapp.Synchronize(func() { u.errorBox(err) })
		}
	}()
}
