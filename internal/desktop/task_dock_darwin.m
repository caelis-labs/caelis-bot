//go:build darwin && cgo

#import "task_dock_darwin.h"
#import "task_dock_layout_darwin.h"
#import <QuartzCore/QuartzCore.h>

@interface BotTaskPanel : NSPanel
@end
@implementation BotTaskPanel
- (BOOL)canBecomeKeyWindow { return NO; }
- (BOOL)canBecomeMainWindow { return NO; }
@end

@interface BotTaskButton : NSButton
@property(copy) void (^hover)(BOOL);
@property BOOL hovered;
@property NSString *detail;
@property NSString *statusText;
@property NSString *statusSymbol;
@property BOOL prominent;
@property BOOL unobscured;
@property NSPoint downPoint;
@property BOOL pressed;
@property CAShapeLayer *spinner;
@property NSTrackingArea *tracking;
@property CALayer *progress;
@property NSArray<CALayer *> *dots;
@property BOOL loading;
@property BOOL reducedMotion;
- (void)updateProgress;
- (NSBezierPath *)pill;
@end

@interface BotTaskStack : NSView
@property NSTrackingArea *tracking;
@property BotTaskButton *selected;
@property BotTaskButton *front;
@property CGFloat stride;
@property BOOL growsUp;
@property NSArray<BotTaskButton *> *cards;
- (void)focusButton:(BotTaskButton *)button;
@end

