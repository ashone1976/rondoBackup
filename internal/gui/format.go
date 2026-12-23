// Package gui contiene l'interfaccia nativa di Windows (finestra e icona nella tray).
// Le funzioni di questo file non dipendono da Windows e sono testabili ovunque.
package gui

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

// When descrive un istante passato o futuro in modo leggibile.
func When(t, now time.Time) string {
	if t.IsZero() {
		return "mai"
	}
	day := func(x time.Time) time.Time { y, m, d := x.Date(); return time.Date(y, m, d, 0, 0, 0, 0, x.Location()) }
	diff := int(day(t).Sub(day(now)).Hours() / 24)
	hm := t.Format("15:04")
	switch diff {
	case 0:
		return "oggi " + hm
	case -1:
		return "ieri " + hm
	case 1:
		return "domani " + hm
	}
	if t.Year() == now.Year() {
		return t.Format("02/01") + " " + hm
	}
	return t.Format("02/01/2006 15:04")
}

// Bytes formatta una dimensione in B, KB, MB, GB, TB.
func Bytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	f := float64(n)
	for _, u := range []string{"KB", "MB", "GB", "TB"} {
		f /= 1024
		if f < 1024 || u == "TB" {
			if f < 10 {
				return fmt.Sprintf("%.1f %s", f, u)
			}
			return fmt.Sprintf("%.0f %s", f, u)
		}
	}
	return ""
}

// Duration formatta una durata in modo compatto (es. "3 min 20 s").
func Duration(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min %d s", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
}

// StatusLabel traduce l'esito di un lavoro.
func StatusLabel(s string) string {
	switch s {
	case "ok":
		return "Riuscito"
	case "warning":
		return "Riuscito con avvisi"
	case "error":
		return "Errore"
	case "running":
		return "In corso"
	case "":
		return "Mai eseguito"
	}
	return s
}

// fileName ricava da un nome scelto dall'utente un pezzo di nome di file.
func fileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return '-'
	}, s)
	return strings.Trim(s, "-")
}
