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
	"os/signal"
	"runtime"
	"syscall"
	"unsafe"

	"keepawake-jiggler/internal/core"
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

	path, _ := settingsPath()
	save := func(c config) {
		if path != "" {
			_ = storeSettings(path, c)
		}
	}
	trusted := func() bool { return C.mb_is_trusted() != 0 }

	ctl := newController(cocoaTray{}, &session{base: backend}, cfg, hidden, save, trusted)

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
	C.mb_request_accessibility() // shows the system prompt only if not yet granted

	ctl.start()
	C.mb_loop()
	return nil
}
