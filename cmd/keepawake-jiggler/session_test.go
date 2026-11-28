package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"keepawake-jiggler/internal/core"
	"keepawake-jiggler/internal/platform"
)

type fakeBackend struct {
	mu        sync.Mutex
	targets   []core.Target
	active    int
	maxActive int
	acquires  int
	globals   int
	jiggled   []core.Target
	points    []core.Point
	jiggleErr error // what JiggleTarget returns, after recording the call
}

func (f *fakeBackend) setTargets(ts []core.Target) {
	f.mu.Lock()
	f.targets = ts
	f.mu.Unlock()
}

func (f *fakeBackend) jiggledCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.jiggled)
}

func (f *fakeBackend) globalCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.globals
}

func (f *fakeBackend) Acquire(bool) (func(), error) {
	f.mu.Lock()
	f.active++
	f.acquires++
	if f.active > f.maxActive {
		f.maxActive = f.active
	}
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
	}, nil
}
func (f *fakeBackend) PointerLocation() (core.Point, error) { return core.Point{X: 100, Y: 100}, nil }
func (f *fakeBackend) DisplayBounds() ([]core.Rect, error) {
	return []core.Rect{{MinX: 0, MinY: 0, MaxX: 1000, MaxY: 1000}}, nil
}
func (f *fakeBackend) JiggleGlobal(core.Point) error {
	f.mu.Lock()
	f.globals++
	f.mu.Unlock()
	return nil
}
func (f *fakeBackend) JiggleTarget(t core.Target, at core.Point) error {
	f.mu.Lock()
	f.jiggled = append(f.jiggled, t)
	f.points = append(f.points, at)
	err := f.jiggleErr
	f.mu.Unlock()
	return err
}
func (f *fakeBackend) ListTargets() ([]core.Target, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.Target(nil), f.targets...), nil
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func win(pid int32, app string, w, h float64) core.Target {
	return core.Target{PID: pid, App: app, Bounds: core.Rect{MinX: 100, MinY: 100, MaxX: 100 + w, MaxY: 100 + h}, Known: true}
}

func TestSessionNeverOverlapsRuns(t *testing.T) {
	fb := &fakeBackend{}
	s := &session{base: fb}
	for i := 0; i < 8; i++ {
		s.Start(config{Interval: time.Minute}, func(string) {})
	}
	time.Sleep(50 * time.Millisecond)
	s.Shutdown()

	fb.mu.Lock()
	defer fb.mu.Unlock()
	if fb.maxActive > 1 {
		t.Errorf("%d sessions held the assertion at once", fb.maxActive)
	}
	if fb.acquires < 1 {
		t.Error("no session ever took the assertion")
	}
	if fb.active != 0 {
		t.Errorf("%d assertions were never released", fb.active)
	}
}

func TestStoppedSessionReleasesAndLateStatusIsDropped(t *testing.T) {
	fb := &fakeBackend{}
	s := &session{base: fb}
	var mu sync.Mutex
	var lines []string
	s.Start(config{Interval: 20 * time.Millisecond, Jiggle: true, TargetApps: []string{"Nothing"}, Tolerant: true}, func(m string) {
		mu.Lock()
		lines = append(lines, m)
		mu.Unlock()
	})
	waitFor(t, "a status line", func() bool { mu.Lock(); defer mu.Unlock(); return len(lines) > 0 })
	s.Shutdown()

	fb.mu.Lock()
	active := fb.active
	fb.mu.Unlock()
	if active != 0 {
		t.Errorf("assertion still held after stop: %d", active)
	}

	mu.Lock()
	n := len(lines)
	first := lines[0]
	mu.Unlock()
	if first != "Waiting for Nothing" {
		t.Errorf("first status = %q", first)
	}
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != n {
		t.Errorf("status kept arriving after shutdown: %v", lines[n:])
	}
	for _, l := range lines {
		if strings.HasPrefix(l, "Stopped") {
			t.Errorf("a normal stop reported as failure: %q", l)
		}
	}
}

