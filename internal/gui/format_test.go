package gui

import (
	"testing"
	"time"
)

func TestWhen(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.Local)
	cases := map[time.Time]string{
		{}:                       "mai",
		now.Add(-2 * time.Hour):  "oggi 07:00",
		now.Add(-20 * time.Hour): "ieri 13:00",
		now.Add(20 * time.Hour):  "domani 05:00",
		now.AddDate(0, 0, -5):    "17/12 09:00",
		now.AddDate(-1, 0, 0):    "22/12/2025 09:00",
	}
	for in, want := range cases {
		if got := When(in, now); got != want {
			t.Errorf("When(%v) = %q, voglio %q", in, got, want)
		}
	}
}

func TestBytes(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1536: "1.5 KB", 50 << 20: "50 MB", 3 << 40: "3.0 TB"} {
		if got := Bytes(n); got != want {
			t.Errorf("Bytes(%d) = %q, voglio %q", n, got, want)
		}
	}
}
