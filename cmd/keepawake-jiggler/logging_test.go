package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func TestLogLinesCarryATimestampAndReachEverySink(t *testing.T) {
	var a, b bytes.Buffer
	var d diagLog
	d.addSink(&a)
	d.addSink(&b)

	d.printf("Citrix Viewer: %s after %d ms", "nudged", 250)

	re := regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3} Citrix Viewer: nudged after 250 ms\n$`)
	for name, got := range map[string]string{"a": a.String(), "b": b.String()} {
		if !re.MatchString(got) {
			t.Errorf("sink %s got %q", name, got)
		}
	}
}

func TestLoggingWithNoSinkIsHarmless(t *testing.T) {
	var d diagLog
	d.printf("nobody is listening")
}

func TestLoggingFromManyGoroutines(t *testing.T) {
	var buf bytes.Buffer
	var d diagLog
	d.addSink(&buf)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); d.printf("line") }()
	}
	wg.Wait()
	if n := strings.Count(buf.String(), "\n"); n != 50 {
		t.Errorf("got %d lines, want 50", n)
	}
}

func TestOpenLogFileAppendsAndCreatesTheFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Logs", "k.log")
	for _, text := range []string{"first\n", "second\n"} {
		f, err := openLogFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(text)
		_ = f.Close()
	}
	got, _ := os.ReadFile(path)
	if string(got) != "first\nsecond\n" {
		t.Errorf("log = %q", got)
	}
}

func TestOversizedLogIsMovedAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.log")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), maxLogSize+1), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := openLogFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("fresh\n")
	_ = f.Close()

	if got, _ := os.ReadFile(path); string(got) != "fresh\n" {
		t.Errorf("new log = %q, want only the fresh line", got)
	}
	if fi, err := os.Stat(path + ".1"); err != nil || fi.Size() != maxLogSize+1 {
		t.Errorf("old log not kept as .1: %v %v", fi, err)
	}
}
