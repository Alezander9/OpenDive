package overlay

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/Alezander9/OpenDive/input"
)

// The overlay is four topmost layered windows on their own UI thread, drawn
// with GDI+ in points (the world transform scales to pixels): ink (the
// model's drawings, click-through, captured), the HUD (click-through, left
// out of capture), the task pill and the mark's click target (both take
// clicks, left out of capture). The HUD lies over the other two and draws the
// mark; clicks fall through it to them.

// MarkPNG is the Mainplane mark.
//
//go:embed mark.png
var MarkPNG []byte

var (
	user32                 = syscall.NewLazyDLL("user32.dll")
	gdi32                  = syscall.NewLazyDLL("gdi32.dll")
	gdiplus                = syscall.NewLazyDLL("gdiplus.dll")
	pRegisterClass         = user32.NewProc("RegisterClassExW")
	pCreateWindow          = user32.NewProc("CreateWindowExW")
	pDefWindowProc         = user32.NewProc("DefWindowProcW")
	pGetMessage            = user32.NewProc("GetMessageW")
	pDispatchMessage       = user32.NewProc("DispatchMessageW")
	pPostMessage           = user32.NewProc("PostMessageW")
	pSetTimer              = user32.NewProc("SetTimer")
	pShowWindow            = user32.NewProc("ShowWindow")
	pSetWindowPos          = user32.NewProc("SetWindowPos")
	pUpdateLayeredWindow   = user32.NewProc("UpdateLayeredWindow")
	pGetMessageExtraInfo   = user32.NewProc("GetMessageExtraInfo")
	pGetWindowLong         = user32.NewProc("GetWindowLongPtrW")
	pSetWindowLong         = user32.NewProc("SetWindowLongPtrW")
	pSetWindowDisplayAffin = user32.NewProc("SetWindowDisplayAffinity")
	pGetKeyState           = user32.NewProc("GetKeyState")
	pCreateCompatibleDC    = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection      = gdi32.NewProc("CreateDIBSection")
	pSelectObject          = gdi32.NewProc("SelectObject")
	pDeleteObject          = gdi32.NewProc("DeleteObject")
	pDeleteDC              = gdi32.NewProc("DeleteDC")
	gdipProcs              = map[string]*syscall.LazyProc{}
	gdipMu                 sync.Mutex
)

// gp calls a GDI+ flat API function. Floats go as f(x): the first four
// arguments travel in both integer and XMM registers.
func gp(name string, a ...uintptr) uintptr {
	gdipMu.Lock()
	p := gdipProcs[name]
	if p == nil {
		p = gdiplus.NewProc(name)
		gdipProcs[name] = p
	}
	gdipMu.Unlock()
	r, _, _ := p.Call(a...)
	return r
}

func f(x float64) uintptr { return uintptr(math.Float32bits(float32(x))) }

func wstr(s string) uintptr {
	p, _ := syscall.UTF16PtrFromString(s)
	return uintptr(unsafe.Pointer(p))
}

func argb(c Color) uintptr {
	b := func(v float64) uint32 { return uint32(math.Round(max(0, min(1, v)) * 255)) }
	return uintptr(b(c[3])<<24 | b(c[0])<<16 | b(c[1])<<8 | b(c[2]))
}

func gray(w, a float64) Color { return Color{w, w, w, a} }

type rectF struct{ X, Y, W, H float32 }

// canvas is a premultiplied BGRA bitmap for one layered window, with a GDI+
// Graphics on it in points.
type canvas struct {
	hwnd, dc, bits, img, g uintptr
	w, h                   int // pixels
}

