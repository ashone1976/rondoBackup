package app

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"time"
)

// decoyFile è un file inventato della vista finta. Il contenuto esiste
// davvero, così le dimensioni tornano e un ripristino produce file che si aprono.
type decoyFile struct {
	path  string // nella versione, es. /C/Users/x/Documents/a.txt
	disk  string // sul disco
	mtime time.Time
	data  []byte
}

// decoyFiles crea file di casa senza nulla di interessante.
func decoyFiles(docs, desk string, now time.Time) []decoyFile {
	var out []decoyFile
	// Le date partono dal lunedì di questa settimana, così non cambiano ogni giorno.
	base := now.AddDate(0, 0, -(int(now.Weekday())+6)%7)
	add := func(root, name string, daysAgo int, text string) {
		h := hash(name)
		disk := filepath.Join(root, filepath.FromSlash(name))
		t := clock(base.AddDate(0, 0, -daysAgo), 9+int(h[0])%12, int(h[1])%60).Add(time.Duration(h[2]%60) * time.Second)
		data := bytes.ReplaceAll([]byte(text), []byte("\n"), []byte("\r\n"))
		out = append(out, decoyFile{path: snapPath(disk), disk: disk, mtime: t, data: data})
	}

	last := base.AddDate(0, 0, -2)
	for i := 0; i < 4; i++ {
		y := last.Year() - i
		end, days := last, 2
		if i > 0 {
			end = time.Date(y, 12, 31, 0, 0, 0, 0, now.Location())
			days = int(base.Sub(end).Hours()/24) - 3
		}
		add(docs, fmt.Sprintf("Casa/spese-%d.csv", y), max(days, 2), decoyExpenses(y, end))
	}
	add(docs, "Casa/lista-lavori.txt", 38, "Lavori da fare in casa\n\n- sistemare la maniglia del bagno\n- cambiare il filtro della cappa\n- ridipingere la ringhiera del balcone\n- chiamare per la caldaia (controllo annuale)\n- comprare le guarnizioni per la finestra della cucina\n")
	add(docs, "Casa/misure-cucina.txt", 412, "Misure cucina\n\nparete lunga 342 cm\nparete corta 218 cm\naltezza soffitto 270 cm\nfinestra 120 x 140, a 95 da terra\nfrigo max 60 di larghezza\n")
	add(docs, "Casa/caldaia.txt", 203, "Caldaia\n\nPressione giusta: tra 1 e 1,5 bar.\nSe scende sotto 1 aprire piano il rubinetto sotto, poi richiudere bene.\nSe compare il blocco: spegnere, aspettare un minuto, riaccendere.\nFiltro dell'acqua da pulire ogni primavera.\n")
	add(docs, "Auto/manutenzione.csv", 96, "data;km;lavoro;euro\n14/03/2022;41200;tagliando;189,00\n02/11/2022;49850;gomme invernali;312,00\n20/03/2023;56100;tagliando e filtri;214,50\n11/10/2023;63400;pastiglie anteriori;128,00\n18/03/2024;70250;tagliando;205,00\n27/09/2024;77900;batteria;96,00\n24/03/2025;84300;tagliando e cinghia;468,00\n")
	add(docs, "Auto/scadenze.txt", 96, "Auto\n\nbollo: gennaio\nassicurazione: giugno\nrevisione: anni pari, marzo\ngomme invernali: da meta' novembre a meta' aprile\n")
	add(docs, "Ricette/ragu.txt", 640, "Ragù\n\n500 g di macinato misto\n1 carota, 1 costa di sedano, 1 cipolla\nmezzo bicchiere di vino rosso\n700 g di passata\nsale, pepe, olio\n\nSoffritto piano per 10 minuti, poi la carne finche' e' ben rosolata.\nSfumare col vino, aggiungere la passata e un bicchiere d'acqua.\nAlmeno 3 ore a fuoco bassissimo.\n")
	add(docs, "Ricette/crostata.txt", 588, "Crostata\n\n300 g farina\n150 g burro\n120 g zucchero\n1 uovo e 1 tuorlo\nscorza di limone\nmarmellata di albicocche\n\nImpasto in frigo mezz'ora. Forno 180 gradi, 35 minuti.\n")
	add(docs, "Ricette/pizza-teglia.txt", 311, "Pizza in teglia\n\n500 g farina 0\n350 g acqua\n3 g lievito secco\n12 g sale\n20 g olio\n\nLievitazione 8 ore a temperatura ambiente, oppure 24 in frigo.\nForno al massimo, 15 minuti sotto e poi mozzarella e altri 6.\n")
	add(docs, "Ricette/minestrone.txt", 145, "Minestrone\n\nzucchine, carote, patate, fagiolini, bietole, borlotti\n\nPrima le verdure dure, dopo 15 minuti le altre. 40 minuti in tutto.\nUna crosta di parmigiano dentro la pentola.\n")
	add(docs, "Viaggi/checklist-valigia.txt", 171, "Da mettere in valigia\n\n- caricatori e adattatore\n- medicine\n- occhiali da sole\n- crema solare\n- k-way\n- scarpe comode\n- libro\n\nPrima di uscire: gas, acqua, finestre, spazzatura.\n")
	add(docs, "Viaggi/idee.txt", 60, "Idee per i prossimi viaggi\n\n- Matera, 3 giorni in primavera\n- laghi di Plitvice\n- Lisbona, volo diretto\n- giro in bici sul lago di Garda\n")
	add(docs, "note-varie.txt", 16, "Note varie\n\nmisura filtro aspirapolvere: 14 cm\nlampadine cucina: GU10 luce calda\ntoner stampante: controllare il modello sull'etichetta dietro\nlibri da restituire in biblioteca: 2\n")
	add(desk, "promemoria.txt", 9, "- ritirare il pacco\n- prenotare il dentista\n- lampadina corridoio\n- rinnovare tessera palestra\n")
	add(desk, "idee-regali.txt", 23, "Regali\n\nmamma: sciarpa o libro di cucina\nzio: bottiglia\nnipoti: gioco da tavolo\n")
	add(desk, "film-da-vedere.txt", 74, "Film da vedere\n\n- Perfetti sconosciuti\n- Il postino\n- La vita e' bella (rivedere)\n- Smetto quando voglio\n")
	return out
}

