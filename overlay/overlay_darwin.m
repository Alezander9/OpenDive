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

// text draws t from its top left at, wrapped at a third of the screen's
// width, or sooner at the screen's right edge.
static void text(NSString *t, NSPoint at, NSFont *f, NSColor *c, double W) {
	double w = MAX(120, MIN(W / 3, W - at.x - 16));
	[t drawWithRect:NSMakeRect(at.x, at.y, w, 1e4) options:NSStringDrawingUsesLineFragmentOrigin
		attributes:@{NSFontAttributeName: f, NSForegroundColorAttributeName: c}];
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
	double W = self.bounds.size.width;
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
			text(s[7], NSMakePoint(n[0].doubleValue, n[1].doubleValue), [NSFont fontWithName:@"Bradley Hand Bold" size:26] ?: [NSFont systemFontOfSize:26], stroke, W);
			continue;
		} else if ([kind isEqual:@"label"]) {
			NSDictionary *sizes = @{@"title": @28, @"headline": @20, @"caption": @12};
			double size = [sizes[s[6]] doubleValue] ?: 15;
			NSFont *f = [NSFont systemFontOfSize:size weight:size >= 20 ? NSFontWeightBold : NSFontWeightRegular];
			text(s[7], NSMakePoint(n[0].doubleValue, n[1].doubleValue), f, stroke, W);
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
@property NSPoint intent, sayAt;
@property NSDate *intentAt, *saidAt, *heardAt;
@property NSString *say, *heard;
@property BOOL thinking, listening, heardFinal, goal;
@end

// pill draws t in font f and color c on a dark rounded platter centered on
// cx, wrapped at maxW, kept on screen; its top at y, or its bottom when up.
static void pill(NSString *t, NSFont *f, NSColor *c, double cx, double y, double maxW, BOOL up, NSSize screen) {
	NSDictionary *at = @{NSFontAttributeName: f, NSForegroundColorAttributeName: c};
	NSSize sz = [t boundingRectWithSize:NSMakeSize(maxW, 1e4) options:NSStringDrawingUsesLineFragmentOrigin attributes:at].size;
	double w = ceil(sz.width) + 28, h = ceil(sz.height) + 12;
	NSRect b = NSMakeRect(MAX(8, MIN(cx - w / 2, screen.width - w - 8)), MAX(8, MIN(up ? y - h : y, screen.height - h - 8)), w, h);
	[[NSColor colorWithWhite:0.1 alpha:0.8] setFill];
	[[NSBezierPath bezierPathWithRoundedRect:b xRadius:MIN(h / 2, 16) yRadius:MIN(h / 2, 16)] fill];
	[t drawWithRect:NSInsetRect(b, 14, 6) options:NSStringDrawingUsesLineFragmentOrigin attributes:at];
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
	if (self.say.length && -self.saidAt.timeIntervalSinceNow < 8) {
		BOOL at = self.sayAt.x >= 0;
		pill(self.say, [NSFont systemFontOfSize:18 weight:NSFontWeightMedium], NSColor.whiteColor, at ? self.sayAt.x : W / 2, at ? self.sayAt.y : H - 60, W * 0.4, !at, self.bounds.size);
	}
	if (self.listening) { // the user's words as they are heard, held 3 s after the utterance ends: small and gray, unlike the model's captions
		NSString *t = self.heard.length && (!self.heardFinal || -self.heardAt.timeIntervalSinceNow < 3) ? self.heard : @"Listening…";
		if (t.length > 160) t = [@"…" stringByAppendingString:[t substringFromIndex:t.length - 160]];
		pill(t, [NSFont systemFontOfSize:12], [NSColor colorWithWhite:0.75 alpha:1], W / 2, self.goal ? 76 : 34, W * 0.3, NO, self.bounds.size);
	}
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

// GoalView is the open goal with a stop button; a click on it stops the goal.
@interface GoalView : NSView
@property NSString *goal;
@end

extern void odGoalStop(void);

static NSDictionary *goalFont(void) {
	return @{NSFontAttributeName: [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold], NSForegroundColorAttributeName: NSColor.whiteColor};
}

@implementation GoalView
- (BOOL)isFlipped { return YES; }
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (void)mouseDown:(NSEvent *)e { odGoalStop(); }
- (void)drawRect:(NSRect)r {
	NSRect b = self.bounds;
	[[NSColor colorWithWhite:0.1 alpha:0.85] setFill];
	[[NSBezierPath bezierPathWithRoundedRect:b xRadius:b.size.height / 2 yRadius:b.size.height / 2] fill];
	[self.goal drawAtPoint:NSMakePoint(16, 8) withAttributes:goalFont()];
	double cx = b.size.width - 20, cy = b.size.height / 2; // stop: a white disc with a dark square
	[NSColor.whiteColor setFill];
	[[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(cx - 11, cy - 11, 22, 22)] fill];
	[[NSColor colorWithWhite:0.1 alpha:1] setFill];
	NSRectFill(NSMakeRect(cx - 4, cy - 4, 8, 8));
}
@end

static NSPanel *inkPanel, *hudPanel, *goalPanel;
static InkView *ink;
static HudView *hudView;
static GoalView *goalView;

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
		goalView = [GoalView new], goalPanel = panel(goalView);
		goalPanel.ignoresMouseEvents = NO, goalPanel.sharingType = NSWindowSharingNone;
		[goalPanel orderOut:nil];
		// Redraw the HUD while something on it moves or fades, and the ink while a pen draws.
		[NSTimer scheduledTimerWithTimeInterval:1.0 / 30 repeats:YES block:^(NSTimer *t) {
			if (hudView.thinking || (hudView.intentAt && -hudView.intentAt.timeIntervalSinceNow < 1.5) ||
				(hudView.saidAt && -hudView.saidAt.timeIntervalSinceNow < 8.5) ||
				(hudView.heardAt && -hudView.heardAt.timeIntervalSinceNow < 3.5)) hudView.needsDisplay = YES;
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
		case 1: hudView.say = t, hudView.sayAt = NSMakePoint(x, y), hudView.saidAt = NSDate.date; break;
		case 2: hudView.thinking = x != 0; break;
		case 3: hudView.listening = x != 0, hudView.heard = nil; break;
		case 4: hudView.heard = t, hudView.heardFinal = x != 0, hudView.heardAt = NSDate.date; break;
		}
		hudView.needsDisplay = YES;
	});
}

void od_goal(const char *c) {
	NSString *t = @(c);
	dispatch_async(dispatch_get_main_queue(), ^{
		hudView.goal = t.length > 0, hudView.needsDisplay = YES;
		if (!t.length) {
			[goalPanel orderOut:nil];
			return;
		}
		goalView.goal = t;
		NSRect s = NSScreen.screens[0].frame;
		double w = [t sizeWithAttributes:goalFont()].width + 58, h = 34;
		[goalPanel setFrame:NSMakeRect(s.origin.x + (s.size.width - w) / 2, NSMaxY(s) - 34 - h, w, h) display:NO];
		goalView.frame = NSMakeRect(0, 0, w, h), goalView.needsDisplay = YES;
		[goalPanel orderFrontRegardless];
	});
}
