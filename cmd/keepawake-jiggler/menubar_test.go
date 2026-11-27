package main

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// events is a shared, ordered log so tests can check what happened first.
type events struct {
	mu  sync.Mutex
	log []string
}

func (e *events) add(s string) {
	e.mu.Lock()
	e.log = append(e.log, s)
	e.mu.Unlock()
}

func (e *events) snapshot() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.log...)
}

type fakeTray struct {
	mu      sync.Mutex
	ev      *events
	titles  map[string]string
	checked map[string]bool
	visible bool
	dimmed  bool
	stopped chan struct{}
}

func newFakeTray(ev *events) *fakeTray {
	return &fakeTray{ev: ev, titles: map[string]string{}, checked: map[string]bool{}, stopped: make(chan struct{})}
}

func (f *fakeTray) SetTitle(id, title string) {
	f.mu.Lock()
	f.titles[id] = title
	f.mu.Unlock()
}
func (f *fakeTray) SetChecked(id string, on bool) {
	f.mu.Lock()
	f.checked[id] = on
	f.mu.Unlock()
}
func (f *fakeTray) SetVisible(v bool) {
	f.mu.Lock()
	f.visible = v
	f.mu.Unlock()
}
func (f *fakeTray) SetDimmed(d bool) {
	f.mu.Lock()
	f.dimmed = d
	f.mu.Unlock()
}
func (f *fakeTray) Stop() {
	f.ev.add("tray.stop")
	close(f.stopped)
}

func (f *fakeTray) title(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.titles[id]
}

type fakeRunner struct {
	ev     *events
	starts []config
	stops  int
}

func (r *fakeRunner) Start(cfg config, _ func(string)) { r.starts = append(r.starts, cfg) }
func (r *fakeRunner) Stop()                            { r.stops++ }
func (r *fakeRunner) Shutdown()                        { r.ev.add("runner.shutdown") }

func newTestController(hidden bool, trusted func() bool) (*controller, *fakeTray, *fakeRunner, *[]config) {
	ev := &events{}
	tr, r := newFakeTray(ev), &fakeRunner{ev: ev}
	var saved []config
	c := newController(tr, r, config{Interval: time.Minute, Key: "ctrl"}, hidden,
		func(cfg config) { saved = append(saved, cfg) }, trusted)
	return c, tr, r, &saved
}

func TestStartShowsStateAndStartsSession(t *testing.T) {
	c, tr, r, _ := newTestController(false, nil)
	c.start()

	if len(r.starts) != 1 {
		t.Fatalf("want 1 session start, got %d", len(r.starts))
	}
	if !tr.visible || tr.dimmed {
		t.Errorf("want visible and not dimmed, got visible=%v dimmed=%v", tr.visible, tr.dimmed)
	}
	if tr.title(idPause) != "Pause" {
		t.Errorf("pause label = %q", tr.title(idPause))
	}
	if !tr.checked["interval:60"] || tr.checked["interval:30"] {
		t.Errorf("interval checkmarks wrong: %v", tr.checked)
	}
	if !tr.checked["key:ctrl"] || tr.checked["key:shift"] {
		t.Errorf("key checkmarks wrong: %v", tr.checked)
	}
}

func TestStartHidden(t *testing.T) {
	c, tr, r, _ := newTestController(true, nil)
	c.start()
	if tr.visible {
		t.Error("icon should start hidden")
	}
	if len(r.starts) != 1 {
		t.Error("a hidden icon must not stop the session from running")
	}
}

func TestPauseAndResume(t *testing.T) {
	c, tr, r, _ := newTestController(false, nil)
	c.start()

	c.Handle(idPause)
	if r.stops != 1 || tr.title(idPause) != "Resume" || !tr.dimmed || tr.title(idStatus) != "Paused" {
		t.Errorf("pause: stops=%d label=%q dimmed=%v status=%q", r.stops, tr.title(idPause), tr.dimmed, tr.title(idStatus))
	}

	c.Handle(idPause)
	if len(r.starts) != 2 || tr.title(idPause) != "Pause" || tr.dimmed {
		t.Errorf("resume: starts=%d label=%q dimmed=%v", len(r.starts), tr.title(idPause), tr.dimmed)
	}
}

