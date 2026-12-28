//go:build windows

package gui

import (
	"strings"

	"github.com/tailscale/walk"
	. "github.com/tailscale/walk/declarative"
)

// info è la spiegazione che si apre con il tasto "i" accanto a un titolo.
type info struct{ title, body string }

// infos, per titolo di pagina o di sezione. Testi brevi: cosa è, perché
// conta, cosa fare.
var infos = map[string]info{
	"Lavori di backup": {"I lavori di backup", "Un lavoro è un elenco di cartelle da salvare, con il suo orario.\n\n" +
		"Ogni volta che parte, RondoBackup cifra i file su questo PC e invia alle destinazioni che hai scelto solo le parti nuove o cambiate: il primo backup è lungo, i successivi sono rapidi.\n\n" +
		"Ogni esecuzione crea una versione: puoi tornare a com'erano i file in quel momento.\n\n" +
		"I tondi colorati: bianco riuscito, giallo riuscito ma con file non letti (di solito file aperti), corallo errore, lilla mai eseguito."},
	"Ripristino": {"Ripristinare i file", "Scegli una versione (la data del backup), spunta i file o le cartelle che ti servono e una cartella di destinazione.\n\n" +
		"Con «Da» decidi da quale destinazione riprenderli: se una non risponde, usa un'altra.\n\n" +
		"Consiglio: ripristina in una cartella nuova, non sopra i file originali, e confronta con calma.\n\n" +
		"Fai una prova di ripristino ogni tanto: un backup che non hai mai provato a riaprire non è ancora un backup sicuro."},
	"Unità cifrata": {"L'unità cifrata", "È un disco (per esempio R:) che vedi in Esplora risorse, ma i file stanno su una delle tue destinazioni, quella che scegli tu.\n\n" +
		"Tutto viene cifrato sul PC prima di partire, anche i nomi dei file: il server vede solo dati illeggibili.\n\n" +
		"Si apre con il tuo codice all'avvio. Se chiudi RondoBackup o blocchi l'unità, prima vengono caricate le ultime modifiche.\n\n" +
		"Importante: conserva il kit di recupero dell'unità. Se dimentichi il codice, solo il kit permette di riaprire i file."},
	"Destinazioni": {"Le destinazioni", "Sono i posti dove finiscono i backup, fino a tre: uno Storage Box, un NAS in casa o remoto, un altro server. Si raggiungono con una connessione SSH.\n\n" +
		"Ognuna si configura una volta sola, nei quattro passi della pagina, ed è indipendente: se una si rompe o non risponde, le altre continuano.\n\n" +
		"Ognuna ha il suo repository, con una password casuale che resta su questo PC, e il suo kit di recupero. Stampali tutti e conservali lontano dal PC.\n\n" +
		"Consiglio: una copia fuori casa e una vicina, per ripristinare in fretta."},
	"Dove sta l'unità": {"Spostare l'unità", "Puoi tenere l'unità cifrata su una qualsiasi delle destinazioni, e cambiare idea quando vuoi.\n\n" +
		"Con «copia lì anche i file» RondoBackup copia tutto prima di cambiare. Se la copia si interrompe l'unità resta dov'era; la volta dopo riprende da lì.\n\n" +
		"I file nella vecchia posizione non vengono cancellati. Se un giorno riporti lì l'unità, ricompaiono anche quelli che nel frattempo avevi eliminato."},
	"Notifiche email": {"Le notifiche email", "RondoBackup ti scrive quando un backup non riesce, così te ne accorgi anche se non guardi il PC.\n\n" +
		"Servono i dati del server di posta (SMTP) del tuo fornitore. Con Outlook o Gmail di solito serve una password per le app, non quella normale.\n\n" +
		"Dopo aver salvato, usa «Invia email di prova»."},
	"Impostazioni": {"Le impostazioni", "Avvio: RondoBackup deve partire con Windows, altrimenti i backup pianificati non vengono eseguiti.\n\n" +
		"Come amministratore può salvare anche i file aperti (Outlook, database) grazie alle copie shadow di Windows.\n\n" +
		"Manutenzione: ogni tanto RondoBackup libera lo spazio delle versioni scadute e verifica che i dati sul server siano integri."},
	"Registro": {"Il registro", "È il diario di RondoBackup: ogni backup, errore e operazione con data e ora.\n\n" +
		"Se qualcosa non va, è il primo posto dove guardare, e la cosa da allegare se chiedi aiuto."},
	"Repository": {"Il repository", "È l'archivio cifrato che contiene le versioni dei tuoi backup. Ce n'è uno in ogni destinazione.\n\n" +
		"«Verifica integrità» rilegge i dati e controlla che non siano danneggiati.\n\n" +
		"«Libera spazio» cancella le versioni più vecchie di quanto deciso in ogni lavoro (Versioni da conservare)."},
	"2. Identità del server": {"L'impronta del server", "L'impronta è come la carta d'identità del server.\n\n" +
		"Confermandola una volta, RondoBackup si rifiuterà di inviare dati a un server diverso che finge di essere il tuo (attacco «man in the middle»).\n\n" +
		"Per lo Storage Box le impronte sono pubblicate da Hetzner. Per un NAS, leggila mentre sei collegato alla sua stessa rete."},
	"3. Chiave SSH del PC": {"La chiave SSH", "Il PC si collega ai server con una chiave sua invece che con la password.\n\n" +
		"La password la scrivi una volta sola per installare la chiave e non viene salvata. Se la chiave venisse rubata, puoi revocarla dal server senza cambiare la password."},
	"4. Repository cifrato": {"Il kit di recupero", "Il kit contiene la password del repository di questa destinazione. Senza, nessuno può aprire i backup: nemmeno tu, se il PC si rompe.\n\n" +
		"Stampalo o salvalo su una chiavetta, conservalo lontano dal PC e non lasciarne copie sul disco."},
	"Manutenzione del repository": {"La manutenzione", "«Libera spazio» toglie dal server le versioni che i lavori non devono più conservare.\n\n" +
		"«Verifica integrità» controlla il repository; la percentuale indica quanta parte dei dati rileggere ogni volta (di più è più sicuro ma più lento).\n\n" +
		"Con 0 giorni l'operazione automatica è disattivata."},
	"Kit di recupero dell'unità": {"Il kit dell'unità", "Contiene la chiave vera dell'unità cifrata. Serve se dimentichi il codice o se reinstalli il PC.\n\n" +
		"Su un altro PC la ricolleghi dalla pagina «Unità cifrata», con «Ricollega un'unità esistente».\n\n" +
		"Per vederlo serve il codice attuale. Conservalo lontano dal PC."},
}

