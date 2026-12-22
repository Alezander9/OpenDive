// Package input posts mouse and keyboard events and watches the user's own.
// On Windows, points are the main display's pixels divided by its DPI scale,
// so that numbers mean the same size as on a Mac.
package input

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	user32                     = syscall.NewLazyDLL("user32.dll")
	pSendInput                 = user32.NewProc("SendInput")
	pGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	pSetDpiAwarenessContext    = user32.NewProc("SetProcessDpiAwarenessContext")
	pMonitorFromPoint          = user32.NewProc("MonitorFromPoint")
	pSetWindowsHookEx          = user32.NewProc("SetWindowsHookExW")
	pCallNextHookEx            = user32.NewProc("CallNextHookEx")
	pGetMessage                = user32.NewProc("GetMessageW")
	pEnumWindows               = user32.NewProc("EnumWindows")
	pIsWindowVisible           = user32.NewProc("IsWindowVisible")
	pGetWindowText             = user32.NewProc("GetWindowTextW")
	pGetWindowLong             = user32.NewProc("GetWindowLongPtrW")
	pGetWindow                 = user32.NewProc("GetWindow")
	pGetWindowThreadProcessId  = user32.NewProc("GetWindowThreadProcessId")
	pShowWindow                = user32.NewProc("ShowWindow")
	pIsIconic                  = user32.NewProc("IsIconic")
	pIsZoomed                  = user32.NewProc("IsZoomed")
	pSetWindowPos              = user32.NewProc("SetWindowPos")
	pGetWindowRect             = user32.NewProc("GetWindowRect")
	pSetForegroundWindow       = user32.NewProc("SetForegroundWindow")
	pGetForegroundWindow       = user32.NewProc("GetForegroundWindow")
	pBringWindowToTop          = user32.NewProc("BringWindowToTop")
	pAttachThreadInput         = user32.NewProc("AttachThreadInput")
	pGetDpiForMonitor          = syscall.NewLazyDLL("shcore.dll").NewProc("GetDpiForMonitor")
	pShellExecute              = syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW")
	pDwmGetWindowAttribute     = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")
	pGetCurrentThreadId        = syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentThreadId")
	pOpenProcess               = syscall.NewLazyDLL("kernel32.dll").NewProc("OpenProcess")
	pQueryFullProcessImageName = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW")
)

// mark is in the dwExtraInfo of every event we post, so Watch can tell them
// from the user's.
const mark = 0x0D1FE

func init() { pSetDpiAwarenessContext.Call(^uintptr(3)) } // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)

// keys are Windows virtual key codes by name.
var keys = map[string]uint16{
	"return": 0x0D, "enter": 0x0D, "tab": 0x09, "space": 0x20, "delete": 0x08, "backspace": 0x08, "forwarddelete": 0x2E,
	"esc": 0x1B, "escape": 0x1B, "shift": 0xA0, "ctrl": 0xA2, "control": 0xA2, "alt": 0xA4, "win": 0x5B, "windows": 0x5B,
	"capslock": 0x14, "insert": 0x2D, "home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28, "printscreen": 0x2C, "menu": 0x5D,
	";": 0xBA, "=": 0xBB, ",": 0xBC, "-": 0xBD, ".": 0xBE, "/": 0xBF, "`": 0xC0, "[": 0xDB, "\\": 0xDC, "]": 0xDD, "'": 0xDE,
}

func init() {
	for c := 'a'; c <= 'z'; c++ {
		keys[string(c)] = uint16(c - 'a' + 'A')
	}
	for c := '0'; c <= '9'; c++ {
		keys[string(c)] = uint16(c)
	}
	for i := 1; i <= 12; i++ {
		keys[fmt.Sprintf("f%d", i)] = uint16(0x70 + i - 1)
	}
}

// extended keys need KEYEVENTF_EXTENDEDKEY.
var extended = map[uint16]bool{0x2E: true, 0x2D: true, 0x24: true, 0x23: true, 0x21: true, 0x22: true, 0x25: true, 0x26: true, 0x27: true, 0x28: true, 0x5B: true, 0x5D: true}

// state is what we hold: the pointer, buttons down, keys down.
var state struct {
	sync.Mutex
	x, y float64
	down []int
	keys []string
}

type mouseInput struct {
	typ         uint32
	_           uint32
	dx, dy      int32
	data, flags uint32
	time        uint32
	_           uint32
	extra       uintptr
}

type keyInput struct {
	typ         uint32
	_           uint32
	vk, scan    uint16
	flags, time uint32
	_           uint32
	extra       uintptr
	_           [8]byte
}

