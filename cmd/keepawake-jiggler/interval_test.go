package main

import (
	"testing"
	"time"
)

func TestParseInterval(t *testing.T) {
	good := map[string]time.Duration{
		"45":    45 * time.Second, // a bare number is seconds
		"5":     5 * time.Second,
		" 90 ":  90 * time.Second,
		"90s":   90 * time.Second,
		"90S":   90 * time.Second,
		"3m":    3 * time.Minute,
		"1m30s": 90 * time.Second,
		"1.5m":  90 * time.Second,
		"1h30m": 90 * time.Minute,
		"24h":   24 * time.Hour,
		"86400": 24 * time.Hour,
	}
	for in, want := range good {
		if got, err := parseInterval(in); err != nil || got != want {
			t.Errorf("parseInterval(%q) = %v, %v; want %v", in, got, err, want)
		}
	}

	bad := []string{"", "  ", "abc", "4", "4.9", "0", "-30s", "-5", "25h", "86401", "NaN", "inf", ".", "1d", "5 minutes", "1e3"}
	for _, in := range bad {
		if d, err := parseInterval(in); err == nil {
			t.Errorf("parseInterval(%q) = %v, want an error", in, d)
		}
	}
}

func TestHumanInterval(t *testing.T) {
	cases := map[time.Duration]string{
		time.Second:                  "1 second",
		30 * time.Second:             "30 seconds",
		time.Minute:                  "1 minute",
		2 * time.Minute:              "2 minutes",
		90 * time.Second:             "1m 30s",
		10*time.Minute + time.Second: "10m 1s",
		time.Hour:                    "1 hour",
		3 * time.Hour:                "3 hours",
		90 * time.Minute:             "1h 30m",
		time.Hour + 5*time.Second:    "1h 5s",
	}
	for d, want := range cases {
		if got := humanInterval(d); got != want {
			t.Errorf("humanInterval(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestEveryPresetIsWithinTheCustomLimits(t *testing.T) {
	for _, d := range intervalChoices {
		if d < minInterval || d > maxInterval {
			t.Errorf("preset %v is outside the custom limits", d)
		}
		if back, err := parseInterval(d.String()); err != nil || back != d {
			t.Errorf("preset %v does not survive parseInterval: %v, %v", d, back, err)
		}
	}
}