// titled restituisce il titolo con il tasto "i" accanto, se c'è una
// spiegazione per quel titolo.
func (u *ui) titled(lbl Widget, key string) Widget {
	in, ok := infos[key]
	if !ok {
		for k, v := range infos {
			if strings.HasPrefix(key, k+" ") {
				in, ok = v, true
			}
		}
	}
	if !ok {
		return lbl
	}
	return Composite{Layout: HBox{MarginsZero: true, Spacing: 10}, Children: []Widget{
		lbl, u.infoDot(in), HSpacer{},
	}}
}

// infoDot è il tondino con la "i".
func (u *ui) infoDot(in info) Widget {
	var cw *walk.CustomWidget
	font, _ := walk.NewFont(fontHeavy, 10, 0)
	bg := u.th.bg
	if !u.th.cards {
		bg = walk.RGB(0xF0, 0xF0, 0xF0)
	}
	return Composite{
		MinSize: Size{Width: 24, Height: 24}, MaxSize: Size{Width: 24, Height: 24},
		Layout: HBox{MarginsZero: true},
		Children: []Widget{CustomWidget{
			AssignTo: &cw, MinSize: Size{Width: 24, Height: 24}, MaxSize: Size{Width: 24, Height: 24},
			ClearsBackground: true, InvalidatesOnResize: true,
			ToolTipText: "Cos'è? Clicca per la spiegazione",
			PaintPixels: func(c *walk.Canvas, _ walk.Rectangle) error {
				b := cw.ClientBoundsPixels()
				g := newAA(b.Width, b.Height, bg)
				side := min(b.Width, b.Height, walk.IntFrom96DPI(24, c.DPI()))
				r := float64(side) / 2
				g.circle(rondoVerde, float64(b.Width)/2, float64(b.Height)/2, r)
				g.blit(c, 0, 0)
				_ = c.DrawTextPixels("i", font, rondoNotte, walk.Rectangle{Width: b.Width, Height: b.Height}, walk.TextSingleLine|walk.TextCenter|walk.TextVCenter)
				return nil
			},
			OnMouseUp: func(x, y int, btn walk.MouseButton) {
				if btn == walk.LeftButton {
					u.showInfo(in)
				}
			},
		}},
	}
}

