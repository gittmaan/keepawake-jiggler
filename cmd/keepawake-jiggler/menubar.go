package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Menu item identifiers. menubar_darwin.m builds the menu with the same
// strings, so changing one means changing the other.
const (
	idStatus         = "status"
	idPause          = "pause"
	idHide           = "hide"
	idQuit           = "quit"
	idNudgeNow       = "nudge-now"          // run one round now, to check it works
	idShowLog        = "show-log"           // open the log file
	idOpenAccess     = "open-accessibility" // open the Accessibility settings pane
	idApps           = "apps"               // the Apps submenu itself
	idAppsClear      = "apps-clear"         // "Clear Selection"
	idIntervalMenu   = "interval"           // the Interval submenu itself
	idIntervalCustom = "interval-custom"
	idRefresh        = "refresh"   // not an item: the menu is about to open
	idShow           = "show"      // not an item: a second launch asks for it
	prefixInterval   = "interval:" // followed by whole seconds
	prefixKey        = "key:"      // followed by a key name
	prefixApp        = "app:"      // followed by an application name
)

var intervalChoices = []time.Duration{
	30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute,
}

var keyChoices = []string{"ctrl", "shift", "f16", "f17", "f18", "f19"}

func intervalID(d time.Duration) string {
	return fmt.Sprintf("%s%d", prefixInterval, int(d/time.Second))
}

// tray is the menu bar item. The Cocoa implementation lives in
// menubar_darwin.go; tests use a fake. Every method may be called from any
// goroutine; only PromptInterval and Alert may take time (they show a
// window).
type tray interface {
	SetTitle(id, title string)
	SetChecked(id string, on bool)
	// SetApps replaces the Apps submenu: one checkable item per name, ticked
	// when it is in selected.
	SetApps(names, selected []string)
	SetVisible(visible bool)
	SetDimmed(dimmed bool)
	// PromptInterval asks for a custom interval, pre-filled with current.
	PromptInterval(current string) (text string, ok bool)
	Alert(title, message string)
	Stop()
}

// runner is the keep-awake session the menu controls.
type runner interface {
	Start(cfg config, status func(string))
	// NudgeNow runs one round straight away, outside the schedule.
	NudgeNow(cfg config, status func(string))
	Stop()
	Shutdown()
}

// controller turns menu clicks into session changes.
type controller struct {
	tray     tray
	runner   runner
	save     func(config)
	trusted  func() bool
	listApps func() ([]string, error)

	// openLog and openAccessibility open the log file and the Accessibility
	// settings pane. They are optional so tests need not provide them.
	openLog           func()
	openAccessibility func()

	mu      sync.Mutex
	cfg     config
	running []string // apps seen the last time the menu was opened
	paused  bool
	visible bool
}

func newController(t tray, r runner, cfg config, hidden bool, save func(config),
	trusted func() bool, listApps func() ([]string, error)) *controller {
	return &controller{
		tray: t, runner: r, cfg: cfg, visible: !hidden,
		save: save, trusted: trusted, listApps: listApps,
	}
}

// start puts the initial state on screen and starts the session.
func (c *controller) start() {
	c.mu.Lock()
	cfg, visible := c.cfg, c.visible
	c.mu.Unlock()

	c.tray.SetVisible(visible)
	c.tray.SetDimmed(false)
	c.tray.SetTitle(idPause, "Pause")
	c.refreshApps()
	c.showChoices(cfg)
	c.setStatus(runningText(cfg))
	c.runner.Start(cfg, c.setStatus)
}

// runningText is the status line while waiting for the first nudge of a
// session: nothing happens before one full interval has passed, so say so.
func runningText(cfg config) string {
	if n := len(cfg.refs()); n > 0 {
		return fmt.Sprintf("Running · %s · first nudge in %s", plural(n, "app"), humanInterval(cfg.Interval))
	}
	return fmt.Sprintf("Running · no app chosen, nudging the screen every %s", humanInterval(cfg.Interval))
}

// setStatus shows a status line. A missing Accessibility grant overrides
// everything else, because without it the nudges are silently dropped.
func (c *controller) setStatus(text string) {
	if c.trusted != nil && !c.trusted() {
		text = "⚠ Needs Accessibility permission"
	}
	c.tray.SetTitle(idStatus, text)
}

// showChoices puts checkmarks and titles in step with cfg.
func (c *controller) showChoices(cfg config) {
	preset := false
	for _, d := range intervalChoices {
		on := d == cfg.Interval
		preset = preset || on
		c.tray.SetChecked(intervalID(d), on)
	}
	c.tray.SetTitle(idIntervalMenu, "Interval: "+humanInterval(cfg.Interval))
	if preset {
		c.tray.SetTitle(idIntervalCustom, "Custom…")
	} else {
		c.tray.SetTitle(idIntervalCustom, "Custom ("+humanInterval(cfg.Interval)+")…")
	}
	c.tray.SetChecked(idIntervalCustom, !preset)

	for _, k := range keyChoices {
		c.tray.SetChecked(prefixKey+k, k == strings.ToLower(cfg.Key))
	}
	c.renderApps(cfg)
}