@implementation BotTaskButton
- (BOOL)isFlipped { return NO; }
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if(self.tag>=0)return;
    if (self.tracking) [self removeTrackingArea:self.tracking];
    self.tracking = [[NSTrackingArea alloc] initWithRect:NSZeroRect options:NSTrackingMouseEnteredAndExited|NSTrackingActiveAlways|NSTrackingInVisibleRect owner:self userInfo:nil];
    [self addTrackingArea:self.tracking];
}
- (void)mouseEntered:(NSEvent *)event {
    self.hovered=YES;self.needsDisplay=YES;
    if(self.tag>=0) {
        [(BotTaskStack *)self.superview focusButton:self];
    }
    if(self.hover)self.hover(YES);
}
- (void)mouseExited:(NSEvent *)event {
    self.hovered=NO;self.needsDisplay=YES;
    if(self.hover)self.hover(NO);
}
// Match the product reading bubble (caelis.css). AppKit draws the same
// palette directly because the desktop dock has no embedded web renderer.
static NSColor *dockColor(BOOL dark, uint32_t light, uint32_t night, CGFloat alpha) {
    uint32_t hex=dark?night:light;
    return [NSColor colorWithSRGBRed:((hex>>16)&255)/255.0 green:((hex>>8)&255)/255.0 blue:(hex&255)/255.0 alpha:alpha];
}
- (BOOL)dark {
    return [[self.effectiveAppearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua,NSAppearanceNameDarkAqua]] isEqualToString:NSAppearanceNameDarkAqua];
}
- (NSBezierPath *)pill {
    NSRect rect=NSInsetRect(self.bounds,0.5,0.5);
    CGFloat radius=MIN(NSHeight(rect),NSWidth(rect))/2;
    return [NSBezierPath bezierPathWithRoundedRect:rect xRadius:radius yRadius:radius];
}
- (NSView *)hitTest:(NSPoint)point {
    return [[self pill] containsPoint:[self convertPoint:point fromView:self.superview]] ? [super hitTest:point] : nil;
}
- (void)viewDidChangeEffectiveAppearance {
    [super viewDidChangeEffectiveAppearance];
    [self updateProgress];
}
- (void)updateSpinner {
    if(!self.spinner) {
        self.wantsLayer=YES;
        self.spinner=[CAShapeLayer layer];
        self.spinner.lineWidth=1.6;
        self.spinner.lineCap=kCALineCapRound;
        self.spinner.fillColor=NSColor.clearColor.CGColor;
        CGMutablePathRef path=CGPathCreateMutable();
        CGPathAddArc(path,NULL,7,7,5.5,0.40,5.2,false);
        self.spinner.path=path;
        CGPathRelease(path);
        [self.layer addSublayer:self.spinner];
    }
    [CATransaction begin];[CATransaction setDisableActions:YES];
    self.spinner.frame=CGRectMake(10,NSMidY(self.bounds)-7,14,14);
    self.spinner.strokeColor=dockColor([self dark],0x5b5da8,0xa9aaf0,1).CGColor;
    self.spinner.hidden=!self.loading || (!self.prominent && !self.unobscured);
    if(self.spinner.hidden || self.reducedMotion) [self.spinner removeAnimationForKey:@"spin"];
    else if(![self.spinner animationForKey:@"spin"]) {
        CABasicAnimation *spin=[CABasicAnimation animationWithKeyPath:@"transform.rotation"];
        spin.toValue=@(-2*M_PI);spin.duration=1;spin.repeatCount=HUGE_VALF;
        [self.spinner addAnimation:spin forKey:@"spin"];
    }
    [CATransaction commit];
}
- (void)updateProgress {
    self.needsDisplay=YES;
    if(self.tag>=0){[self updateSpinner];return;}
    if(!self.progress) {
        self.wantsLayer=YES;self.progress=[CALayer layer];
        [self.layer addSublayer:self.progress];
        NSMutableArray *dots=[NSMutableArray new];
        for(NSUInteger i=0;i<3;i++){CALayer *dot=[CALayer layer];[self.progress addSublayer:dot];[dots addObject:dot];}
        self.dots=dots;
    }
    [CATransaction begin];[CATransaction setDisableActions:YES];
    self.progress.frame=self.bounds;
    CGFloat centerX=NSMidX(self.bounds),centerY=NSMidY(self.bounds);
    for(NSUInteger i=0;i<self.dots.count;i++) {
        CALayer *dot=self.dots[i];
        CGFloat size=4.5;
        dot.bounds=CGRectMake(0,0,size,size);dot.position=CGPointMake(centerX+((NSInteger)i-1)*8,centerY);
        dot.cornerRadius=size/2;dot.backgroundColor=NSColor.whiteColor.CGColor;
        dot.shadowColor=NSColor.blackColor.CGColor;dot.shadowRadius=1;dot.shadowOpacity=0.55;dot.shadowOffset=CGSizeMake(0,-0.5);
        dot.borderColor=[NSColor.blackColor colorWithAlphaComponent:0.25].CGColor;dot.borderWidth=0.5;
        dot.opacity=self.loading?0.7:0.45;
        NSString *key=self.reducedMotion?@"quiet-pulse":@"pulse";
        [dot removeAnimationForKey:self.reducedMotion?@"pulse":@"quiet-pulse"];
        if(self.loading && !self.progress.hidden) {
            if(![dot animationForKey:key]) {
                CAKeyframeAnimation *movement=[CAKeyframeAnimation animationWithKeyPath:@"transform.translation.y"];
                movement.duration=1.25;movement.values=@[@0,@3,@0,@0];movement.keyTimes=@[@0,@0.25,@0.5,@1];
                CAKeyframeAnimation *opacity=[CAKeyframeAnimation animationWithKeyPath:@"opacity"];
                opacity.duration=1.25;opacity.values=@[@0.35,@1,@0.35,@0.35];opacity.keyTimes=movement.keyTimes;
                CAAnimationGroup *pulse=[CAAnimationGroup animation];pulse.animations=self.reducedMotion?@[opacity]:@[movement,opacity];
                if(self.reducedMotion){opacity.duration=2.4;opacity.values=@[@0.6,@1,@0.6];opacity.keyTimes=@[@0,@0.5,@1];}
                pulse.duration=self.reducedMotion?2.4:1.25;pulse.repeatCount=HUGE_VALF;pulse.beginTime=CACurrentMediaTime()+i*0.14;
                pulse.timingFunction=[CAMediaTimingFunction functionWithName:kCAMediaTimingFunctionEaseInEaseOut];
                [dot addAnimation:pulse forKey:key];
            }
        } else [dot removeAnimationForKey:key];
    }
    [CATransaction commit];self.needsDisplay=YES;
}
- (void)mouseDown:(NSEvent *)event {
    if(self.tag<0){[super mouseDown:event];return;}
    [(BotTaskStack *)self.superview focusButton:self];
    self.pressed=self.enabled;
    self.downPoint=event.locationInWindow;
}
- (void)mouseUp:(NSEvent *)event {
    if(self.tag<0){[super mouseUp:event];return;}
    BOOL pressed=self.pressed;
    self.pressed=NO;
    NSPoint point=event.locationInWindow;
    if(!pressed || !self.enabled || hypot(point.x-self.downPoint.x,point.y-self.downPoint.y)>=6) return;
    if([[self pill] containsPoint:[self convertPoint:point fromView:nil]]) [self sendAction:self.action to:self.target];
}
- (void)mouseDragged:(NSEvent *)event {
    if(hypot(event.locationInWindow.x-self.downPoint.x,event.locationInWindow.y-self.downPoint.y)>=6) self.pressed=NO;
}
- (void)drawRect:(NSRect)dirty {
    if(self.tag<0)return;
    BOOL dark=[self dark];
    NSBezierPath *shape=[self pill];
    [dockColor(dark,0xffffff,0x212127,0.96) setFill];[shape fill];
    [dockColor(dark,0xe0e0e6,0x363640,1) setStroke];shape.lineWidth=1;[shape stroke];
    if(!self.prominent && !self.unobscured)return;

    if(!self.loading) {
        NSRect icon=NSMakeRect(10,NSMidY(self.bounds)-7,14,14);
        NSColor *color=dockColor(dark,0x63636c,0xa5a5b0,1);
        if([self.statusSymbol isEqual:@"checkmark.circle.fill"]) {
            // A single-color SF Symbols palette fills the check as well as
            // the circle. Give the two layers their own reading-bubble colors.
            [color setFill];
            [[NSBezierPath bezierPathWithOvalInRect:NSInsetRect(icon,1,1)] fill];
            NSBezierPath *check=[NSBezierPath bezierPath];
            [check moveToPoint:NSMakePoint(NSMinX(icon)+4,NSMidY(icon))];
            [check lineToPoint:NSMakePoint(NSMinX(icon)+6,NSMidY(icon)-2)];
            [check lineToPoint:NSMakePoint(NSMinX(icon)+10,NSMidY(icon)+2)];
            check.lineWidth=1.35;check.lineCapStyle=NSLineCapStyleRound;check.lineJoinStyle=NSLineJoinStyleRound;
            [dockColor(dark,0xffffff,0x212127,1) setStroke];
            [check stroke];
        } else {
            if([self.statusSymbol isEqual:@"exclamationmark.circle"]) color=dockColor(dark,0x996317,0xe6bc78,1);
            if([self.statusSymbol isEqual:@"xmark.circle"]) color=dockColor(dark,0xb33a38,0xf29f9b,1);
            NSImage *symbol=[NSImage imageWithSystemSymbolName:self.statusSymbol ?: @"circle" accessibilityDescription:nil];
            symbol=[symbol imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithPaletteColors:@[color]]];
            [symbol drawInRect:icon];
        }
    }
    NSMutableParagraphStyle *paragraph=[NSMutableParagraphStyle new];
    paragraph.lineBreakMode=NSLineBreakByTruncatingTail;
    NSFont *font=[NSFont systemFontOfSize:13 weight:NSFontWeightMedium];
    NSDictionary *style=@{NSFontAttributeName:font, NSForegroundColorAttributeName:dockColor(dark,0x1f1f24,0xf0f0f4,1), NSParagraphStyleAttributeName:paragraph};
    // The adjacent reader and accessibility label retain the original lines.
    NSString *title=[[self.detail componentsSeparatedByCharactersInSet:NSCharacterSet.newlineCharacterSet] componentsJoinedByString:@" "];
    [title drawWithRect:NSMakeRect(32,NSMidY(self.bounds)-8.5,NSWidth(self.bounds)-43,17)
               options:NSStringDrawingTruncatesLastVisibleLine attributes:style context:nil];
}
@end

