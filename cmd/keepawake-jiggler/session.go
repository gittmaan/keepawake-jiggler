package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"keepawake-jiggler/internal/core"
	"keepawake-jiggler/internal/platform"
)

// config is everything that decides how one keep-awake session behaves.
type config struct {
	Jiggle    bool
	Interval  time.Duration
	TargetPID int
	// TargetApps are the apps to keep alive, by application name. Any number.
	TargetApps   []string
	Watch        bool
	DisplaySleep bool
	HIDFocus     bool
	Key          string

	// Tolerant keeps a session running when a target cannot be found yet or
	// none is chosen. The menu bar app sets it: apps come and go, and with no
	// app chosen it still keeps the Mac awake.
	Tolerant bool
}

// targetRef names one thing to keep alive: a process or an application.
type targetRef struct {
	PID int
	App string
}

func (r targetRef) label() string {
	if r.App != "" {
		return r.App
	}
	return fmt.Sprintf("pid %d", r.PID)
}

// refs lists every target the config asks for.
func (c config) refs() []targetRef {
	var refs []targetRef
	if c.TargetPID != 0 {
		refs = append(refs, targetRef{PID: c.TargetPID})
	}
	for _, a := range c.TargetApps {
		if a = strings.TrimSpace(a); a != "" {
			refs = append(refs, targetRef{App: a})
		}
	}
	return refs
}

// buildBackend wraps base for the config: real-input nudging when asked for,
// and a lookup of the chosen apps on every nudge.
func buildBackend(base core.Backend, cfg config, status func(string)) (core.Backend, []targetRef, error) {
	refs := cfg.refs()
	backend := base
	if cfg.HIDFocus {
		switch {
		case len(refs) > 0:
			wrapped, err := platform.WithFocusNudge(backend, cfg.Key)
			if err != nil {
				return nil, nil, err
			}
			backend = wrapped
		case !cfg.Tolerant:
			return nil, nil, errors.New("-hid-focus needs -target-pid or -target-app")
		}
	}
	if len(refs) > 0 {
		// Look the windows up again on every nudge, so a restarted app (new
		// process id, new window) or one on another Space is picked up.
		backend = &liveBackend{Backend: backend, base: base, refs: refs, status: status}
	}
	return backend, refs, nil
}