func newCanvas(hwnd uintptr, w, h int, s float64) *canvas {
	c := &canvas{hwnd: hwnd, w: w, h: h}
	c.dc, _, _ = pCreateCompatibleDC.Call(0)
	bi := struct {
		size         uint32
		w, h         int32
		planes, bits uint16
		compr, sz    uint32
		xp, yp       int32
		used, imp    uint32
	}{size: 40, w: int32(w), h: -int32(h), planes: 1, bits: 32}
	bmp, _, _ := pCreateDIBSection.Call(c.dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&c.bits)), 0, 0)
	pSelectObject.Call(c.dc, bmp)
	gp("GdipCreateBitmapFromScan0", uintptr(w), uintptr(h), uintptr(w*4), 0xE200B, c.bits, uintptr(unsafe.Pointer(&c.img))) // PARGB
	gp("GdipGetImageGraphicsContext", c.img, uintptr(unsafe.Pointer(&c.g)))
	gp("GdipSetSmoothingMode", c.g, 4)     // anti-alias
	gp("GdipSetTextRenderingHint", c.g, 4) // anti-alias, no ClearType (it needs an opaque background)
	gp("GdipSetPixelOffsetMode", c.g, 4)   // half
	gp("GdipSetInterpolationMode", c.g, 7) // high quality bicubic
	gp("GdipScaleWorldTransform", c.g, f(s), f(s), 0)
	return c
}

// present clears nothing: draw first, then present puts the bitmap on screen at x,y pixels.
func (c *canvas) present(x, y int) {
	gp("GdipFlush", c.g, 1)
	pt := [2]int32{int32(x), int32(y)}
	sz := [2]int32{int32(c.w), int32(c.h)}
	src := [2]int32{}
	blend := uint32(0x01FF0000) // AC_SRC_OVER, 0, 255, AC_SRC_ALPHA
	pUpdateLayeredWindow.Call(c.hwnd, 0, uintptr(unsafe.Pointer(&pt)), uintptr(unsafe.Pointer(&sz)), c.dc, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), 2)
}

func (c *canvas) clear() { gp("GdipGraphicsClear", c.g, 0) }

func (c *canvas) free() {
	gp("GdipDeleteGraphics", c.g)
	gp("GdipDisposeImage", c.img)
	pDeleteDC.Call(c.dc) // the DIB goes with the DC's last selection; small leak acceptable for rare resizes
}

var fonts = map[string]uintptr{}

// font is family at size points, style 0 regular, 1 bold.
func font(family string, size float64, style int) uintptr {
	k := fmt.Sprint(family, size, style)
	if ft, ok := fonts[k]; ok {
		return ft
	}
	var fam, ft uintptr
	if gp("GdipCreateFontFamilyFromName", wstr(family), 0, uintptr(unsafe.Pointer(&fam))) != 0 {
		gp("GdipCreateFontFamilyFromName", wstr("Segoe UI"), 0, uintptr(unsafe.Pointer(&fam)))
	}
	gp("GdipCreateFont", fam, f(size), uintptr(style), 2, uintptr(unsafe.Pointer(&ft))) // UnitPixel: points here
	fonts[k] = ft
	return ft
}

var strFormat uintptr

// measure is the size of t in font ft wrapped at maxW.
func (c *canvas) measure(t string, ft uintptr, maxW float64) (w, h float64) {
	lay, out := rectF{0, 0, float32(maxW), 1e4}, rectF{}
	gp("GdipMeasureString", c.g, wstr(t), ^uintptr(0), ft, uintptr(unsafe.Pointer(&lay)), strFormat, uintptr(unsafe.Pointer(&out)), 0, 0)
	return math.Ceil(float64(out.W)), math.Ceil(float64(out.H))
}

func (c *canvas) text(t string, ft uintptr, col Color, x, y, w, h float64) {
	var br uintptr
	gp("GdipCreateSolidFill", argb(col), uintptr(unsafe.Pointer(&br)))
	r := rectF{float32(x), float32(y), float32(w), float32(h)}
	gp("GdipDrawString", c.g, wstr(t), ^uintptr(0), ft, uintptr(unsafe.Pointer(&r)), strFormat, br)
	gp("GdipDeleteBrush", br)
}

func (c *canvas) fill(p uintptr, col Color) {
	var br uintptr
	gp("GdipCreateSolidFill", argb(col), uintptr(unsafe.Pointer(&br)))
	gp("GdipFillPath", c.g, br, p)
	gp("GdipDeleteBrush", br)
}

