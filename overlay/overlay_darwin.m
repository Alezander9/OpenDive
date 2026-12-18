#import <AppKit/AppKit.h>

static NSColor *color(NSString *s) {
	NSArray *c = [s componentsSeparatedByString:@" "];
	if (c.count != 4) return nil;
	return [NSColor colorWithSRGBRed:[c[0] doubleValue] green:[c[1] doubleValue] blue:[c[2] doubleValue] alpha:[c[3] doubleValue]];
}

static NSArray<NSNumber *> *nums(NSString *s) {
	NSMutableArray *a = [NSMutableArray array];
	for (NSString *x in [s componentsSeparatedByString:@" "]) if (x.length) [a addObject:@(x.doubleValue)];
	return a;
}

// polyline is the first len points of the path through n; done says whether
// that is all of it, and tip is where it ends.
static NSBezierPath *polyline(NSArray<NSNumber *> *n, double len, BOOL *done, NSPoint *tip) {
	NSBezierPath *p = [NSBezierPath bezierPath];
	NSPoint at = NSZeroPoint;
	*done = YES;
	for (NSUInteger i = 0; i + 1 < n.count && *done; i += 2) {
		NSPoint q = NSMakePoint(n[i].doubleValue, n[i+1].doubleValue);
		if (!i) {
			[p moveToPoint:q], at = q;
			continue;
		}
		double d = hypot(q.x - at.x, q.y - at.y);
		if (d > len) q = NSMakePoint(at.x + (q.x - at.x) * len / d, at.y + (q.y - at.y) * len / d), *done = NO;
		[p lineToPoint:q], at = q, len -= d;
	}
	*tip = at;
	p.lineCapStyle = NSLineCapStyleRound, p.lineJoinStyle = NSLineJoinStyleRound;
	return p;
}

static void text(NSString *t, NSPoint at, NSFont *f, NSColor *c) {
	[t drawAtPoint:at withAttributes:@{NSFontAttributeName: f, NSForegroundColorAttributeName: c}];
}

// InkView draws the model's shapes: records of kind, numbers, angles, color,
// fill, width, label style, text (see overlay_darwin.go).
@interface InkView : NSView
@property NSArray<NSArray<NSString *> *> *shapes;
@property BOOL drawing; // a pen stroke is still being drawn
@end

static const double penSpeed = 800; // points a second

@implementation InkView
- (BOOL)isFlipped { return YES; }
- (void)drawRect:(NSRect)r {
	self.drawing = NO;
	for (NSArray<NSString *> *s in self.shapes) {
		NSString *kind = s[0];
		NSArray<NSNumber *> *n = nums(s[1]), *ang = nums(s[2]);
		NSColor *stroke = color(s[3]), *fill = color(s[4]);
		double w = s[5].doubleValue;
		NSBezierPath *p = nil;
		BOOL done;
		NSPoint tip;
		if ([kind isEqual:@"rect"] || [kind isEqual:@"platter"]) {
			NSRect b = NSMakeRect(MIN(n[0].doubleValue, n[2].doubleValue), MIN(n[1].doubleValue, n[3].doubleValue),
				fabs(n[2].doubleValue - n[0].doubleValue), fabs(n[3].doubleValue - n[1].doubleValue));
			p = [kind isEqual:@"platter"] ? [NSBezierPath bezierPathWithRoundedRect:b xRadius:12 yRadius:12] : [NSBezierPath bezierPathWithRect:b];
			if ([kind isEqual:@"platter"]) stroke = nil;
		} else if ([kind isEqual:@"circle"]) {
			double x = n[0].doubleValue, y = n[1].doubleValue, rad = n[2].doubleValue;
			p = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(x - rad, y - rad, 2 * rad, 2 * rad)];
		} else if ([kind isEqual:@"arc"]) {
			p = [NSBezierPath bezierPath];
			[p appendBezierPathWithArcWithCenter:NSMakePoint(n[0].doubleValue, n[1].doubleValue) radius:n[2].doubleValue
				startAngle:ang[0].doubleValue endAngle:ang[1].doubleValue clockwise:NO];
		} else if ([kind isEqual:@"arrow"]) {
			p = polyline(n, INFINITY, &done, &tip);
			double x = n[2].doubleValue, y = n[3].doubleValue, a = atan2(y - n[1].doubleValue, x - n[0].doubleValue), l = 12 + 2 * w;
			for (int side = -1; side <= 1; side += 2) {
				[p moveToPoint:NSMakePoint(x, y)];
				[p lineToPoint:NSMakePoint(x - l * cos(a + side * 0.45), y - l * sin(a + side * 0.45))];
			}
		} else if ([kind isEqual:@"write"]) {
			text(s[7], NSMakePoint(n[0].doubleValue, n[1].doubleValue), [NSFont fontWithName:@"Bradley Hand Bold" size:26] ?: [NSFont systemFontOfSize:26], stroke);
			continue;
		} else if ([kind isEqual:@"label"]) {
			NSDictionary *sizes = @{@"title": @28, @"headline": @20, @"caption": @12};
			double size = [sizes[s[6]] doubleValue] ?: 15;
			NSFont *f = [NSFont systemFontOfSize:size weight:size >= 20 ? NSFontWeightBold : NSFontWeightRegular];
			text(s[7], NSMakePoint(n[0].doubleValue, n[1].doubleValue), f, stroke);
			continue;
		} else if ([kind isEqual:@"pen"]) { // drawn by hand: it grows from its start, the nib at its tip
			p = polyline(n, (NSDate.date.timeIntervalSince1970 - s[8].doubleValue) * penSpeed, &done, &tip);
			if (!done) {
				self.drawing = YES;
				[stroke setFill];
				[[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(tip.x - w - 2, tip.y - w - 2, 2 * w + 4, 2 * w + 4)] fill];
			}
		} else {
			p = polyline(n, INFINITY, &done, &tip); // line, polyline, marker
		}
		p.lineWidth = w;
		if (fill.alphaComponent > 0) { [fill setFill]; [p fill]; }
		if (stroke && stroke.alphaComponent > 0 && w > 0) { [stroke setStroke]; [p stroke]; }
	}
}
@end

