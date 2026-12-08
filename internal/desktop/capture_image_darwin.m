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
static NSArray<NSValue *> *brushPointsForMark(NSDictionary *mark) {
    NSArray<NSValue *> *points=mark[@"points"];
    if(points.count>0)return points;
    if(mark[@"a"]&&mark[@"b"])return @[mark[@"a"],mark[@"b"]];
    if(mark[@"a"])return @[mark[@"a"]];
    return @[];
}
static CGFloat pointToSegmentDistance(NSPoint p,NSPoint a,NSPoint b) {
    CGFloat dx=b.x-a.x,dy=b.y-a.y;
    CGFloat lenSq=dx*dx+dy*dy;
    if(lenSq<=1e-6)return hypot(p.x-a.x,p.y-a.y);
    CGFloat t=MAX(0.0,MIN(1.0,((p.x-a.x)*dx+(p.y-a.y)*dy)/lenSq));
    return hypot(p.x-(a.x+t*dx),p.y-(a.y+t*dy));
}
static void arrowWingPoints(NSPoint a,NSPoint b,CGFloat width,NSPoint *w1,NSPoint *w2) {
    CGFloat angle=atan2(b.y-a.y,b.x-a.x),length=MAX(10.0,width*4.0);
    if(w1)*w1=NSMakePoint(b.x-length*cos(angle-0.5),b.y-length*sin(angle-0.5));
    if(w2)*w2=NSMakePoint(b.x-length*cos(angle+0.5),b.y-length*sin(angle+0.5));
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
        if(maxWidth<=0)maxWidth=MAX(1.0,self.canvasSize.width-a.x);
        NSRect box=botCaptureTextBoxRect(mark[@"text"]?:@"",a,width,maxWidth);
        if(NSPointInRect(point,NSInsetRect(box,-2,-2)))return i;
    }
    return -1;
}
- (NSRect)boundsForMark:(NSDictionary *)mark {
    NSString *kind=mark[@"kind"];
    CGFloat width=MAX(1.0,[mark[@"width"] doubleValue]);
    if([kind isEqual:@"text"]) {
        NSPoint a=[mark[@"a"] pointValue];
        CGFloat maxWidth=[mark[@"maxWidth"] doubleValue];
        if(maxWidth<=0)maxWidth=MAX(1.0,self.canvasSize.width-a.x);
        return botCaptureTextBoxRect(mark[@"text"]?:@"",a,width,maxWidth);
    }
    if([kind isEqual:@"brush"]) {
        NSArray<NSValue *> *points=brushPointsForMark(mark);
        if(!points.count)return NSZeroRect;
        CGFloat minX=CGFLOAT_MAX,minY=CGFLOAT_MAX,maxX=-CGFLOAT_MAX,maxY=-CGFLOAT_MAX;
        for(NSValue *v in points) {
            NSPoint p=v.pointValue;
            if(p.x<minX)minX=p.x;
            if(p.y<minY)minY=p.y;
            if(p.x>maxX)maxX=p.x;
            if(p.y>maxY)maxY=p.y;
        }
        CGFloat pad=MAX(1.0,width/2.0);
        return NSMakeRect(minX-pad,minY-pad,MAX(width,maxX-minX+pad*2.0),MAX(width,maxY-minY+pad*2.0));
    }
    if([kind isEqual:@"arrow"]) {
        NSPoint a=[mark[@"a"] pointValue],b=[mark[@"b"] pointValue],w1=NSZeroPoint,w2=NSZeroPoint;
        arrowWingPoints(a,b,width,&w1,&w2);
        CGFloat minX=MIN(MIN(a.x,b.x),MIN(w1.x,w2.x));
        CGFloat maxX=MAX(MAX(a.x,b.x),MAX(w1.x,w2.x));
        CGFloat minY=MIN(MIN(a.y,b.y),MIN(w1.y,w2.y));
        CGFloat maxY=MAX(MAX(a.y,b.y),MAX(w1.y,w2.y));
        CGFloat pad=MAX(1.0,width/2.0);
        return NSMakeRect(minX-pad,minY-pad,MAX(width,maxX-minX+pad*2.0),MAX(width,maxY-minY+pad*2.0));
    }
    return markRect(mark);
}
- (BOOL)mark:(NSDictionary *)mark hitsPoint:(NSPoint)point {
    NSString *kind=mark[@"kind"];
    CGFloat width=MAX(1.0,[mark[@"width"] doubleValue]);
    CGFloat strokeTol=MAX(6.0,width/2.0+4.0);
    if([kind isEqual:@"text"]) {
        NSRect box=[self boundsForMark:mark];
        return NSPointInRect(point,NSInsetRect(box,-2.0,-2.0));
    }
    if([kind isEqual:@"brush"]) {
        NSArray<NSValue *> *points=brushPointsForMark(mark);
        if(points.count==1) {
            NSPoint p0=points[0].pointValue;
            return hypot(point.x-p0.x,point.y-p0.y)<=strokeTol;
        }
        for(NSUInteger k=0;k+1<points.count;k++) {
            if(pointToSegmentDistance(point,points[k].pointValue,points[k+1].pointValue)<=strokeTol)return YES;
        }
        return NO;
    }
    if([kind isEqual:@"rectangle"]) {
        NSRect r=markRect(mark);
        CGFloat rectTol=MAX(7.0,width/2.0+4.0);
        if(!NSPointInRect(point,NSInsetRect(r,-rectTol,-rectTol)))return NO;
        if(r.size.width<=rectTol*2.0 || r.size.height<=rectTol*2.0)return YES;
        NSPoint tl=NSMakePoint(NSMinX(r),NSMinY(r)),tr=NSMakePoint(NSMaxX(r),NSMinY(r));
        NSPoint br=NSMakePoint(NSMaxX(r),NSMaxY(r)),bl=NSMakePoint(NSMinX(r),NSMaxY(r));
        CGFloat dist=MIN(MIN(pointToSegmentDistance(point,tl,tr),pointToSegmentDistance(point,tr,br)),
                         MIN(pointToSegmentDistance(point,br,bl),pointToSegmentDistance(point,bl,tl)));
        return dist<=rectTol;
    }
    if([kind isEqual:@"mosaic"] || [kind isEqual:@"redact"]) {
        return NSPointInRect(point,NSInsetRect(markRect(mark),-2.0,-2.0));
    }
    // Arrow: shaft or arrowhead wings.
    NSPoint a=[mark[@"a"] pointValue],b=[mark[@"b"] pointValue],w1=NSZeroPoint,w2=NSZeroPoint;
    arrowWingPoints(a,b,width,&w1,&w2);
    CGFloat dist=MIN(pointToSegmentDistance(point,a,b),MIN(pointToSegmentDistance(point,w1,b),pointToSegmentDistance(point,w2,b)));
    return dist<=strokeTol;
}
- (NSInteger)hitTestMarkAtPoint:(NSPoint)point {
    // Match visual paint order: redact marks always render on top of other marks.
    for(NSInteger pass=0;pass<2;pass++) {
        BOOL wantRedact=(pass==0);
        for(NSInteger i=(NSInteger)self.marks.count-1;i>=0;i--) {
            if(i==self.hiddenMarkIndex)continue;
            NSDictionary *mark=self.marks[i];
            BOOL isRedact=[mark[@"kind"] isEqual:@"redact"];
            if(isRedact!=wantRedact)continue;
            if([self mark:mark hitsPoint:point])return i;
        }
    }
    return -1;
}
- (NSDictionary *)translatedMark:(NSDictionary *)mark dx:(CGFloat)dx dy:(CGFloat)dy withinRect:(NSRect)bounds {
    if(!mark)return nil;
    CGFloat cdx=dx,cdy=dy;
    if(!NSIsEmptyRect(bounds)) {
        NSRect box=[self boundsForMark:mark];
        if(box.size.width<=bounds.size.width) {
            cdx=MAX(NSMinX(bounds)-NSMinX(box),MIN(NSMaxX(bounds)-NSMaxX(box),cdx));
        } else {
            cdx=MAX(NSMinX(bounds)-NSMaxX(box)+12.0,MIN(NSMaxX(bounds)-NSMinX(box)-12.0,cdx));
        }
        if(box.size.height<=bounds.size.height) {
            cdy=MAX(NSMinY(bounds)-NSMinY(box),MIN(NSMaxY(bounds)-NSMaxY(box),cdy));
        } else {
            cdy=MAX(NSMinY(bounds)-NSMaxY(box)+12.0,MIN(NSMaxY(bounds)-NSMinY(box)-12.0,cdy));
        }
    }
    NSMutableDictionary *copy=[mark mutableCopy];
    NSPoint a=[mark[@"a"] pointValue],b=[mark[@"b"] pointValue];
    NSPoint nextA=NSMakePoint(a.x+cdx,a.y+cdy),nextB=NSMakePoint(b.x+cdx,b.y+cdy);
    copy[@"a"]=[NSValue valueWithPoint:nextA];
    copy[@"b"]=[NSValue valueWithPoint:nextB];
    NSString *kind=mark[@"kind"];
    if([kind isEqual:@"brush"]) {
        NSArray<NSValue *> *points=brushPointsForMark(mark);
        NSMutableArray<NSValue *> *moved=[NSMutableArray arrayWithCapacity:points.count];
        for(NSValue *v in points) {
            NSPoint p=v.pointValue;
            [moved addObject:[NSValue valueWithPoint:NSMakePoint(p.x+cdx,p.y+cdy)]];
        }
        copy[@"points"]=[moved copy];
        if(moved.count>0) {
            copy[@"a"]=moved.firstObject;
            copy[@"b"]=moved.lastObject;
        }
    } else if([kind isEqual:@"text"] && !NSIsEmptyRect(bounds)) {
        NSRect box=[self boundsForMark:mark];
        CGFloat avail=MAX(1.0,NSMaxX(bounds)-nextA.x);
        CGFloat origMax=[mark[@"maxWidth"] doubleValue];
        if(origMax<=0)origMax=avail;
        copy[@"maxWidth"]=@(MAX(MIN(box.size.width,avail),MIN(origMax,avail)));
        copy[@"b"]=[NSValue valueWithPoint:nextA];
    }
    return [copy copy];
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
            if(maxWidth<=0)maxWidth=MAX(1.0,self.canvasSize.width-a.x);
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
        } else if([kind isEqual:@"brush"]) {
            NSArray<NSValue *> *points=brushPointsForMark(mark);
            if(!points.count)continue;
            CGFloat strokeW=MAX(1.0,width);
            if(points.count==1) {
                NSPoint p0=points[0].pointValue;
                CGFloat rad=strokeW/2.0;
                [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(p0.x-rad,p0.y-rad,strokeW,strokeW)] fill];
            } else {
                NSBezierPath *path=[NSBezierPath new];
                path.lineWidth=strokeW;path.lineCapStyle=NSLineCapStyleRound;path.lineJoinStyle=NSLineJoinStyleRound;
                NSPoint p0=points[0].pointValue;
                [path moveToPoint:p0];
                if(points.count==2) {
                    [path lineToPoint:points[1].pointValue];
                } else {
                    NSPoint prev=p0;
                    for(NSUInteger k=1;k+1<points.count;k++) {
                        NSPoint ctrl=points[k].pointValue;
                        NSPoint next=points[k+1].pointValue;
                        NSPoint mid=NSMakePoint((ctrl.x+next.x)/2.0,(ctrl.y+next.y)/2.0);
                        NSPoint c1=NSMakePoint(prev.x+(2.0/3.0)*(ctrl.x-prev.x),prev.y+(2.0/3.0)*(ctrl.y-prev.y));
                        NSPoint c2=NSMakePoint(mid.x+(2.0/3.0)*(ctrl.x-mid.x),mid.y+(2.0/3.0)*(ctrl.y-mid.y));
                        [path curveToPoint:mid controlPoint1:c1 controlPoint2:c2];
                        prev=mid;
                    }
                    [path lineToPoint:points.lastObject.pointValue];
                }
                [path stroke];
            }
        } else {
            NSBezierPath *path=[NSBezierPath new];path.lineWidth=width;path.lineCapStyle=NSLineCapStyleRound;path.lineJoinStyle=NSLineJoinStyleRound;
            if([kind isEqual:@"rectangle"]) [path appendBezierPathWithRect:r];
            else {
                [path moveToPoint:a];[path lineToPoint:b];
                NSPoint w1=NSZeroPoint,w2=NSZeroPoint;
                arrowWingPoints(a,b,width,&w1,&w2);
                [path moveToPoint:w1];[path lineToPoint:b];[path lineToPoint:w2];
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