func send(in ...keyInput) {
	pSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
}

func mouse(dx, dy int32, data, flags uint32) {
	in := mouseInput{dx: dx, dy: dy, data: data, flags: flags, extra: mark}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func metric(i int) int {
	r, _, _ := pGetSystemMetrics.Call(uintptr(i))
	return int(int32(r))
}

// Scale is the main display's pixels per point (its DPI over 96).
func Scale() float64 {
	m, _, _ := pMonitorFromPoint.Call(0, 1) // 0,0, MONITOR_DEFAULTTOPRIMARY
	var dx, dy uint32
	pGetDpiForMonitor.Call(m, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy)))
	if dx == 0 {
		return 1
	}
	return float64(dx) / 96
}

// Size is the main display in points.
func Size() (w, h float64) {
	s := Scale()
	return float64(metric(0)) / s, float64(metric(1)) / s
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
	s := Scale()
	vx, vy, vw, vh := metric(76), metric(77), metric(78), metric(79)
	nx := (x*s - float64(vx)) * 65535 / float64(vw-1)
	ny := (y*s - float64(vy)) * 65535 / float64(vh-1)
	mouse(int32(nx+0.5), int32(ny+0.5), 0, 0x0001|0x8000|0x4000) // MOVE, ABSOLUTE, VIRTUALDESK
}

// Button presses (down) or releases button b (0 left, 1 right, 2 middle) at
// the pointer. Windows counts double clicks itself, so clicks is unused.
func Button(b int, down bool, clicks int) {
	state.Lock()
	defer state.Unlock()
	f := [3][2]uint32{{0x2, 0x4}, {0x8, 0x10}, {0x20, 0x40}}[b]
	if down {
		state.down = append(state.down, b)
		mouse(0, 0, 0, f[0])
	} else {
		state.down = slices.DeleteFunc(state.down, func(x int) bool { return x == b })
		mouse(0, 0, 0, f[1])
	}
}

// Scroll scrolls by dy, dx points at the pointer (positive dy up, positive dx
// left, as on a Mac); 100 points is one wheel notch. It sends one event per
// notch: Chromium moves at most about 5 notches for one event.
func Scroll(dy, dx int) {
	wheel(dy*120/100, 0x0800)  // WHEEL
	wheel(-dx*120/100, 0x1000) // HWHEEL
}

func wheel(d int, flag uint32) {
	for d != 0 {
		n := max(-120, min(120, d))
		mouse(0, 0, uint32(int32(n)), flag)
		d -= n
	}
}

// Key presses or releases a key by name; a held modifier applies to every
// later event until it is released.
func Key(name string, down bool) error {
	name = strings.ToLower(name)
	vk, ok := keys[name]
	if !ok {
		return fmt.Errorf("unknown key %q", name)
	}
	state.Lock()
	defer state.Unlock()
	f := uint32(0)
	if extended[vk] {
		f |= 1
	}
	if down {
		state.keys = append(state.keys, name)
	} else {
		f |= 2 // KEYUP
		state.keys = slices.DeleteFunc(state.keys, func(x string) bool { return x == name })
	}
	send(keyInput{typ: 1, vk: vk, flags: f, extra: mark})
	return nil
}

