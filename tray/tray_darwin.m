#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#include <pthread.h>
#include "_cgo_export.h"

static void odToggleListen(void);
void od_tray_open_typing(void);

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

@interface Tray : NSObject <NSApplicationDelegate, NSTextFieldDelegate, NSWindowDelegate>
@property NSRunningApplication *user; // the app the user works in: the last active one but ours
@property BOOL typeNext; // open the field once that app is active again
@property NSStatusItem *item;
@property NSMenuItem *listen;
@property NSPanel *typing;
@property NSTextField *field;
@property NSButton *mic;
@end

static Tray *tray;
static BOOL ready; // od_tray_ready ran

@implementation Tray
- (void)toggleListen {
	BOOL on = self.listen.state != NSControlStateValueOn;
	self.listen.state = on ? NSControlStateValueOn : NSControlStateValueOff;
	[self show];
	odListen(on);
}
- (void)show {
	BOOL on = self.listen.state == NSControlStateValueOn;
	self.item.button.title = on ? @"●" : @"";
	self.mic.image = [NSImage imageWithSystemSymbolName:on ? @"waveform" : @"mic.slash" accessibilityDescription:on ? @"Mute" : @"Listen"];
}
- (void)activated:(NSNotification *)n {
	NSRunningApplication *a = n.userInfo[NSWorkspaceApplicationKey];
	if (a.processIdentifier != getpid()) self.user = a;
}
// giveBack makes the user's app active again when ours is: what the model types goes to the active app.
- (BOOL)giveBack {
	if (!NSApp.active || !self.user) return NO;
	[NSApp yieldActivationToApplication:self.user];
	return [self.user activateFromApplication:NSRunningApplication.currentApplication options:0];
}
- (BOOL)applicationShouldHandleReopen:(NSApplication *)a hasVisibleWindows:(BOOL)v { // a click on the Dock icon
	[self openTyping];
	return NO;
}
- (void)applicationDidResignActive:(NSNotification *)n {
	if (self.typeNext) od_tray_open_typing();
	self.typeNext = NO;
}
- (void)clear { odClear(); }
- (void)stop { odStop(); }
- (void)fresh { odFresh(); }
- (void)quit { odQuit(); }
- (BOOL)validateMenuItem:(NSMenuItem *)i { return ready || i.action == @selector(quit); }

// openTyping shows a white "Talk or type" field over the Mainplane mark at
// the top center; Return sends it, Esc or a click elsewhere closes it, and
// the focus goes back to the app the user was in.
- (void)openTyping {
	if (!ready) return;
	self.typeNext = [self giveBack]; // the field closes when it loses the keyboard, so it opens after that
	if (self.typeNext) return;
	double w = 340, h = 36;
	if (!self.typing) {
		self.typing = [[FieldPanel alloc] initWithContentRect:NSMakeRect(0, 0, w, h) styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO]; // takes keys while the user's app stays active (an accessory app may not be let to activate)
		self.typing.opaque = NO, self.typing.backgroundColor = NSColor.clearColor, self.typing.hasShadow = YES;
		self.typing.level = NSPopUpMenuWindowLevel + 1; // over the mark
		self.typing.hidesOnDeactivate = NO, self.typing.canHide = NO;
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
		[tray giveBack];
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

// mainMenu is what the menu bar shows while OpenDive is active. Its keys also
// work in the typing field.
static NSMenu *mainMenu(void) {
	NSMenu *bar = [NSMenu new], *app = [NSMenu new], *edit = [[NSMenu alloc] initWithTitle:@"Edit"];
	[bar addItemWithTitle:@"" action:nil keyEquivalent:@""].submenu = app;
	[bar addItemWithTitle:@"Edit" action:nil keyEquivalent:@""].submenu = edit;
	[app addItemWithTitle:@"Quit OpenDive" action:@selector(terminate:) keyEquivalent:@"q"];
	[edit addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
	[edit addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
	[edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
	[edit addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
	[edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
	return bar;
}

void od_tray_run(const char *svg) {
	[NSApplication sharedApplication];
	NSApp.activationPolicy = NSApplicationActivationPolicyRegular; // a Dock icon; our panels never activate the app
	[NSNotificationCenter.defaultCenter addObserverForName:NSApplicationWillTerminateNotification object:nil queue:nil usingBlock:^(NSNotification *n) { odQuit(); }]; // a quit from macOS (logout, quit event) takes the same clean path
	tray = [Tray new];
	NSApp.delegate = tray;
	NSApp.mainMenu = mainMenu();
	tray.user = NSWorkspace.sharedWorkspace.frontmostApplication;
	if (tray.user.processIdentifier == getpid()) tray.user = nil;
	[NSWorkspace.sharedWorkspace.notificationCenter addObserver:tray selector:@selector(activated:) name:NSWorkspaceDidActivateApplicationNotification object:nil];
	tray.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
	NSImage *mark = [[NSImage alloc] initWithData:[@(svg) dataUsingEncoding:NSUTF8StringEncoding]];
	mark.size = NSMakeSize(18, 18), mark.accessibilityDescription = @"OpenDive";
	tray.item.button.image = mark, tray.item.button.imagePosition = NSImageLeading;
	NSMenu *m = [NSMenu new];
	add(m, @"Type an instruction  (ctrl+space or ctrl+opt+return)", @selector(openTyping));
	tray.listen = add(m, @"Listening  (ctrl+opt+space)", @selector(toggleListen));
	add(m, @"Clear drawings", @selector(clear));
	add(m, @"Stop all tasks  (esc esc)", @selector(stop));
	add(m, @"Start fresh  (forget all so far)", @selector(fresh));
	[m addItem:NSMenuItem.separatorItem];
	add(m, @"Quit OpenDive  (or ctrl+c in its Terminal)", @selector(quit));
	tray.item.menu = m;
	[tray show];

	[NSApp run];
}

// od_tray_ready turns on the menu and the hotkeys. It runs after od_grants: the
// event tap makes macOS prompt for Accessibility when that is off.
void od_tray_ready(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		ready = YES;
		[tray giveBack]; // the start made OpenDive the active app
		EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
		InstallApplicationEventHandler(hotkey, 1, &spec, NULL, NULL);
		EventHotKeyRef ref;
		RegisterEventHotKey(kVK_Space, controlKey | optionKey, (EventHotKeyID){'ODIV', 1}, GetApplicationEventTarget(), 0, &ref);
		RegisterEventHotKey(kVK_Return, controlKey | optionKey, (EventHotKeyID){'ODIV', 2}, GetApplicationEventTarget(), 0, &ref);
		pthread_t t;
		pthread_create(&t, NULL, spaceWatch, NULL);
	});
}
