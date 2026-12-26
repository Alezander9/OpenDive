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
void od_pill(void *win, void *stop);
void od_pass_click(double x, double y, int down);
*/
import "C"

import (
	_ "embed"
	"fmt"
	"strings"
	"unsafe"

	"github.com/Alezander9/OpenDive/input"
)

// New opens the overlay windows. The app's run loop must be running (tray.Run).
func New() *Overlay {
	cs := C.CString(MarkSVG)
	defer C.free(unsafe.Pointer(cs))
	C.od_overlay_init(cs)
	input.OnButton = func(x, y float64, down bool) {
		C.od_pass_click(C.double(x), C.double(y), C.int(map[bool]int{true: 1}[down]))
	}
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
	hudStatus
	hudHeard
	hudStats
	hudHint
	hudTrouble
	hudWorking
)

// MarkSVG is the Mainplane mark (pkg/web/favicon.svg of the mainplane repo).
//
//go:embed mark.svg
var MarkSVG string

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

// Status is the state shown under the mark when no task runs, such as
// "Listening"; the mark breathes while the mic is live.
func (o *Overlay) Status(text string, live bool) {
	hud(hudStatus, map[bool]float64{true: 1}[live], 0, text)
}

// Working shows "Working" instead of the status.
func (o *Overlay) Working(on bool) { hud(hudWorking, map[bool]float64{true: 1}[on], 0, "") }

// Heard shows the utterance being heard, live.
func (o *Overlay) Heard(text string, final bool) {
	hud(hudHeard, map[bool]float64{true: 1}[final], 0, text)
}

// Stats shows the session's cost and the last request's latency over the mark.
func (o *Overlay) Stats(text string) { hud(hudStats, 0, 0, text) }

// Trouble shows what is wrong, under the mark, until "" hides it.
func (o *Overlay) Trouble(text string) { hud(hudTrouble, 0, 0, text) }

// Hint shows how to start, under the mark; "" hides it.
func (o *Overlay) Hint(text string) { hud(hudHint, 0, 0, text) }

// Pill puts the mark at the left end of the tray's text field, a window, and
// keeps the field's stop button up to date; with nil the mark is alone again.
func Pill(win, stop unsafe.Pointer) { C.od_pill(win, stop) }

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
