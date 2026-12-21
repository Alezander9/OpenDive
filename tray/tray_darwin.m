#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#include <pthread.h>
#include "_cgo_export.h"

static void odToggleListen(void);

// FieldPanel can take the keyboard, though it has no title bar.
@interface FieldPanel : NSPanel
@end
@implementation FieldPanel
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)performKeyEquivalent:(NSEvent *)e { // cmd+d: voice on or off, as in Skydive
	if ((e.modifierFlags & NSEventModifierFlagDeviceIndependentFlagsMask) == NSEventModifierFlagCommand && [e.charactersIgnoringModifiers isEqual:@"d"]) {
		odToggleListen();
		return YES;
	}
	return [super performKeyEquivalent:e];
}
@end

// StopView is the round stop button at the field's right end: it stops all tasks.
@interface StopView : NSView
@end
@implementation StopView
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (void)mouseDown:(NSEvent *)e { if (CGEventGetIntegerValueField(e.CGEvent, kCGEventSourceUserData) != 0x0D17E) odStop(); } // not the model's own clicks (input_darwin.c mark)
- (void)drawRect:(NSRect)r {
	[[NSColor colorWithWhite:0.07 alpha:1] setFill];
	[[NSBezierPath bezierPathWithOvalInRect:self.bounds] fill];
	[NSColor.whiteColor setFill];
	NSRectFill(NSInsetRect(self.bounds, 8, 8));
}
@end

@interface Tray : NSObject <NSTextFieldDelegate, NSWindowDelegate>
@property NSStatusItem *item;
@property NSMenuItem *listen;
@property NSPanel *typing;
@property NSTextField *field;
@property NSButton *mic;
@end

static Tray *tray;

@implementation Tray
- (void)toggleListen {
	BOOL on = self.listen.state != NSControlStateValueOn;
	self.listen.state = on ? NSControlStateValueOn : NSControlStateValueOff;
	[self show];
	odListen(on);
}
- (void)show {
	BOOL on = self.listen.state == NSControlStateValueOn;
	self.item.button.title = on ? @"OD ●" : @"OD";
	self.mic.image = [NSImage imageWithSystemSymbolName:on ? @"waveform" : @"mic.slash" accessibilityDescription:on ? @"Mute" : @"Listen"];
}
- (void)clear { odClear(); }
- (void)stop { odStop(); }
- (void)quit { odQuit(); }

// openTyping shows a white "Talk or type" field over the Mainplane mark at
// the top center; Return sends it, Esc or a click elsewhere closes it, and
// the focus goes back to the app the user was in.
- (void)openTyping {
	double w = 340, h = 36;
	if (!self.typing) {
		self.typing = [[FieldPanel alloc] initWithContentRect:NSMakeRect(0, 0, w, h) styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO]; // takes keys while the user's app stays active (an accessory app may not be let to activate)
		self.typing.opaque = NO, self.typing.backgroundColor = NSColor.clearColor, self.typing.hasShadow = YES;
		self.typing.level = NSPopUpMenuWindowLevel + 1; // over the mark
		self.typing.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
		self.typing.sharingType = NSWindowSharingNone;
		self.typing.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
		self.typing.delegate = self;
		NSView *bg = self.typing.contentView;
		bg.wantsLayer = YES, bg.layer.backgroundColor = NSColor.whiteColor.CGColor, bg.layer.cornerRadius = h / 2;
		self.field = [[NSTextField alloc] initWithFrame:NSMakeRect(16, 9, w - 84, 18)];
		self.field.bordered = NO, self.field.drawsBackground = NO, self.field.focusRingType = NSFocusRingTypeNone;
		self.field.font = [NSFont systemFontOfSize:13];
		self.field.usesSingleLineMode = YES, self.field.cell.wraps = NO, self.field.cell.scrollable = YES;
		self.field.placeholderString = @"Talk or type";
		self.field.delegate = self;
		[bg addSubview:self.field];
		self.mic = [NSButton buttonWithImage:[NSImage new] target:self action:@selector(toggleListen)]; // mute: type in a noisy place
		self.mic.bordered = NO, self.mic.contentTintColor = [NSColor colorWithWhite:0.35 alpha:1], self.mic.frame = NSMakeRect(w - 62, 8, 24, 20);
		[bg addSubview:self.mic];
		[self show];
		[bg addSubview:[[StopView alloc] initWithFrame:NSMakeRect(w - 32, 6, 24, 24)]];
	}
	NSRect s = NSScreen.screens[0].frame;
	[self.typing setFrame:NSMakeRect(NSMidX(s) - w / 2, NSMaxY(s) - 58 - h / 2, w, h) display:NO]; // centered on the mark (overlay markY)
	[self.typing makeKeyAndOrderFront:nil];
	[self.typing makeFirstResponder:self.field];
}
- (BOOL)control:(NSControl *)c textView:(NSTextView *)tv doCommandBySelector:(SEL)sel {
	if (sel == @selector(insertNewline:)) {
		NSString *t = self.field.stringValue;
		self.field.stringValue = @"";
		[self.typing orderOut:nil];
		if (t.length) odTyped((char *)t.UTF8String);
		return YES;
	}
	if (sel == @selector(cancelOperation:)) {
		[self.typing orderOut:nil];
		return YES;
	}
	return NO;
}
- (void)windowDidResignKey:(NSNotification *)n { [self.typing orderOut:nil]; }
@end

