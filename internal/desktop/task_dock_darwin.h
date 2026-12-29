#import <Cocoa/Cocoa.h>

// A local presentation of host-owned tasks. No runtime or task lifecycle lives
// in these windows; a task click recalls the original Worker workbench.
@interface BotTaskDock : NSObject
@property(copy) void (^openTask)(NSString *identifier);
@property(copy) void (^gesture)(NSString *name);
@property(readonly) NSPanel *window;
@property(readonly) NSPanel *promptWindow;
@property(readonly) NSUInteger count;
@property(copy, nonatomic) NSDictionary<NSString *, NSString *> *language;
// A temporary attachment menu keeps the entry clickable, but only a click
// expands it; opening the menu collapses any cards already on screen.
- (void)setDisplayMode:(int)mode;
- (void)updateHitAt:(NSPoint)point;
- (void)setTasks:(NSArray *)tasks;
- (void)placeWithPet:(NSRect)pet bounds:(NSRect)bounds visible:(BOOL)visible;
- (void)toggle;
- (void)setShortcutHeld:(BOOL)held;
- (void)stop;
@end
