//go:build darwin && cgo

#import "bubble_hover_darwin.h"

NSString *bot_bubble_style(BotBubbleLayout layout) {
    return [NSString stringWithFormat:
        @"{const root=document.documentElement;root.style.setProperty('--bubble-max-height','%gpx');"
         "root.style.setProperty('--bubble-tail-x','%gpx');root.dataset.bubblePlacement='%s';}",
        layout.maxHeight,layout.tailX,layout.placement];
}

@implementation BotBubbleSurface {
    NSTrackingArea *_hoverTracking;
    BOOL _hovered;
}
// The WKWebView fills the native window, including the transparent 6pt
// shadow inset. Pass its margins and rounded corners to the app underneath.
- (void)updateHitAt:(NSPoint)screenPoint {
    NSWindow *window=self.window;
    if(!window.visible)return;
    NSPoint point=[window convertPointFromScreen:screenPoint];
    NSRect body=NSInsetRect(self.bounds,6,6);
    CGFloat r=MIN(20,NSHeight(body)/2);
    CGFloat dx=MAX(0,fabs(point.x-NSMidX(body))-NSWidth(body)/2+r);
    CGFloat dy=MAX(0,fabs(point.y-NSMidY(body))-NSHeight(body)/2+r);
    BOOL margin=NSPointInRect(point,self.bounds) && dx*dx+dy*dy>r*r;
    if(window.ignoresMouseEvents!=margin)window.ignoresMouseEvents=margin;
}
- (BOOL)hovered { return _hovered; }
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (_hoverTracking) [self removeTrackingArea:_hoverTracking];
    _hoverTracking = [[NSTrackingArea alloc] initWithRect:NSZeroRect
        options:NSTrackingMouseEnteredAndExited|NSTrackingActiveAlways|NSTrackingInVisibleRect
        owner:self userInfo:nil];
    [self addTrackingArea:_hoverTracking];
}
- (void)setHovered:(BOOL)inside {
    if (_hovered == inside) return;
    _hovered = inside;
    if (self.hoverChanged) self.hoverChanged(inside);
}
- (void)mouseEntered:(NSEvent *)event {
    if (self.window.visible && self.window.onActiveSpace && !self.hidden) [self setHovered:YES];
}
- (void)mouseExited:(NSEvent *)event { [self setHovered:NO]; }
- (void)resetHover { [self setHovered:NO]; }
- (void)viewWillMoveToWindow:(NSWindow *)window {
    [self resetHover];
    [super viewWillMoveToWindow:window];
}
@end