// decoyExpenses scrive le spese di casa di un anno, sempre uguali per lo stesso anno.
func decoyExpenses(year int, end time.Time) string {
	kinds := []struct {
		name     string
		min, max int // centesimi
	}{
		{"spesa supermercato", 1800, 9800}, {"benzina", 3000, 6500}, {"farmacia", 450, 3900},
		{"pane e frutta", 380, 1900}, {"pizzeria", 2200, 5800}, {"ferramenta", 400, 3600},
		{"bar", 150, 980}, {"abbigliamento", 1900, 8900}, {"casa e pulizie", 700, 3200},
	}
	r := rand.New(rand.NewPCG(uint64(year), 7))
	var b bytes.Buffer
	b.WriteString("data;voce;euro\n")
	for t := time.Date(year, 1, 2, 0, 0, 0, 0, end.Location()); !t.After(end); t = t.AddDate(0, 0, 1) {
		if t.Day() == 12 && t.Month()%2 == 0 {
			fmt.Fprintf(&b, "%s;bolletta luce;%d,%02d\n", t.Format("02/01/2006"), 60+r.IntN(50), r.IntN(100))
		}
		if t.Day() == 20 && t.Month()%2 == 1 {
			fmt.Fprintf(&b, "%s;bolletta gas;%d,%02d\n", t.Format("02/01/2006"), 40+r.IntN(130), r.IntN(100))
		}
		if r.IntN(10) < 6 {
			k := kinds[r.IntN(len(kinds))]
			c := k.min + r.IntN(k.max-k.min)
			fmt.Fprintf(&b, "%s;%s;%d,%02d\n", t.Format("02/01/2006"), k.name, c/100, c%100)
		}
	}
	return b.String()
}
