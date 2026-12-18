package overlay

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
void od_overlay_init(void);
unsigned od_ink_window(void);
void od_ink_set(const char *shapes);
void od_hud(int what, double x, double y, const char *text);
*/
import "C"

import (
	"fmt"
	"strings"
	"unsafe"
)

// New opens the overlay windows. The app's run loop must be running (tray.Run).
func New() *Overlay {
	C.od_overlay_init()
	return &Overlay{}
}

// InkWindow is the window of the drawings, the one window of ours the capture keeps.
func (o *Overlay) InkWindow() uint32 { return uint32(C.od_ink_window()) }

// show hands every shape to the view, one record each, fields split by 0x1f:
// kind, numbers, angles, color, fill, width, label style, text, drawn at (Unix s).
func (o *Overlay) show() {
	var b strings.Builder
	nums := func(f []float64) string { return strings.Trim(fmt.Sprint(f), "[]") }
	for _, s := range o.shapes {
		fmt.Fprintf(&b, "%s\x1f%s\x1f%s\x1f%s\x1f%s\x1f%g\x1f%s\x1f%s\x1f%.3f\x1e", s.Kind, nums(s.N), nums(s.Angles),
			nums(s.Color[:]), nums(s.Fill[:]), s.Width, s.Style.Text, s.Text, float64(s.At.UnixMilli())/1000)
	}
	cs := C.CString(b.String())
	defer C.free(unsafe.Pointer(cs))
	C.od_ink_set(cs)
}

const (
	hudIntent = iota
	hudSay
	hudStatus
	hudThinking
)

func hud(what int, x, y float64, text string) {
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	C.od_hud(C.int(what), C.double(x), C.double(y), cs)
}

// Intent shows where the pointer is about to act.
func (o *Overlay) Intent(x, y float64) { hud(hudIntent, x, y, "") }

// Say shows a caption to the user.
func (o *Overlay) Say(text string) { hud(hudSay, 0, 0, text) }

// Status shows the task label.
func (o *Overlay) Status(text string) { hud(hudStatus, 0, 0, text) }

// Thinking shows or hides the ring drawn while a reply streams.
func (o *Overlay) Thinking(on bool) { hud(hudThinking, map[bool]float64{true: 1}[on], 0, "") }
