//go:build windows

package gui

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"

	"rondobackup/internal/engine"
)

// snapModel è l'elenco delle versioni (snapshot) nel repository.
type snapModel struct {
	walk.TableModelBase
	snaps []engine.Snapshot
	names map[string]string // id lavoro → nome
}

func (m *snapModel) RowCount() int { return len(m.snaps) }
func (m *snapModel) Value(row, col int) interface{} {
	s := m.snaps[row]
	switch col {
	case 0:
		return s.Time.Local().Format("02/01/2006 15:04")
	case 1:
		for _, t := range s.Tags {
			if n, ok := m.names[strings.TrimPrefix(t, "job:")]; ok && strings.HasPrefix(t, "job:") {
				return n
			}
		}
		return strings.Join(s.Paths, ", ")
	case 2:
		if s.Summary != nil {
			return fmt.Sprintf("%d", s.Summary.TotalFiles)
		}
		return ""
	case 3:
		if s.Summary != nil {
			return Bytes(s.Summary.TotalBytes)
		}
		return ""
	}
	return s.ShortID
}

// nodeModel è il contenuto di una cartella della versione, con le caselle
// per scegliere cosa ripristinare.
type nodeModel struct {
	walk.TableModelBase
	nodes []engine.Node
	sel   map[string]bool // percorsi scelti, anche in altre cartelle
}

func (m *nodeModel) RowCount() int { return len(m.nodes) }
func (m *nodeModel) Value(row, col int) interface{} {
	n := m.nodes[row]
	switch col {
	case 0:
		if n.Type == "dir" {
			return "📁 " + n.Name
		}
		return n.Name
	case 1:
		if n.Type == "dir" {
			return ""
		}
		return Bytes(n.Size)
	}
	if n.MTime.IsZero() {
		return ""
	}
	return n.MTime.Local().Format("02/01/2006 15:04")
}
func (m *nodeModel) Checked(row int) bool { return m.sel[m.nodes[row].Path] }
func (m *nodeModel) SetChecked(row int, on bool) error {
	p := m.nodes[row].Path
	if on {
		m.sel[p] = true
	} else {
		delete(m.sel, p)
	}
	return nil
}

