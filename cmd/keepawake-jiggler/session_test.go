package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"keepawake-jiggler/internal/core"
)

type fakeBackend struct {
	mu        sync.Mutex
	targets   []core.Target
	active    int
	maxActive int
	acquires  int
	jiggled   []core.Target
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
func (f *fakeBackend) JiggleGlobal(core.Point) error { return nil }
func (f *fakeBackend) JiggleTarget(t core.Target, _ core.Point) error {
	f.mu.Lock()
	f.jiggled = append(f.jiggled, t)
	f.mu.Unlock()
	return nil
}
func (f *fakeBackend) ListTargets() ([]core.Target, error) { return f.targets, nil }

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

func TestSessionStopReleasesAndLateStatusIsDropped(t *testing.T) {
	fb := &fakeBackend{}
	s := &session{base: fb}
	var mu sync.Mutex
	var lines []string
	s.Start(config{Interval: time.Minute, TargetApp: "Nothing", Tolerant: true}, func(m string) {
		mu.Lock()
		lines = append(lines, m)
		mu.Unlock()
	})
	time.Sleep(50 * time.Millisecond)
	s.Stop()
	s.Shutdown()

	fb.mu.Lock()
	active := fb.active
	fb.mu.Unlock()
	if active != 0 {
		t.Errorf("assertion still held after stop: %d", active)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "Waiting for Nothing") {
		t.Errorf("want a waiting status first, got %v", lines)
	}
	for _, l := range lines {
		if strings.HasPrefix(l, "Stopped") {
			t.Errorf("a normal stop reported as failure: %q", l)
		}
	}
}

func TestRunSessionTargetNotFound(t *testing.T) {
	fb := &fakeBackend{}
	err := runSession(context.Background(), fb, config{Interval: time.Minute, TargetApp: "Missing"}, nil)
	if err == nil || !strings.Contains(err.Error(), "Missing") {
		t.Errorf("command-line mode must fail loudly for an unknown target, got %v", err)
	}
}

func TestRunSessionRejectsBadInterval(t *testing.T) {
	err := runSession(context.Background(), &fakeBackend{}, config{}, nil)
	if err == nil {
		t.Error("zero interval should be rejected")
	}
}

func TestLiveBackendPicksLargestWindowFresh(t *testing.T) {
	fb := &fakeBackend{targets: []core.Target{
		{PID: 7, App: "Citrix Viewer", Bounds: core.Rect{MaxX: 100, MaxY: 100}},
		{PID: 8, App: "Citrix Viewer", Bounds: core.Rect{MaxX: 1600, MaxY: 900}},
		{PID: 9, App: "Safari", Bounds: core.Rect{MaxX: 2000, MaxY: 2000}},
	}}
	var status string
	l := &liveBackend{Backend: fb, base: fb, app: "citrix viewer", status: func(s string) { status = s }}

	if err := l.JiggleTarget(core.Target{PID: 1}, core.Point{}); err != nil {
		t.Fatal(err)
	}
	if len(fb.jiggled) != 1 || fb.jiggled[0].PID != 8 {
		t.Fatalf("want the largest Citrix window (pid 8), got %+v", fb.jiggled)
	}
	if !strings.HasPrefix(status, "Last check ") {
		t.Errorf("status = %q", status)
	}

	// Citrix quits: nothing is nudged and the status says it is being awaited.
	fb.targets = fb.targets[2:]
	fb.jiggled = nil
	if err := l.JiggleTarget(core.Target{PID: 8}, core.Point{}); err != nil {
		t.Fatal(err)
	}
	if len(fb.jiggled) != 0 {
		t.Error("nudged a window that no longer exists")
	}
	if status != "Waiting for citrix viewer" {
		t.Errorf("status = %q", status)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "settings.json")
	if _, ok := loadSettings(path); ok {
		t.Fatal("missing file reported as loaded")
	}
	cfg := config{Interval: 2 * time.Minute, Key: "shift", TargetApp: "Citrix Viewer", HIDFocus: true, DisplaySleep: true}
	if err := storeSettings(path, cfg); err != nil {
		t.Fatal(err)
	}
	s, ok := loadSettings(path)
	if !ok || s.IntervalSeconds != 120 || s.Key != "shift" || s.TargetApp != "Citrix Viewer" || !s.HIDFocus || !s.DisplaySleep {
		t.Errorf("round trip lost data: %+v ok=%v", s, ok)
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

func TestExplicitFlagsBeatSavedSettings(t *testing.T) {
	saved := savedSettings{IntervalSeconds: 300, Key: "f16", TargetApp: "Citrix Viewer", HIDFocus: true}
	base := config{Interval: time.Minute, Key: "ctrl"}

	got := applySaved(base, saved, map[string]bool{})
	if got.Interval != 5*time.Minute || got.Key != "f16" || got.TargetApp != "Citrix Viewer" || !got.HIDFocus {
		t.Errorf("saved settings not applied: %+v", got)
	}

	got = applySaved(base, saved, map[string]bool{"interval": true, "target-pid": true, "hid-focus": true})
	if got.Interval != time.Minute {
		t.Errorf("explicit -interval lost: %v", got.Interval)
	}
	if got.TargetApp != "" {
		t.Errorf("explicit -target-pid should keep a saved app name out: %q", got.TargetApp)
	}
	if got.HIDFocus {
		t.Error("explicit -hid-focus=false should beat the saved true")
	}
	if got.Key != "f16" {
		t.Errorf("unspecified key should come from saved: %q", got.Key)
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