func TestAppThatIsNotRunningAtLaunchIsNudgedOnceItAppears(t *testing.T) {
	// Regression: a target missing at start used to leave an empty window
	// rectangle behind, which made every later nudge a silent no-op.
	fb := &fakeBackend{}
	s := &session{base: fb}
	s.Start(config{Interval: 20 * time.Millisecond, Jiggle: true, TargetApps: []string{"Late App"}, Tolerant: true}, func(string) {})
	defer s.Shutdown()

	time.Sleep(100 * time.Millisecond)
	if n := fb.jiggledCount(); n != 0 {
		t.Fatalf("nudged %d times before the app existed", n)
	}

	fb.setTargets([]core.Target{win(42, "Late App", 800, 600)})
	waitFor(t, "a nudge after the app appeared", func() bool { return fb.jiggledCount() > 0 })

	fb.mu.Lock()
	defer fb.mu.Unlock()
	if fb.jiggled[0].PID != 42 {
		t.Errorf("nudged pid %d, want 42", fb.jiggled[0].PID)
	}
}

func TestNoAppsChosenStillNudgesTheWholeScreen(t *testing.T) {
	fb := &fakeBackend{}
	s := &session{base: fb}
	s.Start(config{Interval: 20 * time.Millisecond, Jiggle: true, HIDFocus: true, Tolerant: true}, func(string) {})
	defer s.Shutdown()

	waitFor(t, "a global nudge", func() bool { return fb.globalCount() > 0 })
	if fb.jiggledCount() != 0 {
		t.Error("no app was chosen, so nothing should be aimed at an app")
	}
}