func (u *ui) restoreWidgets() []Widget {
	var (
		destCB, jobCB    *walk.ComboBox
		snapTV, nodeTV   *walk.TableView
		snapInfo, where  *walk.Label
		selInfo, status  *walk.Label
		target           *walk.LineEdit
		jobIDs           []string
		cur              *engine.Snapshot
		curDest          string // destinazione della versione aperta
		dir              string
		loadingSnapshots bool
	)
	cfg := u.a.Config()
	jobNames := []string{"Tutti i lavori"}
	names := map[string]string{}
	jobIDs = []string{""}
	for _, j := range cfg.Jobs {
		jobNames = append(jobNames, j.Name)
		jobIDs = append(jobIDs, j.ID)
		names[j.ID] = j.Name
	}
	var destNames, destIDs []string
	for _, d := range cfg.Destinations {
		if d.Initialized {
			destNames, destIDs = append(destNames, d.Name), append(destIDs, d.ID)
		}
	}
	sm := &snapModel{names: names}
	nm := &nodeModel{sel: map[string]bool{}}
	home, _ := os.UserHomeDir()
	defTarget := filepath.Join(home, "Ripristino RondoBackup")

	alive := func(w walk.Window) bool { return w != nil && !w.IsDisposed() }
	setStatus := func(text string, isErr bool) {
		if !alive(status) {
			return
		}
		_ = status.SetText(text)
		if isErr {
			status.SetTextColor(walk.RGB(0xA0, 0x10, 0x10))
		} else {
			status.SetTextColor(u.th.muted)
		}
	}
	updateSel := func() {
		if !alive(selInfo) {
			return
		}
		n := len(nm.sel)
		switch n {
		case 0:
			_ = selInfo.SetText("Nessun elemento scelto.")
		case 1:
			_ = selInfo.SetText("1 elemento scelto.")
		default:
			_ = selInfo.SetText(fmt.Sprintf("%d elementi scelti.", n))
		}
	}
	browse := func(d string) {
		if cur == nil {
			return
		}
		snap, dest := cur.ID, curDest
		setStatus("Lettura della cartella…", false)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			nodes, err := u.a.ListFiles(ctx, dest, snap, d)
			u.wapp.Synchronize(func() {
				if !alive(nodeTV) || cur == nil || cur.ID != snap {
					return
				}
				if err != nil {
					setStatus(err.Error(), true)
					return
				}
				sort.Slice(nodes, func(i, j int) bool {
					if (nodes[i].Type == "dir") != (nodes[j].Type == "dir") {
						return nodes[i].Type == "dir"
					}
					return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
				})
				dir = d
				nm.nodes = nodes
				nm.PublishRowsReset()
				shown := d
				if shown == "" {
					shown = "/"
				}
				_ = where.SetText("Cartella: " + shown)
				setStatus("", false)
			})
		}()
	}
	loadSnaps := func() {
		if loadingSnapshots {
			return
		}
		if len(destIDs) == 0 {
			setStatus("Nessuna destinazione pronta: completala nella pagina «Destinazioni».", true)
			return
		}
		loadingSnapshots = true
		dest := destIDs[max(0, destCB.CurrentIndex())]
		// Le versioni di un'altra destinazione non valgono più.
		cur, curDest, dir = nil, dest, ""
		sm.snaps, nm.nodes, nm.sel = nil, nil, map[string]bool{}
		sm.PublishRowsReset()
		nm.PublishRowsReset()
		updateSel()
		_ = snapInfo.SetText("Scegli una versione qui sopra.")
		_ = where.SetText("Cartella: /")
		job := jobIDs[max(0, jobCB.CurrentIndex())]
		destCB.SetEnabled(false)
		jobCB.SetEnabled(false)
		setStatus("Lettura delle versioni da "+destNames[max(0, destCB.CurrentIndex())]+"…", false)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			snaps, err := u.a.Snapshots(ctx, dest, job)
			u.wapp.Synchronize(func() {
				loadingSnapshots = false
				if !alive(snapTV) {
					return
				}
				destCB.SetEnabled(true)
				jobCB.SetEnabled(true)
				if err != nil {
					setStatus(err.Error(), true)
					return
				}
				sort.Slice(snaps, func(i, j int) bool { return snaps[i].Time.After(snaps[j].Time) })
				sm.snaps = snaps
				sm.PublishRowsReset()
				if len(snaps) == 0 {
					setStatus("Nessuna versione trovata.", false)
				} else {
					setStatus(fmt.Sprintf("%d versioni. Scegline una per vedere i file.", len(snaps)), false)
				}
			})
		}()
	}
	openSnap := func() {
		i := snapTV.CurrentIndex()
		if i < 0 || i >= len(sm.snaps) {
			return
		}
		s := sm.snaps[i]
		cur = &s
		nm.sel = map[string]bool{}
		updateSel()
		_ = snapInfo.SetText("Versione del " + s.Time.Local().Format("02/01/2006 alle 15:04"))
		browse("")
	}
	up := func() {
		if dir == "" || dir == "/" {
			return
		}
		p := path.Dir(dir)
		if p == "/" || p == "." {
			p = ""
		}
		browse(p)
	}
	doRestore := func(includes []string) {
		if cur == nil {
			setStatus("Scegli prima una versione.", true)
			return
		}
		t := strings.TrimSpace(target.Text())
		if !filepath.IsAbs(t) {
			setStatus("Scegli la cartella in cui ripristinare (percorso completo).", true)
			return
		}
		if u.a.Busy() {
			setStatus("È già in corso un'altra operazione: riprova quando è finita.", true)
			return
		}
		what := "tutta la versione"
		if len(includes) > 0 {
			what = fmt.Sprintf("%d elementi scelti", len(includes))
		}
		if walk.MsgBox(u.mw, "Ripristino", "Ripristinare "+what+" in\n"+t+"?\n\nI file già presenti con lo stesso nome verranno sovrascritti.", walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
			return
		}
		snap, dest := cur.ID, curDest
		go func() {
			err := u.a.Restore(dest, snap, t, includes)
			if err != nil {
				u.a.Logf("ripristino fallito: %v", err)
			} else {
				u.a.Logf("ripristino completato in %s", t)
			}
			u.wapp.Synchronize(func() {
				if err != nil {
					setStatus("Ripristino non riuscito: "+err.Error(), true)
				} else {
					setStatus("Ripristino completato in "+t+".", false)
				}
			})
		}()
		setStatus("Ripristino avviato: l'avanzamento è anche nella Panoramica.", false)
	}

	loadW, _ := u.button("Mostra versioni", true, loadSnaps)
	upW, _ := u.button("Cartella superiore", false, up)
	pickW, _ := u.button("Sfoglia…", false, func() {
		fd := walk.FileDialog{Title: "Dove ripristinare i file"}
		if ok, _ := fd.ShowBrowseFolder(u.mw); ok && fd.FilePath != "" {
			_ = target.SetText(fd.FilePath)
		}
	})
	goSelW, _ := u.button("Ripristina gli elementi scelti", true, func() {
		if len(nm.sel) == 0 {
			setStatus("Spunta almeno un file o una cartella, oppure ripristina tutta la versione.", true)
			return
		}
		var inc []string
		for p := range nm.sel {
			inc = append(inc, p)
		}
		sort.Strings(inc)
		doRestore(inc)
	})
	goAllW, _ := u.button("Ripristina tutta la versione", false, func() { doRestore(nil) })
	u.pageInit = loadSnaps

	w := u.pageTitle("Ripristino")
	return append(w,
		Label{AssignTo: &status, TextColor: u.th.muted},
		u.card("1. Scegli la versione", nil, true, 40,
			Composite{Layout: HBox{MarginsZero: true, Spacing: 10}, Children: []Widget{
				Label{Text: "Da"},
				ComboBox{AssignTo: &destCB, Model: destNames, CurrentIndex: min(0, len(destNames)-1), OnCurrentIndexChanged: loadSnaps, MinSize: Size{Width: 160}},
				Label{Text: "Lavoro"},
				ComboBox{AssignTo: &jobCB, Model: jobNames, CurrentIndex: 0, OnCurrentIndexChanged: loadSnaps, MinSize: Size{Width: 160}},
				loadW,
				HSpacer{},
			}},
			TableView{
				AssignTo: &snapTV, Model: sm, AlternatingRowBG: true, MinSize: Size{Height: 140}, StretchFactor: 100,
				Columns: []TableViewColumn{
					{Title: "Data", Width: 140},
					{Title: "Lavoro", Width: 220},
					{Title: "File", Width: 90},
					{Title: "Dimensione", Width: 110},
					{Title: "Codice", Width: 90},
				},
				OnCurrentIndexChanged: openSnap,
			},
		),
		u.card("2. Scegli i file", nil, true, 60,
			Label{AssignTo: &snapInfo, Text: "Scegli una versione qui sopra.", Font: Font{Family: fontBody, PointSize: 10, Bold: true}},
			Composite{Layout: HBox{MarginsZero: true, Spacing: 10}, Children: []Widget{
				Label{AssignTo: &where, Text: "Cartella: /"},
				HSpacer{},
				upW,
			}},
			TableView{
				AssignTo: &nodeTV, Model: nm, CheckBoxes: true, AlternatingRowBG: true, MinSize: Size{Height: 180}, StretchFactor: 100,
				Columns: []TableViewColumn{
					{Title: "Nome", Width: 380},
					{Title: "Dimensione", Width: 110},
					{Title: "Modificato", Width: 140},
				},
				OnItemActivated: func() {
					if i := nodeTV.CurrentIndex(); i >= 0 && i < len(nm.nodes) && nm.nodes[i].Type == "dir" {
						browse(nm.nodes[i].Path)
					}
				},
				OnMouseUp: func(x, y int, b walk.MouseButton) { updateSel() },
				OnKeyUp:   func(k walk.Key) { updateSel() },
			},
			Label{AssignTo: &selInfo, Text: "Nessun elemento scelto.", TextColor: u.th.muted},
			u.note("Doppio clic su una cartella per aprirla. Le spunte restano anche cambiando cartella."),
		),
		u.card("3. Dove ripristinare", nil, true, 0,
			Composite{Layout: HBox{MarginsZero: true, Spacing: 10}, Children: []Widget{
				LineEdit{AssignTo: &target, Text: defTarget},
				pickW,
			}},
			buttonRow(goSelW, goAllW),
		),
	)
}
