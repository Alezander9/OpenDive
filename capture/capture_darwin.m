#import <ScreenCaptureKit/ScreenCaptureKit.h>
#include <unistd.h>
#include "_cgo_export.h"

// Sink hands each complete frame (SCK sends one only when the screen changed)
// to Go. Dirty rects come in display points; scale makes them frame pixels.
@interface ODSink : NSObject <SCStreamOutput, SCStreamDelegate>
@property double scale;
@end

@implementation ODSink
- (void)stream:(SCStream *)s didOutputSampleBuffer:(CMSampleBufferRef)sb ofType:(SCStreamOutputType)type {
	if (type != SCStreamOutputTypeScreen) return;
	CFArrayRef atts = CMSampleBufferGetSampleAttachmentsArray(sb, false);
	if (!atts || CFArrayGetCount(atts) == 0) return;
	NSDictionary *a = (__bridge NSDictionary *)CFArrayGetValueAtIndex(atts, 0);
	if ([a[SCStreamFrameInfoStatus] integerValue] != SCFrameStatusComplete) return;
	CVPixelBufferRef pb = CMSampleBufferGetImageBuffer(sb);
	if (!pb) return;
	NSArray *dr = a[SCStreamFrameInfoDirtyRects];
	int n = (int)dr.count, rects[4 * (n ? n : 1)];
	for (int i = 0; i < n; i++) {
		CGRect r;
		CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)dr[i], &r);
		rects[4*i] = r.origin.x * self.scale, rects[4*i+1] = r.origin.y * self.scale;
		rects[4*i+2] = CGRectGetMaxX(r) * self.scale + 1, rects[4*i+3] = CGRectGetMaxY(r) * self.scale + 1;
	}
	CVPixelBufferLockBaseAddress(pb, kCVPixelBufferLock_ReadOnly);
	odFrame(CVPixelBufferGetBaseAddress(pb), (int)CVPixelBufferGetWidth(pb), (int)CVPixelBufferGetHeight(pb),
		(int)CVPixelBufferGetBytesPerRow(pb), rects, n);
	CVPixelBufferUnlockBaseAddress(pb, kCVPixelBufferLock_ReadOnly);
}

- (void)stream:(SCStream *)s didStopWithError:(NSError *)e {
	fprintf(stderr, "opendive: capture stopped: %s\n", e.description.UTF8String);
	exit(1);
}
@end

static ODSink *sink;
static SCStream *stream;

const char *od_capture_start(int width, int fps, unsigned int keep) {
	__block const char *err = NULL;
	dispatch_semaphore_t done = dispatch_semaphore_create(0);
	[SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:YES completionHandler:^(SCShareableContent *c, NSError *e) {
		if (e) { err = strdup(e.description.UTF8String); dispatch_semaphore_signal(done); return; }
		SCDisplay *d = c.displays[0];
		for (SCDisplay *x in c.displays) if (x.displayID == CGMainDisplayID()) d = x;
		NSMutableArray *apps = [NSMutableArray array], *except = [NSMutableArray array];
		for (SCRunningApplication *app in c.applications) if (app.processID == getpid()) [apps addObject:app];
		for (SCWindow *w in c.windows) if (keep && w.windowID == keep) [except addObject:w];
		SCContentFilter *f = [[SCContentFilter alloc] initWithDisplay:d excludingApplications:apps exceptingWindows:except];
		SCStreamConfiguration *cfg = [SCStreamConfiguration new];
		cfg.width = width;
		cfg.height = width * d.height / d.width;
		cfg.minimumFrameInterval = CMTimeMake(1, fps);
		cfg.showsCursor = NO;
		cfg.queueDepth = 3;
		cfg.pixelFormat = kCVPixelFormatType_32BGRA;
		sink = [ODSink new];
		sink.scale = (double)width / d.width;
		stream = [[SCStream alloc] initWithFilter:f configuration:cfg delegate:sink];
		NSError *ae;
		if (![stream addStreamOutput:sink type:SCStreamOutputTypeScreen sampleHandlerQueue:dispatch_queue_create("capture", NULL) error:&ae]) {
			err = strdup(ae.description.UTF8String); dispatch_semaphore_signal(done); return;
		}
		[stream startCaptureWithCompletionHandler:^(NSError *se) {
			if (se) err = strdup(se.description.UTF8String);
			dispatch_semaphore_signal(done);
		}];
	}];
	dispatch_semaphore_wait(done, DISPATCH_TIME_FOREVER);
	return err;
}
