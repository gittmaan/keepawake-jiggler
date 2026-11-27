package main

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Menu item identifiers. menubar_darwin.m builds the menu with the same
// strings, so changing one means changing the other.
const (
	idStatus       = "status"
	idPause        = "pause"
	idHide         = "hide"
	idShow         = "show" // not a menu item: a second launch asks for it
	idQuit         = "quit"
	prefixInterval = "interval:" // followed by whole seconds
	prefixKey      = "key:"      // followed by a key name
)

var intervalChoices = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}

var keyChoices = []string{"ctrl", "shift", "f16", "f17", "f18", "f19"}

func intervalID(d time.Duration) string {
	return fmt.Sprintf("%s%d", prefixInterval, int(d/time.Second))
}

// tray is the menu bar item. The Cocoa implementation lives in
// menubar_darwin.go; tests use a fake. Every method may be called from any
// goroutine and must not block.
type tray interface {
	SetTitle(id, title string)
	SetChecked(id string, on bool)
	SetVisible(visible bool)
	SetDimmed(dimmed bool)
	Stop()
}

// runner is the keep-awake session the menu controls.
type runner interface {
	Start(cfg config, status func(string))
	Stop()
	Shutdown()
}

// controller turns menu clicks into session changes.
type controller struct {
	tray    tray
	runner  runner
	save    func(config)
	trusted func() bool

	mu      sync.Mutex
	cfg     config
	paused  bool
	visible bool
}

func newController(t tray, r runner, cfg config, hidden bool, save func(config), trusted func() bool) *controller {
	return &controller{tray: t, runner: r, cfg: cfg, visible: !hidden, save: save, trusted: trusted}
}

// start puts the initial state on screen and starts the session.
func (c *controller) start() {
	c.mu.Lock()
	cfg, visible := c.cfg, c.visible
	c.mu.Unlock()

	c.tray.SetVisible(visible)
	c.tray.SetDimmed(false)
	c.tray.SetTitle(idPause, "Pause")
	c.showChoices(cfg)
	c.setStatus("Running")
	c.runner.Start(cfg, c.setStatus)
}

// setStatus shows a status line. A missing Accessibility grant overrides
// everything else, because without it the nudges are silently dropped.
func (c *controller) setStatus(text string) {
	if c.trusted != nil && !c.trusted() {
		text = "⚠ Needs Accessibility permission"
	}
	c.tray.SetTitle(idStatus, text)
}

func (c *controller) showChoices(cfg config) {
	for _, d := range intervalChoices {
		c.tray.SetChecked(intervalID(d), d == cfg.Interval)
	}
	for _, k := range keyChoices {
		c.tray.SetChecked(prefixKey+k, k == strings.ToLower(cfg.Key))
	}
}

// Handle reacts to one menu item id. It never blocks, because the Cocoa
// side calls it on the main thread.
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
	c.setStatus("Running")
	c.runner.Start(cfg, c.setStatus)
}

// change applies a settings change: it is remembered, shown as a checkmark,
// and takes effect at once unless the session is paused.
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