func TestRunSessionTargetNotFoundFailsLoudlyOutsideMenuBarMode(t *testing.T) {
	err := runSession(context.Background(), &fakeBackend{}, config{Interval: time.Minute, TargetApps: []string{"Missing"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "Missing") {
		t.Errorf("want an error naming the missing app, got %v", err)
	}
}

func TestRunSessionHIDFocusNeedsATargetOutsideMenuBarMode(t *testing.T) {
	err := runSession(context.Background(), &fakeBackend{}, config{Interval: time.Minute, HIDFocus: true}, nil)
	if err == nil {
		t.Error("-hid-focus with no target should be an error on the command line")
	}
}

func TestRunSessionRejectsBadInterval(t *testing.T) {
	if err := runSession(context.Background(), &fakeBackend{}, config{}, nil); err == nil {
		t.Error("zero interval should be rejected")
	}
}

func TestEveryChosenAppIsNudgedAndMissingOnesAreReported(t *testing.T) {
	fb := &fakeBackend{targets: []core.Target{win(1, "Citrix Viewer", 1600, 900), win(2, "Microsoft Teams", 900, 700)}}
	var status string
	l := &liveBackend{
		Backend: fb, base: fb,
		refs:   []targetRef{{App: "Citrix Viewer"}, {App: "Microsoft Teams"}, {App: "Slack"}},
		status: func(s string) { status = s },
	}

	if err := l.JiggleTarget(core.Target{}, core.Point{}); err != nil {
		t.Fatal(err)
	}
	if len(fb.jiggled) != 2 || fb.jiggled[0].PID != 1 || fb.jiggled[1].PID != 2 {
		t.Fatalf("nudged %+v, want pids 1 and 2 in order", fb.jiggled)
	}
	if !strings.HasPrefix(status, "Nudged ") || !strings.HasSuffix(status, "(2 apps) · waiting for Slack") {
		t.Errorf("status = %q", status)
	}
}

func TestNudgeIsAimedInsideEachWindow(t *testing.T) {
	fb := &fakeBackend{targets: []core.Target{win(1, "A", 400, 300)}}
	l := &liveBackend{Backend: fb, base: fb, refs: []targetRef{{App: "A"}}, status: func(string) {}}

	// The pointer is nowhere near the window; the nudge must still land in it.
	if err := l.JiggleTarget(core.Target{}, core.Point{X: 900, Y: 900}); err != nil {
		t.Fatal(err)
	}
	if p := fb.points[0]; !fb.targets[0].Bounds.Contains(p) {
		t.Errorf("nudged at %v, outside the window %v", p, fb.targets[0].Bounds)
	}
}

func TestRestartedAppIsFoundAgainAndGoneAppIsAwaited(t *testing.T) {
	fb := &fakeBackend{targets: []core.Target{win(7, "Citrix Viewer", 1600, 900)}}
	var status string
	l := &liveBackend{Backend: fb, base: fb, refs: []targetRef{{App: "Citrix Viewer"}}, status: func(s string) { status = s }}

	_ = l.JiggleTarget(core.Target{}, core.Point{})
	fb.setTargets([]core.Target{win(99, "Citrix Viewer", 1600, 900)}) // restarted: new pid
	_ = l.JiggleTarget(core.Target{}, core.Point{})
	if fb.jiggled[1].PID != 99 {
		t.Errorf("second nudge went to pid %d, want the restarted 99", fb.jiggled[1].PID)
	}

	fb.setTargets(nil)
	before := len(fb.jiggled)
	if err := l.JiggleTarget(core.Target{}, core.Point{}); err != nil {
		t.Fatal(err)
	}
	if len(fb.jiggled) != before {
		t.Error("nudged an app that is no longer running")
	}
	if status != "Waiting for Citrix Viewer" {
		t.Errorf("status = %q", status)
	}
}

func TestExactAppNameBeatsASubstringMatch(t *testing.T) {
	fb := &fakeBackend{targets: []core.Target{
		win(1, "Xcode", 2000, 1400),
		win(2, "Code", 600, 400),
		win(3, "Citrix Viewer", 1600, 900),
	}}

	got, err := resolveRef(fb, targetRef{App: "code"})
	if err != nil || got.PID != 2 {
		t.Errorf("\"code\" resolved to %+v, %v; want the app named Code, not the bigger Xcode", got, err)
	}
	got, err = resolveRef(fb, targetRef{App: "citrix"})
	if err != nil || got.PID != 3 {
		t.Errorf("\"citrix\" resolved to %+v, %v; want the substring fallback", got, err)
	}
	if _, err := resolveRef(fb, targetRef{App: "nothing like it"}); err == nil {
		t.Error("an unknown app should not resolve")
	}
}

func TestLargestWindowOfAnAppWins(t *testing.T) {
	fb := &fakeBackend{targets: []core.Target{win(5, "Citrix Viewer", 120, 120), win(5, "Citrix Viewer", 1800, 1000), win(6, "Safari", 4000, 4000)}}
	got, err := resolveRef(fb, targetRef{App: "Citrix Viewer"})
	if err != nil || got.Bounds.MaxX-got.Bounds.MinX != 1800 {
		t.Errorf("got %+v, %v; want the 1800-wide session window", got, err)
	}
}

func TestSummary(t *testing.T) {
	now := time.Date(2026, 11, 27, 9, 5, 7, 0, time.UTC)
	cases := []struct {
		done                     int
		missing, skipped, failed []string
		want                     string
	}{
		{1, nil, nil, nil, "Nudged 09:05:07 (1 app)"},
		{3, nil, nil, nil, "Nudged 09:05:07 (3 apps)"},
		{0, []string{"Slack"}, nil, nil, "Waiting for Slack"},
		{0, []string{"A", "B"}, nil, nil, "Waiting for A, B"},
		{0, nil, []string{"A (you were busy)"}, nil, "Skipped A (you were busy)"},
		{1, nil, []string{"B (you were busy)"}, nil, "Nudged 09:05:07 (1 app) · skipped B (you were busy)"},
		{2, []string{"A"}, nil, []string{"B: boom"}, "Nudged 09:05:07 (2 apps) · waiting for A · failed: B: boom"},
		{0, nil, nil, []string{"B: boom"}, "Failed: B: boom"},
		{0, nil, nil, nil, ""},
	}
	for _, c := range cases {
		if got := summary(c.done, c.missing, c.skipped, c.failed, now); got != c.want {
			t.Errorf("summary(%d,%v,%v,%v) = %q, want %q", c.done, c.missing, c.skipped, c.failed, got, c.want)
		}
	}
}

func TestASkippedNudgeIsNeverReportedAsANudge(t *testing.T) {
	fb := &fakeBackend{
		targets:   []core.Target{win(1, "Citrix Viewer", 1600, 900)},
		jiggleErr: &platform.Skipped{Reason: "you were typing"},
	}
	var status string
	l := &liveBackend{Backend: fb, base: fb, refs: []targetRef{{App: "Citrix Viewer"}}, status: func(s string) { status = s }}

	if err := l.JiggleTarget(core.Target{}, core.Point{}); err != nil {
		t.Fatalf("a skip is not an error, got %v", err)
	}
	if status != "Skipped Citrix Viewer (you were typing)" {
		t.Errorf("status = %q", status)
	}
	if strings.Contains(status, "Nudged") {
		t.Error("a skipped round must not claim to have nudged")
	}
}

func TestAFailedNudgeIsReportedAndReturned(t *testing.T) {
	boom := errors.New("could not bring the target forward")
	fb := &fakeBackend{targets: []core.Target{win(1, "A", 800, 600)}, jiggleErr: boom}
	var status string
	l := &liveBackend{Backend: fb, base: fb, refs: []targetRef{{App: "A"}}, status: func(s string) { status = s }}

	if err := l.JiggleTarget(core.Target{}, core.Point{}); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the failure", err)
	}
	if status != "Failed: A: could not bring the target forward" {
		t.Errorf("status = %q", status)
	}
}

func TestNudgeNowWithAnAppReportsTheRound(t *testing.T) {
	fb := &fakeBackend{targets: []core.Target{win(9, "Safari", 900, 700)}}
	s := &session{base: fb}
	var mu sync.Mutex
	var status string
	s.NudgeNow(config{Interval: time.Minute, TargetApps: []string{"Safari"}, Tolerant: true}, func(m string) {
		mu.Lock()
		status = m
		mu.Unlock()
	})
	waitFor(t, "the nudge", func() bool { return fb.jiggledCount() == 1 })
	waitFor(t, "the status", func() bool { mu.Lock(); defer mu.Unlock(); return strings.HasPrefix(status, "Nudged ") })
}

func TestNudgeNowWithNoAppMovesThePointer(t *testing.T) {
	fb := &fakeBackend{}
	s := &session{base: fb}
	var mu sync.Mutex
	var status string
	s.NudgeNow(config{Interval: time.Minute, HIDFocus: true, Tolerant: true}, func(m string) {
		mu.Lock()
		status = m
		mu.Unlock()
	})
	waitFor(t, "a global nudge", func() bool { return fb.globalCount() == 1 })
	waitFor(t, "the status", func() bool { mu.Lock(); defer mu.Unlock(); return strings.HasPrefix(status, "Nudged ") })
}

func TestSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "settings.json")
	if _, ok := loadSettings(path); ok {
		t.Fatal("missing file reported as loaded")
	}
	cfg := config{Interval: 90 * time.Second, Key: "shift", TargetApps: []string{"Citrix Viewer", "Microsoft Teams"}, DisplaySleep: true}
	if err := storeSettings(path, cfg); err != nil {
		t.Fatal(err)
	}
	s, ok := loadSettings(path)
	want := savedSettings{IntervalSeconds: 90, Key: "shift", TargetApps: []string{"Citrix Viewer", "Microsoft Teams"}, DisplaySleep: true}
	if !ok || !reflect.DeepEqual(s, want) {
		t.Errorf("round trip: got %+v ok=%v, want %+v", s, ok, want)
	}
}

func TestCorruptSettingsAreIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadSettings(path); ok {
		t.Error("corrupt settings must not be applied")
	}
}

func TestSavedAppsAreRestoredAndAnEarlierSingleAppStillLoads(t *testing.T) {
	base := config{Interval: time.Minute, Key: "ctrl"}

	got := applySaved(base, savedSettings{IntervalSeconds: 300, Key: "f16", TargetApps: []string{"A", "B"}}, nil)
	if got.Interval != 5*time.Minute || got.Key != "f16" || !reflect.DeepEqual(got.TargetApps, []string{"A", "B"}) {
		t.Errorf("saved settings not applied: %+v", got)
	}

	old := applySaved(base, savedSettings{TargetApp: "Citrix Viewer"}, nil)
	if !reflect.DeepEqual(old.TargetApps, []string{"Citrix Viewer"}) {
		t.Errorf("single app from an earlier version lost: %+v", old.TargetApps)
	}
}

func TestExplicitFlagsBeatSavedSettings(t *testing.T) {
	saved := savedSettings{IntervalSeconds: 300, Key: "f16", TargetApps: []string{"Citrix Viewer"}}
	base := config{Interval: time.Minute, Key: "ctrl", TargetApps: []string{"Slack"}}

	got := applySaved(base, saved, map[string]bool{"interval": true, "target-app": true})
	if got.Interval != time.Minute {
		t.Errorf("explicit -interval lost: %v", got.Interval)
	}
	if !reflect.DeepEqual(got.TargetApps, []string{"Slack"}) {
		t.Errorf("explicit -target-app lost: %v", got.TargetApps)
	}
	if got.Key != "f16" {
		t.Errorf("an unspecified key should come from saved: %q", got.Key)
	}

	got = applySaved(base, saved, map[string]bool{"target-pid": true})
	if !reflect.DeepEqual(got.TargetApps, []string{"Slack"}) {
		t.Errorf("-target-pid should keep saved apps out: %v", got.TargetApps)
	}
}

