package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"

	"keepawake-jiggler/internal/core"
	"keepawake-jiggler/internal/platform"
)

// config is everything that decides how one keep-awake session behaves.
type config struct {
	Jiggle       bool
	Interval     time.Duration
	TargetPID    int
	TargetApp    string
	Watch        bool
	DisplaySleep bool
	HIDFocus     bool
	Key          string

	// Tolerant keeps a session running when the target window cannot be
	// found yet. The menu bar app sets it, because Citrix Viewer may be
	// started long after the app is.
	Tolerant bool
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

	opts := core.Options{
		Jiggle:              cfg.Jiggle || cfg.HIDFocus,
		Interval:            cfg.Interval,
		PreventDisplaySleep: cfg.DisplaySleep,
	}
	backend := base

	if cfg.TargetPID != 0 || cfg.TargetApp != "" {
		target, err := resolveTarget(base, cfg.TargetPID, cfg.TargetApp)
		switch {
		case err == nil:
			fmt.Fprintf(os.Stderr, "aiming the nudge at %s\n", describeTarget(target))
		case cfg.Tolerant:
			target = core.Target{PID: int32(cfg.TargetPID), App: cfg.TargetApp}
			status("Waiting for " + describeTarget(target))
		default:
			return err
		}
		opts.Target = &target
	}

	if cfg.HIDFocus {
		if opts.Target == nil {
			return errors.New("-hid-focus needs -target-pid or -target-app")
		}
		wrapped, err := platform.WithFocusNudge(backend, cfg.Key)
		if err != nil {
			return err
		}
		backend = wrapped
		fmt.Fprintf(os.Stderr, "focus mode: every %s the target is brought forward, nudged with the pointer and the %s key, then focus is restored\n",
			opts.Interval, cfg.Key)
	}

	if opts.Target != nil {
		// Look the window up again on every nudge, so a restarted Citrix
		// Viewer (new process id, new window) is picked up.
		backend = &liveBackend{Backend: backend, base: base, pid: cfg.TargetPID, app: cfg.TargetApp, status: status}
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
		if opts.Target == nil {
			return errors.New("-watch-target needs -target-pid or -target-app")
		}
		fmt.Fprintf(os.Stderr, "keeping the machine awake only while %s is in the foreground\n", describeTarget(*opts.Target))
		return runner.RunWhile(ctx, opts, ticks, func() (bool, error) {
			t, err := resolveTarget(base, cfg.TargetPID, cfg.TargetApp)
			if err != nil {
				return false, nil // not running, so certainly not in front
			}
			return platform.IsFocused(t)
		})
	}

	fmt.Fprintln(os.Stderr, "keeping the machine awake; press Ctrl-C to stop")
	return runner.Run(ctx, opts, ticks)
}

// liveBackend re-resolves the target before every nudge and reports how it
// went.
type liveBackend struct {
	core.Backend
	base   core.Backend
	pid    int
	app    string
	status func(string)
}

func (l *liveBackend) JiggleTarget(_ core.Target, at core.Point) error {
	t, err := resolveTarget(l.base, l.pid, l.app)
	if err != nil {
		l.status("Waiting for " + l.label())
		return nil
	}
	if err := l.Backend.JiggleTarget(t, at); err != nil {
		l.status("Nudge failed: " + err.Error())
		return err
	}
	l.status("Last check " + time.Now().Format("15:04:05"))
	return nil
}

func (l *liveBackend) label() string {
	if l.app != "" {
		return l.app
	}
	return fmt.Sprintf("pid %d", l.pid)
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
		if err := runSession(ctx, s.base, cfg, quiet); err != nil && !errors.Is(err, context.Canceled) {
			quiet("Stopped: " + err.Error())
		}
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

// resolveTarget finds the window to aim at. When several windows match a
// name (a launcher plus the desktop session, say) the largest one wins, so
// "Citrix Viewer" picks the session window rather than a helper.
func resolveTarget(backend core.Backend, pid int, app string) (core.Target, error) {
	if pid != 0 {
		t, ok := platform.TargetByPID(backend, int32(pid))
		if !ok {
			return core.Target{}, fmt.Errorf("no window found for process %d", pid)
		}
		return t, nil
	}
	targets, err := backend.ListTargets()
	if err != nil {
		return core.Target{}, err
	}
	var best core.Target
	var bestArea float64
	found := false
	for _, t := range targets {
		if !platform.MatchesApp(t, app) {
			continue
		}
		area := (t.Bounds.MaxX - t.Bounds.MinX) * (t.Bounds.MaxY - t.Bounds.MinY)
		if !found || area > bestArea {
			best, bestArea, found = t, area, true
		}
	}
	if !found {
		return core.Target{}, fmt.Errorf("no window matched %q", app)
	}
	return best, nil
}
