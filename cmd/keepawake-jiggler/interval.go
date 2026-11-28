package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Limits for an interval typed into the menu. Below 5 s the focus switching
// would never let you work; above a day the nudge is pointless.
const (
	minInterval = 5 * time.Second
	maxInterval = 24 * time.Hour
)

// parseInterval reads what a person types into the "Custom…" box: a bare
// number is seconds, anything else is a Go duration such as 90s, 3m, 1h30m.
func parseInterval(text string) (time.Duration, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	hint := "enter seconds (45) or a duration such as 90s, 3m or 1h30m"
	if text == "" {
		return 0, errors.New(hint)
	}

	var d time.Duration
	if strings.Trim(text, "0123456789.") == "" {
		secs, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return 0, fmt.Errorf("%q is not a number: %s", text, hint)
		}
		d = time.Duration(secs * float64(time.Second))
	} else {
		var err error
		if d, err = time.ParseDuration(text); err != nil {
			return 0, fmt.Errorf("%q is not a valid interval: %s", text, hint)
		}
	}

	switch {
	case d < minInterval:
		return 0, fmt.Errorf("the interval must be at least %s", humanInterval(minInterval))
	case d > maxInterval:
		return 0, fmt.Errorf("the interval can be at most %s", humanInterval(maxInterval))
	}
	return d.Round(time.Second), nil
}

// humanInterval renders an interval for the menu: "30 seconds", "2 minutes",
// "1h 30m".
func humanInterval(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return plural(int(d/time.Second), "second")
	}
	h := int(d / time.Hour)
	m := int(d % time.Hour / time.Minute)
	s := int(d % time.Minute / time.Second)
	switch {
	case h == 0 && s == 0:
		return plural(m, "minute")
	case m == 0 && s == 0:
		return plural(h, "hour")
	}
	var parts []string
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%dh", h))
	}
	if m > 0 {
		parts = append(parts, fmt.Sprintf("%dm", m))
	}
	if s > 0 {
		parts = append(parts, fmt.Sprintf("%ds", s))
	}
	return strings.Join(parts, " ")
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
