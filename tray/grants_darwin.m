#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#include <unistd.h>

// alert shows what is off. Its first button opens that pane of Settings; it
// returns whether the user took the second button instead.
static BOOL alert(NSString *title, NSString *text, NSString *pane, NSString *other) {
	__block BOOL second;
	dispatch_sync(dispatch_get_main_queue(), ^{
		NSAlert *a = [NSAlert new];
		a.messageText = title;
		a.informativeText = text;
		[a addButtonWithTitle:@"Open Settings"];
		[a addButtonWithTitle:other];
		[NSApp activateIgnoringOtherApps:YES];
		second = [a runModal] != NSAlertFirstButtonReturn;
		if (!second) [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:[@"x-apple.systempreferences:com.apple.preference.security?" stringByAppendingString:pane]]];
	});
	return second;
}

static void waitFor(const char *grant) {
	fprintf(stderr, "opendive: waiting for a permission: turn OpenDive on in System Settings > Privacy & Security > %s\n", grant);
}

// od_grants returns when Screen Recording and Accessibility are on, or 0 when
// the user quits. It asks for one at a time and waits: macOS shows its
// permission prompts one after the other, and lists an app under Screen
// Recording only once that prompt has had its turn. So nothing else may ask
// before it, and no alert of ours may cover it.
int od_grants(void) {
	if (!CGPreflightScreenCaptureAccess()) {
		NSUserDefaults *d = NSUserDefaults.standardUserDefaults;
		BOOL asked = [d boolForKey:@"askedScreen"];
		[d setBool:YES forKey:@"askedScreen"];
		CGRequestScreenCaptureAccess();
		waitFor("Screen & System Audio Recording"); // before the alert: a coding agent reads the log
		// macOS prompts only the first time; its prompt opens Settings itself.
		if (asked && alert(@"OpenDive needs Screen Recording",
			@"Turn OpenDive on in System Settings > Privacy & Security > Screen & System Audio Recording. If it is not in the list, add it with the + button: it is in Applications.",
			@"Privacy_ScreenCapture", @"Quit")) return 0;
		while (!CGPreflightScreenCaptureAccess()) usleep(500000);
	}
	if (!AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)@{(__bridge NSString *)kAXTrustedCheckOptionPrompt: @YES})) {
		waitFor("Accessibility");
		while (!AXIsProcessTrusted()) usleep(500000);
	}
	return 1;
}
