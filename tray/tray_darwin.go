// Package tray is the menu-bar icon, its menu, the global hotkeys, and the
// small window where the user types an instruction. It owns the app's main
// thread.
package tray

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework Carbon
#include <stdlib.h>
void od_tray_run(void);
void od_tray_state(const char *s);
*/
import "C"

import (
	"runtime"
	"unsafe"
)

func init() { runtime.LockOSThread() } // AppKit runs on the main thread

// Menu is what the user can do from the tray and the hotkeys:
// ctrl+opt+space toggles listening, ctrl+opt+return opens the typing window.
type Menu struct {
	Type   func(text string)
	Listen func(on bool)
	Clear  func()
	Quit   func()
}

var menu Menu

// Run shows the tray, runs main in a goroutine and the app on this thread. It
// does not return.
func Run(m Menu, main func()) {
	menu = m
	go main()
	C.od_tray_run()
}

// State shows a short state in the menu bar: listening, acting, paused.
func State(s string) {
	cs := C.CString(s)
	defer C.free(unsafe.Pointer(cs))
	C.od_tray_state(cs)
}

//export odTyped
func odTyped(c *C.char) { menu.Type(C.GoString(c)) }

//export odListen
func odListen(on C.int) { menu.Listen(on != 0) }

//export odClear
func odClear() { menu.Clear() }

//export odQuit
func odQuit() { menu.Quit() }
