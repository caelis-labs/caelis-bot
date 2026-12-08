#import <Cocoa/Cocoa.h>

extern const CGFloat kBotCaptureTextPadX;
extern const CGFloat kBotCaptureTextPadY;
extern const CGFloat kBotCaptureTextCornerRadius;
extern const CGFloat kBotCaptureTextMinWidth;

NSFont *botCaptureTextFont(CGFloat strokeWidth);
NSColor *botCaptureTextBackdropColor(NSColor *ink);
NSRect botCaptureTextBoxRect(NSString *text, NSPoint origin, CGFloat strokeWidth, CGFloat maxWidth);

@interface BotCaptureDocument : NSObject
@property NSImage *image;
@property NSSize canvasSize;
@property CGFloat pixelScale;
@property NSRect selection;
@property NSMutableArray<NSDictionary *> *marks;
@property NSMutableArray<NSDictionary *> *redoMarks;
@property NSInteger hiddenMarkIndex;
@property NSArray<NSValue *> *windows;
@property NSString *applicationName;
@property NSString *windowTitle;
@property NSString *capturedAt;
@property NSString *source;
@property NSString *note;
@property NSString *identifier;
@property NSString *outcome;
@property(readonly) BOOL canUndo;
@property(readonly) BOOL canRedo;
- (instancetype)init;
- (void)addMark:(NSDictionary *)mark;
- (void)replaceMarkAtIndex:(NSUInteger)index withMark:(NSDictionary *)mark;
- (void)removeMarkAtIndex:(NSUInteger)index;
- (void)clearMarks;
- (NSInteger)hitTestTextMarkAtPoint:(NSPoint)point;
- (NSInteger)hitTestMarkAtPoint:(NSPoint)point;
- (NSRect)boundsForMark:(NSDictionary *)mark;
- (NSDictionary *)translatedMark:(NSDictionary *)mark dx:(CGFloat)dx dy:(CGFloat)dy withinRect:(NSRect)bounds;
- (void)undo;
- (void)redo;
- (void)drawMarks;
- (NSBitmapImageRep *)renderWithMaximumEdge:(CGFloat)edge;
- (BOOL)noteWithinLimit;
- (NSDictionary *)writeToRoot:(NSString *)root error:(NSError **)error;
@end
