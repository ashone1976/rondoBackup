//go:build windows

package gui

import (
	"slices"
	"strconv"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"

	"rondobackup/internal/config"
)

// step è un passo della guida: done dice se è già stato fatto (nil se non si
// può sapere), section è la pagina da aprire.
type step struct {
	title, body string
	optional    bool
	done        func() bool
	section     string
}

func (u *ui) guideSteps() []step {
	// any dice se almeno una destinazione è arrivata a quel punto.
	any := func(ok func(config.Storage) bool) func() bool {
		return func() bool { return slices.ContainsFunc(u.a.Config().Destinations, ok) }
	}
	return []step{
		{title: "Aggiungi una destinazione", section: "Destinazioni",
			body: "Uno Storage Box, un NAS o un altro server con SSH. Meglio con un utente dedicato al PC.",
			done: any(func(d config.Storage) bool { return d.Host != "" })},
		{title: "Verifica il server e installa la chiave", section: "Destinazioni",
			body: "Leggi e conferma l'impronta del server, poi installa la chiave SSH con la password dell'utente.",
			done: any(func(d config.Storage) bool { return d.HostKeyFingerprint != "" })},
		{title: "Crea il repository e conserva il kit", section: "Destinazioni",
			body: "Crea il repository cifrato. Stampa il kit di recupero e mettilo lontano dal PC: senza, i backup non si aprono.",
			done: any(func(d config.Storage) bool { return d.Initialized })},
		{title: "Crea il primo lavoro di backup", section: "Lavori di backup",
			body: "Scegli le cartelle da salvare e quando. Per i documenti va bene ogni giorno; per il lavoro in corso, ogni ora.",
			done: func() bool { return len(u.a.Config().Jobs) > 0 }},
		{title: "Fai il primo backup", section: "Panoramica",
			body: "Dalla Panoramica premi «Esegui tutti». Il primo è il più lungo: i successivi inviano solo le modifiche.",
			done: func() bool {
				st, _ := u.a.State()
				for _, js := range st.Jobs {
					if js != nil && !js.LastSuccess.IsZero() {
						return true
					}
				}
				return false
			}},
		{title: "Aggiungi una seconda destinazione", section: "Destinazioni", optional: true,
			body: "Una copia in un altro posto, per esempio sul NAS: se perdi una destinazione, resta l'altra. Poi spuntala nei lavori.",
			done: func() bool {
				n := 0
				for _, d := range u.a.Config().Destinations {
					if d.Initialized {
						n++
					}
				}
				return n > 1
			}},
		{title: "Attiva le notifiche email", section: "Notifiche email", optional: true,
			body: "Così se un backup non riesce te ne accorgi subito. Poi invia l'email di prova.",
			done: func() bool { return u.a.Config().SMTP.Enabled }},
		{title: "Crea l'unità cifrata", section: "Unità cifrata", optional: true,
			body: "Un disco R: in Esplora risorse, con i file cifrati sulla destinazione che scegli. Conserva anche il suo kit di recupero.",
			done: func() bool { return u.a.VaultStatus().Configured }},
		{title: "Avvia RondoBackup con Windows", section: "Impostazioni",
			body: "Senza avvio automatico i backup pianificati non partono. Come amministratore salva anche i file aperti.",
			done: func() bool { return u.a.Config().Autostart }},
		{title: "Prova un ripristino", section: "Ripristino", optional: true,
			body: "Ripristina un file in una cartella di prova e aprilo. È l'unico modo per essere sicuri che il backup funzioni."},
	}
}

// setupDone dice se i passi indispensabili sono fatti (per aprire la guida
// al primo avvio).
func (u *ui) setupDone() bool {
	for _, s := range u.guideSteps() {
		if !s.optional && s.done != nil && !s.done() {
			return false
		}
	}
	return true
}

