#import <Cocoa/Cocoa.h>
#include "bubble_layout.h"

NSString *bot_bubble_style(BotBubbleLayout layout);

// Passive reading must work even while another app owns keyboard focus.
@interface BotBubbleSurface : NSView
@property (copy) void (^hoverChanged)(BOOL inside);
@property (readonly) BOOL hovered;
- (void)resetHover;
- (void)updateHitAt:(NSPoint)screenPoint;
@end
