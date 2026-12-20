#import <AppKit/AppKit.h>
#import <AVFoundation/AVFoundation.h>
#import <ApplicationServices/ApplicationServices.h>

// od_grants checks Screen Recording, Accessibility and Microphone. It asks for
// what was never asked (macOS then lists OpenDive in those settings), shows what
// is missing and can open its settings. It returns 0 when OpenDive cannot run:
// Screen Recording or Accessibility is off.
int od_grants(void) {
	__block int ok = 1;
	dispatch_sync(dispatch_get_main_queue(), ^{
		NSMutableArray *miss = [NSMutableArray new];
		NSString *pane = nil;
		if (!CGPreflightScreenCaptureAccess()) {
			CGRequestScreenCaptureAccess();
			[miss addObject:@"Screen Recording"], pane = @"Privacy_ScreenCapture", ok = 0;
		}
		if (!AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)@{(__bridge NSString *)kAXTrustedCheckOptionPrompt: @YES})) {
			[miss addObject:@"Accessibility"], pane = pane ?: @"Privacy_Accessibility", ok = 0;
		}
		AVAuthorizationStatus mic = [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
		if (mic == AVAuthorizationStatusNotDetermined) [AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL granted) {}];
		if (mic == AVAuthorizationStatusDenied || mic == AVAuthorizationStatusRestricted) {
			[miss addObject:@"Microphone"], pane = pane ?: @"Privacy_Microphone";
		}
		if (!miss.count) return;
		NSAlert *a = [NSAlert new];
		a.messageText = [@"OpenDive needs " stringByAppendingString:[miss componentsJoinedByString:@", "]];
		a.informativeText = ok ? @"Without the microphone OpenDive cannot listen; typing works. Turn OpenDive on in System Settings > Privacy & Security > Microphone."
		                       : @"Turn OpenDive on in System Settings > Privacy & Security for each, then open OpenDive again. Screen Recording is in Screen & System Audio Recording.";
		[a addButtonWithTitle:@"Open Settings"];
		[a addButtonWithTitle:ok ? @"Continue" : @"Quit"];
		[NSApp activateIgnoringOtherApps:YES];
		if ([a runModal] == NSAlertFirstButtonReturn)
			[NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:[@"x-apple.systempreferences:com.apple.preference.security?" stringByAppendingString:pane]]];
	});
	return ok;
}

