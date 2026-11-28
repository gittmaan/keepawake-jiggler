//go:build darwin

package main

/*
#cgo darwin CFLAGS: -x objective-c -fobjc-arc
#cgo darwin LDFLAGS: -framework Cocoa -framework ApplicationServices
#include <stdlib.h>
#include "menubar_darwin.h"
*/
import "C"

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"keepawake-jiggler/internal/core"
	"keepawake-jiggler/internal/platform"
)

func init() {
	// Cocoa must run on the process's main thread. Locking in init is what
	// guarantees the main goroutine stays on it.
	runtime.LockOSThread()
}

// menuHandler receives menu clicks from the Cocoa side.
var menuHandler func(id string)

//export goMenuClicked
func goMenuClicked(ident *C.char) {
	if h := menuHandler; h != nil {
		h(C.GoString(ident))
	}
}

// cocoaTray is the NSStatusItem behind the tray interface.
type cocoaTray struct{}

func (cocoaTray) SetTitle(id, title string) {
	cid, ctitle := C.CString(id), C.CString(title)
	defer C.free(unsafe.Pointer(cid))
	defer C.free(unsafe.Pointer(ctitle))
	C.mb_set_title(cid, ctitle)
}

func (cocoaTray) SetChecked(id string, on bool) {
	cid := C.CString(id)
	defer C.free(unsafe.Pointer(cid))
	C.mb_set_checked(cid, boolInt(on))
}

func (cocoaTray) SetApps(names, selected []string) {
	cn, cs := C.CString(strings.Join(names, "\n")), C.CString(strings.Join(selected, "\n"))
	defer C.free(unsafe.Pointer(cn))
	defer C.free(unsafe.Pointer(cs))
	C.mb_set_apps(cn, cs)
}

func (cocoaTray) PromptInterval(current string) (string, bool) {
	cc := C.CString(current)
	defer C.free(unsafe.Pointer(cc))
	res := C.mb_prompt_interval(cc)
	if res == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(res))
	return C.GoString(res), true
}

func (cocoaTray) Alert(title, message string) {
	ct, cm := C.CString(title), C.CString(message)
	defer C.free(unsafe.Pointer(ct))
	defer C.free(unsafe.Pointer(cm))
	C.mb_alert(ct, cm)
}

func (cocoaTray) SetVisible(visible bool) { C.mb_set_visible(boolInt(visible)) }
func (cocoaTray) SetDimmed(dimmed bool)   { C.mb_set_dimmed(boolInt(dimmed)) }
func (cocoaTray) Stop()                   { C.mb_stop() }

func boolInt(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

// runMenuBar runs the keep-awake session behind a menu bar item and blocks
// until Quit is chosen.
func runMenuBar(cfg config, backend core.Backend, hidden bool) error {
	cfg.Jiggle = true
	cfg.Tolerant = true
	// Chosen apps are kept alive with real input: a per-process nudge never
	// reaches a remote session such as Citrix.
	cfg.HIDFocus = true

	path, _ := settingsPath()
	save := func(c config) {
		if path != "" {
			_ = storeSettings(path, c)
		}
	}
	trusted := func() bool { return C.mb_is_trusted() != 0 }

	ctl := newController(cocoaTray{}, &session{base: backend}, cfg, hidden, save, trusted, platform.RunningApps)
	ctl.openLog = func() {
		if err := exec.Command("/usr/bin/open", logFilePath()).Start(); err != nil {
			logf("could not open the log: %v", err)
		}
	}
	ctl.openAccessibility = func() {
		const pane = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
		if err := exec.Command("/usr/bin/open", pane).Start(); err != nil {
			logf("could not open the Accessibility settings: %v", err)
		}
	}

	release, already, err := acquireSingleton(socketPath(), func() { ctl.Handle(idShow) })
	if err != nil {
		return err
	}
	if already {
		fmt.Fprintln(os.Stderr, "keepawake-jiggler is already running; asked it to show its icon")
		return nil
	}
	defer release()

	save(cfg) // remember flags given on this launch

	// SIGTERM (launchctl, pkill) quits the same way the menu does.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigs
		ctl.Handle(idQuit)
	}()

	menuHandler = ctl.Handle
	tip := C.CString("keepawake-jiggler")
	defer C.free(unsafe.Pointer(tip))
	C.mb_init(tip, boolInt(!hidden))
	granted := C.mb_request_accessibility() != 0 // shows the system prompt only if not yet granted
	exe, _ := os.Executable()
	logf("accessibility granted for %s: %v", exe, granted)
	if !granted {
		logf("NOT granted: macOS drops every nudge and refuses to bring apps forward until it is. " +
			"System Settings > Privacy & Security > Accessibility, switch keepawake-jiggler on, then quit and reopen it.")
	}

	ctl.start()
	C.mb_loop()
	return nil
}