static OSStatus hotkey(EventHandlerCallRef h, EventRef e, void *ctx) {
	EventHotKeyID id;
	GetEventParameter(e, kEventParamDirectObject, typeEventHotKeyID, NULL, sizeof id, NULL, &id);
	id.id == 1 ? [tray toggleListen] : [tray openTyping];
	return noErr;
}

static NSMenuItem *add(NSMenu *m, NSString *title, SEL sel) {
	NSMenuItem *i = [m addItemWithTitle:title action:sel keyEquivalent:@""];
	i.target = tray;
	return i;
}

static void odToggleListen(void) { [tray toggleListen]; }

void od_tray_toggle_listen(void) {
	dispatch_async(dispatch_get_main_queue(), ^{ [tray toggleListen]; });
}

void od_tray_open_typing(void) {
	dispatch_async(dispatch_get_main_queue(), ^{ [tray openTyping]; });
}

// od_tray_menu pops the tray's menu at the pointer (a right-click on the mark).
void od_tray_menu(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp activateIgnoringOtherApps:YES];
		[tray.item.menu popUpMenuPositioningItem:nil atLocation:NSEvent.mouseLocation inView:nil];
	});
}

// ctrl+space is Skydive's launcher (and the input source switch), and a hotkey
// registered with RegisterEventHotKey loses it to them. An active event tap
// sees the key first: it takes ctrl+space for the typing field while we run.
static CFMachPortRef spaceTap;

static CGEventRef spaceKey(CGEventTapProxy p, CGEventType type, CGEventRef e, void *ctx) {
	if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
		CGEventTapEnable(spaceTap, true);
		return e;
	}
	CGEventFlags mods = CGEventGetFlags(e) & (kCGEventFlagMaskControl | kCGEventFlagMaskAlternate | kCGEventFlagMaskCommand | kCGEventFlagMaskShift);
	if (CGEventGetIntegerValueField(e, kCGKeyboardEventKeycode) != kVK_Space || mods != kCGEventFlagMaskControl) return e;
	if (type == kCGEventKeyDown && !CGEventGetIntegerValueField(e, kCGKeyboardEventAutorepeat)) od_tray_open_typing();
	return NULL;
}

static void *spaceWatch(void *arg) {
	spaceTap = CGEventTapCreate(kCGHIDEventTap, kCGHeadInsertEventTap, kCGEventTapOptionDefault,
		CGEventMaskBit(kCGEventKeyDown) | CGEventMaskBit(kCGEventKeyUp), spaceKey, NULL);
	if (!spaceTap) {
		fprintf(stderr, "opendive: no event tap for ctrl+space; use ctrl+opt+return\n");
		return NULL;
	}
	CFRunLoopAddSource(CFRunLoopGetCurrent(), CFMachPortCreateRunLoopSource(NULL, spaceTap, 0), kCFRunLoopCommonModes);
	CFRunLoopRun();
	return NULL;
}

void od_tray_run(void) {
	[NSApplication sharedApplication];
	NSApp.activationPolicy = NSApplicationActivationPolicyAccessory;
	[NSNotificationCenter.defaultCenter addObserverForName:NSApplicationWillTerminateNotification object:nil queue:nil usingBlock:^(NSNotification *n) { odQuit(); }]; // a quit from macOS (logout, quit event) takes the same clean path
	tray = [Tray new];
	tray.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
	NSMenu *m = [NSMenu new];
	add(m, @"Type an instruction  (ctrl+space or ctrl+opt+return)", @selector(openTyping));
	tray.listen = add(m, @"Listening  (ctrl+opt+space)", @selector(toggleListen));
	add(m, @"Clear drawings", @selector(clear));
	add(m, @"Stop all tasks  (esc esc)", @selector(stop));
	[m addItem:NSMenuItem.separatorItem];
	add(m, @"Quit OpenDive  (or ctrl+c in its Terminal)", @selector(quit));
	tray.item.menu = m;
	[tray show];

	EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
	InstallApplicationEventHandler(hotkey, 1, &spec, NULL, NULL);
	EventHotKeyRef ref;
	RegisterEventHotKey(kVK_Space, controlKey | optionKey, (EventHotKeyID){'ODIV', 1}, GetApplicationEventTarget(), 0, &ref);
	RegisterEventHotKey(kVK_Return, controlKey | optionKey, (EventHotKeyID){'ODIV', 2}, GetApplicationEventTarget(), 0, &ref);
	pthread_t t;
	pthread_create(&t, NULL, spaceWatch, NULL);
	[NSApp run];
}
