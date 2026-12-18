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

static CGEventRef tapped(CGEventTapProxy p, CGEventType type, CGEventRef e, void *ctx) {
	if (type <= kCGEventScrollWheel && CGEventGetIntegerValueField(e, kCGEventSourceUserData) != mark) odUser(type);
	return e;
}

static void *watch(void *arg) {
	CGEventMask m = CGEventMaskBit(kCGEventLeftMouseDown) | CGEventMaskBit(kCGEventRightMouseDown) | CGEventMaskBit(kCGEventOtherMouseDown) |
		CGEventMaskBit(kCGEventMouseMoved) | CGEventMaskBit(kCGEventLeftMouseDragged) | CGEventMaskBit(kCGEventKeyDown) | CGEventMaskBit(kCGEventScrollWheel);
	CFMachPortRef tap = CGEventTapCreate(kCGHIDEventTap, kCGHeadInsertEventTap, kCGEventTapOptionListenOnly, m, tapped, NULL);
	if (!tap) { odUser(-1); return NULL; }
	CFRunLoopAddSource(CFRunLoopGetCurrent(), CFMachPortCreateRunLoopSource(NULL, tap, 0), kCFRunLoopCommonModes);
	CFRunLoopRun();
	return NULL;
}

void od_watch(void) {
	pthread_t t;
	pthread_create(&t, NULL, watch, NULL);
}
