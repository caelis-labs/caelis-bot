//go:build darwin && cgo
#import "capture_image_darwin.h"
#include <math.h>

const CGFloat kBotCaptureTextPadX = 6.0;
const CGFloat kBotCaptureTextPadY = 4.0;
const CGFloat kBotCaptureTextCornerRadius = 6.0;
const CGFloat kBotCaptureTextMinWidth = 80.0;

NSFont *botCaptureTextFont(CGFloat strokeWidth) {
    return [NSFont systemFontOfSize:MAX(14.0, strokeWidth * 5.0) weight:NSFontWeightSemibold];
}

NSColor *botCaptureTextBackdropColor(NSColor *ink) {
    NSColor *srgb = [(ink ?: NSColor.systemRedColor) colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
    CGFloat r = srgb ? srgb.redComponent : 0.9;
    CGFloat g = srgb ? srgb.greenComponent : 0.2;
    CGFloat b = srgb ? srgb.blueComponent : 0.2;
    CGFloat luminance = 0.2126 * r + 0.7152 * g + 0.0722 * b;
    if (luminance > 0.55) {
        return [NSColor colorWithSRGBRed:0.10 green:0.12 blue:0.15 alpha:0.86];
    }
    return [NSColor colorWithSRGBRed:0.99 green:0.99 blue:1.00 alpha:0.90];
}

static NSDictionary<NSAttributedStringKey, id> *botCaptureTextAttributes(CGFloat strokeWidth, NSColor *color) {
    NSMutableParagraphStyle *style = [NSMutableParagraphStyle new];
    style.lineBreakMode = NSLineBreakByWordWrapping;
    return @{
        NSFontAttributeName: botCaptureTextFont(strokeWidth),
        NSForegroundColorAttributeName: color ?: NSColor.systemRedColor,
        NSParagraphStyleAttributeName: style,
    };
}

static void botCaptureLayoutText(NSString *text, CGFloat strokeWidth, NSColor *color, CGFloat maxWidth,
                                 NSTextStorage **outStorage, NSLayoutManager **outLayout, NSTextContainer **outContainer, NSSize *outContentSize) {
    CGFloat contentLimit = MAX(1.0, (maxWidth > 0 ? maxWidth : 400.0) - kBotCaptureTextPadX * 2.0);
    NSTextStorage *storage = [[NSTextStorage alloc] initWithString:text ?: @"" attributes:botCaptureTextAttributes(strokeWidth, color)];
    NSLayoutManager *layout = [NSLayoutManager new];
    NSTextContainer *container = [[NSTextContainer alloc] initWithContainerSize:NSMakeSize(contentLimit, CGFLOAT_MAX)];
    container.lineFragmentPadding = 0;
    [layout addTextContainer:container];
    [storage addLayoutManager:layout];
    [layout ensureLayoutForTextContainer:container];
    NSRect used = [layout usedRectForTextContainer:container];
    NSRect extra = layout.extraLineFragmentRect;
    if (!NSIsEmptyRect(extra)) {
        used = NSUnionRect(used, extra);
    }
    if (used.size.height <= 0) {
        used.size.height = ceil([layout defaultLineHeightForFont:botCaptureTextFont(strokeWidth)]);
    }
    if (outStorage) *outStorage = storage;
    if (outLayout) *outLayout = layout;
    if (outContainer) *outContainer = container;
    if (outContentSize) *outContentSize = NSMakeSize(ceil(used.size.width), ceil(used.size.height));
}

NSRect botCaptureTextBoxRect(NSString *text, NSPoint origin, CGFloat strokeWidth, CGFloat maxWidth) {
    NSSize content = NSZeroSize;
    botCaptureLayoutText(text, strokeWidth, nil, maxWidth, nil, nil, nil, &content);
    CGFloat w = MAX(1.0, content.width) + kBotCaptureTextPadX * 2.0;
    CGFloat h = MAX(1.0, content.height) + kBotCaptureTextPadY * 2.0;
    return NSMakeRect(origin.x, origin.y, w, h);
}

// Match screeninput's UTF-8 limits. Optional OS metadata may be shortened;
// user-authored notes must remain intact for correction instead of truncation.
static NSString *boundedUTF8(NSString *value, NSUInteger maximum) {
    NSData *data=[(value?:@"") dataUsingEncoding:NSUTF8StringEncoding];
    if(data.length<=maximum)return value?:@"";
    while(maximum>0) {
        NSString *prefix=[[NSString alloc] initWithData:[data subdataWithRange:NSMakeRange(0,maximum)] encoding:NSUTF8StringEncoding];
        if(prefix)return prefix;
        maximum--;
    }
    return @"";
}

static NSRect markRect(NSDictionary *mark) {
    NSPoint a=[mark[@"a"] pointValue],b=[mark[@"b"] pointValue];
    return NSMakeRect(MIN(a.x,b.x),MIN(a.y,b.y),fabs(a.x-b.x),fabs(a.y-b.y));
}
static NSBitmapImageRep *bitmap(NSInteger width,NSInteger height) {
    return [[NSBitmapImageRep alloc] initWithBitmapDataPlanes:NULL pixelsWide:MAX(1,width) pixelsHigh:MAX(1,height)
        bitsPerSample:8 samplesPerPixel:4 hasAlpha:YES isPlanar:NO colorSpaceName:NSCalibratedRGBColorSpace bytesPerRow:0 bitsPerPixel:0];
}

@interface BotCaptureDocument ()
@property NSMutableArray<NSArray<NSDictionary *> *> *undoStack;
@property NSMutableArray<NSArray<NSDictionary *> *> *redoStack;
@end

@implementation BotCaptureDocument
- (instancetype)init {
    if((self=[super init])) {
        _marks=[NSMutableArray new];_redoMarks=[NSMutableArray new];
        _undoStack=[NSMutableArray new];_redoStack=[NSMutableArray new];
        _hiddenMarkIndex=-1;
        _windows=@[];
        _source=@"screen";_note=@"";_applicationName=@"";_windowTitle=@"";
        _capturedAt=[[NSISO8601DateFormatter new] stringFromDate:NSDate.date];
        _pixelScale=1;_outcome=@"draft";
    }
    return self;
}
- (BOOL)canUndo { return self.undoStack.count > 0 || self.marks.count > 0; }
- (BOOL)canRedo { return self.redoStack.count > 0 || self.redoMarks.count > 0; }
- (void)pushUndoSnapshot {
    [self.undoStack addObject:[self.marks copy]];
    [self.redoStack removeAllObjects];
    [self.redoMarks removeAllObjects];
    self.identifier=nil;
}
- (void)addMark:(NSDictionary *)mark {
    [self pushUndoSnapshot];
    [self.marks addObject:mark];
}
- (void)replaceMarkAtIndex:(NSUInteger)index withMark:(NSDictionary *)mark {
    if(index>=self.marks.count||!mark)return;
    [self pushUndoSnapshot];
    self.marks[index]=mark;
}
- (void)removeMarkAtIndex:(NSUInteger)index {
    if(index>=self.marks.count)return;
    [self pushUndoSnapshot];
    [self.marks removeObjectAtIndex:index];
}
- (void)clearMarks {
    [self.marks removeAllObjects];
    [self.redoMarks removeAllObjects];
    [self.undoStack removeAllObjects];
    [self.redoStack removeAllObjects];
    self.hiddenMarkIndex=-1;
    self.identifier=nil;
}
- (NSInteger)hitTestTextMarkAtPoint:(NSPoint)point {
    for(NSInteger i=(NSInteger)self.marks.count-1;i>=0;i--) {
        if(i==self.hiddenMarkIndex)continue;
        NSDictionary *mark=self.marks[i];
        if(![mark[@"kind"] isEqual:@"text"])continue;
        NSPoint a=[mark[@"a"] pointValue];
        CGFloat width=[mark[@"width"] doubleValue];
        CGFloat maxWidth=[mark[@"maxWidth"] doubleValue];
        if(maxWidth<=0)maxWidth=MAX(kBotCaptureTextMinWidth,self.canvasSize.width-a.x);
        NSRect box=botCaptureTextBoxRect(mark[@"text"]?:@"",a,width,maxWidth);
        if(NSPointInRect(point,NSInsetRect(box,-2,-2)))return i;
    }
    return -1;
}
- (void)undo {
    if(self.undoStack.count) {
        [self.redoStack addObject:[self.marks copy]];
        [self.marks setArray:self.undoStack.lastObject];
        [self.undoStack removeLastObject];
        self.identifier=nil;
        return;
    }
    if(!self.marks.count)return;
    [self.redoMarks addObject:self.marks.lastObject];[self.marks removeLastObject];self.identifier=nil;
}
- (void)redo {
    if(self.redoStack.count) {
        [self.undoStack addObject:[self.marks copy]];
        [self.marks setArray:self.redoStack.lastObject];
        [self.redoStack removeLastObject];
        self.identifier=nil;
        return;
    }
    if(!self.redoMarks.count)return;
    [self.marks addObject:self.redoMarks.lastObject];[self.redoMarks removeLastObject];self.identifier=nil;
}
- (void)drawMarks {
    NSMutableArray<NSDictionary *> *visible=[NSMutableArray arrayWithCapacity:self.marks.count];
    for(NSUInteger i=0;i<self.marks.count;i++) {
        if((NSInteger)i==self.hiddenMarkIndex)continue;
        [visible addObject:self.marks[i]];
    }
    // Opaque privacy masks are always last, including after overlapping mosaic.
    NSArray *ordered=[visible sortedArrayUsingComparator:^NSComparisonResult(NSDictionary *a,NSDictionary *b) {
        BOOL ar=[a[@"kind"] isEqual:@"redact"],br=[b[@"kind"] isEqual:@"redact"];
        return ar==br?NSOrderedSame:(ar?NSOrderedDescending:NSOrderedAscending);
    }];
    for(NSDictionary *mark in ordered) {
        NSString *kind=mark[@"kind"];
        NSPoint a=[mark[@"a"] pointValue],b=[mark[@"b"] pointValue];
        NSRect r=markRect(mark);
        CGFloat width=[mark[@"width"] doubleValue];
        NSColor *color=mark[@"color"]?:NSColor.systemRedColor;
        [color setStroke];[color setFill];
        if([kind isEqual:@"text"]) {
            NSString *text=mark[@"text"]?:@"";
            if(!text.length)continue;
            CGFloat maxWidth=[mark[@"maxWidth"] doubleValue];
            if(maxWidth<=0)maxWidth=MAX(kBotCaptureTextMinWidth,self.canvasSize.width-a.x);
            NSTextStorage *storage=nil;NSLayoutManager *layout=nil;NSTextContainer *container=nil;NSSize content=NSZeroSize;
            botCaptureLayoutText(text,width,color,maxWidth,&storage,&layout,&container,&content);
            NSRect box=NSMakeRect(a.x,a.y,MAX(1.0,content.width)+kBotCaptureTextPadX*2.0,MAX(1.0,content.height)+kBotCaptureTextPadY*2.0);
            [botCaptureTextBackdropColor(color) setFill];
            [[NSBezierPath bezierPathWithRoundedRect:box xRadius:kBotCaptureTextCornerRadius yRadius:kBotCaptureTextCornerRadius] fill];
            NSRange glyphs=[layout glyphRangeForTextContainer:container];
            [layout drawGlyphsForGlyphRange:glyphs atPoint:NSMakePoint(a.x+kBotCaptureTextPadX,a.y+kBotCaptureTextPadY)];
            (void)storage;
        } else if([kind isEqual:@"redact"]) {
            [NSColor.blackColor setFill];NSRectFill(NSInsetRect(r,-1,-1));
        } else if([kind isEqual:@"mosaic"]) {
            // Downsample the source region, then nearest-neighbour enlarge.
            NSInteger w=MAX(1,ceil(r.size.width/12)),h=MAX(1,ceil(r.size.height/12));
            NSBitmapImageRep *rep=bitmap(w,h);
            NSGraphicsContext *old=NSGraphicsContext.currentContext;
            NSGraphicsContext *small=[NSGraphicsContext graphicsContextWithBitmapImageRep:rep];
            NSGraphicsContext.currentContext=small;
            // NSImage source rectangles are bottom-left even in a flipped view.
            NSRect source=NSMakeRect(r.origin.x,self.canvasSize.height-NSMaxY(r),r.size.width,r.size.height);
            [self.image drawInRect:NSMakeRect(0,0,w,h) fromRect:source operation:NSCompositingOperationCopy fraction:1 respectFlipped:NO hints:nil];
            NSGraphicsContext.currentContext=old;
            NSImage *pixelated=[[NSImage alloc] initWithSize:NSMakeSize(w,h)];[pixelated addRepresentation:rep];
            NSImageInterpolation previous=old.imageInterpolation;old.imageInterpolation=NSImageInterpolationNone;
            [pixelated drawInRect:NSInsetRect(r,-0.5,-0.5) fromRect:NSZeroRect operation:NSCompositingOperationCopy fraction:1 respectFlipped:YES hints:nil];
            old.imageInterpolation=previous;
        } else {
            NSBezierPath *path=[NSBezierPath new];path.lineWidth=width;path.lineCapStyle=NSLineCapStyleRound;path.lineJoinStyle=NSLineJoinStyleRound;
            if([kind isEqual:@"rectangle"]) [path appendBezierPathWithRect:r];
            else {
                [path moveToPoint:a];[path lineToPoint:b];
                CGFloat angle=atan2(b.y-a.y,b.x-a.x),length=MAX(10,width*4);
                [path moveToPoint:NSMakePoint(b.x-length*cos(angle-0.5),b.y-length*sin(angle-0.5))];
                [path lineToPoint:b];[path lineToPoint:NSMakePoint(b.x-length*cos(angle+0.5),b.y-length*sin(angle+0.5))];
            }
            [path stroke];
        }
    }
}
- (NSBitmapImageRep *)renderWithMaximumEdge:(CGFloat)edge {
    NSRect region=self.selection;
    if(region.size.width<=0 || region.size.height<=0)return nil;
    CGFloat scale=self.pixelScale;
    if(edge>0)scale=MIN(scale,edge/MAX(region.size.width,region.size.height));
    NSInteger w=MAX(1,llround(region.size.width*scale)),h=MAX(1,llround(region.size.height*scale));
    NSBitmapImageRep *rep=bitmap(w,h);
    NSGraphicsContext *old=NSGraphicsContext.currentContext;
    NSGraphicsContext *target=[NSGraphicsContext graphicsContextWithBitmapImageRep:rep];
    CGContextRef cg=target.CGContext;
    CGContextTranslateCTM(cg,0,h);CGContextScaleCTM(cg,(CGFloat)w/region.size.width,-(CGFloat)h/region.size.height);
    CGContextTranslateCTM(cg,-region.origin.x,-region.origin.y);
    NSGraphicsContext.currentContext=[NSGraphicsContext graphicsContextWithCGContext:cg flipped:YES];
    [self.image drawInRect:NSMakeRect(0,0,self.canvasSize.width,self.canvasSize.height) fromRect:NSZeroRect operation:NSCompositingOperationCopy fraction:1 respectFlipped:YES hints:nil];
    [self drawMarks];
    NSGraphicsContext.currentContext=old;
    return rep;
}
- (BOOL)noteWithinLimit {
    NSData *data=[(self.note?:@"") dataUsingEncoding:NSUTF8StringEncoding];
    return data && data.length<=4096;
}
- (NSDictionary *)writeToRoot:(NSString *)root error:(NSError **)error {
    if(![self noteWithinLimit]) {
        if(error)*error=[NSError errorWithDomain:@"CaelisCapture" code:1 userInfo:@{NSLocalizedDescriptionKey:@"Note exceeds 4096 UTF-8 bytes"}];
        return nil;
    }
    if(!self.identifier.length)self.identifier=NSUUID.UUID.UUIDString;
    NSString *dir=[root stringByAppendingPathComponent:self.identifier];
    if(![NSFileManager.defaultManager createDirectoryAtPath:dir withIntermediateDirectories:YES attributes:@{NSFilePosixPermissions:@0700} error:error])return nil;
    CGFloat edge=MAX(self.selection.size.width,self.selection.size.height)*self.pixelScale;
    NSData *crop=nil;
    for(int i=0;i<12;i++) {
        crop=[[self renderWithMaximumEdge:edge] representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
        if(crop.length<=8*1024*1024)break;
        edge*=0.8;
    }
    if(!crop || crop.length>8*1024*1024)return nil;
    if(![crop writeToFile:[dir stringByAppendingPathComponent:@"selection.png"] options:NSDataWritingAtomic error:error])return nil;
    NSDictionary *meta=@{@"version":@1,@"id":self.identifier,@"capturedAt":self.capturedAt,@"application":boundedUTF8(self.applicationName,512),@"windowTitle":boundedUTF8(self.windowTitle,2048),@"source":self.source,@"note":self.note?:@""};
    NSData *json=[NSJSONSerialization dataWithJSONObject:meta options:0 error:error];
    if(!json || ![json writeToFile:[dir stringByAppendingPathComponent:@"capture.json"] options:NSDataWritingAtomic error:error])return nil;
    for(NSString *file in @[@"selection.png",@"capture.json"]) {
        [NSFileManager.defaultManager setAttributes:@{NSFilePosixPermissions:@0600} ofItemAtPath:[dir stringByAppendingPathComponent:file] error:nil];
    }
    return meta;
}
@end
