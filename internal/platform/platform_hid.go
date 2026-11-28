package platform

import (
	"errors"
	"fmt"
	"os"
	"time"

	"keepawake-jiggler/internal/core"
)

// Logf receives a diagnostic line for each step of a focus nudge. The
// command sets it to its log; by default the lines are dropped.
var Logf = func(format string, args ...any) {}

// Skipped is returned by a focus nudge that deliberately did nothing, for
// example because the person was busy typing. It is not a failure, but it is
// not a nudge either, and the caller should say so.
type Skipped struct{ Reason string }

func (s *Skipped) Error() string { return "skipped: " + s.Reason }

// IsSkipped reports whether err is a deliberate skip, and why.
func IsSkipped(err error) (reason string, ok bool) {
	var s *Skipped
	if errors.As(err, &s) {
		return s.Reason, true
	}
	return "", false
}

// focusNudger is implemented by backends that can deliver real, HID-level
// input to a target by briefly bringing it to the front (macOS only).
type focusNudger interface {
	FocusNudge(t core.Target, key string) error
	CheckKey(key string) error
}

// focusBackend routes the runner's targeted nudge through FocusNudge, so
// the core run loop needs no changes.
type focusBackend struct {
	core.Backend
	fn  focusNudger
	key string
}

// JiggleTarget ignores the computed point: FocusNudge aims at the centre of
// the target's current largest window instead. A skip is passed on to the
// caller as a *Skipped error.
func (f focusBackend) JiggleTarget(t core.Target, _ core.Point) error {
	err := f.fn.FocusNudge(t, f.key)
	if reason, skipped := IsSkipped(err); skipped {
		Logf("%s: skipped, %s", t.App, reason)
		return err
	}
	if err != nil {
		Logf("%s: FAILED, %v", t.App, err)
		fmt.Fprintf(os.Stderr, "%s focus nudge failed: %v\n", time.Now().Format("15:04:05"), err)
		return err
	}
	Logf("%s: nudged", t.App)
	return nil
}

// WithFocusNudge wraps b so that targeted nudges use focus-based HID input.
// It must be applied after the target has been resolved, because the wrapper
// hides the per-platform target lookup.
func WithFocusNudge(b core.Backend, key string) (core.Backend, error) {
	fn, ok := b.(focusNudger)
	if !ok {
		return nil, fmt.Errorf("-hid-focus is only supported on macOS")
	}
	if err := fn.CheckKey(key); err != nil {
		return nil, err
	}
	return focusBackend{Backend: b, fn: fn, key: key}, nil
}