func (c *canvas) stroke(p uintptr, col Color, w float64) {
	var pen uintptr
	gp("GdipCreatePen1", argb(col), f(w), 0, uintptr(unsafe.Pointer(&pen)))
	gp("GdipSetPenStartCap", pen, 2)
	gp("GdipSetPenEndCap", pen, 2)
	gp("GdipSetPenLineJoin", pen, 2)
	gp("GdipDrawPath", c.g, pen, p)
	gp("GdipDeletePen", pen)
}

func path() uintptr {
	var p uintptr
	gp("GdipCreatePath", 0, uintptr(unsafe.Pointer(&p)))
	return p
}

func roundRect(x, y, w, h, r float64) uintptr {
	p := path()
	r = min(r, w/2, h/2)
	if r <= 0 {
		gp("GdipAddPathRectangle", p, f(x), f(y), f(w), f(h))
		return p
	}
	d := 2 * r
	gp("GdipAddPathArc", p, f(x), f(y), f(d), f(d), f(180), f(90))
	gp("GdipAddPathArc", p, f(x+w-d), f(y), f(d), f(d), f(270), f(90))
	gp("GdipAddPathArc", p, f(x+w-d), f(y+h-d), f(d), f(d), f(0), f(90))
	gp("GdipAddPathArc", p, f(x), f(y+h-d), f(d), f(d), f(90), f(90))
	gp("GdipClosePathFigure", p)
	return p
}

func ellipse(cx, cy, r float64) uintptr {
	p := path()
	gp("GdipAddPathEllipse", p, f(cx-r), f(cy-r), f(2*r), f(2*r))
	return p
}

func freePath(p uintptr) { gp("GdipDeletePath", p) }

// polyline is the first len points of the path through n; done says whether
// that is all of it, and tip is where it ends.
func polyline(p uintptr, n []float64, length float64) (done bool, tx, ty float64) {
	if len(n) < 2 {
		return true, 0, 0
	}
	tx, ty = n[0], n[1]
	for i := 2; i+1 < len(n); i += 2 {
		qx, qy := n[i], n[i+1]
		d := math.Hypot(qx-tx, qy-ty)
		if d > length {
			qx, qy = tx+(qx-tx)*length/d, ty+(qy-ty)*length/d
			gp("GdipAddPathLine", p, f(tx), f(ty), f(qx), f(qy))
			return false, qx, qy
		}
		gp("GdipAddPathLine", p, f(tx), f(ty), f(qx), f(qy))
		tx, ty, length = qx, qy, length-d
	}
	return true, tx, ty
}

const (
	PillW  = 340.0 // the tray's text field
	markY  = 58.0
	taskH  = 24.0
	markR  = 18.0
	pillY  = markY + markR + 4
	penPPS = 800.0 // pen speed, points a second
)

// ui is what the windows show; the methods set it and post a redraw.
var uiMu sync.Mutex

var ui struct {
	shapes                     []Shape
	intentX, intentY           float64
	intentAt, saidAt, heardAt  time.Time
	say, heard, stats, task    string
	status, hint, trouble      string
	sayX, sayY                 float64
	thinking, listening, final bool
	working                    bool
	inkDrawing                 bool
	pill                       uintptr // the tray's text field, 0 when hidden
}

const (
	msgInk = 0x8000 + iota // WM_APP
	msgHud
	msgTask
	msgPill
	MsgBusy // to the tray's text field: Busy changed
)

var win struct {
	ink, hud, task, mark uintptr
	inkC, hudC, taskC    *canvas
	markImg              uintptr
	s, W, H              float64 // pixels per point, screen in points
	ready                chan struct{}
}

func post(m uintptr) {
	if win.hud != 0 {
		pPostMessage.Call(win.hud, m, 0, 0)
	}
}

// New opens the overlay windows on their own UI thread.
func New() *Overlay {
	win.ready = make(chan struct{})
	go uiThread()
	<-win.ready
	input.OnOwn = passClicks
	return &Overlay{}
}

