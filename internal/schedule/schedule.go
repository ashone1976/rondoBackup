// Package schedule calcola la prossima esecuzione di un lavoro.
package schedule

import (
	"sort"
	"time"

	"rondobackup/internal/config"
)

// Next restituisce il primo istante pianificato strettamente successivo ad
// after. Restituisce il tempo zero se il lavoro è manuale o mal configurato.
func Next(s config.Schedule, after time.Time) time.Time {
	switch s.Mode {
	case "interval":
		if s.IntervalMinutes <= 0 {
			return time.Time{}
		}
		return after.Add(time.Duration(s.IntervalMinutes) * time.Minute)
	case "daily", "weekly":
		times := parseTimes(s.Times)
		if len(times) == 0 {
			return time.Time{}
		}
		days := map[time.Weekday]bool{}
		for _, d := range s.Weekdays {
			days[time.Weekday(d)] = true
		}
		loc := after.Location()
		for i := 0; i <= 8; i++ {
			day := after.AddDate(0, 0, i)
			if s.Mode == "weekly" && !days[day.Weekday()] {
				continue
			}
			for _, m := range times {
				t := time.Date(day.Year(), day.Month(), day.Day(), m/60, m%60, 0, 0, loc)
				if t.After(after) {
					return t
				}
			}
		}
	}
	return time.Time{}
}

// Due indica se il lavoro deve partire ora, dato l'ultimo avvio e l'istante
// di avvio del programma. Se lastRun è zero si usa started come riferimento,
// così un lavoro appena creato non parte immediatamente.
func Due(s config.Schedule, lastRun, started, now time.Time) bool {
	ref := lastRun
	if ref.IsZero() {
		ref = started
	}
	next := Next(s, ref)
	if next.IsZero() {
		return false
	}
	if now.Before(next) {
		return false
	}
	// L'orario è passato. Se è passato "da poco" (meno di 2 minuti) si esegue
	// sempre; se è passato da più tempo (PC spento o in sospensione) si esegue
	// solo con il recupero delle esecuzioni perse abilitato.
	if s.CatchUp || s.Mode == "interval" {
		return true
	}
	return now.Sub(next) < 2*time.Minute
}

// Skip calcola il nuovo riferimento quando un'esecuzione persa va saltata:
// l'ultima occorrenza pianificata non successiva a now.
func Skip(s config.Schedule, lastRun, now time.Time) time.Time {
	ref := lastRun
	for i := 0; i < 10000; i++ {
		n := Next(s, ref)
		if n.IsZero() || n.After(now) {
			return ref
		}
		ref = n
	}
	return now
}

func parseTimes(in []string) []int {
	var out []int
	for _, t := range in {
		pt, err := time.Parse("15:04", t)
		if err != nil {
			continue
		}
		out = append(out, pt.Hour()*60+pt.Minute())
	}
	sort.Ints(out)
	return out
}
