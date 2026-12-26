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
@property NSString *say, *heard, *stats, *status, *hint, *trouble;
@property BOOL thinking, working, listening, heardFinal, task;
@end

static NSImage *markImage; // the Mainplane mark
static const double markY = 58, markR = 18, taskH = 24, pillY = markY + markR + 4; // the mark's center and radius, the task pill's height, and the top of the pills under the mark

static NSPanel *markPanel;

static NSColor *hairline(void) { return [NSColor colorWithWhite:0 alpha:0.25]; }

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

// whitePill draws t small on a white platter centered on cx, its top at y, and
// returns its bottom. The hairline shows the platter on a white screen.
static double whitePill(NSString *t, NSColor *c, double cx, double y, double maxW) {
	NSDictionary *at = @{NSFontAttributeName: [NSFont systemFontOfSize:12], NSForegroundColorAttributeName: c};
	NSSize sz = [t boundingRectWithSize:NSMakeSize(maxW, 1e4) options:NSStringDrawingUsesLineFragmentOrigin attributes:at].size;
	double w = ceil(sz.width), h = ceil(sz.height), pad = 4, r = MIN(h / 2 + pad, 12);
	NSBezierPath *p = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(cx - w / 2 - 10, y, w + 20, h + 2 * pad) xRadius:r yRadius:r];
	[[NSColor colorWithWhite:1 alpha:0.96] setFill], [p fill];
	[hairline() setStroke], [p stroke];
	[t drawWithRect:NSMakeRect(cx - w / 2, y + pad, w, h) options:NSStringDrawingUsesLineFragmentOrigin attributes:at];
	return y + h + 2 * pad;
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
	// The top area: the stats over the mark; under it the task pill (its own
	// window), what is wrong, the user's words or the state, and the hint, each hugging its text.
	double cx = W / 2;
	if (self.stats.length) {
		NSDictionary *at = @{NSFontAttributeName: [NSFont monospacedDigitSystemFontOfSize:10 weight:NSFontWeightRegular], NSForegroundColorAttributeName: [NSColor colorWithWhite:0.42 alpha:1]};
		NSSize sz = [self.stats sizeWithAttributes:at];
		[[NSColor colorWithWhite:1 alpha:0.85] setFill];
		[[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(cx - sz.width / 2 - 7, markY - markR - 19, sz.width + 14, sz.height + 4) xRadius:8 yRadius:8] fill];
		[self.stats drawAtPoint:NSMakePoint(cx - sz.width / 2, markY - markR - 17) withAttributes:at];
	}
	double top = self.task ? pillY + taskH + 4 : pillY;
	if (self.trouble.length) top = whitePill(self.trouble, [NSColor colorWithSRGBRed:0.77 green:0.12 blue:0.1 alpha:1], cx, top, W * 0.3) + 4;
	// The user's words as they are heard, held 3 s after the utterance ends: small and gray, unlike the model's captions.
	NSString *t = self.working ? @"Working" : self.status;
	if (self.heard.length && (!self.heardFinal || -self.heardAt.timeIntervalSinceNow < 3)) t = self.heard;
	else if (self.task || self.trouble.length) t = nil;
	if (t.length > 160) t = [@"…" stringByAppendingString:[t substringFromIndex:t.length - 160]];
	if (t.length) top = whitePill(t, [NSColor colorWithWhite:0.43 alpha:1], cx, top, W * 0.3) + 4;
	if (self.hint.length) whitePill(self.hint, [NSColor colorWithWhite:0.11 alpha:1], cx, top, W * 0.4);
	double now = NSDate.date.timeIntervalSince1970;
	cx = NSMidX(markPanel.frame);
	if (self.listening || self.thinking) { // a blue glow; it breathes while listening
		double r = markR + 10 + (self.listening && !self.thinking ? 4 * sin(now * 4) : 0);
		NSGradient *g = [[NSGradient alloc] initWithColors:@[[NSColor colorWithSRGBRed:0.27 green:0.75 blue:1 alpha:0.85], [NSColor colorWithSRGBRed:0 green:0.53 blue:0.64 alpha:0]]];
		[g drawFromCenter:NSMakePoint(cx, markY) radius:0 toCenter:NSMakePoint(cx, markY) radius:r options:0];
	}
	NSBezierPath *disc = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(cx - markR, markY - markR, 2 * markR, 2 * markR)];
	[NSColor.whiteColor setFill], [disc fill];
	[hairline() setStroke], [disc stroke];
	[markImage drawInRect:NSMakeRect(cx - 12, markY - 12, 24, 24) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1 respectFlipped:YES hints:nil];
	if (self.thinking) { // a light ring turns around the mark
		double a = fmod(now * 360, 360);
		NSBezierPath *ring = [NSBezierPath bezierPath];
		[ring appendBezierPathWithArcWithCenter:NSMakePoint(cx, markY) radius:markR + 3 startAngle:a endAngle:a + 300 clockwise:NO];
		ring.lineWidth = 2;
		[[NSColor colorWithSRGBRed:0.47 green:0.86 blue:1 alpha:0.95] setStroke];
		[ring stroke];
	}
}
@end