func TestSavedAppsDoNotAliasTheSavedStruct(t *testing.T) {
	saved := savedSettings{TargetApps: []string{"A"}}
	got := applySaved(config{}, saved, nil)
	got.TargetApps[0] = "changed"
	if saved.TargetApps[0] != "A" {
		t.Error("applySaved handed out the saved slice itself")
	}
}

func TestTargetAppFlagTakesSeveralApps(t *testing.T) {
	var apps stringList
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.Var(&apps, "target-app", "")
	if err := fs.Parse([]string{"-target-app", "Citrix Viewer", "-target-app", "Teams, Slack ,", "-target-app", ""}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"Citrix Viewer", "Teams", "Slack"}; !reflect.DeepEqual([]string(apps), want) {
		t.Errorf("apps = %v, want %v", []string(apps), want)
	}
}

func TestSecondLaunchAsksFirstToShow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.sock")
	shown := make(chan struct{}, 1)

	release, already, err := acquireSingleton(path, func() { shown <- struct{}{} })
	if err != nil || already {
		t.Fatalf("first launch: already=%v err=%v", already, err)
	}
	defer release()

	release2, already2, err := acquireSingleton(path, func() { t.Error("a second copy must not take over") })
	if err != nil || !already2 {
		t.Fatalf("second launch: already=%v err=%v", already2, err)
	}
	release2()

	select {
	case <-shown:
	case <-time.After(2 * time.Second):
		t.Fatal("the running copy was never asked to show its icon")
	}
}

func TestStaleSocketIsReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.sock")
	if err := os.WriteFile(path, nil, 0o600); err != nil { // leftover from a crash
		t.Fatal(err)
	}
	release, already, err := acquireSingleton(path, func() {})
	if err != nil || already {
		t.Fatalf("stale socket blocked startup: already=%v err=%v", already, err)
	}
	release()
}
