#include <ApplicationServices/ApplicationServices.h>
#include <pthread.h>
#include "_cgo_export.h"

// mark tags our own events, so the tap below sees only the user's.
static const int64_t mark = 0x0D17E;

static CGEventSourceRef src;

static void post(CGEventRef e, CGEventFlags flags) {
	CGEventSetFlags(e, flags);
	CGEventSetIntegerValueField(e, kCGEventSourceUserData, mark);
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
}

void od_mouse(int type, double x, double y, int button, int clicks, uint64_t flags) {
	CGEventRef e = CGEventCreateMouseEvent(src, type, CGPointMake(x, y), button);
	CGEventSetIntegerValueField(e, kCGMouseEventClickState, clicks);
	post(e, flags);
}

void od_scroll(int dy, int dx, uint64_t flags) {
	post(CGEventCreateScrollWheelEvent(src, kCGScrollEventUnitPixel, 2, dy, dx), flags);
}

void od_key(int code, int down, uint64_t flags) {
	post(CGEventCreateKeyboardEvent(src, code, down), flags);
}

void od_char(UniChar c, uint64_t flags) {
	for (int down = 1; down >= 0; down--) {
		CGEventRef e = CGEventCreateKeyboardEvent(src, 0, down);
		CGEventKeyboardSetUnicodeString(e, 1, &c);
		post(e, flags);
	}
}

// Events from the HID system state source act like the hardware's.
__attribute__((constructor)) static void init(void) { src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState); }

void od_size(double *w, double *h) {
	CGRect r = CGDisplayBounds(CGMainDisplayID());
	*w = r.size.width, *h = r.size.height;
}

static CFMachPortRef tap;

static CGEventRef tapped(CGEventTapProxy p, CGEventType type, CGEventRef e, void *ctx) {
	if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
		CGEventTapEnable(tap, true);
		return e;
	}
	if (type == kCGEventKeyDown && CGEventGetIntegerValueField(e, kCGKeyboardEventKeycode) == 53) type = 53; // escape
	if ((type <= kCGEventScrollWheel || type == 53) && CGEventGetIntegerValueField(e, kCGEventSourceUserData) != mark) odUser(type);
	return e;
}

static void *watch(void *arg) {
	CGEventMask m = CGEventMaskBit(kCGEventLeftMouseDown) | CGEventMaskBit(kCGEventRightMouseDown) | CGEventMaskBit(kCGEventOtherMouseDown) |
		CGEventMaskBit(kCGEventMouseMoved) | CGEventMaskBit(kCGEventLeftMouseDragged) | CGEventMaskBit(kCGEventKeyDown) | CGEventMaskBit(kCGEventScrollWheel);
	tap = CGEventTapCreate(kCGHIDEventTap, kCGHeadInsertEventTap, kCGEventTapOptionListenOnly, m, tapped, NULL);
	if (!tap) { odUser(-1); return NULL; }
	CFRunLoopAddSource(CFRunLoopGetCurrent(), CFMachPortCreateRunLoopSource(NULL, tap, 0), kCFRunLoopCommonModes);
	CFRunLoopRun();
	return NULL;
}

void od_watch(void) {
	pthread_t t;
	pthread_create(&t, NULL, watch, NULL);
}

// od_window acts by Accessibility on the main window of the frontmost app
// whose name contains app: 0 move to x,y, 1 resize to x,y, 2 move to x,y and
// resize to w,h, 3 minimize, 4 raise (unminimized, app in front). It returns an AXError,
// or -1 when no such app has a window. An app whose windows are all minimized
// has no main window: raise takes its first window.
int od_window(const char *app, int what, double x, double y, double w, double h) {
	CFStringRef name = CFStringCreateWithCString(NULL, app, kCFStringEncodingUTF8);
	CFArrayRef ws = CGWindowListCopyWindowInfo(kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	pid_t pid = 0;
	for (CFIndex i = 0; ws && i < CFArrayGetCount(ws) && !pid; i++) {
		CFDictionaryRef d = CFArrayGetValueAtIndex(ws, i);
		CFStringRef owner = CFDictionaryGetValue(d, kCGWindowOwnerName);
		int layer = -1;
		CFNumberGetValue(CFDictionaryGetValue(d, kCGWindowLayer), kCFNumberIntType, &layer);
		if (layer == 0 && owner && CFStringFind(owner, name, kCFCompareCaseInsensitive).location != kCFNotFound)
			CFNumberGetValue(CFDictionaryGetValue(d, kCGWindowOwnerPID), kCFNumberIntType, &pid);
	}
	if (ws) CFRelease(ws);
	CFRelease(name);
	if (!pid) return -1;
	AXUIElementRef a = AXUIElementCreateApplication(pid), win = NULL;
	AXError err = AXUIElementCopyAttributeValue(a, kAXMainWindowAttribute, (CFTypeRef *)&win);
	CFArrayRef all = NULL;
	if (err && what == 4 && !AXUIElementCopyAttributeValues(a, kAXWindowsAttribute, 0, 1, &all) && CFArrayGetCount(all)) {
		win = (AXUIElementRef)CFRetain(CFArrayGetValueAtIndex(all, 0));
		err = 0;
	}
	if (all) CFRelease(all);
	if (err) {
		CFRelease(a);
		return err;
	}
	CGPoint p = {x, y};
	CGSize s = what == 1 ? (CGSize){x, y} : (CGSize){w, h};
	if (what == 0 || what == 2) {
		AXValueRef v = AXValueCreate(kAXValueCGPointType, &p);
		err = AXUIElementSetAttributeValue(win, kAXPositionAttribute, v);
		CFRelease(v);
	}
	if ((what == 1 || what == 2) && !err) {
		AXValueRef v = AXValueCreate(kAXValueCGSizeType, &s);
		err = AXUIElementSetAttributeValue(win, kAXSizeAttribute, v);
		CFRelease(v);
	}
	if (what == 3) err = AXUIElementSetAttributeValue(win, kAXMinimizedAttribute, kCFBooleanTrue);
	if (what == 4) {
		AXUIElementSetAttributeValue(win, kAXMinimizedAttribute, kCFBooleanFalse);
		err = AXUIElementPerformAction(win, kAXRaiseAction);
		AXUIElementSetAttributeValue(a, kAXFrontmostAttribute, kCFBooleanTrue);
	}
	CFRelease(win);
	CFRelease(a);
	return err;
}
