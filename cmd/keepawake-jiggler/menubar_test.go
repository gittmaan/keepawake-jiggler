package main

import (
	"errors"
	"reflect"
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
	mu       sync.Mutex
	ev       *events
	titles   map[string]string
	checked  map[string]bool
	apps     []string
	selected []string
	visible  bool
	dimmed   bool
	prompts  []string // the "current" value each prompt was opened with
	answer   string   // what the person "types" into the prompt
	cancel   bool
	alerts   []string
	stopped  chan struct{}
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
func (f *fakeTray) SetApps(names, selected []string) {
	f.mu.Lock()
	f.apps, f.selected = names, selected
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
func (f *fakeTray) PromptInterval(current string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, current)
	return f.answer, !f.cancel
}
func (f *fakeTray) Alert(title, message string) {
	f.mu.Lock()
	f.alerts = append(f.alerts, title+": "+message)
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
	nudges []config
	stops  int
}

func (r *fakeRunner) Start(cfg config, _ func(string))    { r.starts = append(r.starts, cfg) }
func (r *fakeRunner) NudgeNow(cfg config, _ func(string)) { r.nudges = append(r.nudges, cfg) }
func (r *fakeRunner) Stop()                               { r.stops++ }
func (r *fakeRunner) Shutdown()                           { r.ev.add("runner.shutdown") }

type harness struct {
	c     *controller
	tray  *fakeTray
	run   *fakeRunner
	saved []config
}

func newHarness(hidden bool, trusted func() bool, running []string) *harness {
	ev := &events{}
	h := &harness{tray: newFakeTray(ev), run: &fakeRunner{ev: ev}}
	list := func() ([]string, error) {
		if running == nil {
			return nil, errors.New("no windows")
		}
		return running, nil
	}
	h.c = newController(h.tray, h.run, config{Interval: time.Minute, Key: "ctrl"}, hidden,
		func(cfg config) { h.saved = append(h.saved, cfg) }, trusted, list)
	return h
}

func TestStartShowsStateAndStartsSession(t *testing.T) {
	h := newHarness(false, nil, []string{"Safari"})
	h.c.start()

	if len(h.run.starts) != 1 {
		t.Fatalf("want 1 session start, got %d", len(h.run.starts))
	}
	if !h.tray.visible || h.tray.dimmed {
		t.Errorf("want visible and not dimmed, got visible=%v dimmed=%v", h.tray.visible, h.tray.dimmed)
	}
	if h.tray.title(idPause) != "Pause" {
		t.Errorf("pause label = %q", h.tray.title(idPause))
	}
	if !h.tray.checked["interval:60"] || h.tray.checked["interval:30"] {
		t.Errorf("interval checkmarks wrong: %v", h.tray.checked)
	}
	if h.tray.checked[idIntervalCustom] {
		t.Error("a preset interval must not tick Custom")
	}
	if got := h.tray.title(idIntervalMenu); got != "Interval: 1 minute" {
		t.Errorf("interval menu title = %q", got)
	}
	if !h.tray.checked["key:ctrl"] || h.tray.checked["key:shift"] {
		t.Errorf("key checkmarks wrong: %v", h.tray.checked)
	}
	if !reflect.DeepEqual(h.tray.apps, []string{"Safari"}) {
		t.Errorf("apps = %v", h.tray.apps)
	}
}

func TestStartHidden(t *testing.T) {
	h := newHarness(true, nil, nil)
	h.c.start()
	if h.tray.visible {
		t.Error("icon should start hidden")
	}
	if len(h.run.starts) != 1 {
		t.Error("a hidden icon must not stop the session from running")
	}
}

func TestPauseAndResume(t *testing.T) {
	h := newHarness(false, nil, nil)
	h.c.start()

	h.c.Handle(idPause)
	if h.run.stops != 1 || h.tray.title(idPause) != "Resume" || !h.tray.dimmed || h.tray.title(idStatus) != "Paused" {
		t.Errorf("pause: stops=%d label=%q dimmed=%v status=%q", h.run.stops, h.tray.title(idPause), h.tray.dimmed, h.tray.title(idStatus))
	}

	h.c.Handle(idPause)
	if len(h.run.starts) != 2 || h.tray.title(idPause) != "Pause" || h.tray.dimmed {
		t.Errorf("resume: starts=%d label=%q dimmed=%v", len(h.run.starts), h.tray.title(idPause), h.tray.dimmed)
	}
}

func TestPickingAppsIsNotLimitedToOne(t *testing.T) {
	h := newHarness(false, nil, []string{"Citrix Viewer", "Microsoft Teams", "Safari"})
	h.c.start()

	h.c.Handle("app:Citrix Viewer")
	h.c.Handle("app:Microsoft Teams")
	h.c.Handle("app:Safari")

	last := h.run.starts[len(h.run.starts)-1]
	if !reflect.DeepEqual(last.TargetApps, []string{"Citrix Viewer", "Microsoft Teams", "Safari"}) {
		t.Errorf("session apps = %v", last.TargetApps)
	}
	if h.tray.title(idApps) != "Apps (3 selected)" {
		t.Errorf("apps title = %q", h.tray.title(idApps))
	}
	if !reflect.DeepEqual(h.tray.selected, []string{"Citrix Viewer", "Microsoft Teams", "Safari"}) {
		t.Errorf("ticked = %v", h.tray.selected)
	}

	h.c.Handle("app:Microsoft Teams") // untick one
	last = h.run.starts[len(h.run.starts)-1]
	if !reflect.DeepEqual(last.TargetApps, []string{"Citrix Viewer", "Safari"}) {
		t.Errorf("after untick, apps = %v", last.TargetApps)
	}
	if len(h.saved) != 4 || !reflect.DeepEqual(h.saved[3].TargetApps, []string{"Citrix Viewer", "Safari"}) {
		t.Errorf("selection not saved each time: %d saves", len(h.saved))
	}
}

func TestAppNamesWithColonsSurvive(t *testing.T) {
	h := newHarness(false, nil, []string{"Foo: Bar"})
	h.c.start()
	h.c.Handle("app:Foo: Bar")
	if got := h.run.starts[len(h.run.starts)-1].TargetApps; !reflect.DeepEqual(got, []string{"Foo: Bar"}) {
		t.Errorf("apps = %v", got)
	}
}

func TestChosenAppThatIsNotRunningStaysListedSoItCanBeUnticked(t *testing.T) {
	h := newHarness(false, nil, []string{"Safari"})
	h.c.cfg.TargetApps = []string{"Citrix Viewer"} // chosen earlier, not running now
	h.c.start()

	if !reflect.DeepEqual(h.tray.apps, []string{"Citrix Viewer", "Safari"}) {
		t.Errorf("apps = %v", h.tray.apps)
	}
	h.c.Handle("app:Citrix Viewer")
	if got := h.run.starts[len(h.run.starts)-1].TargetApps; len(got) != 0 {
		t.Errorf("unticking left %v", got)
	}
}

func TestRefreshUpdatesRunningAppsAndKeepsSelection(t *testing.T) {
	running := []string{"Safari"}
	ev := &events{}
	tr, r := newFakeTray(ev), &fakeRunner{ev: ev}
	c := newController(tr, r, config{Interval: time.Minute, Key: "ctrl", TargetApps: []string{"Safari"}}, false, nil, nil,
		func() ([]string, error) { return running, nil })
	c.start()

	running = []string{"Safari", "Slack", "Notes"}
	c.Handle(idRefresh)

	if !reflect.DeepEqual(tr.apps, []string{"Notes", "Safari", "Slack"}) {
		t.Errorf("apps = %v", tr.apps)
	}
	if !reflect.DeepEqual(tr.selected, []string{"Safari"}) {
		t.Errorf("ticked = %v", tr.selected)
	}
	if len(r.starts) != 1 {
		t.Error("opening the menu must not restart the session")
	}
}

func TestClearSelection(t *testing.T) {
	h := newHarness(false, nil, []string{"A", "B"})
	h.c.start()
	h.c.Handle("app:A")
	h.c.Handle("app:B")
	h.c.Handle(idAppsClear)

	if got := h.run.starts[len(h.run.starts)-1].TargetApps; len(got) != 0 {
		t.Errorf("apps after clear = %v", got)
	}
	if h.tray.title(idApps) != "Apps" {
		t.Errorf("apps title = %q", h.tray.title(idApps))
	}
}

func TestPresetIntervalChangeRestartsAndSaves(t *testing.T) {
	h := newHarness(false, nil, nil)
	h.c.start()

	h.c.Handle("interval:300")

	if len(h.run.starts) != 2 || h.run.starts[1].Interval != 5*time.Minute {
		t.Fatalf("want a restart with 5m, got %+v", h.run.starts)
	}
	if !h.tray.checked["interval:300"] || h.tray.checked["interval:60"] {
		t.Errorf("checkmarks not moved: %v", h.tray.checked)
	}
	if len(h.saved) != 1 || h.saved[0].Interval != 5*time.Minute {
		t.Errorf("setting not saved: %+v", h.saved)
	}
}

func TestCustomInterval(t *testing.T) {
	h := newHarness(false, nil, nil)
	h.c.start()
	h.tray.answer = "90s"

	h.c.Handle(idIntervalCustom)

	if len(h.tray.prompts) != 1 || h.tray.prompts[0] != "1 minute" {
		t.Errorf("prompt should open pre-filled with the current interval, got %v", h.tray.prompts)
	}
	if got := h.run.starts[len(h.run.starts)-1].Interval; got != 90*time.Second {
		t.Errorf("interval = %v, want 1m30s", got)
	}
	if !h.tray.checked[idIntervalCustom] {
		t.Error("Custom should be ticked for a non-preset interval")
	}
	for _, d := range intervalChoices {
		if h.tray.checked[intervalID(d)] {
			t.Errorf("preset %v ticked beside a custom interval", d)
		}
	}
	if got := h.tray.title(idIntervalCustom); got != "Custom (1m 30s)…" {
		t.Errorf("custom title = %q", got)
	}
	if got := h.tray.title(idIntervalMenu); got != "Interval: 1m 30s" {
		t.Errorf("interval menu title = %q", got)
	}
	if h.saved[len(h.saved)-1].Interval != 90*time.Second {
		t.Error("custom interval not saved")
	}
}

func TestCustomIntervalCancelledOrInvalidChangesNothing(t *testing.T) {
	h := newHarness(false, nil, nil)
	h.c.start()

	h.tray.cancel = true
	h.c.Handle(idIntervalCustom)

	h.tray.cancel = false
	for _, bad := range []string{"", "abc", "2", "0", "-30s", "25h", "NaN"} {
		h.tray.answer = bad
		h.c.Handle(idIntervalCustom)
	}

	if len(h.run.starts) != 1 || len(h.saved) != 0 {
		t.Errorf("a bad or cancelled prompt changed state: starts=%d saved=%d", len(h.run.starts), len(h.saved))
	}
	if len(h.tray.alerts) != 7 {
		t.Errorf("want one alert per bad entry (7), got %d: %v", len(h.tray.alerts), h.tray.alerts)
	}
}

func TestKeyChangeWhilePausedSavesWithoutRestart(t *testing.T) {
	h := newHarness(false, nil, nil)
	h.c.start()
	h.c.Handle(idPause)
	starts := len(h.run.starts)

	h.c.Handle("key:shift")

	if len(h.run.starts) != starts {
		t.Error("a paused session must not be restarted by a settings change")
	}
	if !h.tray.checked["key:shift"] || h.tray.checked["key:ctrl"] {
		t.Errorf("key checkmarks wrong: %v", h.tray.checked)
	}
	if len(h.saved) != 1 || h.saved[0].Key != "shift" {
		t.Errorf("key not saved: %+v", h.saved)
	}

	h.c.Handle(idPause) // resume picks up the new key
	if got := h.run.starts[len(h.run.starts)-1].Key; got != "shift" {
		t.Errorf("resumed with key %q, want shift", got)
	}
}

func TestBadMenuIDsAreIgnored(t *testing.T) {
	h := newHarness(false, nil, nil)
	h.c.start()
	h.c.Handle("interval:abc")
	h.c.Handle("interval:0")
	h.c.Handle("interval:-5")
	h.c.Handle("nonsense")
	if len(h.run.starts) != 1 || len(h.saved) != 0 {
		t.Errorf("bad ids changed state: starts=%d saved=%d", len(h.run.starts), len(h.saved))
	}
}

func TestHideAndShow(t *testing.T) {
	h := newHarness(false, nil, nil)
	h.c.start()

	h.c.Handle(idHide)
	if h.tray.visible {
		t.Error("hide did not hide the icon")
	}
	if len(h.run.starts) != 1 || h.run.stops != 0 {
		t.Error("hiding the icon must not touch the session")
	}

	h.c.Handle(idShow) // what a second launch sends
	if !h.tray.visible {
		t.Error("show did not bring the icon back")
	}
}

func TestQuitShutsDownBeforeStoppingTheLoop(t *testing.T) {
	h := newHarness(false, nil, nil)
	h.c.start()

	h.c.Handle(idQuit)
	select {
	case <-h.tray.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("quit never stopped the menu bar loop")
	}
	if got := strings.Join(h.tray.ev.snapshot(), ","); got != "runner.shutdown,tray.stop" {
		t.Errorf("order = %q, want the session shut down first", got)
	}
}

func TestMissingAccessibilityOverridesStatus(t *testing.T) {
	trusted := false
	h := newHarness(false, func() bool { return trusted }, nil)
	h.c.start()
	if !strings.Contains(h.tray.title(idStatus), "Accessibility") {
		t.Errorf("status = %q, want the Accessibility warning", h.tray.title(idStatus))
	}

	trusted = true
	h.c.setStatus("Last check 12:00:00")
	if h.tray.title(idStatus) != "Last check 12:00:00" {
		t.Errorf("status = %q after access was granted", h.tray.title(idStatus))
	}
}

func TestToggleAppNeverMutatesItsInput(t *testing.T) {
	orig := []string{"A", "B"}
	got := toggleApp(orig, "A")
	if !reflect.DeepEqual(orig, []string{"A", "B"}) {
		t.Errorf("input modified: %v", orig)
	}
	if !reflect.DeepEqual(got, []string{"B"}) {
		t.Errorf("got %v", got)
	}
	if toggleApp([]string{"A"}, "A") != nil {
		t.Error("removing the last app should give nil")
	}
}

func TestChoicesMatchTheNativeMenu(t *testing.T) {
	// menubar_darwin.m hard-codes these ids; keep both lists in step.
	want := []string{"interval:30", "interval:60", "interval:120", "interval:300", "interval:600"}
	if len(intervalChoices) != len(want) {
		t.Fatalf("interval choices changed: %v", intervalChoices)
	}
	for i, d := range intervalChoices {
		if intervalID(d) != want[i] {
			t.Errorf("interval %d: %q != %q", i, intervalID(d), want[i])
		}
	}
	if strings.Join(keyChoices, ",") != "ctrl,shift,f16,f17,f18,f19" {
		t.Errorf("key choices changed: %v", keyChoices)
	}
}

func TestStatusSaysNothingHappensBeforeTheFirstInterval(t *testing.T) {
	h := newHarness(false, nil, []string{"Safari"})
	h.c.cfg.TargetApps = []string{"Safari", "Slack"}
	h.c.start()
	if got := h.tray.title(idStatus); got != "Running · 2 apps · first nudge in 1 minute" {
		t.Errorf("status = %q", got)
	}

	h.c.Handle("interval:300")
	if got := h.tray.title(idStatus); got != "Running · 2 apps · first nudge in 5 minutes" {
		t.Errorf("status after a change = %q", got)
	}

	h.c.Handle(idAppsClear)
	if got := h.tray.title(idStatus); !strings.Contains(got, "no app chosen") {
		t.Errorf("status with no app = %q", got)
	}
}

func TestNudgeNowRunsOneRoundWithTheCurrentSettings(t *testing.T) {
	h := newHarness(false, nil, []string{"Safari"})
	h.c.start()
	h.c.Handle("app:Safari")

	h.c.Handle(idNudgeNow)

	if len(h.run.nudges) != 1 || !reflect.DeepEqual(h.run.nudges[0].TargetApps, []string{"Safari"}) {
		t.Errorf("nudges = %+v", h.run.nudges)
	}
	if got := h.tray.title(idStatus); got != "Nudging now…" {
		t.Errorf("status = %q", got)
	}
}

func TestNudgeNowWorksWhilePaused(t *testing.T) {
	h := newHarness(false, nil, nil)
	h.c.start()
	h.c.Handle(idPause)
	h.c.Handle(idNudgeNow)
	if len(h.run.nudges) != 1 {
		t.Error("Nudge Now should work as a test even while paused")
	}
}

func TestShowLogAndAccessibilityItems(t *testing.T) {
	h := newHarness(false, nil, nil)
	h.c.start()

	h.c.Handle(idShowLog) // no opener set: must not crash
	h.c.Handle(idOpenAccess)

	var log, access int
	h.c.openLog = func() { log++ }
	h.c.openAccessibility = func() { access++ }
	h.c.Handle(idShowLog)
	h.c.Handle(idOpenAccess)
	if log != 1 || access != 1 {
		t.Errorf("openLog=%d openAccessibility=%d", log, access)
	}
}