// TaskView is the oldest open task with a stop button; a click on it stops all tasks.
@interface TaskView : NSView
@property NSString *task;
@end

// own is true for a click OpenDive itself posted (input_darwin.c mark): the model cannot see these
// panels (left out of the capture), so its clicks that land on them must do nothing.
static BOOL own(NSEvent *e) { return CGEventGetIntegerValueField(e.CGEvent, kCGEventSourceUserData) == 0x0D17E; }
extern void odTaskStop(void);

static NSDictionary *goalFont(void) {
	return @{NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold], NSForegroundColorAttributeName: [NSColor colorWithWhite:0.11 alpha:1]};
}

@implementation TaskView
- (BOOL)isFlipped { return YES; }
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (void)mouseDown:(NSEvent *)e { if (!own(e)) odTaskStop(); }
- (void)drawRect:(NSRect)r {
	NSRect b = self.bounds;
	[[NSColor colorWithWhite:1 alpha:0.96] setFill];
	[[NSBezierPath bezierPathWithRoundedRect:b xRadius:b.size.height / 2 yRadius:b.size.height / 2] fill];
	NSSize t = [self.task sizeWithAttributes:goalFont()];
	[self.task drawAtPoint:NSMakePoint(12, (b.size.height - t.height) / 2) withAttributes:goalFont()];
	double cx = b.size.width - 16, cy = b.size.height / 2; // stop: a dark disc with a white square
	[[NSColor colorWithWhite:0.07 alpha:1] setFill];
	[[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(cx - 8, cy - 8, 16, 16)] fill];
	[NSColor.whiteColor setFill];
	NSRectFill(NSMakeRect(cx - 3, cy - 3, 6, 6));
}
@end

// MarkView takes clicks on the mark: a click opens the typing field, a
// right-click or ctrl+click the menu (with Quit).
@interface MarkView : NSView
@end

extern void odMarkClick(int menu);

@implementation MarkView
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (void)mouseDown:(NSEvent *)e { if (!own(e)) odMarkClick((e.modifierFlags & NSEventModifierFlagControl) != 0); }
- (void)rightMouseDown:(NSEvent *)e { if (!own(e)) odMarkClick(1); }
@end

static NSPanel *inkPanel, *hudPanel, *taskPanel;
static NSPanel *pillPanel; // the tray's text field, nil when hidden
static NSView *pillStop;
static InkView *ink;
static HudView *hudView;
static TaskView *taskView;

