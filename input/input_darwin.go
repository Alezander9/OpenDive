// Package input posts mouse and keyboard events and watches the user's own.
package input

/*
#cgo LDFLAGS: -framework ApplicationServices
#include <stdint.h>
#include <stdlib.h>
typedef unsigned short UniChar;
void od_mouse(int type, double x, double y, int button, int clicks, uint64_t flags);
void od_scroll(int dy, int dx, uint64_t flags);
void od_key(int code, int down, uint64_t flags);
void od_char(UniChar c, uint64_t flags);
void od_size(double *w, double *h);
void od_watch(void);
int od_window(const char *app, int what, double x, double y, double w, double h);
*/
import "C"

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"
)

// CGEventType values: [button] is down, up, dragged.
var (
	buttons = [3][3]C.int{{1, 2, 6}, {3, 4, 7}, {25, 26, 27}}
	moved   = C.int(5)
)

// keys are macOS virtual key codes (US layout) by name.
var keys = map[string]int{
	"a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11, "q": 12, "w": 13, "e": 14,
	"r": 15, "y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "=": 24, "9": 25, "7": 26, "-": 27,
	"8": 28, "0": 29, "]": 30, "o": 31, "u": 32, "[": 33, "i": 34, "p": 35, "return": 36, "enter": 36, "l": 37, "j": 38,
	"'": 39, "k": 40, ";": 41, "\\": 42, ",": 43, "/": 44, "n": 45, "m": 46, ".": 47, "tab": 48, "space": 49, "`": 50,
	"delete": 51, "backspace": 51, "esc": 53, "escape": 53, "cmd": 55, "shift": 56, "capslock": 57, "alt": 58, "option": 58,
	"opt": 58, "ctrl": 59, "control": 59, "fn": 63, "f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98,
	"f8": 100, "f9": 101, "f10": 109, "f11": 103, "f12": 111, "home": 115, "pageup": 116, "forwarddelete": 117, "end": 119,
	"pagedown": 121, "left": 123, "right": 124, "down": 125, "up": 126,
}

// mods are the event flags each modifier key sets.
var mods = map[int]uint64{55: 1 << 20, 56: 1 << 17, 58: 1 << 19, 59: 1 << 18, 63: 1 << 23}

// state is what we hold: the pointer, buttons down, modifier keys down.
var state struct {
	sync.Mutex
	x, y  float64
	down  []int    // buttons
	keys  []string // keys held with Key(name, true)
	flags uint64
}

// Size is the main display in points.
func Size() (w, h float64) {
	var cw, ch C.double
	C.od_size(&cw, &ch)
	return float64(cw), float64(ch)
}

// Pos is where we last put the pointer.
func Pos() (x, y float64) {
	state.Lock()
	defer state.Unlock()
	return state.x, state.y
}

// Move puts the pointer at x,y (points), dragging any held button.
func Move(x, y float64) {
	state.Lock()
	defer state.Unlock()
	state.x, state.y = x, y
	t, b := moved, 0
	if len(state.down) > 0 {
		b = state.down[0]
		t = buttons[b][2]
	}
	C.od_mouse(t, C.double(x), C.double(y), C.int(b), 0, C.uint64_t(state.flags))
}

// Button presses (down) or releases button b (0 left, 1 right, 2 middle) at
// the pointer; clicks is the click count (2 for the second of a double click).
func Button(b int, down bool, clicks int) {
	x, y := Pos()
	if down {
		OnButton(x, y, true)
	} else {
		defer OnButton(x, y, false)
	}
	state.Lock()
	defer state.Unlock()
	i := 1
	if down {
		i = 0
		state.down = append(state.down, b)
	} else {
		state.down = slices.DeleteFunc(state.down, func(x int) bool { return x == b })
	}
	C.od_mouse(buttons[b][i], C.double(state.x), C.double(state.y), C.int(b), C.int(clicks), C.uint64_t(state.flags))
}

// Scroll scrolls by dy, dx pixels at the pointer.
func Scroll(dy, dx int) {
	state.Lock()
	defer state.Unlock()
	C.od_scroll(C.int(dy), C.int(dx), C.uint64_t(state.flags))
}

// Key presses or releases a key by name; a held modifier applies to every
// later event until it is released.
func Key(name string, down bool) error {
	name = strings.ToLower(name)
	code, ok := keys[name]
	if !ok {
		return fmt.Errorf("unknown key %q", name)
	}
	state.Lock()
	defer state.Unlock()
	if down {
		state.flags |= mods[code]
		state.keys = append(state.keys, name)
	} else {
		state.flags &^= mods[code]
		state.keys = slices.DeleteFunc(state.keys, func(x string) bool { return x == name })
	}
	C.od_key(C.int(code), C.int(map[bool]int{true: 1}[down]), C.uint64_t(state.flags))
	return nil
}

// Type types text as literal characters, whatever the keyboard layout.
func Type(text string) {
	state.Lock()
	defer state.Unlock()
	for _, c := range utf16.Encode([]rune(text)) {
		C.od_char(C.UniChar(c), C.uint64_t(state.flags))
	}
}

// Held names what is held down, for the model's next tick.
func Held() []string {
	state.Lock()
	defer state.Unlock()
	var s []string
	for _, b := range state.down {
		s = append(s, []string{"mouse", "right mouse", "middle mouse"}[b])
	}
	return append(s, state.keys...)
}

// Open opens or switches to an app by name.
func Open(app string) error { return exec.Command("open", "-a", app).Run() }

// Window moves, resizes, minimizes or focuses the main window of the
// frontmost app whose name contains app, by Accessibility. n is X,Y for move
// (X,Y,W,H to resize too) and W,H for resize, in points.
func Window(act, app string, n []float64) error {
	what, ok := map[string]int{"move": 0, "resize": 1, "min": 3, "focus": 4}[act]
	want := map[string][]int{"move": {2, 4}, "resize": {2}}[act]
	if !ok || want != nil && !slices.Contains(want, len(n)) || want == nil && len(n) > 0 {
		return fmt.Errorf("want window move APP X,Y[,W,H], resize APP W,H, min APP or focus APP")
	}
	if len(n) == 4 {
		what = 2
	}
	n = append(n, 0, 0, 0, 0)
	cs := C.CString(app)
	defer C.free(unsafe.Pointer(cs))
	switch err := C.od_window(cs, C.int(what), C.double(n[0]), C.double(n[1]), C.double(n[2]), C.double(n[3])); err {
	case 0:
		return nil
	case -1:
		return fmt.Errorf("no app %q has a window", app)
	default:
		return fmt.Errorf("accessibility error %d", err)
	}
}

// ReleaseAll lets go of every held button and key.
func ReleaseAll() {
	state.Lock()
	down, ks := state.down, state.keys
	state.Unlock()
	for _, b := range down {
		Button(b, false, 1)
	}
	for _, k := range ks {
		Key(k, false)
	}
}

var onUser func(kind string)

// OnButton, set before the first Button, is called before each press of ours
// and after each release.
var OnButton func(x, y float64, down bool)

// Watch calls f, from its own thread, for each mouse or key event the user
// makes; our own events are not reported. kind is click, move, key, escape or scroll.
func Watch(f func(kind string)) {
	onUser = f
	C.od_watch()
}

//export odUser
func odUser(t C.int) {
	switch t {
	case -1:
		panic("input: no event tap; grant Accessibility to the app that runs opendive")
	case 1, 3, 25:
		onUser("click")
	case 5, 6:
		onUser("move")
	case 10:
		onUser("key")
	case 22:
		onUser("scroll")
	case 53:
		onUser("escape")
	}
}
