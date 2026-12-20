package overlay

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
void od_overlay_init(const char *svg);
unsigned od_ink_window(void);
void od_ink_set(const char *shapes);
void od_hud(int what, double x, double y, const char *text);
void od_task(const char *text);
*/
import "C"

import (
	_ "embed"
	"fmt"
	"strings"
	"unsafe"
)

// New opens the overlay windows. The app's run loop must be running (tray.Run).
func New() *Overlay {
	cs := C.CString(markSVG)
	defer C.free(unsafe.Pointer(cs))
	C.od_overlay_init(cs)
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
	hudThinking
	hudListening
	hudHeard
	hudStats
)

// markSVG is the Mainplane mark (pkg/web/favicon.svg of the mainplane repo).
//
//go:embed mark.svg
var markSVG string

func hud(what int, x, y float64, text string) {
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	C.od_hud(C.int(what), C.double(x), C.double(y), cs)
}

// Intent shows where the pointer is about to act.
func (o *Overlay) Intent(x, y float64) { hud(hudIntent, x, y, "") }

// Say shows a caption to the user, centered under x,y, or at the bottom
// center when x is negative.
func (o *Overlay) Say(x, y float64, text string) { hud(hudSay, x, y, text) }

// Listening shows whether speech is on.
func (o *Overlay) Listening(on bool) { hud(hudListening, map[bool]float64{true: 1}[on], 0, "") }

// Heard shows the utterance being heard, live.
func (o *Overlay) Heard(text string, final bool) {
	hud(hudHeard, map[bool]float64{true: 1}[final], 0, text)
}

// Stats shows the session's cost and the last request's latency over the mark.
func (o *Overlay) Stats(usd, ms float64) {
	hud(hudStats, 0, 0, fmt.Sprintf("$%.2f   %.0f ms", usd, ms))
}

var taskStop func()

// Task shows the task with a stop button that calls stop; "" hides it.
func (o *Overlay) Task(text string, stop func()) {
	taskStop = stop
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	C.od_task(cs)
}

//export odTaskStop
func odTaskStop() {
	if taskStop != nil {
		go taskStop()
	}
}

var markClick func(menu bool)

// OnMark calls f when the user clicks the Mainplane mark; menu is true for a
// right-click or ctrl+click.
func (o *Overlay) OnMark(f func(menu bool)) { markClick = f }

//export odMarkClick
func odMarkClick(menu C.int) {
	if markClick != nil {
		go markClick(menu != 0)
	}
}

// Thinking shows or hides the ring drawn while a reply streams.
func (o *Overlay) Thinking(on bool) { hud(hudThinking, map[bool]float64{true: 1}[on], 0, "") }