// showInfo apre la spiegazione in una piccola finestra.
func (u *ui) showInfo(in info) {
	var dlg *walk.Dialog
	var okBtn *walk.PushButton
	text := wrap(in.body, 70)
	// Altezza calcolata dalle righe: Windows misura male le etichette a più righe.
	lines := strings.Count(text, "\n") + 1
	_ = Dialog{
		AssignTo: &dlg, Title: in.title, Icon: u.logoIcon,
		Font:          Font{Family: fontBody, PointSize: 11},
		Background:    SolidColorBrush{Color: rondoMenta},
		DefaultButton: &okBtn, CancelButton: &okBtn,
		MinSize: Size{Width: 560, Height: 170 + lines*22},
		Layout:  VBox{Margins: Margins{Left: 28, Top: 22, Right: 28, Bottom: 18}, Spacing: 12},
		Children: []Widget{
			Composite{Layout: HBox{MarginsZero: true, Spacing: 10}, Children: []Widget{
				logoWidget(30, rondoMenta),
				Label{Text: in.title + ".", Font: Font{Family: fontHeavy, PointSize: 18}, TextColor: rondoNotte},
				HSpacer{},
			}},
			textBlock(text, 500, lines*22, rondoMenta),
			Composite{Layout: HBox{MarginsZero: true}, Children: []Widget{
				HSpacer{},
				PushButton{AssignTo: &okBtn, Text: "Ho capito", OnClicked: func() { dlg.Accept() }},
			}},
		},
	}.Create(u.mw)
	if dlg != nil {
		dlg.Run()
	}
}

// textBlock disegna un testo su più righe in un riquadro di misura fissa
// (a 96 dpi): le etichette di Windows a volte ne tagliano il fondo.
func textBlock(text string, w, h int, bg walk.Color) Widget {
	var cw *walk.CustomWidget
	font, _ := walk.NewFont(fontBody, 11, 0)
	return Composite{
		MinSize: Size{Width: w, Height: h}, MaxSize: Size{Width: w, Height: h},
		Layout: HBox{MarginsZero: true},
		Children: []Widget{CustomWidget{
			AssignTo: &cw, MinSize: Size{Width: w, Height: h}, MaxSize: Size{Width: w, Height: h},
			ClearsBackground: true, InvalidatesOnResize: true,
			PaintPixels: func(c *walk.Canvas, _ walk.Rectangle) error {
				b := cw.ClientBoundsPixels()
				br, err := walk.NewSolidColorBrush(bg)
				if err == nil {
					_ = c.FillRectanglePixels(br, walk.Rectangle{Width: b.Width, Height: b.Height})
					br.Dispose()
				}
				return c.DrawTextPixels(text, font, rondoNotte, walk.Rectangle{Width: b.Width, Height: b.Height}, walk.TextWordbreak)
			},
		}},
	}
}
