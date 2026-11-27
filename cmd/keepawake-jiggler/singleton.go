package main

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// socketPath is where the running menu bar app listens for "show". It sits
// in the home directory because unix socket paths are limited to ~104 bytes.
func socketPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "keepawake-jiggler.sock")
	}
	return filepath.Join(home, ".keepawake-jiggler.sock")
}

// acquireSingleton makes sure only one menu bar app runs. If another copy is
// already listening, it is asked to show its icon (so launching the app a
// second time brings a hidden icon back) and already is true. Otherwise this
// process starts listening and calls onShow for every later "show" request.
func acquireSingleton(path string, onShow func()) (release func(), already bool, err error) {
	if c, derr := net.DialTimeout("unix", path, time.Second); derr == nil {
		_, _ = c.Write([]byte("show\n"))
		_ = c.Close()
		return func() {}, true, nil
	}

	_ = os.Remove(path) // stale socket left by a crashed copy
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, false, err
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
				line, _ := bufio.NewReader(c).ReadString('\n')
				if strings.TrimSpace(line) == "show" {
					onShow()
				}
			}(c)
		}
	}()
	return func() {
		_ = l.Close()
		_ = os.Remove(path)
	}, false, nil
}