// HudView draws what the model is doing; the capture leaves it out.
@interface HudView : NSView
@property NSPoint intent;
@property NSDate *intentAt, *sayAt;
@property NSString *say, *status;
@property BOOL thinking;
@end

static void pill(NSString *t, double cx, double y, double size) {
	NSDictionary *at = @{NSFontAttributeName: [NSFont systemFontOfSize:size weight:NSFontWeightMedium], NSForegroundColorAttributeName: NSColor.whiteColor};
	NSSize sz = [t sizeWithAttributes:at];
	NSRect b = NSMakeRect(cx - sz.width / 2 - 14, y, sz.width + 28, sz.height + 12);
	[[NSColor colorWithWhite:0.1 alpha:0.8] setFill];
	[[NSBezierPath bezierPathWithRoundedRect:b xRadius:b.size.height / 2 yRadius:b.size.height / 2] fill];
	[t drawAtPoint:NSMakePoint(b.origin.x + 14, y + 6) withAttributes:at];
}

@implementation HudView
- (BOOL)isFlipped { return YES; }
- (void)drawRect:(NSRect)r {
	double W = self.bounds.size.width, H = self.bounds.size.height;
	if (self.intentAt && -self.intentAt.timeIntervalSinceNow < 1.2) {
		NSBezierPath *c = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(self.intent.x - 14, self.intent.y - 14, 28, 28)];
		c.lineWidth = 3;
		[[NSColor colorWithSRGBRed:0 green:0.48 blue:1 alpha:0.9] setStroke];
		[c stroke];
	}
	if (self.say.length && -self.sayAt.timeIntervalSinceNow < 8) pill(self.say, W / 2, H - 90, 18);
	if (self.status.length || self.thinking) pill(self.status.length ? self.status : @"…", W / 2, 34, 13);
	if (self.thinking) {
		double a = fmod(NSDate.date.timeIntervalSince1970 * 360, 360);
		NSBezierPath *ring = [NSBezierPath bezierPath];
		[ring appendBezierPathWithArcWithCenter:NSMakePoint(W / 2, 20) radius:8 startAngle:a endAngle:a + 270 clockwise:NO];
		ring.lineWidth = 2.5;
		[[NSColor colorWithSRGBRed:0 green:0.48 blue:1 alpha:0.9] setStroke];
		[ring stroke];
	}
}
@end

static NSPanel *inkPanel, *hudPanel;
static InkView *ink;
static HudView *hudView;

static NSPanel *panel(NSView *v) {
	NSRect f = NSScreen.screens[0].frame;
	NSPanel *p = [[NSPanel alloc] initWithContentRect:f styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
	p.opaque = NO, p.backgroundColor = NSColor.clearColor, p.hasShadow = NO, p.ignoresMouseEvents = YES;
	p.level = NSPopUpMenuWindowLevel; // ScreenCaptureKit cannot leave out a window at screen-saver level
	p.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorStationary |
		NSWindowCollectionBehaviorFullScreenAuxiliary | NSWindowCollectionBehaviorIgnoresCycle;
	v.frame = NSMakeRect(0, 0, f.size.width, f.size.height);
	p.contentView = v;
	[p orderFrontRegardless];
	return p;
}

void od_overlay_init(void) {
	dispatch_sync(dispatch_get_main_queue(), ^{
		ink = [InkView new], hudView = [HudView new];
		inkPanel = panel(ink), hudPanel = panel(hudView);
		hudPanel.sharingType = NSWindowSharingNone; // the window filter alone lost it after some clicks
		// Redraw the HUD while something on it moves or fades, and the ink while a pen draws.
		[NSTimer scheduledTimerWithTimeInterval:1.0 / 30 repeats:YES block:^(NSTimer *t) {
			if (hudView.thinking || (hudView.intentAt && -hudView.intentAt.timeIntervalSinceNow < 1.5) ||
				(hudView.sayAt && -hudView.sayAt.timeIntervalSinceNow < 8.5)) hudView.needsDisplay = YES;
			if (ink.drawing) ink.needsDisplay = YES;
		}];
	});
}

unsigned od_ink_window(void) { return (unsigned)inkPanel.windowNumber; }

void od_ink_set(const char *c) {
	NSMutableArray *shapes = [NSMutableArray array];
	for (NSString *rec in [@(c) componentsSeparatedByString:@"\x1e"]) {
		if (rec.length) [shapes addObject:[rec componentsSeparatedByString:@"\x1f"]];
	}
	dispatch_async(dispatch_get_main_queue(), ^{ ink.shapes = shapes; ink.needsDisplay = YES; });
}

void od_hud(int what, double x, double y, const char *c) {
	NSString *t = @(c);
	dispatch_async(dispatch_get_main_queue(), ^{
		switch (what) {
		case 0: hudView.intent = NSMakePoint(x, y), hudView.intentAt = NSDate.date; break;
		case 1: hudView.say = t, hudView.sayAt = NSDate.date; break;
		case 2: hudView.status = t; break;
		case 3: hudView.thinking = x != 0; break;
		}
		hudView.needsDisplay = YES;
	});
}