static NSPanel *panel(NSView *v) {
	NSRect f = NSScreen.screens[0].frame;
	NSPanel *p = [[NSPanel alloc] initWithContentRect:f styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
	p.opaque = NO, p.backgroundColor = NSColor.clearColor, p.hasShadow = NO, p.ignoresMouseEvents = YES;
	p.hidesOnDeactivate = NO, p.canHide = NO; // the overlay stays when the user's app is the active one
	p.level = NSPopUpMenuWindowLevel; // ScreenCaptureKit cannot leave out a window at screen-saver level
	p.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorStationary |
		NSWindowCollectionBehaviorFullScreenAuxiliary | NSWindowCollectionBehaviorIgnoresCycle;
	v.frame = NSMakeRect(0, 0, f.size.width, f.size.height);
	p.contentView = v;
	[p orderFrontRegardless];
	return p;
}

static void showBusy(void) { [pillStop setValue:@(hudView.task || hudView.working) forKey:@"busy"]; }

void od_pill(void *win, void *stop) {
	pillPanel = (__bridge NSPanel *)win, pillStop = (__bridge NSView *)stop;
	NSRect s = NSScreen.screens[0].frame;
	double x = pillPanel ? NSMinX(pillPanel.frame) : NSMidX(s) - markR;
	[markPanel setFrame:NSMakeRect(x, NSMaxY(s) - markY - markR, 2 * markR, 2 * markR) display:NO];
	hudView.needsDisplay = YES;
	showBusy();
}

void od_overlay_init(const char *svg) {
	NSData *markSVG = [@(svg) dataUsingEncoding:NSUTF8StringEncoding];
	dispatch_sync(dispatch_get_main_queue(), ^{
		markImage = [[NSImage alloc] initWithData:markSVG];
		ink = [InkView new], hudView = [HudView new];
		inkPanel = panel(ink), hudPanel = panel(hudView);
		hudPanel.sharingType = NSWindowSharingNone; // the window filter alone lost it after some clicks
		taskView = [TaskView new], taskPanel = panel(taskView);
		taskPanel.ignoresMouseEvents = NO, taskPanel.sharingType = NSWindowSharingNone;
		[taskPanel orderOut:nil];
		MarkView *mark = [MarkView new];
		markPanel = panel(mark);
		od_pill(NULL, NULL);
		mark.frame = NSMakeRect(0, 0, 2 * markR, 2 * markR);
		markPanel.ignoresMouseEvents = NO, markPanel.sharingType = NSWindowSharingNone;
		[hudPanel orderFrontRegardless]; // the HUD draws the mark over its click target
		// Redraw the HUD while something on it moves or fades, and the ink while a pen draws.
		[NSTimer scheduledTimerWithTimeInterval:1.0 / 30 repeats:YES block:^(NSTimer *t) {
			if (hudView.thinking || hudView.listening || (hudView.intentAt && -hudView.intentAt.timeIntervalSinceNow < 1.5) ||
				(hudView.saidAt && -hudView.saidAt.timeIntervalSinceNow < 8.5) ||
				(hudView.heardAt && -hudView.heardAt.timeIntervalSinceNow < 3.5)) hudView.needsDisplay = YES;
			if (ink.drawing) ink.needsDisplay = YES;
		}];
	});
}

// od_pass_click lets a press of ours at x,y fall through the pills and the
// mark to the app below, until its release: the model cannot see them, so its
// clicks are not for them.
void od_pass_click(double x, double y, int down) {
	void (^pass)(BOOL) = ^(BOOL on) { taskPanel.ignoresMouseEvents = on, markPanel.ignoresMouseEvents = on, pillPanel.ignoresMouseEvents = on; };
	if (!down) {
		dispatch_async(dispatch_get_main_queue(), ^{ pass(NO); });
		return;
	}
	__block BOOL hit;
	dispatch_sync(dispatch_get_main_queue(), ^{
		NSPoint p = NSMakePoint(x, NSMaxY(NSScreen.screens[0].frame) - y);
		hit = NSPointInRect(p, markPanel.frame) || NSPointInRect(p, pillPanel.frame) || (taskPanel.visible && NSPointInRect(p, taskPanel.frame));
		if (hit) pass(YES);
	});
	if (hit) usleep(50000); // the window server takes 5 to 20 ms to see it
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
		case 3: hudView.status = t, hudView.listening = x != 0, hudView.heard = nil; break;
		case 4: hudView.heard = t, hudView.heardFinal = x != 0, hudView.heardAt = NSDate.date; break;
		case 5: hudView.stats = t; break;
		case 6: hudView.hint = t; break;
		case 7: hudView.trouble = t; break;
		case 8: hudView.working = x != 0, showBusy(); break;
		}
		hudView.needsDisplay = YES;
	});
}

void od_task(const char *c) {
	NSString *t = @(c);
	dispatch_async(dispatch_get_main_queue(), ^{
		hudView.task = t.length > 0, hudView.needsDisplay = YES, showBusy();
		if (!t.length) {
			[taskPanel orderOut:nil];
			return;
		}
		taskView.task = t;
		NSRect s = NSScreen.screens[0].frame;
		double w = MAX(60, [t sizeWithAttributes:goalFont()].width + 46);
		[taskPanel setFrame:NSMakeRect(s.origin.x + (s.size.width - w) / 2, NSMaxY(s) - pillY - taskH, w, taskH) display:NO];
		taskView.frame = NSMakeRect(0, 0, w, taskH), taskView.needsDisplay = YES;
		[taskPanel orderFrontRegardless];
		[markPanel orderFrontRegardless];
		[hudPanel orderFrontRegardless]; // the mark over the pill; the HUD lets clicks through to it
	});
}
