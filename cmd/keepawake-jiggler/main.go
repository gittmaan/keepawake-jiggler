// Command keepawake-jiggler keeps the machine awake without administrator
// rights and, optionally, nudges the pointer a little at a chosen interval.
//
// The pointer nudge reproduces the "Move pointer slightly" feature of
// Vorssaint 3.4.4. It can be aimed at one window or application instead of
// the whole screen; see README.md for what that does and does not achieve.
//
// On macOS, -menubar runs it as a menu bar item with no Dock icon.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"keepawake-jiggler/internal/core"
	"keepawake-jiggler/internal/platform"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		fmt.Fprintln(os.Stderr, "keepawake-jiggler:", err)
		os.Exit(1)
	}
}

func run() error {
	runtime.LockOSThread()

	var (
		jiggle          = flag.Bool("jiggle", false, "nudge the pointer slightly at each interval")
		interval        = flag.Duration("interval", time.Minute, "how often to nudge the pointer")
		targetPID       = flag.Int("target-pid", 0, "aim the nudge at this process id instead of the whole screen")
		watchTarget     = flag.Bool("watch-target", false, "keep the machine awake only while the target application is in the foreground")
		displaySlee     = flag.Bool("display-sleep", false, "also keep the display awake, not just the system")
		listTargetsFlag = flag.Bool("list-targets", false, "list the windows a nudge can be aimed at, then exit")
		hidFocus        = flag.Bool("hid-focus", false, "macOS: bring the target forward, send real pointer and key input, then restore focus (needed for Citrix/VDI)")
		hidKey          = flag.String("key", "ctrl", "key tapped by -hid-focus: ctrl, shift or f16-f19 (F13-F15 are refused: brightness / Print Screen)")
		menubarFlag     = flag.Bool("menubar", false, "macOS: run as a menu bar item with no Dock icon")
		hidden          = flag.Bool("hidden", false, "with -menubar: start with the icon hidden (launch the app again to show it)")
		verbose         = flag.Bool("verbose", false, "print a diagnostic line for every nudge step to stderr")
	)
	var targetApps stringList
	flag.Var(&targetApps, "target-app", "aim the nudge at the app whose name or window title contains this text; repeat the flag or separate with commas for several apps")
	flag.Parse()

	// Which flags were typed on this launch; they beat saved menu settings.
	explicit := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { explicit[f.Name] = true })

	backend := platform.New()

	if *listTargetsFlag {
		return printTargets(backend)
	}

	cfg := config{
		Jiggle:       *jiggle,
		Interval:     *interval,
		TargetPID:    *targetPID,
		TargetApps:   targetApps,
		Watch:        *watchTarget,
		DisplaySleep: *displaySlee,
		HIDFocus:     *hidFocus,
		Key:          *hidKey,
	}

	// Opening the .app from Finder passes no flags: that means menu bar mode.
	menubar := *menubarFlag || (flag.NFlag() == 0 && insideAppBundle())
	if *hidden && !menubar {
		return errors.New("-hidden needs -menubar")
	}

	// Diagnostics: every nudge step goes to the log file in menu bar mode, and
	// to stderr with -verbose.
	platform.Logf = logf
	if *verbose {
		diag.addSink(os.Stderr)
	}
	if menubar {
		if f, err := openLogFile(logFilePath()); err == nil {
			defer f.Close()
			diag.addSink(f)
			logf("keepawake-jiggler starting in the menu bar; log file %s", logFilePath())
		} else {
			fmt.Fprintln(os.Stderr, "keepawake-jiggler: cannot open the log file:", err)
		}
	}
	if menubar {
		if path, err := settingsPath(); err == nil {
			if s, ok := loadSettings(path); ok {
				cfg = applySaved(cfg, s, explicit)
			}
		}
		return runMenuBar(cfg, backend, *hidden)
	}

	if cfg.Interval <= 0 {
		return errors.New("-interval must be positive")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return runSession(ctx, backend, cfg, nil)
}

// stringList is a flag that may be repeated and may hold comma-separated
// values: -target-app "Citrix Viewer" -target-app Teams, or
// -target-app "Citrix Viewer,Teams".
type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }

func (l *stringList) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*l = append(*l, part)
		}
	}
	return nil
}

// insideAppBundle reports whether this binary was started from a .app.
func insideAppBundle() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return strings.Contains(exe, ".app/Contents/MacOS/")
}

// printTargets prints the windows a nudge can be aimed at.
func printTargets(backend core.Backend) error {
	targets, err := backend.ListTargets()
	if err != nil {
		return err
	}
	for _, t := range targets {
		fmt.Printf("%-8d %-28s %s\n", t.PID, t.App, t.Title)
	}
	return nil
}

func init() {
	// Warn early when the process cannot post synthetic pointer events.
	platform.WarnIfNotTrusted()
}