func TestIntervalChangeRestartsAndSaves(t *testing.T) {
	c, tr, r, saved := newTestController(false, nil)
	c.start()

	c.Handle("interval:300")

	if len(r.starts) != 2 || r.starts[1].Interval != 5*time.Minute {
		t.Fatalf("want a restart with 5m, got %+v", r.starts)
	}
	if !tr.checked["interval:300"] || tr.checked["interval:60"] {
		t.Errorf("checkmarks not moved: %v", tr.checked)
	}
	if len(*saved) != 1 || (*saved)[0].Interval != 5*time.Minute {
		t.Errorf("setting not saved: %+v", *saved)
	}
}

func TestKeyChangeWhilePausedSavesWithoutRestart(t *testing.T) {
	c, tr, r, saved := newTestController(false, nil)
	c.start()
	c.Handle(idPause)
	starts := len(r.starts)

	c.Handle("key:shift")

	if len(r.starts) != starts {
		t.Error("a paused session must not be restarted by a settings change")
	}
	if !tr.checked["key:shift"] || tr.checked["key:ctrl"] {
		t.Errorf("key checkmarks wrong: %v", tr.checked)
	}
	if len(*saved) != 1 || (*saved)[0].Key != "shift" {
		t.Errorf("key not saved: %+v", *saved)
	}

	c.Handle(idPause) // resume picks up the new key
	if got := r.starts[len(r.starts)-1].Key; got != "shift" {
		t.Errorf("resumed with key %q, want shift", got)
	}
}

func TestBadMenuIDsAreIgnored(t *testing.T) {
	c, _, r, saved := newTestController(false, nil)
	c.start()
	c.Handle("interval:abc")
	c.Handle("interval:0")
	c.Handle("interval:-5")
	c.Handle("nonsense")
	if len(r.starts) != 1 || len(*saved) != 0 {
		t.Errorf("bad ids changed state: starts=%d saved=%d", len(r.starts), len(*saved))
	}
}

func TestHideAndShow(t *testing.T) {
	c, tr, r, _ := newTestController(false, nil)
	c.start()

	c.Handle(idHide)
	if tr.visible {
		t.Error("hide did not hide the icon")
	}
	if len(r.starts) != 1 || r.stops != 0 {
		t.Error("hiding the icon must not touch the session")
	}

	c.Handle(idShow) // what a second launch sends
	if !tr.visible {
		t.Error("show did not bring the icon back")
	}
}

func TestQuitShutsDownBeforeStoppingTheLoop(t *testing.T) {
	c, tr, _, _ := newTestController(false, nil)
	ev := tr.ev
	c.start()

	c.Handle(idQuit)
	select {
	case <-tr.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("quit never stopped the menu bar loop")
	}
	got := strings.Join(ev.snapshot(), ",")
	if got != "runner.shutdown,tray.stop" {
		t.Errorf("order = %q, want the session shut down first", got)
	}
}

func TestMissingAccessibilityOverridesStatus(t *testing.T) {
	trusted := false
	c, tr, _, _ := newTestController(false, func() bool { return trusted })
	c.start()
	if !strings.Contains(tr.title(idStatus), "Accessibility") {
		t.Errorf("status = %q, want the Accessibility warning", tr.title(idStatus))
	}

	trusted = true
	c.setStatus("Last check 12:00:00")
	if tr.title(idStatus) != "Last check 12:00:00" {
		t.Errorf("status = %q after access was granted", tr.title(idStatus))
	}
}

func TestChoicesMatchTheNativeMenu(t *testing.T) {
	// menubar_darwin.m hard-codes these ids; keep both lists in step.
	want := []string{"interval:30", "interval:60", "interval:120", "interval:300"}
	for i, d := range intervalChoices {
		if intervalID(d) != want[i] {
			t.Errorf("interval %d: %q != %q", i, intervalID(d), want[i])
		}
	}
	if strings.Join(keyChoices, ",") != "ctrl,shift,f16,f17,f18,f19" {
		t.Errorf("key choices changed: %v", keyChoices)
	}
}