@implementation BotTaskStack
- (void)focusButton:(BotTaskButton *)button {
    if(!button)return;
    NSUInteger index=[self.cards indexOfObjectIdenticalTo:button];if(index==NSNotFound)return;
    if(self.selected!=button)[self.selected mouseExited:[NSEvent new]];
    self.selected=button;
    if(button.prominent)return;
    if(self.stride<taskDockHeight) {
        NSMutableArray *depth=[NSMutableArray new];
        for(NSUInteger i=0;i<index;i++)[depth addObject:self.cards[i]];
        for(NSUInteger i=self.cards.count;i>index+1;i--)[depth addObject:self.cards[i-1]];
        [depth addObject:button];self.subviews=depth;
    }
    self.front.prominent=NO;
    [self.front updateProgress];
    self.front=button;button.prominent=YES;
    [button updateProgress];
}
- (void)updateTrackingAreas {
    [super updateTrackingAreas];if(self.tracking)[self removeTrackingArea:self.tracking];
    self.tracking=[[NSTrackingArea alloc] initWithRect:NSZeroRect options:NSTrackingMouseMoved|NSTrackingMouseEnteredAndExited|NSTrackingActiveAlways|NSTrackingInVisibleRect owner:self userInfo:nil];[self addTrackingArea:self.tracking];
}
- (void)mouseMoved:(NSEvent *)event {
    if(!self.cards.count)return;
    NSPoint point=[self convertPoint:event.locationInWindow fromView:nil];
    // Use fixed row centers for hover. Clicks still go through the actual
    // AppKit hit order, so a pill brought forward never retargets the press.
    CGFloat firstCenter=NSMidY(self.cards.firstObject.frame);
    NSUInteger index=taskDockIndexAtY(point.y,firstCenter,self.stride,self.growsUp,self.cards.count);
    BotTaskButton *button=self.cards[index];
    // A small deadband avoids alternating at a midpoint. Every row's center
    // stays outside its neighbors' deadbands, even in a very dense column.
    CGFloat margin=MIN(2,self.stride*0.15);
    if(self.selected && fabs(point.y-NSMidY(self.selected.frame))<=self.stride/2+margin &&
        [[self.selected pill] containsPoint:[self.selected convertPoint:point fromView:self]]) {
        button=self.selected;
    }
    if(![[button pill] containsPoint:[button convertPoint:point fromView:self]])button=nil;
    if(button!=self.selected) {
        if(button)[button mouseEntered:event];
        else {[self.selected mouseExited:event];self.selected=nil;}
    }
}
- (void)mouseEntered:(NSEvent *)event { [self mouseMoved:event]; }
- (void)mouseExited:(NSEvent *)event { [self.selected mouseExited:event];self.selected=nil; }
@end