// Pill puts the mark at the left end of the tray's text field, the window h, and
// over it; with 0 the mark is alone again.
func Pill(h uintptr) {
	uiMu.Lock()
	ui.pill = h
	uiMu.Unlock()
	post(msgPill)
}

// Busy is whether there is work to stop.
func Busy() bool {
	uiMu.Lock()
	defer uiMu.Unlock()
	return ui.task != "" || ui.working
}

func tellPill() {
	uiMu.Lock()
	defer uiMu.Unlock()
	if ui.pill != 0 {
		pPostMessage.Call(ui.pill, MsgBusy, 0, 0)
	}
}

// markX is the mark's center.
func markX() float64 {
	uiMu.Lock()
	defer uiMu.Unlock()
	if ui.pill != 0 {
		return win.W/2 - PillW/2 + markR
	}
	return win.W / 2
}

// passClicks lets clicks fall through the pills and the mark to the app
// below: the model cannot see them, so its clicks are not for them.
func passClicks(on bool) {
	uiMu.Lock()
	pill := ui.pill
	uiMu.Unlock()
	for _, h := range []uintptr{win.task, win.mark, pill} {
		ex, _, _ := pGetWindowLong.Call(h, ^uintptr(19)) // GWL_EXSTYLE
		ex &^= 0x20                                      // TRANSPARENT
		if on {
			ex |= 0x20
		}
		pSetWindowLong.Call(h, ^uintptr(19), ex)
	}
}

// InkWindow is the drawings' window. On Windows each of our windows leaves
// itself out of capture, so the capture does not need it.
func (o *Overlay) InkWindow() uint32 { return uint32(win.ink) }

