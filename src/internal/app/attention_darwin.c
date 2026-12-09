// Dock attention for macOS (editor.attention_on_bell).
//
// See openfile_darwin.c for why this is a separate translation unit rather
// than a cgo preamble.
//
// All calls come from Go goroutines, so the AppKit work is queued onto the
// main thread asynchronously: blocking here could deadlock against a main
// thread that is itself waiting on Gio's event loop.

#import <Cocoa/Cocoa.h>

// State below is only touched on the main thread.

// Pending critical request.
static NSInteger snv_attention_request = 0;

// macOS ignores requestUserAttention from the active app, so a forced
// request while active hops the icon inside its Dock tile instead, until
// cleared or until the app is deactivated (then the Dock bounces it).
static NSTimer *snv_hop_timer = nil;
static CFAbsoluteTime snv_hop_start = 0;
static id snv_resign_observer = nil;

// One hop takes snv_hop_up seconds up and down, then rests until
// snv_hop_period; the icon is drawn at snv_hop_scale so it fits the tile.
static const CFTimeInterval snv_hop_up = 0.45;
static const CFTimeInterval snv_hop_period = 0.9;
static const CGFloat snv_hop_scale = 0.72;

@interface SNVHopView : NSView
@end

@implementation SNVHopView
- (void)drawRect:(NSRect)dirty {
    (void)dirty;
    NSImage *icon = [NSApp applicationIconImage];
    if (icon == nil) {
        return;
    }
    NSRect b = [self bounds];
    CGFloat w = b.size.width * snv_hop_scale, h = b.size.height * snv_hop_scale;
    CFTimeInterval t = fmod(CFAbsoluteTimeGetCurrent() - snv_hop_start, snv_hop_period);
    CGFloat lift = t < snv_hop_up ? sin(M_PI * t / snv_hop_up) * (b.size.height - h) : 0;
    NSRect r = NSMakeRect(b.origin.x + (b.size.width - w) / 2, b.origin.y + lift, w, h);
    [icon drawInRect:r fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1.0];
}
@end

static void snv_native_request(void) {
    if (snv_attention_request != 0) {
        [NSApp cancelUserAttentionRequest:snv_attention_request];
    }
    // Bounce until the app is activated (switched to).
    snv_attention_request = [NSApp requestUserAttention:NSCriticalRequest];
}

static void snv_stop_hop(void) {
    if (snv_hop_timer == nil) {
        return;
    }
    [snv_hop_timer invalidate];
    snv_hop_timer = nil;
    // Without a content view the tile falls back to the bundle icon, so
    // re-apply the per-instance one (see icon_darwin.c).
    NSImage *icon = [NSApp applicationIconImage];
    [[NSApp dockTile] setContentView:nil];
    [NSApp setApplicationIconImage:nil];
    [NSApp setApplicationIconImage:icon];
}

static void snv_start_hop(void) {
    if (snv_resign_observer == nil) {
        snv_resign_observer = [[NSNotificationCenter defaultCenter]
            addObserverForName:NSApplicationDidResignActiveNotification
                        object:nil
                         queue:[NSOperationQueue mainQueue]
                    usingBlock:^(NSNotification *note) {
                        (void)note;
                        if (snv_hop_timer != nil) {
                            snv_stop_hop();
                            snv_native_request();
                        }
                    }];
    }
    if (snv_hop_timer != nil) {
        return;
    }
    NSDockTile *tile = [NSApp dockTile];
    [tile setContentView:[[SNVHopView alloc] initWithFrame:NSMakeRect(0, 0, [tile size].width, [tile size].height)]];
    snv_hop_start = CFAbsoluteTimeGetCurrent();
    snv_hop_timer = [NSTimer scheduledTimerWithTimeInterval:1.0 / 30
                                                    repeats:YES
                                                      block:^(NSTimer *timer) {
                                                          (void)timer;
                                                          [[NSApp dockTile] display];
                                                      }];
    [[NSRunLoop mainRunLoop] addTimer:snv_hop_timer forMode:NSRunLoopCommonModes];
}

void snv_request_attention(int force) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if ([NSApp isActive]) {
            if (!force) {
                return;
            }
            snv_start_hop();
        } else {
            snv_native_request();
        }
        [[NSApp dockTile] setBadgeLabel:@"\u25CF"];
    });
}

void snv_clear_attention(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (snv_attention_request != 0) {
            [NSApp cancelUserAttentionRequest:snv_attention_request];
            snv_attention_request = 0;
        }
        snv_stop_hop();
        [[NSApp dockTile] setBadgeLabel:nil];
    });
}