func (u *ui) guideWidgets() []Widget {
	steps := u.guideSteps()
	// Lunghezza fissa: AssignTo tiene l'indirizzo degli elementi.
	states := make([]*walk.Label, len(steps))
	dots := make([]*stepDot, len(steps))
	var count *walk.Label
	show := func() {
		if count == nil || count.IsDisposed() {
			return
		}
		need, ok := 0, 0
		for i, s := range steps {
			if s.done == nil {
				_ = states[i].SetText("consigliato")
				dots[i].set(false)
				continue
			}
			d := s.done()
			if !s.optional {
				need++
				if d {
					ok++
				}
			}
			txt := "da fare"
			if d {
				txt = "fatto"
			} else if s.optional {
				txt = "facoltativo"
			}
			_ = states[i].SetText(txt)
			if !d && !s.optional {
				states[i].SetTextColor(walk.RGB(0xB0, 0x30, 0x10))
			} else {
				states[i].SetTextColor(u.th.muted)
			}
			dots[i].set(d)
		}
		if ok == need {
			_ = count.SetText("I passi indispensabili sono tutti fatti. RondoBackup lavora da solo: ogni tanto dai un'occhiata alla Panoramica.")
		} else {
			_ = count.SetText("Fatti " + strconv.Itoa(ok) + " passi indispensabili su " + strconv.Itoa(need) + ". Segui l'ordine: ogni passo usa quello prima.")
		}
	}
	rows := []Widget{}
	for i, s := range steps {
		s := s
		d := &stepDot{num: i + 1}
		dots[i] = d
		title := s.title
		if s.optional {
			title += " (facoltativo)"
		}
		go_, _ := u.button("Vai", false, func() {
			for _, sec := range u.sections {
				if sec.title == s.section {
					u.openSection(sec)
				}
			}
		})
		rows = append(rows, Composite{
			Layout: HBox{Margins: Margins{Top: 6, Bottom: 6}, Spacing: 14},
			Children: []Widget{
				d.widget(u.th.bg),
				Composite{Layout: VBox{MarginsZero: true, Spacing: 2}, Children: []Widget{
					Label{Text: title, Font: Font{Family: fontBody, PointSize: 11, Bold: true}, TextColor: u.th.text},
					Label{Text: wrap(s.body, 85), TextColor: u.th.muted},
				}},
				HSpacer{},
				Label{AssignTo: &states[i], MinSize: Size{Width: 80}, TextColor: u.th.muted},
				go_,
			},
		})
	}
	u.pageInit, u.pageRefresh = show, show
	w := u.pageTitle("Guida passo passo")
	w = append(w, Label{AssignTo: &count, Font: Font{Family: fontBody, PointSize: 11}, TextColor: u.th.text})
	return append(w, u.card("", nil, true, 0, rows...))
}

// stepDot è il tondo numerato di un passo: pieno di verde se fatto.
type stepDot struct {
	cw   *walk.CustomWidget
	num  int
	done bool
	font *walk.Font
}

func (d *stepDot) set(done bool) {
	if d.done != done {
		d.done = done
		if d.cw != nil && !d.cw.IsDisposed() {
			_ = d.cw.Invalidate()
		}
	}
}

func (d *stepDot) widget(bg walk.Color) Widget {
	d.font, _ = walk.NewFont(fontHeavy, 11, 0)
	return Composite{
		MinSize: Size{Width: 34, Height: 34}, MaxSize: Size{Width: 34, Height: 34},
		Layout: HBox{MarginsZero: true},
		Children: []Widget{CustomWidget{
			AssignTo: &d.cw, MinSize: Size{Width: 34, Height: 34}, MaxSize: Size{Width: 34, Height: 34},
			ClearsBackground: true, InvalidatesOnResize: true,
			PaintPixels: func(c *walk.Canvas, _ walk.Rectangle) error {
				b := d.cw.ClientBoundsPixels()
				g := newAA(b.Width, b.Height, bg)
				side := min(b.Width, b.Height)
				r := float64(side) / 2
				cx, cy := float64(b.Width)/2, r
				text := strconv.Itoa(d.num)
				if d.done {
					g.circle(rondoVerde, cx, cy, r)
				} else {
					g.circle(rondoNotte, cx, cy, r)
					g.circle(bg, cx, cy, r-float64(walk.IntFrom96DPI(2, c.DPI())))
				}
				g.blit(c, 0, 0)
				_ = c.DrawTextPixels(text, d.font, rondoNotte, walk.Rectangle{Width: b.Width, Height: side}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
				return nil
			},
		}},
	}
}
