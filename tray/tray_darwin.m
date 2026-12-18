#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#include "_cgo_export.h"

@interface Tray : NSObject <NSTextFieldDelegate>
@property NSStatusItem *item;
@property NSMenuItem *listen;
@property NSPanel *typing;
@property NSTextField *field;
@property NSRunningApplication *prev;
@property NSString *state;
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
	self.item.button.title = [NSString stringWithFormat:@"OD%@ %@", self.listen.state == NSControlStateValueOn ? @" ●" : @"", self.state ?: @""];
}
- (void)clear { odClear(); }
- (void)quit { odQuit(); }

// openTyping shows a field for one instruction; Return sends it and gives
// the focus back to the app the user was in.
- (void)openTyping {
	if (!self.typing) {
		self.typing = [[NSPanel alloc] initWithContentRect:NSMakeRect(0, 0, 520, 44) styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskUtilityWindow backing:NSBackingStoreBuffered defer:NO];
		self.typing.title = @"OpenDive";
		self.typing.level = NSFloatingWindowLevel;
		self.field = [[NSTextField alloc] initWithFrame:NSMakeRect(10, 10, 500, 24)];
		self.field.placeholderString = @"Tell OpenDive what to do";
		self.field.delegate = self;
		[self.typing.contentView addSubview:self.field];
	}
	NSRunningApplication *front = NSWorkspace.sharedWorkspace.frontmostApplication;
	if (front.processIdentifier != getpid()) self.prev = front;
	[self.typing center];
	[NSApp activateIgnoringOtherApps:YES];
	[self.typing makeKeyAndOrderFront:nil];
	[self.typing makeFirstResponder:self.field];
}
- (BOOL)control:(NSControl *)c textView:(NSTextView *)tv doCommandBySelector:(SEL)sel {
	if (sel == @selector(insertNewline:)) {
		NSString *t = self.field.stringValue;
		self.field.stringValue = @"";
		[self.typing orderOut:nil];
		[self.prev activateWithOptions:0];
		if (t.length) odTyped((char *)t.UTF8String);
		return YES;
	}
	if (sel == @selector(cancelOperation:)) {
		[self.typing orderOut:nil];
		[self.prev activateWithOptions:0];
		return YES;
	}
	return NO;
}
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

void od_tray_run(void) {
	[NSApplication sharedApplication];
	NSApp.activationPolicy = NSApplicationActivationPolicyAccessory;
	tray = [Tray new];
	tray.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
	NSMenu *m = [NSMenu new];
	add(m, @"Type an instruction  (ctrl+opt+return)", @selector(openTyping));
	tray.listen = add(m, @"Listening  (ctrl+opt+space)", @selector(toggleListen));
	add(m, @"Clear drawings", @selector(clear));
	[m addItem:NSMenuItem.separatorItem];
	add(m, @"Quit OpenDive", @selector(quit));
	tray.item.menu = m;
	[tray show];

	EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
	InstallApplicationEventHandler(hotkey, 1, &spec, NULL, NULL);
	EventHotKeyRef ref;
	RegisterEventHotKey(kVK_Space, controlKey | optionKey, (EventHotKeyID){'ODIV', 1}, GetApplicationEventTarget(), 0, &ref);
	RegisterEventHotKey(kVK_Return, controlKey | optionKey, (EventHotKeyID){'ODIV', 2}, GetApplicationEventTarget(), 0, &ref);
	[NSApp run];
}

void od_tray_state(const char *s) {
	NSString *t = @(s);
	dispatch_async(dispatch_get_main_queue(), ^{ tray.state = t; [tray show]; });
}
