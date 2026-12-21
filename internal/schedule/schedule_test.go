package schedule

import (
	"testing"
	"time"

	"rondobackup/internal/config"
)

var loc = time.FixedZone("CET", 3600)

func at(y int, m time.Month, d, h, min int) time.Time { return time.Date(y, m, d, h, min, 0, 0, loc) }

func TestNextDaily(t *testing.T) {
	s := config.Schedule{Mode: "daily", Times: []string{"21:00", "08:30"}}
	cases := []struct{ after, want time.Time }{
		{at(2026, 12, 21, 7, 0), at(2026, 12, 21, 8, 30)},
		{at(2026, 12, 21, 8, 30), at(2026, 12, 21, 21, 0)},
		{at(2026, 12, 21, 22, 0), at(2026, 12, 22, 8, 30)},
	}
	for _, c := range cases {
		if got := Next(s, c.after); !got.Equal(c.want) {
			t.Errorf("Next(%v)=%v want %v", c.after, got, c.want)
		}
	}
}

func TestNextWeekly(t *testing.T) {
	// 21/12/2026 è lunedì.
	s := config.Schedule{Mode: "weekly", Times: []string{"12:00"}, Weekdays: []int{5}} // venerdì
	got := Next(s, at(2026, 12, 21, 13, 0))
	if want := at(2026, 12, 25, 12, 0); !got.Equal(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	got = Next(s, at(2026, 12, 25, 12, 0))
	if want := at(2027, 1, 1, 12, 0); !got.Equal(want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestInterval(t *testing.T) {
	s := config.Schedule{Mode: "interval", IntervalMinutes: 60}
	last := at(2026, 12, 21, 10, 0)
	if Due(s, last, last, at(2026, 12, 21, 10, 59)) {
		t.Fatal("non doveva partire")
	}
	if !Due(s, last, last, at(2026, 12, 21, 11, 0)) {
		t.Fatal("doveva partire")
	}
}

func TestMissedRun(t *testing.T) {
	s := config.Schedule{Mode: "daily", Times: []string{"02:00"}}
	last := at(2026, 12, 20, 2, 0)
	now := at(2026, 12, 21, 9, 0) // PC acceso alle 9, esecuzione delle 2 persa
	if Due(s, last, last, now) {
		t.Fatal("senza recupero non doveva partire")
	}
	s.CatchUp = true
	if !Due(s, last, last, now) {
		t.Fatal("con recupero doveva partire")
	}
	s.CatchUp = false
	if got := Skip(s, last, now); !got.Equal(at(2026, 12, 21, 2, 0)) {
		t.Fatalf("Skip=%v", got)
	}
}

func TestManual(t *testing.T) {
	s := config.Schedule{Mode: "manual"}
	if !Next(s, time.Now()).IsZero() {
		t.Fatal("manuale non ha prossima esecuzione")
	}
}