// runSession holds the power assertions and nudges until ctx is cancelled.
// status, when not nil, receives short human-readable progress lines.
func runSession(ctx context.Context, base core.Backend, cfg config, status func(string)) error {
	// SetThreadExecutionState is per-thread, so the goroutine that takes and
	// releases the assertion must stay on one OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	if status == nil {
		status = func(string) {}
	}
	if cfg.Interval <= 0 {
		return errors.New("-interval must be positive")
	}

	logf("session start: every %s, apps %q, pid %d, real input %v, key %s",
		cfg.Interval, cfg.TargetApps, cfg.TargetPID, cfg.HIDFocus, cfg.Key)

	opts := core.Options{
		Jiggle:              cfg.Jiggle || cfg.HIDFocus,
		Interval:            cfg.Interval,
		PreventDisplaySleep: cfg.DisplaySleep,
	}

	refs := cfg.refs()
	if len(refs) > 0 {
		for _, r := range refs {
			t, err := resolveRef(base, r)
			switch {
			case err == nil:
				fmt.Fprintf(os.Stderr, "aiming the nudge at %s\n", describeTarget(t))
				logf("%s: found, pid %d", r.label(), t.PID)
			case cfg.Tolerant:
				// Not running yet; it is looked up again on every nudge.
				logf("%s: not running yet", r.label())
			default:
				return err
			}
		}
		// The runner only needs to know that a target exists. The real
		// windows are looked up per nudge, and the empty bounds tell the
		// runner not to confine the nudge to this stand-in.
		stand := placeholderTarget(refs[0])
		opts.Target = &stand
	}

	backend, _, err := buildBackend(base, cfg, status)
	if err != nil {
		return err
	}
	if cfg.HIDFocus && len(refs) > 0 {
		fmt.Fprintf(os.Stderr, "focus mode: every %s each target is brought forward, nudged with the pointer and the %s key, then focus is restored\n",
			opts.Interval, cfg.Key)
	}

	// A nil channel makes RunWhile poll its gate on its own cadence.
	var ticks chan time.Time
	if opts.Jiggle {
		ticks = make(chan time.Time)
		ticker := time.NewTicker(opts.Interval)
		defer ticker.Stop()
		go func() {
			for {
				select {
				case t := <-ticker.C:
					select {
					case ticks <- t:
					case <-ctx.Done():
						return
					}
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	runner := &core.Runner{Backend: backend}

	if cfg.Watch {
		if len(refs) == 0 {
			return errors.New("-watch-target needs -target-pid or -target-app")
		}
		fmt.Fprintf(os.Stderr, "keeping the machine awake only while one of %s is in the foreground\n", labels(refs))
		return runner.RunWhile(ctx, opts, ticks, func() (bool, error) {
			for _, r := range refs {
				t, err := resolveRef(base, r)
				if err != nil {
					continue // not running, so certainly not in front
				}
				if focused, err := platform.IsFocused(t); err == nil && focused {
					return true, nil
				}
			}
			return false, nil
		})
	}

	fmt.Fprintln(os.Stderr, "keeping the machine awake; press Ctrl-C to stop")
	return runner.Run(ctx, opts, ticks)
}

// placeholderTarget stands in for the real window(s) in core.Options.
func placeholderTarget(r targetRef) core.Target {
	return core.Target{
		PID: int32(r.PID),
		App: r.App,
		// min > max: core.Rect.IsEmpty, so the nudge is not confined to it.
		Bounds: core.Rect{MinX: 1, MinY: 1, MaxX: 0, MaxY: 0},
	}
}

func labels(refs []targetRef) string {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.label()
	}
	return strings.Join(names, ", ")
}

// liveBackend nudges every target, looking each one up again first, and
// reports how it went.
type liveBackend struct {
	core.Backend
	base   core.Backend
	refs   []targetRef
	status func(string)
}

// JiggleTarget is called once per interval by the runner; it ignores the
// stand-in target and nudges all the real ones, one after the other.
func (l *liveBackend) JiggleTarget(_ core.Target, at core.Point) error {
	var (
		done                     int
		missing, skipped, failed []string
		firstErr                 error
	)
	logf("round: %d chosen target(s)", len(l.refs))
	for _, r := range l.refs {
		t, err := resolveRef(l.base, r)
		if err != nil {
			logf("%s: not found (%v)", r.label(), err)
			missing = append(missing, r.label())
			continue
		}
		logf("%s: found pid %d, window %.0fx%.0f", r.label(), t.PID, t.Bounds.MaxX-t.Bounds.MinX, t.Bounds.MaxY-t.Bounds.MinY)
		pt := at
		if !t.Bounds.IsEmpty() {
			// Aim inside this window, not wherever the pointer happens to be.
			c := core.Point{X: (t.Bounds.MinX + t.Bounds.MaxX) / 2, Y: (t.Bounds.MinY + t.Bounds.MaxY) / 2}
			if p, ok := core.NudgeTarget(c, t.Bounds, &t.Bounds); ok {
				pt = p
			}
		}
		err = l.Backend.JiggleTarget(t, pt)
		if reason, ok := platform.IsSkipped(err); ok {
			skipped = append(skipped, r.label()+" ("+reason+")")
			continue
		}
		if err != nil {
			failed = append(failed, r.label()+": "+err.Error())
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		done++
	}
	s := summary(done, missing, skipped, failed, time.Now())
	logf("round result: %s", s)
	l.status(s)
	return firstErr
}

// summary builds the status line for one round of nudges. "Nudged" is only
// ever said for an app that really was brought forward and nudged.
func summary(done int, missing, skipped, failed []string, now time.Time) string {
	var parts []string
	if done > 0 {
		parts = append(parts, fmt.Sprintf("Nudged %s (%s)", now.Format("15:04:05"), plural(done, "app")))
	}
	if len(missing) > 0 {
		parts = append(parts, "waiting for "+strings.Join(missing, ", "))
	}
	if len(skipped) > 0 {
		parts = append(parts, "skipped "+strings.Join(skipped, "; "))
	}
	if len(failed) > 0 {
		parts = append(parts, "failed: "+strings.Join(failed, "; "))
	}
	s := strings.Join(parts, " · ")
	if done == 0 && s != "" {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

// nudgeGlobalOnce moves the pointer one point, system-wide.
func nudgeGlobalOnce(b core.Backend) error {
	cur, err := b.PointerLocation()
	if err != nil {
		return err
	}
	displays, err := b.DisplayBounds()
	if err != nil {
		return err
	}
	display, ok := core.DisplayFor(cur, displays)
	if !ok {
		return errors.New("the pointer is outside every display")
	}
	at, ok := core.NudgeTarget(cur, display, nil)
	if !ok {
		return errors.New("no room to move the pointer")
	}
	return b.JiggleGlobal(at)
}

// session runs at most one runSession at a time. Starting a new one stops
// the old one first and waits for it, because the power assertion handles
// belong to the backend and must not be shared by two runs.
type session struct {
	base core.Backend

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

// Start replaces any running session with one using cfg. It does not block.
func (s *session) Start(cfg config, status func(string)) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prevCancel, prevDone := s.cancel, s.done
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.cancel, s.done = cancel, done

	go func() {
		defer close(done)
		if prevCancel != nil {
			prevCancel()
		}
		if prevDone != nil {
			<-prevDone
		}
		if ctx.Err() != nil {
			return // replaced or stopped before it began
		}
		// A superseded session may still be finishing a nudge; its late
		// status lines must not overwrite the newer state.
		quiet := func(msg string) {
			if ctx.Err() == nil && status != nil {
				status(msg)
			}
		}
		err := runSession(ctx, s.base, cfg, quiet)
		logf("session end: %v", err)
		if err != nil && !errors.Is(err, context.Canceled) {
			quiet("Stopped: " + err.Error())
		}
	}()
}

// NudgeNow runs one round straight away instead of waiting for the interval,
// and reports the result in the status line. It is how to check that nudging
// really works.
func (s *session) NudgeNow(cfg config, status func(string)) {
	go func() {
		logf("nudge now: requested from the menu")
		backend, refs, err := buildBackend(s.base, cfg, status)
		if err != nil {
			logf("nudge now: %v", err)
			status("Nudge failed: " + err.Error())
			return
		}
		if len(refs) > 0 {
			// liveBackend reports the result itself.
			_ = backend.JiggleTarget(placeholderTarget(refs[0]), core.Point{})
			return
		}
		if err := nudgeGlobalOnce(s.base); err != nil {
			logf("nudge now: %v", err)
			status("Nudge failed: " + err.Error())
			return
		}
		logf("nudge now: no app chosen, moved the pointer one point")
		status("Nudged " + time.Now().Format("15:04:05") + " (no app chosen: moved the pointer)")
	}()
}

// Stop cancels the running session without waiting for it.
func (s *session) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

// Shutdown stops the session and waits, for a bounded time, until the power
// assertions have been released.
func (s *session) Shutdown() {
	s.Stop()
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(15 * time.Second):
	}
}

// describeTarget renders a target for the log line.
func describeTarget(t core.Target) string {
	switch {
	case t.Title != "" && t.App != "":
		return t.App + " — " + t.Title
	case t.Title != "":
		return t.Title
	case t.App != "":
		return t.App
	default:
		return fmt.Sprintf("pid %d", t.PID)
	}
}

// resolveRef finds the window to aim at for one target, including windows on
// other Spaces. When an app has several windows (a launcher plus the desktop
// session, say) the largest wins, so "Citrix Viewer" picks the session
// window rather than a helper. An app name matches exactly first; if nothing
// has exactly that name it falls back to a substring of the app name or the
// window title, which is what -target-app has always done.
func resolveRef(backend core.Backend, r targetRef) (core.Target, error) {
	if r.PID != 0 {
		t, ok := platform.TargetByPID(backend, int32(r.PID))
		if !ok {
			return core.Target{}, fmt.Errorf("no window found for process %d", r.PID)
		}
		return t, nil
	}
	targets, err := platform.AllTargets(backend)
	if err != nil {
		return core.Target{}, err
	}
	if t, ok := largestWindow(targets, func(t core.Target) bool { return strings.EqualFold(t.App, r.App) }); ok {
		return t, nil
	}
	if t, ok := largestWindow(targets, func(t core.Target) bool { return platform.MatchesApp(t, r.App) }); ok {
		return t, nil
	}
	return core.Target{}, fmt.Errorf("no window matched %q", r.App)
}

func largestWindow(targets []core.Target, match func(core.Target) bool) (core.Target, bool) {
	var best core.Target
	var bestArea float64
	found := false
	for _, t := range targets {
		if !match(t) {
			continue
		}
		area := (t.Bounds.MaxX - t.Bounds.MinX) * (t.Bounds.MaxY - t.Bounds.MinY)
		if !found || area > bestArea {
			best, bestArea, found = t, area, true
		}
	}
	return best, found
}