// Type types text as literal characters, whatever the keyboard layout.
func Type(text string) {
	state.Lock()
	defer state.Unlock()
	for _, c := range utf16.Encode([]rune(text)) {
		switch c {
		case '\n':
			send(keyInput{typ: 1, vk: 0x0D, extra: mark}, keyInput{typ: 1, vk: 0x0D, flags: 2, extra: mark})
		case '\t':
			send(keyInput{typ: 1, vk: 0x09, extra: mark}, keyInput{typ: 1, vk: 0x09, flags: 2, extra: mark})
		default:
			send(keyInput{typ: 1, scan: c, flags: 4, extra: mark}, keyInput{typ: 1, scan: c, flags: 4 | 2, extra: mark}) // UNICODE
		}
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

// Open switches to an app's window when it has one, else starts it: a Start
// menu shortcut whose name matches, a Store app of that name (Calculator), or
// whatever ShellExecute finds (an exe on the PATH or in App Paths, a URL,
// ms-settings:).
func Open(app string) error {
	if find(app) != 0 {
		return Window("focus", app, nil)
	}
	var lnks []string
	for _, root := range []string{os.Getenv("APPDATA"), os.Getenv("ProgramData")} {
		filepath.WalkDir(filepath.Join(root, `Microsoft\Windows\Start Menu\Programs`), func(p string, d os.DirEntry, err error) error {
			if err == nil && strings.EqualFold(filepath.Ext(p), ".lnk") {
				lnks = append(lnks, p)
			}
			return nil
		})
	}
	name := func(p string) string { return strings.ToLower(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))) }
	a := strings.ToLower(app)
	target := app
	if i := slices.IndexFunc(lnks, func(p string) bool { return name(p) == a }); i >= 0 {
		target = lnks[i]
	} else if i := slices.IndexFunc(lnks, func(p string) bool { return strings.Contains(name(p), a) }); i >= 0 {
		target = lnks[i]
	} else if id := startApp(a); id != "" {
		target = `shell:AppsFolder\` + id
	}
	r, _, _ := pShellExecute.Call(0, ptr("open"), ptr(target), 0, 0, 1)
	if r <= 32 {
		return fmt.Errorf("cannot open %q (%d)", app, r)
	}
	return nil
}

// startApp is the AppUserModelID of the Start menu app named a (lowercase),
// else of the first whose name contains a, else "". Store apps have no .lnk.
func startApp(a string) string {
	c := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "Get-StartApps | % { $_.Name + [char]9 + $_.AppID }")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, _ := c.Output()
	var apps [][]string
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.SplitN(strings.TrimSpace(l), "\t", 2); len(f) == 2 {
			apps = append(apps, []string{strings.ToLower(f[0]), f[1]})
		}
	}
	if i := slices.IndexFunc(apps, func(f []string) bool { return f[0] == a }); i >= 0 {
		return apps[i][1]
	}
	if i := slices.IndexFunc(apps, func(f []string) bool { return strings.Contains(f[0], a) }); i >= 0 {
		return apps[i][1]
	}
	return ""
}

func ptr(s string) uintptr {
	p, _ := syscall.UTF16PtrFromString(s)
	return uintptr(unsafe.Pointer(p))
}

// find is the topmost window of an app: a visible, titled, unowned window
// whose program name (chrome for chrome.exe) matches app, or whose title is
// app or ends with " - app".
func find(app string) uintptr {
	a := strings.ToLower(strings.TrimSpace(app))
	flat := strings.ReplaceAll(a, " ", "")
	var found uintptr
	cb := syscall.NewCallback(func(h, _ uintptr) uintptr {
		if v, _, _ := pIsWindowVisible.Call(h); v == 0 {
			return 1
		}
		if o, _, _ := pGetWindow.Call(h, 4); o != 0 { // GW_OWNER: dialogs and tool windows
			return 1
		}
		if ex, _, _ := pGetWindowLong.Call(h, ^uintptr(19)); ex&0x80 != 0 { // GWL_EXSTYLE, WS_EX_TOOLWINDOW
			return 1
		}
		buf := make([]uint16, 512)
		n, _, _ := pGetWindowText.Call(h, uintptr(unsafe.Pointer(&buf[0])), 512)
		if n == 0 {
			return 1
		}
		title := strings.ToLower(strings.ReplaceAll(syscall.UTF16ToString(buf[:n]), "\u200b", ""))
		exe := strings.ToLower(strings.TrimSuffix(filepath.Base(program(h)), ".exe"))
		if exe == flat || strings.Contains(flat, exe) && len(exe) >= 4 || strings.Contains(exe, flat) ||
			title == a || strings.HasSuffix(title, " - "+a) {
			found = h
			return 0
		}
		return 1
	})
	pEnumWindows.Call(cb, 0)
	return found
}

// program is the path of the exe that owns window h.
func program(h uintptr) string {
	var pid uint32
	pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
	p, _, _ := pOpenProcess.Call(0x1000, 0, uintptr(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
	if p == 0 {
		return ""
	}
	defer syscall.CloseHandle(syscall.Handle(p))
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	pQueryFullProcessImageName.Call(p, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	return syscall.UTF16ToString(buf[:n])
}

// Window moves, resizes, minimizes or focuses the topmost window of the app
// whose name matches app. n is X,Y for move (X,Y,W,H to resize too) and W,H
// for resize, in points.
func Window(act, app string, n []float64) error {
	want := map[string][]int{"move": {2, 4}, "resize": {2}, "min": {0}, "focus": {0}}[act]
	if want == nil || !slices.Contains(want, len(n)) {
		return fmt.Errorf("want window move APP X,Y[,W,H], resize APP W,H, min APP or focus APP")
	}
	h := find(app)
	if h == 0 {
		return fmt.Errorf("no app %q has a window", app)
	}
	switch act {
	case "min":
		pShowWindow.Call(h, 6) // SW_MINIMIZE
		return nil
	case "focus":
		Foreground(h)
		return nil
	}
	if z, _, _ := pIsZoomed.Call(h); z != 0 {
		pShowWindow.Call(h, 9) // SW_RESTORE: a maximized window does not move
	}
	if i, _, _ := pIsIconic.Call(h); i != 0 {
		pShowWindow.Call(h, 9)
	}
	// The window rect includes invisible resize borders; the frame is what shows.
	var wr, fr [4]int32
	pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr)))
	if r, _, _ := pDwmGetWindowAttribute.Call(h, 9, uintptr(unsafe.Pointer(&fr)), 16); r != 0 {
		fr = wr
	}
	s := Scale()
	x, y, w, ht := fr[0], fr[1], fr[2]-fr[0], fr[3]-fr[1]
	flags := uintptr(0x0004 | 0x0010) // NOZORDER, NOACTIVATE
	switch {
	case act == "resize":
		w, ht = int32(n[0]*s), int32(n[1]*s)
	case len(n) == 4:
		x, y, w, ht = int32(n[0]*s), int32(n[1]*s), int32(n[2]*s), int32(n[3]*s)
	default:
		x, y = int32(n[0]*s), int32(n[1]*s)
	}
	l, t, r, b := fr[0]-wr[0], fr[1]-wr[1], wr[2]-fr[2], wr[3]-fr[3]
	pSetWindowPos.Call(h, 0, uintptr(x-l), uintptr(y-t), uintptr(w+l+r), uintptr(ht+t+b), flags)
	return nil
}

// Foreground restores window h if minimized and brings it to the front with
// the keyboard focus. Windows lets only the foreground thread do that, so we
// attach to its input for the call.
func Foreground(h uintptr) {
	if i, _, _ := pIsIconic.Call(h); i != 0 {
		pShowWindow.Call(h, 9)
	}
	fg, _, _ := pGetForegroundWindow.Call()
	ft, _, _ := pGetWindowThreadProcessId.Call(fg, 0)
	me, _, _ := pGetCurrentThreadId.Call()
	if ft != 0 && ft != me {
		pAttachThreadInput.Call(me, ft, 1)
		defer pAttachThreadInput.Call(me, ft, 0)
	}
	pBringWindowToTop.Call(h)
	pSetForegroundWindow.Call(h)
}

var onUser = make(chan string, 64)

// OnOwn, set before Watch, is called with true before Windows delivers a mouse
// event of ours that follows one of the user's, and with false the other way round.
var OnOwn func(own bool)

// Watch calls f, from its own goroutine, for each mouse or key event the user
// makes; our own events are not reported. kind is click, move, key, escape or scroll.
func Watch(f func(kind string)) {
	go func() {
		for k := range onUser {
			f(k)
		}
	}()
	go func() {
		runtime.LockOSThread()
		report := func(k string) {
			select {
			case onUser <- k:
			default: // a burst of moves: drop
			}
		}
		var last bool
		mouseHook := syscall.NewCallback(func(code int32, msg, l uintptr) uintptr {
			own := (*struct {
				x, y, data, flags, time uint32
				extra                   uintptr
			})(unsafe.Pointer(l)).extra == mark
			if code >= 0 && own != last {
				last = own
				OnOwn(own)
			}
			if code >= 0 && !own {
				switch msg {
				case 0x201, 0x204, 0x207:
					report("click")
				case 0x200:
					report("move")
				case 0x20A, 0x20E:
					report("scroll")
				}
			}
			r, _, _ := pCallNextHookEx.Call(0, uintptr(code), msg, l)
			return r
		})
		keyHook := syscall.NewCallback(func(code int32, msg, l uintptr) uintptr {
			k := (*struct {
				vk, scan, flags, time uint32
				extra                 uintptr
			})(unsafe.Pointer(l))
			if code >= 0 && k.extra != mark && (msg == 0x100 || msg == 0x104) {
				if k.vk == 0x1B {
					report("escape")
				} else {
					report("key")
				}
			}
			r, _, _ := pCallNextHookEx.Call(0, uintptr(code), msg, l)
			return r
		})
		mod, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
		if h, _, err := pSetWindowsHookEx.Call(14, mouseHook, mod, 0); h == 0 {
			panic(fmt.Sprint("input: mouse hook: ", err))
		}
		if h, _, err := pSetWindowsHookEx.Call(13, keyHook, mod, 0); h == 0 {
			panic(fmt.Sprint("input: key hook: ", err))
		}
		var msg [48]byte
		for {
			if r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0); int32(r) <= 0 {
				return
			}
		}
	}()
}