func uiThread() {
	runtime.LockOSThread()
	var tok uintptr
	in := struct {
		ver            uint32
		cb             uintptr
		noThread, noCC int32
	}{ver: 1}
	gp("GdiplusStartup", uintptr(unsafe.Pointer(&tok)), uintptr(unsafe.Pointer(&in)), 0)
	gp("GdipCreateStringFormat", 0, 0, uintptr(unsafe.Pointer(&strFormat)))
	win.s = input.Scale()
	win.W, win.H = input.Size()
	pw, ph := int(math.Round(win.W*win.s)), int(math.Round(win.H*win.s))

	if img, err := png.Decode(bytes.NewReader(MarkPNG)); err == nil {
		rgba := image.NewRGBA(img.Bounds())
		draw.Draw(rgba, rgba.Rect, img, img.Bounds().Min, draw.Src)
		b := rgba.Rect.Size()
		pix := make([]byte, len(rgba.Pix)) // premultiplied BGRA
		for i := 0; i < len(pix); i += 4 {
			a := uint32(rgba.Pix[i+3])
			pix[i], pix[i+1], pix[i+2], pix[i+3] = byte(uint32(rgba.Pix[i+2])*a/255), byte(uint32(rgba.Pix[i+1])*a/255), byte(uint32(rgba.Pix[i])*a/255), byte(a)
		}
		markPix = pix
		gp("GdipCreateBitmapFromScan0", uintptr(b.X), uintptr(b.Y), uintptr(b.X*4), 0xE200B, uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&win.markImg)))
	}

	cls := wstr("OpenDiveOverlay")
	wc := struct {
		size, style                  uint32
		proc                         uintptr
		clsExtra, wndExtra           int32
		inst, icon, cursor, bg, menu uintptr
		name                         uintptr
		iconSm                       uintptr
	}{size: 80, proc: syscall.NewCallback(wndProc), name: cls}
	wc.cursor, _, _ = user32.NewProc("LoadCursorW").Call(0, 32512)
	pRegisterClass.Call(uintptr(unsafe.Pointer(&wc)))
	mk := func(clickThrough, hidden bool, x, y, w, h int) uintptr {
		ex := uintptr(0x80000 | 0x8 | 0x80 | 0x8000000) // LAYERED, TOPMOST, TOOLWINDOW, NOACTIVATE
		if clickThrough {
			ex |= 0x20 // TRANSPARENT
		}
		hw, _, _ := pCreateWindow.Call(ex, cls, 0, 0x80000000, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, 0, 0) // WS_POPUP
		if hidden {
			pSetWindowDisplayAffin.Call(hw, 0x11) // WDA_EXCLUDEFROMCAPTURE
		}
		pShowWindow.Call(hw, 4) // SW_SHOWNOACTIVATE
		return hw
	}
	win.ink = mk(true, false, 0, 0, pw, ph)
	ms := int(math.Round(2 * markR * win.s))
	win.mark = mk(false, true, pw/2-ms/2, int(math.Round(markY*win.s))-ms/2, ms, ms)
	win.task = mk(false, true, 0, 0, 1, 1)
	pShowWindow.Call(win.task, 0)
	win.hud = mk(true, true, 0, 0, pw, ph)
	win.inkC = newCanvas(win.ink, pw, ph, win.s)
	win.hudC = newCanvas(win.hud, pw, ph, win.s)
	mc := newCanvas(win.mark, ms, ms, win.s) // the click target: a disc too faint to see
	mc.clear()
	mc.fill(ellipse(markR, markR, markR), Color{1, 1, 1, 1.0 / 255})
	mc.present(pw/2-ms/2, int(math.Round(markY*win.s))-ms/2)
	drawHud()
	drawInk()
	pSetTimer.Call(win.hud, 1, 33, 0)
	close(win.ready)
	var msg [48]byte
	for {
		if r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

var markPix []byte // the mark bitmap's pixels: GDI+ does not copy them

func wndProc(h, m, wp, lp uintptr) uintptr {
	switch m {
	case msgInk:
		drawInk()
		return 0
	case msgHud:
		drawHud()
		return 0
	case msgTask:
		layoutTask()
		return 0
	case msgPill:
		r := markR * win.s
		pSetWindowPos.Call(win.mark, 0, uintptr(math.Round(markX()*win.s-r)), uintptr(math.Round(markY*win.s-r)), 0, 0, 0x1|0x4|0x10) // NOSIZE, NOZORDER, NOACTIVATE
		raise()
		drawHud()
		return 0
	case 0x0113: // WM_TIMER: redraw while something moves or fades
		uiMu.Lock()
		now := time.Now()
		hud := ui.thinking || ui.listening || now.Sub(ui.intentAt) < 1500*time.Millisecond || now.Sub(ui.saidAt) < 8500*time.Millisecond || now.Sub(ui.heardAt) < 3500*time.Millisecond
		ink := ui.inkDrawing
		uiMu.Unlock()
		if hud {
			drawHud()
		}
		if ink {
			drawInk()
		}
		return 0
	case 0x0021: // WM_MOUSEACTIVATE: never take the focus
		return 3 // MA_NOACTIVATE
	case 0x0201, 0x0204: // left, right button down
		if own, _, _ := pGetMessageExtraInfo.Call(); own == 0x0D1FE { // a click of the model (input_windows.go mark), which cannot see these windows
			return 0
		}
		ctrl, _, _ := pGetKeyState.Call(0x11)
		menu := m == 0x0204 || int16(ctrl) < 0
		if h == win.task && taskStop != nil {
			go taskStop()
		}
		if h == win.mark && markClick != nil {
			go markClick(menu)
		}
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, m, wp, lp)
	return r
}

func drawInk() {
	uiMu.Lock()
	shapes := ui.shapes
	uiMu.Unlock()
	c := win.inkC
	c.clear()
	drawing := false
	now := time.Now()
	for _, s := range shapes {
		n := s.N
		at := func(i int) float64 {
			if i < len(n) {
				return n[i]
			}
			return 0
		}
		stroke, fillC, w := s.Color, s.Fill, s.Width
		p := path()
		switch s.Kind {
		case "rect", "platter":
			x, y, bw, bh := min(at(0), at(2)), min(at(1), at(3)), math.Abs(at(2)-at(0)), math.Abs(at(3)-at(1))
			freePath(p)
			if s.Kind == "platter" {
				p, stroke = roundRect(x, y, bw, bh, 12), Color{}
			} else {
				p = roundRect(x, y, bw, bh, 0)
			}
		case "circle":
			gp("GdipAddPathEllipse", p, f(at(0)-at(2)), f(at(1)-at(2)), f(2*at(2)), f(2*at(2)))
		case "arc":
			var a0, a1 float64
			if len(s.Angles) == 2 {
				a0, a1 = s.Angles[0], s.Angles[1]
			}
			r := at(2)
			gp("GdipAddPathArc", p, f(at(0)-r), f(at(1)-r), f(2*r), f(2*r), f(a0), f(math.Mod(math.Mod(a1-a0, 360)+360, 360)))
		case "arrow":
			polyline(p, n, math.Inf(1))
			x, y := at(2), at(3)
			a, l := math.Atan2(y-at(1), x-at(0)), 12+2*w
			for side := -1.0; side <= 1; side += 2 {
				gp("GdipStartPathFigure", p)
				gp("GdipAddPathLine", p, f(x), f(y), f(x-l*math.Cos(a+side*0.45)), f(y-l*math.Sin(a+side*0.45)))
			}
		case "write", "label":
			freePath(p)
			ft := font("Segoe Print", 26, 1)
			if s.Kind == "label" {
				size := map[string]float64{"title": 28, "headline": 20, "caption": 12}[s.Style.Text]
				if size == 0 {
					size = 15
				}
				ft = font("Segoe UI", size, map[bool]int{true: 1}[size >= 20])
			}
			x, y := at(0), at(1)
			c.text(s.Text, ft, stroke, x, y, max(120, min(win.W/3, win.W-x-16)), 1e4)
			continue
		case "pen": // drawn by hand: it grows from its start, the nib at its tip
			done, tx, ty := polyline(p, n, now.Sub(s.At).Seconds()*penPPS)
			if !done {
				drawing = true
				e := ellipse(tx, ty, w+2)
				c.fill(e, stroke)
				freePath(e)
			}
		default: // line, polyline, marker
			polyline(p, n, math.Inf(1))
		}
		if fillC[3] > 0 {
			c.fill(p, fillC)
		}
		if stroke[3] > 0 && w > 0 {
			c.stroke(p, stroke, w)
		}
		freePath(p)
	}
	c.present(0, 0)
	uiMu.Lock()
	ui.inkDrawing = drawing
	uiMu.Unlock()
}

// pill draws t on a dark rounded platter centered on cx, wrapped at maxW,
// kept on screen; its top at y, or its bottom when up.
func pill(c *canvas, t string, ft uintptr, col Color, cx, y, maxW float64, up bool) {
	tw, th := c.measure(t, ft, maxW)
	w, h := tw+28, th+12
	x := max(8, min(cx-w/2, win.W-w-8))
	if up {
		y -= h
	}
	y = max(8, min(y, win.H-h-8))
	p := roundRect(x, y, w, h, min(h/2, 16))
	c.fill(p, gray(0.1, 0.8))
	freePath(p)
	c.text(t, ft, col, x+14, y+6, tw+1, th+1)
}

// whitePill draws t small on a white platter centered on cx, its top at y, and
// returns its bottom. The hairline shows the platter on a white screen.
func whitePill(c *canvas, t string, col Color, cx, y, maxW float64) float64 {
	ft := font("Segoe UI", 12, 0)
	tw, th := c.measure(t, ft, maxW)
	h := th + 8
	p := roundRect(cx-tw/2-10, y, tw+20, h, min(h/2, 12))
	c.fill(p, gray(1, 0.96))
	c.stroke(p, hairline, 1)
	freePath(p)
	c.text(t, ft, col, cx-tw/2, y+4, tw+1, th+1)
	return y + h
}

var hairline = gray(0, 0.25)

func drawHud() {
	uiMu.Lock()
	u := ui
	uiMu.Unlock()
	c := win.hudC
	c.clear()
	now := time.Now()
	W, H, cx := win.W, win.H, win.W/2
	if now.Sub(u.intentAt) < 1200*time.Millisecond {
		p := ellipse(u.intentX, u.intentY, 14)
		c.stroke(p, Color{0, 0.48, 1, 0.9}, 3)
		freePath(p)
	}
	if u.say != "" && now.Sub(u.saidAt) < 8*time.Second {
		if u.sayX >= 0 {
			pill(c, u.say, font("Segoe UI Semibold", 18, 0), gray(1, 1), u.sayX, u.sayY, W*0.4, false)
		} else {
			pill(c, u.say, font("Segoe UI Semibold", 18, 0), gray(1, 1), W/2, H-60, W*0.4, true)
		}
	}
	if u.stats != "" {
		ft := font("Consolas", 10, 0)
		tw, th := c.measure(u.stats, ft, 1e4)
		p := roundRect(cx-tw/2-7, markY-markR-19, tw+14, th+4, 8)
		c.fill(p, gray(1, 0.85))
		freePath(p)
		c.text(u.stats, ft, gray(0.42, 1), cx-tw/2, markY-markR-17, tw+1, th+1)
	}
	top := pillY
	if u.task != "" {
		top += taskH + 4
	}
	if u.trouble != "" {
		top = whitePill(c, u.trouble, Color{0.77, 0.12, 0.1, 1}, cx, top, W*0.3) + 4
	}
	line := u.status
	if u.working {
		line = "Working"
	}
	if u.heard != "" && (!u.final || now.Sub(u.heardAt) < 3*time.Second) { // the user's words as heard, held 3 s after the utterance ends
		line = u.heard
	} else if u.task != "" || u.trouble != "" {
		line = ""
	}
	if r := []rune(line); len(r) > 160 {
		line = "…" + string(r[len(r)-160:])
	}
	if line != "" {
		top = whitePill(c, line, gray(0.43, 1), cx, top, W*0.3) + 4
	}
	if u.hint != "" {
		whitePill(c, u.hint, gray(0.11, 1), cx, top, W*0.4)
	}
	cx = markX()
	t := float64(now.UnixMilli()) / 1000
	if u.listening || u.thinking { // a blue glow; it breathes while listening
		r := markR + 10
		if u.listening && !u.thinking {
			r += 4 * math.Sin(t*4)
		}
		p := ellipse(cx, markY, r)
		var br uintptr
		gp("GdipCreatePathGradientFromPath", p, uintptr(unsafe.Pointer(&br)))
		gp("GdipSetPathGradientCenterColor", br, argb(Color{0.27, 0.75, 1, 0.85}))
		edge, cnt := uint32(argb(Color{0, 0.53, 0.64, 0})), int32(1)
		gp("GdipSetPathGradientSurroundColorsWithCount", br, uintptr(unsafe.Pointer(&edge)), uintptr(unsafe.Pointer(&cnt)))
		gp("GdipFillPath", c.g, br, p)
		gp("GdipDeleteBrush", br)
		freePath(p)
	}
	p := ellipse(cx, markY, markR)
	c.fill(p, gray(1, 1))
	c.stroke(p, hairline, 1)
	freePath(p)
	if win.markImg != 0 {
		gp("GdipDrawImageRect", c.g, win.markImg, f(cx-12), f(markY-12), f(24), f(24))
	}
	if u.thinking { // a light ring turns around the mark
		a := math.Mod(t*360, 360)
		p := path()
		gp("GdipAddPathArc", p, f(cx-markR-3), f(markY-markR-3), f(2*markR+6), f(2*markR+6), f(a), f(300))
		c.stroke(p, Color{0.47, 0.86, 1, 0.95}, 2)
		freePath(p)
	}
	c.present(0, 0)
}

// layoutTask sizes and draws the task pill, or hides it.
func layoutTask() {
	uiMu.Lock()
	t := ui.task
	uiMu.Unlock()
	if t == "" {
		pShowWindow.Call(win.task, 0)
		drawHud()
		return
	}
	ft := font("Segoe UI Semibold", 12, 0)
	tw, th := win.hudC.measure(t, ft, 1e4)
	w := max(60, tw+46)
	pw, ph := int(math.Ceil(w*win.s)), int(math.Ceil(taskH*win.s))
	if win.taskC != nil {
		win.taskC.free()
	}
	c := newCanvas(win.task, pw, ph, win.s)
	win.taskC = c
	c.clear()
	p := roundRect(0, 0, w, taskH, taskH/2)
	c.fill(p, gray(1, 0.96))
	freePath(p)
	c.text(t, ft, gray(0.11, 1), 12, (taskH-th)/2, tw+1, th+1)
	sx, sy := w-16, taskH/2 // stop: a dark disc with a white square
	p = ellipse(sx, sy, 8)
	c.fill(p, gray(0.07, 1))
	freePath(p)
	p = roundRect(sx-3, sy-3, 6, 6, 0)
	c.fill(p, gray(1, 1))
	freePath(p)
	x, y := int(math.Round((win.W-w)/2*win.s)), int(math.Round(pillY*win.s))
	c.present(x, y)
	pShowWindow.Call(win.task, 4)
	raise()
	drawHud()
}

// raise puts the task pill, then the mark, then the HUD over all else.
func raise() {
	for _, h := range []uintptr{win.task, win.mark, win.hud} {
		pSetWindowPos.Call(h, ^uintptr(0), 0, 0, 0, 0, 0x1|0x2|0x10) // HWND_TOPMOST, NOSIZE, NOMOVE, NOACTIVATE
	}
}

// show hands the shapes to the ink window.
func (o *Overlay) show() {
	uiMu.Lock()
	ui.shapes = append([]Shape(nil), o.shapes...)
	uiMu.Unlock()
	post(msgInk)
}

func setHud(f func()) {
	uiMu.Lock()
	f()
	uiMu.Unlock()
	post(msgHud)
}

// Intent shows where the pointer is about to act.
func (o *Overlay) Intent(x, y float64) {
	setHud(func() { ui.intentX, ui.intentY, ui.intentAt = x, y, time.Now() })
}

// Say shows a caption to the user, centered under x,y, or at the bottom
// center when x is negative.
func (o *Overlay) Say(x, y float64, text string) {
	setHud(func() { ui.say, ui.sayX, ui.sayY, ui.saidAt = text, x, y, time.Now() })
}

// Status is the state shown under the mark when no task runs, such as
// "Listening"; the mark breathes while the mic is live.
func (o *Overlay) Status(text string, live bool) {
	setHud(func() { ui.status, ui.listening, ui.heard = text, live, "" })
}

// Working shows "Working" instead of the status.
func (o *Overlay) Working(on bool) {
	setHud(func() { ui.working = on })
	tellPill()
}

// Heard shows the utterance being heard, live.
func (o *Overlay) Heard(text string, final bool) {
	setHud(func() { ui.heard, ui.final, ui.heardAt = text, final, time.Now() })
}

// Stats shows the session's cost and the last request's latency over the mark.
func (o *Overlay) Stats(text string) { setHud(func() { ui.stats = text }) }

// Trouble shows what is wrong, under the mark, until "" hides it.
func (o *Overlay) Trouble(text string) { setHud(func() { ui.trouble = text }) }

// Hint shows how to start, under the mark; "" hides it.
func (o *Overlay) Hint(text string) { setHud(func() { ui.hint = text }) }

// Thinking shows or hides the ring drawn while a reply streams.
func (o *Overlay) Thinking(on bool) { setHud(func() { ui.thinking = on }) }

var taskStop func()

// Task shows the task with a stop button that calls stop; "" hides it.
func (o *Overlay) Task(text string, stop func()) {
	taskStop = stop
	uiMu.Lock()
	ui.task = text
	uiMu.Unlock()
	post(msgTask)
	tellPill()
}

var markClick func(menu bool)

// OnMark calls f when the user clicks the Mainplane mark; menu is true for a
// right-click or ctrl+click.
func (o *Overlay) OnMark(f func(menu bool)) { markClick = f }
