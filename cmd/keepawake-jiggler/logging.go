package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// maxLogSize is how big the log may be at startup before it is moved aside to
// <name>.1, which keeps the newest ~1 MB and the one before it.
const maxLogSize = 1 << 20

// diagLog fans diagnostic lines out to its sinks, each with a timestamp.
type diagLog struct {
	mu    sync.Mutex
	sinks []io.Writer
}

var diag diagLog

// logf records one diagnostic line. It is safe to call from any goroutine and
// does nothing until a sink has been added.
func logf(format string, args ...any) { diag.printf(format, args...) }

func (d *diagLog) addSink(w io.Writer) {
	d.mu.Lock()
	d.sinks = append(d.sinks, w)
	d.mu.Unlock()
}

func (d *diagLog) printf(format string, args ...any) {
	line := time.Now().Format("2006-01-02 15:04:05.000") + " " + fmt.Sprintf(format, args...) + "\n"
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, w := range d.sinks {
		_, _ = io.WriteString(w, line)
	}
}

// logFilePath is ~/Library/Logs/keepawake-jiggler.log on macOS, which is where
// the Console app looks.
func logFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "keepawake-jiggler.log")
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Logs", "keepawake-jiggler.log")
	}
	return filepath.Join(home, ".keepawake-jiggler.log")
}

// openLogFile opens path for appending, first moving an oversized log aside.
func openLogFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxLogSize {
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
}