// renderApps shows the running apps plus any chosen app that is not running
// right now, so a chosen app can always be un-ticked.
func (c *controller) renderApps(cfg config) {
	c.mu.Lock()
	running := c.running
	c.mu.Unlock()

	c.tray.SetApps(mergeApps(running, cfg.TargetApps), cfg.TargetApps)
	title := "Apps"
	if n := len(cfg.TargetApps); n > 0 {
		title = fmt.Sprintf("Apps (%d selected)", n)
	}
	c.tray.SetTitle(idApps, title)
}

// refreshApps re-reads the list of running apps.
func (c *controller) refreshApps() {
	if c.listApps == nil {
		return
	}
	names, err := c.listApps()
	if err != nil {
		return
	}
	c.mu.Lock()
	c.running = names
	cfg := c.cfg
	c.mu.Unlock()
	c.renderApps(cfg)
}

// mergeApps is the union of two name lists, sorted without regard to case.
func mergeApps(running, chosen []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, list := range [][]string{running, chosen} {
		for _, n := range list {
			if n != "" && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i]), strings.ToLower(out[j])
		if a != b {
			return a < b
		}
		return out[i] < out[j]
	})
	return out
}

// toggleApp returns apps with name added, or removed if it was there. It
// never modifies the slice it is given, which a running session may hold.
func toggleApp(apps []string, name string) []string {
	out := make([]string, 0, len(apps)+1)
	found := false
	for _, a := range apps {
		if a == name {
			found = true
			continue
		}
		out = append(out, a)
	}
	if !found {
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Handle reacts to one menu item id. The Cocoa side calls it on the main
// thread, so it must be quick; the one exception is the custom-interval
// prompt, which is a modal window.
func (c *controller) Handle(id string) {
	switch {
	case id == idPause:
		c.togglePause()
	case id == idHide:
		c.setVisible(false)
	case id == idShow:
		c.setVisible(true)
	case id == idQuit:
		go c.quit()
	case id == idRefresh:
		c.refreshApps()
	case id == idNudgeNow:
		c.mu.Lock()
		cfg := c.cfg
		c.mu.Unlock()
		c.setStatus("Nudging now…")
		c.runner.NudgeNow(cfg, c.setStatus)
	case id == idShowLog:
		if c.openLog != nil {
			c.openLog()
		}
	case id == idOpenAccess:
		if c.openAccessibility != nil {
			c.openAccessibility()
		}
	case id == idAppsClear:
		c.change(func(cfg *config) { cfg.TargetApps = nil })
	case id == idIntervalCustom:
		c.promptInterval()
	case strings.HasPrefix(id, prefixApp):
		name := strings.TrimPrefix(id, prefixApp)
		c.change(func(cfg *config) { cfg.TargetApps = toggleApp(cfg.TargetApps, name) })
	case strings.HasPrefix(id, prefixInterval):
		secs, err := strconv.Atoi(strings.TrimPrefix(id, prefixInterval))
		if err != nil || secs <= 0 {
			return
		}
		c.change(func(cfg *config) { cfg.Interval = time.Duration(secs) * time.Second })
	case strings.HasPrefix(id, prefixKey):
		key := strings.TrimPrefix(id, prefixKey)
		c.change(func(cfg *config) { cfg.Key = key })
	}
}

// promptInterval asks for a custom interval and applies it.
func (c *controller) promptInterval() {
	c.mu.Lock()
	current := c.cfg.Interval
	c.mu.Unlock()

	text, ok := c.tray.PromptInterval(humanInterval(current))
	if !ok {
		return
	}
	d, err := parseInterval(text)
	if err != nil {
		c.tray.Alert("That interval can't be used", err.Error())
		return
	}
	c.change(func(cfg *config) { cfg.Interval = d })
}

func (c *controller) togglePause() {
	c.mu.Lock()
	c.paused = !c.paused
	paused, cfg := c.paused, c.cfg
	c.mu.Unlock()

	if paused {
		c.runner.Stop()
		c.tray.SetTitle(idPause, "Resume")
		c.tray.SetDimmed(true)
		c.setStatus("Paused")
		return
	}
	c.tray.SetTitle(idPause, "Pause")
	c.tray.SetDimmed(false)
	c.setStatus(runningText(cfg))
	c.runner.Start(cfg, c.setStatus)
}

// change applies a settings change: it is remembered, shown in the menu, and
// takes effect at once unless the session is paused.
func (c *controller) change(mutate func(*config)) {
	c.mu.Lock()
	mutate(&c.cfg)
	cfg, paused := c.cfg, c.paused
	c.mu.Unlock()

	c.showChoices(cfg)
	if c.save != nil {
		c.save(cfg)
	}
	if !paused {
		c.setStatus(runningText(cfg))
		c.runner.Start(cfg, c.setStatus)
	}
}

func (c *controller) setVisible(v bool) {
	c.mu.Lock()
	c.visible = v
	c.mu.Unlock()
	c.tray.SetVisible(v)
}

// quit stops the session, waits for the power assertions to be released, and
// then ends the menu bar loop.
func (c *controller) quit() {
	c.runner.Shutdown()
	c.tray.Stop()
}