@interface BotTaskDock ()
@property NSPanel *window;
@property(nonatomic) NSArray *tasks;
@property NSArray *pendingTasks;
@property BOOL expanded;
@property BOOL stackUp;
@property BOOL visible;
@property NSRect pet;
@property NSRect bounds;
@property NSTimer *openTimer;
@property NSTimer *closeTimer;
@property NSTimer *promptTimer;
@property NSTimer *openingTimer;
@property NSUInteger hoverGeneration;
@property NSArray<BotTaskButton *> *buttons;
@property NSString *opening;
@property(copy, nonatomic) NSDictionary *transitions;
@property NSString *openingMessage;
@property(nonatomic) BOOL shortcutHeld;
@property BOOL shortcutPeek;
@property id outsideMonitor;
@property id localMonitor;
@property BOOL stopped;
@property NSPanel *promptWindow;
@property NSTextView *promptText;
@property NSString *promptID;
@property BOOL promptHovered;
@property CGFloat promptMeasuredWidth;
@property CGFloat promptPreferredHeight;
@end

@implementation BotTaskDock
static NSPanel *taskPanel(NSString *title) {
    NSPanel *panel=[[BotTaskPanel alloc] initWithContentRect:NSMakeRect(0,0,48,26) styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
    panel.title=title; panel.opaque=NO; panel.backgroundColor=NSColor.clearColor;
    panel.hasShadow=NO;panel.acceptsMouseMovedEvents=YES; panel.hidesOnDeactivate=NO; panel.releasedWhenClosed=NO;
    // The composer rises by one level for its attachment menu. Keep task
    // controls above it without entering AppKit's modal-panel level.
    panel.level=NSFloatingWindowLevel+2;
    panel.collectionBehavior=NSWindowCollectionBehaviorCanJoinAllSpaces|NSWindowCollectionBehaviorStationary|NSWindowCollectionBehaviorIgnoresCycle|NSWindowCollectionBehaviorFullScreenAuxiliary;
    if (@available(macOS 13.0,*)) panel.collectionBehavior|=NSWindowCollectionBehaviorCanJoinAllApplications;
    return panel;
}
- (instancetype)init {
    if((self=[super init])) {
        _tasks=@[]; _window=taskPanel(@"Caelis Bot — 任务");
        [NSWorkspace.sharedWorkspace.notificationCenter addObserver:self selector:@selector(updateActivity) name:NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification object:nil];
    }
    return self;
}
- (void)setDisplayMode:(int)mode {
    NSString *name=mode==1 ? NSAppearanceNameDarkAqua : mode==2 ? NSAppearanceNameAqua : nil;
    self.window.appearance=name ? [NSAppearance appearanceNamed:name] : nil;
    self.promptWindow.appearance=self.window.appearance;
}
- (void)updateHitAt:(NSPoint)point {
    if(!self.window.visible)return;
    BOOL hit=NO;
    if (NSPointInRect(point,self.window.frame)) {
        NSPoint windowPoint=[self.window convertPointFromScreen:point];
        for(BotTaskButton *button in self.buttons) {
            if([[button pill] containsPoint:[button convertPoint:windowPoint fromView:nil]]){hit=YES;break;}
        }
    }
    if(self.window.ignoresMouseEvents==hit) self.window.ignoresMouseEvents=!hit;
    BOOL promptHovered=self.promptWindow.visible && NSPointInRect(point,self.promptWindow.frame);
    if(promptHovered) {
        [self.closeTimer invalidate];self.closeTimer=nil;
    } else if(self.promptHovered && !hit) {
        [self scheduleCollapse];
    }
    self.promptHovered=promptHovered;
}
- (NSUInteger)count { return self.tasks.count; }
- (void)setTasks:(NSArray *)tasks {
    NSMutableArray *valid=[NSMutableArray new]; NSMutableSet *ids=[NSMutableSet new];
    for(id entry in tasks) {
        if(![entry isKindOfClass:NSDictionary.class])continue;
        id identifier=entry[@"id"], prompt=entry[@"prompt"];
        if(![identifier isKindOfClass:NSString.class] || ![identifier length] || [ids containsObject:identifier] || ![prompt isKindOfClass:NSString.class])continue;
        NSString *status=[entry[@"status"] isKindOfClass:NSString.class] ? entry[@"status"] : @"unknown";
        NSString *label=[entry[@"targetLabel"] isKindOfClass:NSString.class] ? entry[@"targetLabel"] : @"";
        [valid addObject:@{@"id":identifier,@"prompt":prompt,@"status":status,@"targetLabel":label}];
        [ids addObject:identifier];
    }
    // An incoming snapshot must not move another task under the pointer.
    if(self.expanded && valid.count) {
        self.pendingTasks=valid;
        NSMutableArray *stable=[NSMutableArray new];
        for(NSDictionary *old in self.tasks) {
            NSDictionary *latest=nil;
            for(NSDictionary *entry in valid) if([entry[@"id"] isEqual:old[@"id"]]) { latest=entry; break; }
            [stable addObject:latest ?: @{@"id":old[@"id"],@"prompt":old[@"prompt"],@"status":@"unknown"}];
        }
        BOOL appended=NO;
        for(NSDictionary *entry in valid) {
            BOOL found=NO;for(NSDictionary *old in stable)if([old[@"id"] isEqual:entry[@"id"]]){found=YES;break;}
            if(!found){[stable addObject:entry];appended=YES;}
        }
        _tasks=stable;
        if(appended){[self render];[self layout];}else [self updateActivity];
        return;
    }
    _tasks=[valid copy]; self.pendingTasks=nil;
    if(!valid.count) [self collapse]; else [self render];
    [self layout];
}
- (NSString *)text:(NSString *)key { return self.language[key] ?: key; }
- (void)setLanguage:(NSDictionary<NSString *, NSString *> *)language {
    _language = [language copy];
    _window.title = [self text:@"tasksTitle"];
    if (self.tasks.count) [self render];
}
- (BotTaskButton *)button:(NSString *)title frame:(NSRect)frame index:(NSInteger)index {
    BotTaskButton *button=[[BotTaskButton alloc] initWithFrame:frame];
    button.title=title; button.bordered=NO; button.tag=index; button.target=self;
    // Hover may expand while the entry is tracking a click. Its eventual
    // action must stay "expand", never toggle the new cards closed again.
    button.action=index<0 ? @selector(expand) : @selector(open:);
    __weak BotTaskDock *weak=self;
    button.hover=^(BOOL entered){ [weak hover:index entered:entered]; };
    button.accessibilityLabel=index<0 ? [self text:@"expandTasks"] : [self promptAt:index];
    if(index>=0) {
        button.identifier=self.tasks[index][@"id"];
        button.detail=[self promptAt:index];
        button.accessibilityHelp=[self text:@"openTaskInChat"];
    }
    return button;
}
- (NSString *)promptAt:(NSInteger)index {
    NSString *text=self.tasks[index][@"prompt"];
    return text.length ? text : [self text:@"taskPromptMissing"];
}
- (void)render {
    NSString *focusedID=nil;BOOL wasHovered=NO;
    for(BotTaskButton *button in self.buttons)if(button.prominent){focusedID=button.identifier;wasHovered=button.hovered;break;}
    BotTaskDockPlacement placement=taskDockPlacement(self.pet,self.bounds,self.tasks.count,self.expanded);
    self.stackUp=placement.growsUp;
    CGFloat width=placement.frame.size.width,height=placement.frame.size.height;
    NSView *surface=[[NSView alloc] initWithFrame:NSMakeRect(0,0,width,height)];
    self.window.hasShadow=NO;
    NSMutableArray *buttons=[NSMutableArray new];
    if(self.expanded) {
        BotTaskStack *row=[[BotTaskStack alloc] initWithFrame:surface.bounds];
        row.stride=taskDockCardStride(height,self.tasks.count);
        row.growsUp=self.stackUp;
        for(NSUInteger i=0;i<self.tasks.count;i++) {
            NSRect frame=taskDockCardFrame(row.bounds.size,self.tasks.count,i,self.stackUp);
            BotTaskButton *button=[self button:@"" frame:frame index:i];
            // A slight overlap can cover the rim while leaving the text clear.
            button.unobscured=self.tasks.count==1 || row.stride>=28;
            [row addSubview:button];[buttons addObject:button];
        }
        BotTaskButton *focused=buttons.firstObject;
        for(BotTaskButton *button in buttons)if([button.identifier isEqual:focusedID]){focused=button;break;}
        row.cards=buttons;[row focusButton:focused];row.selected=nil;
        if(wasHovered && [focused.identifier isEqual:focusedID]) {
            focused.hovered=YES;row.selected=focused;
        }
        [surface addSubview:row];
    } else {
        BotTaskButton *button=[self button:@"" frame:surface.bounds index:-1];[surface addSubview:button];[buttons addObject:button];
    }
    // NSWindow resizes a newly assigned contentView to its existing bounds.
    // Set the intended content size first, never read it back from that view.
    [self.window setContentSize:NSMakeSize(width,height)];
    self.window.contentView=surface;
    self.buttons=buttons;
    [self updateActivity];
}
- (void)updateActivity {
    BOOL anyActive=NO;
    for(NSDictionary *task in (self.pendingTasks ?: self.tasks)) if([self activeStatus:task[@"status"]])anyActive=YES;
    BOOL reduced=NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
    for(BotTaskButton *button in self.buttons) {
        NSString *status=button.tag>=0 && (NSUInteger)button.tag<self.tasks.count ? self.tasks[button.tag][@"status"] : @"";
        NSString *phase=button.tag>=0 ? self.transitions[self.tasks[button.tag][@"id"]] : nil;
        BOOL opening=button.tag<0 ? (self.transitions.count>0 || self.opening.length>0) : (phase.length>0 || [self.tasks[button.tag][@"id"] isEqual:self.opening]);
        NSString *statusKey=[self activeStatus:status] ? @"taskRunning" : ([status isEqual:@"completed"] ? @"taskFinished" : ([status isEqual:@"approval"] || [status isEqual:@"waiting_approval"] || [status isEqual:@"awaiting_approval"] ? @"taskApproval" : ([status isEqual:@"unknown"] || [status isEqual:@"unconfirmed"] ? @"taskUnknown" : ([status isEqual:@"unavailable"] ? @"taskUnavailable" : ([status isEqual:@"failed"] ? @"taskFailed" : ([status isEqual:@"interrupted"] ? @"taskInterrupted" : @"taskIdle"))))));
        button.statusText=opening?[self text:[phase isEqual:@"closing"]?@"taskClosing":([phase isEqual:@"opening"]?@"taskOpening":@"taskSwitching")]:[self text:statusKey];
        if(button.tag>=0) {
            button.detail=[self promptAt:button.tag];
            button.accessibilityLabel=button.detail;
            NSString *machine=self.tasks[button.tag][@"targetLabel"];
            if(machine.length)button.statusText=[NSString stringWithFormat:@"%@ · %@",button.statusText,machine];
            button.accessibilityValue=button.statusText;
            if([status isEqual:@"completed"]) button.statusSymbol=@"checkmark.circle.fill";
            else if([status isEqual:@"failed"]) button.statusSymbol=@"xmark.circle";
            else if([status isEqual:@"interrupted"]) button.statusSymbol=@"pause.circle";
            else if([statusKey isEqual:@"taskApproval"]) button.statusSymbol=@"exclamationmark.circle";
            else button.statusSymbol=@"circle";
        }
        button.loading=(self.visible || self.shortcutPeek) && (opening || (button.tag<0 ? anyActive : [self activeStatus:status]));
        button.reducedMotion=reduced; [button updateProgress];
    }
    if(self.promptID) {
        BotTaskButton *button=[self buttonFor:self.promptID];
        if(!button)[self hidePrompt];
        else if(![self.promptText.string isEqual:button.detail])[self showPrompt:button];
    }
}

- (BotTaskButton *)buttonFor:(NSString *)identifier {
    for(BotTaskButton *button in self.buttons)if([button.identifier isEqual:identifier])return button;
    return nil;
}
- (BOOL)activeStatus:(NSString *)status {
    return [@[@"pending",@"working",@"running",@"inProgress",@"starting",@"sending",@"interrupting"] containsObject:status ?: @""];
}
- (void)hidePrompt {
    [self.promptTimer invalidate];self.promptTimer=nil;
    self.promptID=nil;
    self.promptHovered=NO;
    [self.promptWindow orderOut:nil];
}
- (void)showPrompt:(BotTaskButton *)button {
    NSRect anchor=[self.window convertRectToScreen:[button convertRect:button.bounds toView:nil]];
    NSRect frame=taskDockPromptFrame(self.bounds,self.window.frame,anchor,280);
    if(NSIsEmptyRect(frame)){[self hidePrompt];return;}
    NSFont *font=[NSFont systemFontOfSize:13];
    BOOL changed=![self.promptID isEqual:button.identifier] || ![self.promptText.string isEqual:button.detail];
    if(changed || self.promptMeasuredWidth!=NSWidth(frame)) {
        // Leave room for text insets, line fragments and a legacy scrollbar.
        NSSize textBox=NSMakeSize(MAX(1,NSWidth(frame)-44),CGFLOAT_MAX);
        CGFloat height=[button.detail boundingRectWithSize:textBox options:NSStringDrawingUsesLineFragmentOrigin|NSStringDrawingUsesFontLeading
            attributes:@{NSFontAttributeName:font} context:nil].size.height;
        self.promptMeasuredWidth=NSWidth(frame);
        self.promptPreferredHeight=MIN(280,MAX(44,ceil(height)+24));
    }
    frame=taskDockPromptFrame(self.bounds,self.window.frame,anchor,self.promptPreferredHeight);
    if(!self.promptWindow) {
        self.promptWindow=taskPanel([self text:@"tasksTitle"]);
        self.promptWindow.appearance=self.window.appearance;
        self.promptWindow.hasShadow=YES;
        NSScrollView *scroll=[[NSScrollView alloc] initWithFrame:(NSRect){NSZeroPoint,frame.size}];
        scroll.hasVerticalScroller=YES;scroll.autohidesScrollers=YES;
        // Use the same opaque reading surface as the Caelis content palette.
        scroll.backgroundColor=[NSColor colorWithName:nil dynamicProvider:^NSColor *(NSAppearance *appearance) {
            BOOL dark=[[appearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua,NSAppearanceNameDarkAqua]] isEqualToString:NSAppearanceNameDarkAqua];
            return dockColor(dark,0xffffff,0x212127,1);
        }];
        scroll.borderType=NSBezelBorder;
        NSTextView *body=[[NSTextView alloc] initWithFrame:scroll.contentView.bounds];
        body.editable=NO;body.selectable=YES;
        body.drawsBackground=NO;body.textColor=NSColor.labelColor;
        body.font=font;
        body.textContainerInset=NSMakeSize(9,9);
        body.verticallyResizable=YES;body.autoresizingMask=NSViewWidthSizable;
        body.maxSize=NSMakeSize(CGFLOAT_MAX,CGFLOAT_MAX);
        body.textContainer.widthTracksTextView=YES;
        scroll.documentView=body;
        self.promptWindow.contentView=scroll;
        self.promptText=body;
    }
    if(!NSEqualRects(self.promptWindow.frame,frame))[self.promptWindow setFrame:frame display:YES];
    if(changed) {
        self.promptText.string=button.detail;
        [self.promptText scrollRangeToVisible:NSMakeRange(0,0)];
    }
    self.promptID=button.identifier;
    if(!self.promptWindow.visible)[self.promptWindow orderFrontRegardless];
}
- (BOOL)pointerInDockOrPrompt {
    NSPoint pointer=NSEvent.mouseLocation;
    return NSPointInRect(pointer,self.window.frame) ||
        (self.promptWindow.visible && NSPointInRect(pointer,self.promptWindow.frame));
}
- (void)scheduleCollapse {
    [self.closeTimer invalidate];
    NSUInteger generation=++self.hoverGeneration;
    __weak BotTaskDock *weak=self;
    self.closeTimer=[NSTimer scheduledTimerWithTimeInterval:0.42 repeats:NO block:^(NSTimer *timer){
        if(generation!=weak.hoverGeneration || weak.shortcutHeld || [weak pointerInDockOrPrompt])return;
        [weak collapse];
    }];
}
- (void)hover:(NSInteger)index entered:(BOOL)entered {
    if((!self.visible && !self.shortcutPeek))return;
    [self.openTimer invalidate]; self.openTimer=nil;
    [self.closeTimer invalidate]; self.closeTimer=nil;
    ++self.hoverGeneration;
    [self.promptTimer invalidate];self.promptTimer=nil;
    __weak BotTaskDock *weak=self;
    if(entered) {
        if(index<0) self.openTimer=[NSTimer scheduledTimerWithTimeInterval:0.16 repeats:NO block:^(NSTimer *timer){[weak expand];}];
        else {
            BotTaskButton *button=self.buttons[index];
            if([self.promptID isEqual:button.identifier])return;
            [self hidePrompt];
            NSString *identifier=button.identifier;
            self.promptTimer=[NSTimer scheduledTimerWithTimeInterval:0.24 repeats:NO block:^(NSTimer *timer){
                BotTaskButton *current=[weak buttonFor:identifier];
                if(current.hovered)[weak showPrompt:current];
            }];
        }
    } else {
        [self scheduleCollapse];
    }
}
- (void)toggle { if(self.expanded)[self collapse];else [self expand]; }
- (void)setShortcutHeld:(BOOL)held {
    _shortcutHeld=held;
    if(held){self.shortcutPeek=YES;[self expand];}
    else if(![self pointerInDockOrPrompt])[self collapse];
}
- (void)expand {
    if(self.expanded || (!self.visible && !self.shortcutPeek) || !self.tasks.count)return;
    [self.openTimer invalidate]; self.openTimer=nil;
    self.expanded=YES; [self render]; [self layout];
    __weak BotTaskDock *weak=self;
    self.outsideMonitor=[NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown|NSEventMaskRightMouseDown handler:^(NSEvent *event){[weak collapse];}];
    self.localMonitor=[NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskLeftMouseDown|NSEventMaskRightMouseDown|NSEventMaskKeyDown handler:^NSEvent *(NSEvent *event){
        if((event.type==NSEventTypeKeyDown && event.keyCode==53) ||
           (event.type!=NSEventTypeKeyDown && event.window!=weak.window && event.window!=weak.promptWindow)) [weak collapse];
        return event;
    }];
    if(self.gesture)self.gesture(@"attention");
}
- (void)collapse {
    [self hidePrompt];
    [self.openTimer invalidate]; self.openTimer=nil; [self.closeTimer invalidate]; self.closeTimer=nil;
    ++self.hoverGeneration;
    self.expanded=NO; self.shortcutPeek=NO;
    if(self.outsideMonitor){[NSEvent removeMonitor:self.outsideMonitor];self.outsideMonitor=nil;}
    if(self.localMonitor){[NSEvent removeMonitor:self.localMonitor];self.localMonitor=nil;}
    if(self.pendingTasks) { _tasks=self.pendingTasks; self.pendingTasks=nil; }
    [self render]; [self layout];
}
- (void)open:(BotTaskButton *)button {
    if((!self.visible && !self.shortcutPeek) || !button.enabled || button.tag<0 || [self buttonFor:button.identifier]!=button)return;
    NSString *identifier=button.identifier;
    // Keep cards reachable for a second click; this panel never activates the app.
    if(self.gesture)self.gesture(@"nod");
    if(self.openTask)self.openTask(identifier);
}
- (void)placeWithPet:(NSRect)pet bounds:(NSRect)bounds visible:(BOOL)visible {
    self.pet=pet; self.bounds=bounds; self.visible=visible;
    if(!visible && !self.shortcutPeek){[self collapse];} else { [self updateActivity]; [self layout]; }
}
- (void)layout {
    if((!self.visible && !self.shortcutPeek) || !self.tasks.count) { [self.window orderOut:nil]; return; }
    BotTaskDockPlacement placement=taskDockPlacement(self.pet,self.bounds,self.tasks.count,self.expanded);
    if(self.stackUp!=placement.growsUp || !NSEqualSizes(self.window.frame.size,placement.frame.size))[self render];
    [self.window setFrame:placement.frame display:YES];
    if(!self.window.visible)[self.window orderFrontRegardless];
    BotTaskButton *previewed=[self buttonFor:self.promptID];
    if(previewed)[self showPrompt:previewed];
    [self updateHitAt:NSEvent.mouseLocation];
}
- (void)showFailure:(NSString *)message {
    if(self.notice)self.notice(@"",message,NO);
}
- (void)setTransitions:(NSDictionary *)transitions {
    _transitions=[transitions copy];
    [self updateActivity];
}
- (void)setOpening:(NSString *)identifier message:(NSString *)message {
    [self.openingTimer invalidate];self.openingTimer=nil;
    self.opening=identifier;self.openingMessage=message;
    // Status changes must keep the actual mouse responder and hover target.
    // Rebuilding the cards here loses a subsequent mouse-down/up mid-transition.
    [self updateActivity];
    if(self.notice)self.notice(@"",@"",YES);
    if(identifier.length && message.length) {
        __weak BotTaskDock *weak=self;
        self.openingTimer=[NSTimer scheduledTimerWithTimeInterval:0.65 repeats:NO block:^(NSTimer *timer){
            if(!weak.stopped && [weak.opening isEqual:identifier] && [weak.openingMessage isEqual:message] && weak.notice)weak.notice(identifier,message,YES);
        }];
    }
}
- (void)stop {
    [self.openingTimer invalidate];self.openingTimer=nil;
    self.stopped=YES;
    [NSWorkspace.sharedWorkspace.notificationCenter removeObserver:self];
    self.visible=NO; [self collapse]; [self.window close];
    [self.promptWindow close];self.promptWindow=nil;
    self.openTask=nil;self.gesture=nil;self.notice=nil;
}
@end
