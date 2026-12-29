//go:build darwin && cgo
#import "capture_darwin.h"
#import "capture_image_darwin.h"
#import "permission_capture_darwin.h"
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#include <math.h>
extern void desktopCaptureEvent(uintptr_t handle,int kind,char *text);

@interface BotCaptureIconCell : NSButtonCell @end
@implementation BotCaptureIconCell
- (NSRect)imageRectForBounds:(NSRect)bounds {
    NSSize size=self.image.size;
    if(size.width<=0||size.height<=0)return NSZeroRect;
    CGFloat scale=MIN(18/size.width,18/size.height);
    size=NSMakeSize(size.width*scale,size.height*scale);
    return NSMakeRect(NSMidX(bounds)-size.width/2,NSMidY(bounds)-size.height/2,size.width,size.height);
}
- (void)drawInteriorWithFrame:(NSRect)frame inView:(NSView *)view {
    [self drawImage:self.image withFrame:[self imageRectForBounds:frame] inView:view];
}
@end

// NSImageLeft spreads the image and title across a borderless button. Keep the
// symbol and localized label together, centered within equal horizontal insets.
@interface BotCaptureAskCell : NSButtonCell @end
@implementation BotCaptureAskCell
- (NSSize)labelSize { return [self.title sizeWithAttributes:@{NSFontAttributeName:self.font}]; }
- (NSRect)imageRectForBounds:(NSRect)bounds {
    CGFloat groupWidth=14+5+[self labelSize].width;
    return NSMakeRect(NSMidX(bounds)-groupWidth/2,NSMidY(bounds)-7,14,14);
}
- (NSRect)titleRectForBounds:(NSRect)bounds {
    NSSize size=[self labelSize];NSRect icon=[self imageRectForBounds:bounds];
    return NSMakeRect(NSMaxX(icon)+5,NSMidY(bounds)-size.height/2,size.width,size.height);
}
- (void)drawInteriorWithFrame:(NSRect)frame inView:(NSView *)view {
    [self drawImage:self.image withFrame:[self imageRectForBounds:frame] inView:view];
    NSColor *color=self.enabled?((NSButton *)view).contentTintColor:NSColor.disabledControlTextColor;
    [self.title drawInRect:[self titleRectForBounds:frame] withAttributes:@{NSFontAttributeName:self.font,NSForegroundColorAttributeName:color?:NSColor.labelColor}];
}
@end

// CALayer stores resolved CGColors. Re-resolve semantic colors in the actual
// window appearance when a toolbar is attached or the system theme changes.
@interface BotCaptureSurface : NSView
@property NSColor *fillColor;
@property NSColor *strokeColor;
- (void)refreshColors;
@end
@implementation BotCaptureSurface
- (void)refreshColors {
    [self.effectiveAppearance performAsCurrentDrawingAppearance:^{
        self.layer.backgroundColor=self.fillColor.CGColor;
        self.layer.borderColor=self.strokeColor.CGColor;
    }];
}
- (void)viewDidMoveToWindow { [super viewDidMoveToWindow];[self refreshColors]; }
- (void)viewDidChangeEffectiveAppearance { [super viewDidChangeEffectiveAppearance];[self refreshColors]; }
@end

@class BotCaptureCanvas;

@interface BotCaptureToolbarButton : NSButton
@property(nonatomic) BOOL selectedTool;
@property(nonatomic) BOOL hovered;
@property NSTrackingArea *hoverTracking;
- (void)refreshAppearance;
@end
@implementation BotCaptureToolbarButton
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if(self.hoverTracking)[self removeTrackingArea:self.hoverTracking];
    self.hoverTracking=[[NSTrackingArea alloc] initWithRect:NSZeroRect options:NSTrackingMouseEnteredAndExited|NSTrackingActiveAlways|NSTrackingInVisibleRect owner:self userInfo:nil];
    [self addTrackingArea:self.hoverTracking];
}
- (void)mouseEntered:(NSEvent *)event { self.hovered=YES;[self refreshAppearance]; }
- (void)mouseExited:(NSEvent *)event { self.hovered=NO;[self refreshAppearance]; }
- (void)setSelectedTool:(BOOL)selectedTool { _selectedTool=selectedTool;[self refreshAppearance]; }
- (void)setEnabled:(BOOL)enabled { [super setEnabled:enabled];[self refreshAppearance]; }
- (void)viewDidMoveToWindow { [super viewDidMoveToWindow];[self refreshAppearance]; }
- (void)viewDidChangeEffectiveAppearance { [super viewDidChangeEffectiveAppearance];[self refreshAppearance]; }
- (void)refreshAppearance {
    self.alphaValue=self.enabled?1.0:0.35;
    [self.effectiveAppearance performAsCurrentDrawingAppearance:^{
        if(self.selectedTool) {
            self.layer.backgroundColor=[NSColor.controlAccentColor colorWithAlphaComponent:0.18].CGColor;
            if(!self.identifier || ![self.identifier isEqual:@"color"])self.contentTintColor=NSColor.controlAccentColor;
        } else {
            self.layer.backgroundColor=(self.hovered && self.enabled)?[NSColor.labelColor colorWithAlphaComponent:0.08].CGColor:NSColor.clearColor.CGColor;
            if(!self.identifier || ![self.identifier isEqual:@"color"])self.contentTintColor=NSColor.labelColor;
        }
    }];
}
@end

@interface BotCaptureFieldEditor : NSTextView
@property BOOL interpretingMarkedText;
@end
@implementation BotCaptureFieldEditor
- (void)keyDown:(NSEvent *)event {
    self.interpretingMarkedText=self.hasMarkedText;
    [super keyDown:event];
    self.interpretingMarkedText=NO;
}
@end

@interface BotCaptureTextView : NSTextView
@property(weak) BotCaptureCanvas *captureCanvas;
@property BOOL interpretingMarkedText;
@end

static BOOL composing(NSTextView *editor) {
    if(editor.hasMarkedText)return YES;
    if([editor isKindOfClass:BotCaptureFieldEditor.class] && ((BotCaptureFieldEditor *)editor).interpretingMarkedText)return YES;
    if([editor isKindOfClass:BotCaptureTextView.class] && ((BotCaptureTextView *)editor).interpretingMarkedText)return YES;
    return NO;
}
@interface BotStrokePreview : NSView
@property CGFloat stroke;
@property NSColor *ink;
@end
@implementation BotStrokePreview
- (void)drawRect:(NSRect)dirtyRect {
    [self.ink setStroke];NSBezierPath *path=[NSBezierPath new];
    path.lineWidth=self.stroke;path.lineCapStyle=NSLineCapStyleRound;
    [path moveToPoint:NSMakePoint(12,NSMidY(self.bounds))];
    [path lineToPoint:NSMakePoint(NSMaxX(self.bounds)-12,NSMidY(self.bounds))];[path stroke];
}
@end


@interface BotCapturePanel : NSPanel <NSWindowDelegate>
@property(weak) BotCaptureCanvas *captureCanvas;
@property BotCaptureFieldEditor *captureEditor;
@end


@interface BotCapture ()
@property NSMutableArray<BotCapturePanel *> *pins;
@property BotCapturePanel *overlay;
@property BotCaptureCanvas *canvas;
@property NSRunningApplication *previousApp;
@property NSUInteger generation;
@property BOOL preparing;
@property BOOL stopped;
@property(nonatomic) NSDictionary *availability;
@property NSTimer *refreshTimer;
@property NSMutableArray *observers;
@property id keyMonitor;
- (NSString *)text:(NSString *)key fallback:(NSString *)fallback;
- (void)finish:(BOOL)restoreFocus;
- (void)pinDocument:(BotCaptureDocument *)document at:(NSPoint)point;
- (void)ask:(BotCaptureCanvas *)canvas;
- (void)refresh;
@end

@interface BotCaptureCanvas : NSView <NSTextFieldDelegate>
@property(weak) BotCapture *owner;
@property BotCaptureDocument *document;
@property BOOL pinned;
@property BOOL restored;
@property BOOL editing;
@property NSString *tool;
@property NSColor *ink;
@property CGFloat stroke;
@property NSPoint start;
@property NSPoint last;
@property NSRect originalSelection;
@property NSInteger resizeEdges;
@property BOOL selecting;
@property BOOL moving;
@property NSInteger selectedMarkIndex;
@property BOOL movingMark;
@property BOOL movedMarkDuringDrag;
@property NSDictionary *movingOriginalMark;
@property NSDictionary *movingPreviewMark;
@property NSDictionary *previewMark;
@property NSMutableArray<NSValue *> *previewBrushPoints;
@property NSView *toolbar;
@property BotCapturePanel *toolbarPanel;
@property NSTextField *statusLabel;
@property BotCaptureTextView *textEditor;
@property NSPoint textOrigin;
@property CGFloat textMaxWidth;
@property NSInteger editingMarkIndex;
@property NSDictionary *editingOriginalMark;
@property NSTextField *noteEditor;
@property NSButton *askButton;
@property NSMutableArray<BotCaptureToolbarButton *> *toolButtons;
@property BotCaptureToolbarButton *colorButton;
@property BotCaptureToolbarButton *widthButton;
@property BotCaptureToolbarButton *undoButton;
@property BotCaptureToolbarButton *redoButton;
@property NSPopover *widthPopover;
@property NSTextField *widthValue;
@property BotStrokePreview *widthPreview;
@property BOOL adjustingSelection;
@property BOOL gestureActive;
@property NSRect hoverRect;
@property NSTrackingArea *tracking;
- (void)focusNote;
- (void)layoutTextEditor;
- (void)beginTextEditAt:(NSPoint)point existingIndex:(NSInteger)index;
- (void)commitText;
- (void)cancelTextEdit;
- (void)closeAction:(id)sender;
- (void)undoAction:(id)sender;
- (void)redoAction:(id)sender;
- (void)buildToolbar;
- (void)updateAvailability;
- (void)copyImage;
- (void)pin;
- (void)save;
- (void)showMessage:(NSString *)message;
@end

@implementation BotCaptureTextView
- (void)keyDown:(NSEvent *)event {
    self.interpretingMarkedText=self.hasMarkedText;
    [super keyDown:event];
    self.interpretingMarkedText=NO;
}
- (void)setMarkedText:(id)string selectedRange:(NSRange)selectedRange replacementRange:(NSRange)replacementRange {
    [super setMarkedText:string selectedRange:selectedRange replacementRange:replacementRange];
    [self.captureCanvas layoutTextEditor];
}
- (void)unmarkText {
    [super unmarkText];
    [self.captureCanvas layoutTextEditor];
}
- (void)didChangeText {
    [super didChangeText];
    [self.captureCanvas layoutTextEditor];
}
- (void)doCommandBySelector:(SEL)selector {
    if(selector==@selector(insertNewline:)||selector==@selector(insertNewlineIgnoringFieldEditor:)) {
        // Keep the Return that accepts an IME candidate inside the text system.
        if(self.hasMarkedText||self.interpretingMarkedText)return;
        if((NSApp.currentEvent.modifierFlags&NSEventModifierFlagCommand)!=0) {
            [self.captureCanvas commitText];
            [self.captureCanvas focusNote];
            return;
        }
        [self insertText:@"\n" replacementRange:self.selectedRange];
        [self.captureCanvas layoutTextEditor];
        return;
    }
    if(selector==@selector(cancelOperation:)) {
        if(self.hasMarkedText||self.interpretingMarkedText)return;
        [self.captureCanvas cancelTextEdit];
        return;
    }
    [super doCommandBySelector:selector];
}
@end

@implementation BotCapturePanel
- (BOOL)canBecomeKeyWindow {return YES;}
- (BOOL)canBecomeMainWindow {return NO;}
- (id)windowWillReturnFieldEditor:(NSWindow *)window toObject:(id)object {
    if(![object isKindOfClass:NSTextField.class]||![[object delegate] isKindOfClass:BotCaptureCanvas.class])return nil;
    if(!self.captureEditor){self.captureEditor=[BotCaptureFieldEditor new];self.captureEditor.fieldEditor=YES;}
    return self.captureEditor;
}
- (BOOL)performKeyEquivalent:(NSEvent *)event {
    BOOL command=(event.modifierFlags&NSEventModifierFlagCommand)!=0;
    NSString *key=event.charactersIgnoringModifiers.lowercaseString;
    NSTextView *editor=[self.firstResponder isKindOfClass:NSTextView.class]?(NSTextView *)self.firstResponder:nil;
    if(command && self.captureCanvas) {
        if(editor && editor==self.captureCanvas.textEditor && (event.keyCode==36||event.keyCode==76)) {
            if(composing(editor))return YES;
            [self.captureCanvas commitText];
            [self.captureCanvas focusNote];
            return YES;
        }
        if([key isEqual:@"c"]){
            // Default note focus must not swallow image copy, but text selection owns Copy.
            if(composing(editor))return YES;
            if(editor.selectedRange.length>0){[editor copy:nil];return YES;}
            if(editor && editor==self.captureCanvas.textEditor)return YES;
            [self.captureCanvas copyImage];return YES;
        }
        if(editor)return [super performKeyEquivalent:event];
        if([key isEqual:@"s"]){[self.captureCanvas save];return YES;}
        if([key isEqual:@"z"]){if(event.modifierFlags&NSEventModifierFlagShift)[self.captureCanvas redoAction:nil];else [self.captureCanvas undoAction:nil];return YES;}
    }
    return [super performKeyEquivalent:event];
}
@end


static NSRect selectionBetween(NSPoint a,NSPoint b,NSRect bounds) {
    NSRect r=NSMakeRect(MIN(a.x,b.x),MIN(a.y,b.y),fabs(a.x-b.x),fabs(a.y-b.y));
    return NSIntersectionRect(r,bounds);
}
static NSImage *imageFromBitmap(NSBitmapImageRep *rep) {
    if(!rep)return nil;
    NSImage *image=[[NSImage alloc] initWithSize:NSMakeSize(rep.pixelsWide,rep.pixelsHigh)];
    [image addRepresentation:rep];return image;
}
static NSWindowCollectionBehavior captureBehavior(void) {
    NSWindowCollectionBehavior behavior=NSWindowCollectionBehaviorCanJoinAllSpaces|NSWindowCollectionBehaviorFullScreenAuxiliary;
    if(@available(macOS 13.0,*))behavior|=NSWindowCollectionBehaviorCanJoinAllApplications;
    return behavior;
}
static BotCapturePanel *capturePanel(NSRect frame,BOOL overlay) {
    BotCapturePanel *panel=[[BotCapturePanel alloc] initWithContentRect:frame styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
    panel.delegate=panel;panel.releasedWhenClosed=NO;panel.hidesOnDeactivate=NO;panel.becomesKeyOnlyIfNeeded=NO;
    // Stay above the menu bar and floating pet, but below NSPopUpMenuWindowLevel
    // so system IME candidate windows always appear above the capture overlay.
    panel.level=overlay?(NSStatusWindowLevel+1):NSFloatingWindowLevel;
    panel.collectionBehavior=captureBehavior();panel.opaque=overlay;panel.backgroundColor=NSColor.clearColor;
    panel.hasShadow=!overlay;panel.acceptsMouseMovedEvents=YES;
    return panel;
}

@implementation BotCaptureCanvas
- (BOOL)control:(NSControl *)control textView:(NSTextView *)editor doCommandBySelector:(SEL)command {
    if(command==@selector(insertNewline:)) {
        // Keep the Return that accepts an IME candidate inside the text system.
        if(composing(editor))return YES;
        if(control==self.noteEditor){[self askAction:control];return YES;}
    }
    if(command==@selector(cancelOperation:)) {
        if(composing(editor))return NO;
        [self closeAction:nil];
        return YES;
    }
    return NO;
}
- (void)controlTextDidBeginEditing:(NSNotification *)notification {
    if(notification.object==self.noteEditor && self.textEditor)[self commitText];
}
- (void)controlTextDidChange:(NSNotification *)notification {
    if(notification.object==self.noteEditor)self.document.note=self.noteEditor.stringValue;
}
- (void)focusNote {
    if(!self.noteEditor.editable||self.toolbar.hidden||self.textEditor||NSIsEmptyRect(self.document.selection))return;
    self.adjustingSelection=NO;
    [self.noteEditor.window makeKeyWindow];[self.noteEditor.window makeFirstResponder:self.noteEditor];
    NSTextView *editor=(NSTextView *)self.noteEditor.currentEditor;
    [editor setSelectedRange:NSMakeRange(editor.string.length,0)];
}
- (void)adjustWidth:(NSSlider *)sender {
    self.stroke=sender.doubleValue;
    [self updateWidthPreview];
    if(self.textEditor)[self layoutTextEditor];
}
- (void)updateColorSwatch {
    if(!self.colorButton)return;
    NSColor *ink=self.ink?:NSColor.systemRedColor;
    __weak BotCaptureCanvas *weakSelf=self;
    NSImage *image=[NSImage imageWithSize:NSMakeSize(18,18) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        NSAppearance *appearance=weakSelf.effectiveAppearance?:NSAppearance.currentDrawingAppearance;
        [appearance performAsCurrentDrawingAppearance:^{
            NSBezierPath *dot=[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(2.5,2.5,13,13)];
            [ink setFill];[dot fill];
            [[NSColor.labelColor colorWithAlphaComponent:0.35] setStroke];
            dot.lineWidth=1.25;[dot stroke];
        }];
        return YES;
    }];
    image.template=NO;
    self.colorButton.image=image;
}
- (void)updateHistoryButtons {
    BOOL locked=self.document.identifier.length>0;
    self.undoButton.enabled=!locked && self.document.canUndo;
    self.redoButton.enabled=!locked && self.document.canRedo;
}
- (void)updateWidthPreview {
    // Draw three graduated stroke bars so the button is unmistakably stroke width
    // (never confused with a minus sign), while the popover previews exact width.
    NSImage *image=[NSImage imageWithSize:NSMakeSize(18,18) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        [NSColor.blackColor setStroke];
        CGFloat ys[3]={14.0,9.0,3.8};
        CGFloat ws[3]={1.1,2.2,3.4};
        for(int i=0;i<3;i++) {
            NSBezierPath *path=[NSBezierPath new];
            path.lineWidth=ws[i];path.lineCapStyle=NSLineCapStyleRound;
            [path moveToPoint:NSMakePoint(2.5,ys[i])];
            [path lineToPoint:NSMakePoint(15.5,ys[i])];
            [path stroke];
        }
        return YES;
    }];
    image.template=YES;
    self.widthButton.image=image;
    NSString *label=[self.owner text:@"capture.width" fallback:@"Stroke width"];
    self.widthButton.toolTip=[NSString stringWithFormat:@"%@ · %.1f",label,self.stroke];
    [self.widthButton setAccessibilityLabel:self.widthButton.toolTip];
    self.widthValue.stringValue=[NSString stringWithFormat:@"%.1f",self.stroke];
    self.widthPreview.stroke=self.stroke;self.widthPreview.ink=self.ink;self.widthPreview.needsDisplay=YES;
}
- (void)updateTools {
    for(BotCaptureToolbarButton *button in self.toolButtons) {
        button.selectedTool=[button.identifier isEqual:self.tool];
    }
    [self updateColorSwatch];
    [self updateHistoryButtons];
}
- (void)separator:(CGFloat)x {
    NSBox *line=[[NSBox alloc] initWithFrame:NSMakeRect(x,55,1,18)];line.boxType=NSBoxSeparator;[self.toolbar addSubview:line];
}
static NSImage *botCapturePointerIcon(void) {
    NSImage *image=[NSImage imageWithSize:NSMakeSize(18,18) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        [NSColor.blackColor setStroke];
        NSBezierPath *cursor=[NSBezierPath new];
        cursor.lineWidth=1.45;cursor.lineCapStyle=NSLineCapStyleRound;cursor.lineJoinStyle=NSLineJoinStyleRound;
        [cursor moveToPoint:NSMakePoint(4.2,15.2)];
        [cursor lineToPoint:NSMakePoint(4.2,3.4)];
        [cursor lineToPoint:NSMakePoint(7.8,6.8)];
        [cursor lineToPoint:NSMakePoint(10.3,2.7)];
        [cursor lineToPoint:NSMakePoint(12.2,3.7)];
        [cursor lineToPoint:NSMakePoint(9.8,7.8)];
        [cursor lineToPoint:NSMakePoint(14.3,7.8)];
        [cursor closePath];
        [cursor stroke];
        return YES;
    }];
    image.template=YES;
    return image;
}
static NSImage *botCaptureBrushIcon(void) {
    NSImage *image=[NSImage imageWithSize:NSMakeSize(18,18) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        [NSColor.blackColor setStroke];
        NSBezierPath *pen=[NSBezierPath new];
        pen.lineWidth=1.4;pen.lineCapStyle=NSLineCapStyleRound;pen.lineJoinStyle=NSLineJoinStyleRound;
        [pen moveToPoint:NSMakePoint(3.4,3.4)];
        [pen lineToPoint:NSMakePoint(4.4,7.4)];
        [pen lineToPoint:NSMakePoint(12.2,15.0)];
        [pen lineToPoint:NSMakePoint(15.0,12.2)];
        [pen lineToPoint:NSMakePoint(7.4,4.4)];
        [pen closePath];
        [pen stroke];
        NSBezierPath *collar=[NSBezierPath new];
        collar.lineWidth=1.3;collar.lineCapStyle=NSLineCapStyleRound;
        [collar moveToPoint:NSMakePoint(10.2,13.0)];
        [collar lineToPoint:NSMakePoint(13.0,10.2)];
        [collar stroke];
        return YES;
    }];
    image.template=YES;
    return image;
}
static NSImage *botCaptureTextIcon(void) {
    NSImage *image=[NSImage imageWithSize:NSMakeSize(18,18) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        [NSColor.blackColor setStroke];
        NSBezierPath *path=[NSBezierPath new];
        path.lineWidth=1.5;path.lineCapStyle=NSLineCapStyleRound;path.lineJoinStyle=NSLineJoinStyleRound;
        [path moveToPoint:NSMakePoint(4.0,14.0)];[path lineToPoint:NSMakePoint(14.0,14.0)];
        [path moveToPoint:NSMakePoint(4.0,14.0)];[path lineToPoint:NSMakePoint(4.0,12.2)];
        [path moveToPoint:NSMakePoint(14.0,14.0)];[path lineToPoint:NSMakePoint(14.0,12.2)];
        [path moveToPoint:NSMakePoint(9.0,14.0)];[path lineToPoint:NSMakePoint(9.0,3.8)];
        [path moveToPoint:NSMakePoint(6.8,3.8)];[path lineToPoint:NSMakePoint(11.2,3.8)];
        [path stroke];
        return YES;
    }];
    image.template=YES;
    return image;
}
static NSImage *botCaptureMosaicIcon(void) {
    NSImage *image=[NSImage imageWithSize:NSMakeSize(18,18) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        [NSColor.blackColor setStroke];
        [NSColor.blackColor setFill];
        NSBezierPath *outer=[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(3.0,3.0,12.0,12.0) xRadius:2.0 yRadius:2.0];
        outer.lineWidth=1.4;[outer stroke];
        NSRectFill(NSMakeRect(3.7,9.0,5.3,5.3));
        NSRectFill(NSMakeRect(9.0,3.7,5.3,5.3));
        return YES;
    }];
    image.template=YES;
    return image;
}
static NSImage *botCaptureSaveIcon(void) {
    NSImage *image=[NSImage imageWithSize:NSMakeSize(18,18) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        [NSColor.blackColor setStroke];
        NSBezierPath *body=[NSBezierPath new];
        body.lineWidth=1.4;body.lineCapStyle=NSLineCapStyleRound;body.lineJoinStyle=NSLineJoinStyleRound;
        [body moveToPoint:NSMakePoint(4.0,3.2)];
        [body lineToPoint:NSMakePoint(14.0,3.2)];
        [body lineToPoint:NSMakePoint(14.8,4.0)];
        [body lineToPoint:NSMakePoint(14.8,11.6)];
        [body lineToPoint:NSMakePoint(12.2,14.8)];
        [body lineToPoint:NSMakePoint(4.0,14.8)];
        [body lineToPoint:NSMakePoint(3.2,14.0)];
        [body lineToPoint:NSMakePoint(3.2,4.0)];
        [body closePath];
        [body stroke];
        NSBezierPath *topSlot=[NSBezierPath bezierPathWithRect:NSMakeRect(6.0,10.6,5.2,4.0)];
        topSlot.lineWidth=1.2;[topSlot stroke];
        NSBezierPath *label=[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(5.6,3.4,6.8,4.6) xRadius:0.8 yRadius:0.8];
        label.lineWidth=1.2;[label stroke];
        return YES;
    }];
    image.template=YES;
    return image;
}
- (BotCaptureToolbarButton *)icon:(NSString *)symbol key:(NSString *)key fallback:(NSString *)fallback action:(SEL)action x:(CGFloat)x {
    NSString *label=[self.owner text:key fallback:fallback];
    BotCaptureToolbarButton *b=[[BotCaptureToolbarButton alloc] initWithFrame:NSMakeRect(x,50,28,28)];b.cell=[BotCaptureIconCell new];
    b.target=self;b.action=action;b.imagePosition=NSImageOnly;
    if([symbol isEqual:@"@pointer"]) {
        b.image=botCapturePointerIcon();
    } else if([symbol isEqual:@"@brush"]) {
        b.image=botCaptureBrushIcon();
    } else if([symbol isEqual:@"@text"]) {
        b.image=botCaptureTextIcon();
    } else if([symbol isEqual:@"@mosaic"]) {
        b.image=botCaptureMosaicIcon();
    } else if([symbol isEqual:@"@save"]) {
        b.image=botCaptureSaveIcon();
    } else if(symbol.length) {
        NSImage *image=[NSImage imageWithSystemSymbolName:symbol accessibilityDescription:label];
        b.image=[image imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithPointSize:14.5 weight:NSFontWeightRegular]];
    }
    b.bordered=NO;b.bezelStyle=NSBezelStyleRegularSquare;b.imageScaling=NSImageScaleProportionallyDown;
    b.toolTip=label;[b setAccessibilityLabel:label];b.contentTintColor=NSColor.labelColor;b.wantsLayer=YES;b.layer.cornerRadius=6;
    [self.toolbar addSubview:b];return b;
}
- (instancetype)initWithFrame:(NSRect)frame {
    if((self=[super initWithFrame:frame])){_tool=@"select";_ink=NSColor.systemRedColor;_stroke=3;_editingMarkIndex=-1;_selectedMarkIndex=-1;}
    return self;
}
- (void)viewDidChangeEffectiveAppearance {
    [super viewDidChangeEffectiveAppearance];
    if(!self.toolbar)return;
    [self.effectiveAppearance performAsCurrentDrawingAppearance:^{
        [self updateTools];[self updateAvailability];
        if(self.textEditor){
            self.textEditor.backgroundColor=botCaptureTextBackdropColor(self.ink);
            self.textEditor.layer.borderColor=NSColor.controlAccentColor.CGColor;
        }
    }];
}
- (BOOL)isFlipped {return YES;}
- (BOOL)acceptsFirstResponder {return YES;}
- (BOOL)acceptsFirstMouse:(NSEvent *)event {return YES;}
- (NSPoint)documentPoint:(NSEvent *)event {
    NSPoint p=[self convertPoint:event.locationInWindow fromView:nil];
    NSRect region=self.pinned?self.document.selection:NSMakeRect(0,0,self.document.canvasSize.width,self.document.canvasSize.height);
    p.x=region.origin.x+p.x*region.size.width/self.bounds.size.width;
    p.y=region.origin.y+p.y*region.size.height/self.bounds.size.height;
    p.x=MAX(0,MIN(self.document.canvasSize.width,p.x));p.y=MAX(0,MIN(self.document.canvasSize.height,p.y));
    return p;
}
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if(self.tracking)[self removeTrackingArea:self.tracking];
    self.tracking=[[NSTrackingArea alloc] initWithRect:self.bounds options:NSTrackingMouseMoved|NSTrackingMouseEnteredAndExited|NSTrackingActiveAlways owner:self userInfo:nil];
    [self addTrackingArea:self.tracking];
}
- (BOOL)dimensionsBadgeForSelection:(NSRect)r rect:(NSRect *)outRect text:(NSString **)outText {
    if(self.pinned || NSIsEmptyRect(r))return NO;
    NSString *label=[NSString stringWithFormat:@"%ld × %ld",(long)llround(r.size.width*self.document.pixelScale),(long)llround(r.size.height*self.document.pixelScale)];
    NSDictionary *attrs=@{NSFontAttributeName:[NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightMedium]};
    NSSize textSize=[label sizeWithAttributes:attrs];
    CGFloat bw=ceil(textSize.width)+12.0,bh=ceil(textSize.height)+6.0;
    CGFloat y=r.origin.y-bh-6.0;
    if(y<4.0)return NO;
    CGFloat x=MAX(4.0,MIN(self.bounds.size.width-bw-4.0,r.origin.x));
    NSRect badge=NSMakeRect(x,y,bw,bh);
    if(self.toolbar && !self.toolbar.hidden && NSIntersectsRect(NSInsetRect(badge,-2.0,-2.0),self.toolbar.frame))return NO;
    if(outRect)*outRect=badge;
    if(outText)*outText=label;
    return YES;
}
- (void)drawRect:(NSRect)dirty {
    BotCaptureDocument *doc=self.document;
    [NSGraphicsContext saveGraphicsState];
    NSAffineTransform *transform=[NSAffineTransform transform];
    NSRect region=self.pinned?doc.selection:NSMakeRect(0,0,doc.canvasSize.width,doc.canvasSize.height);
    [transform scaleXBy:self.bounds.size.width/region.size.width yBy:self.bounds.size.height/region.size.height];
    [transform translateXBy:-region.origin.x yBy:-region.origin.y];[transform concat];
    [doc.image drawInRect:NSMakeRect(0,0,doc.canvasSize.width,doc.canvasSize.height) fromRect:NSZeroRect operation:NSCompositingOperationCopy fraction:1 respectFlipped:YES hints:nil];
    NSDictionary *swappedMark=nil;
    NSInteger swappedIndex=-1;
    if(self.movingMark && self.movingPreviewMark && self.selectedMarkIndex>=0 && self.selectedMarkIndex<(NSInteger)doc.marks.count) {
        swappedIndex=self.selectedMarkIndex;
        swappedMark=doc.marks[swappedIndex];
        doc.marks[swappedIndex]=self.movingPreviewMark;
    }
    if(self.previewMark)[doc.marks addObject:self.previewMark];
    if(!self.pinned && !NSIsEmptyRect(doc.selection)) {
        [NSGraphicsContext saveGraphicsState];
        [NSBezierPath clipRect:doc.selection];
        [doc drawMarks];
        [NSGraphicsContext restoreGraphicsState];
    } else {
        [doc drawMarks];
    }
    if(self.previewMark)[doc.marks removeLastObject];
    if(swappedIndex>=0 && swappedMark) {
        doc.marks[swappedIndex]=swappedMark;
    }
    // Draw preview-only selection outline around the active annotation in Select mode.
    if([self.tool isEqual:@"select"] && self.selectedMarkIndex>=0 && self.selectedMarkIndex<(NSInteger)doc.marks.count && !self.selecting && !self.moving && !self.resizeEdges) {
        NSDictionary *activeMark=(self.movingMark && self.movingPreviewMark)?self.movingPreviewMark:doc.marks[self.selectedMarkIndex];
        NSRect markBox=[doc boundsForMark:activeMark];
        if(!NSIsEmptyRect(markBox)) {
            [NSGraphicsContext saveGraphicsState];
            if(!self.pinned && !NSIsEmptyRect(doc.selection))[NSBezierPath clipRect:doc.selection];
            NSBezierPath *outline=[NSBezierPath bezierPathWithRoundedRect:NSInsetRect(markBox,-4,-4) xRadius:4 yRadius:4];
            CGFloat dash[2]={5,3};
            [outline setLineDash:dash count:2 phase:0];
            outline.lineWidth=1.5;
            [NSColor.controlAccentColor setStroke];
            [outline stroke];
            [NSGraphicsContext restoreGraphicsState];
        }
    }
    [NSGraphicsContext restoreGraphicsState];
    if(!self.pinned) {
        NSRect r=doc.selection;
        if(NSIsEmptyRect(r))r=self.hoverRect;
        NSBezierPath *shade=[NSBezierPath bezierPathWithRect:self.bounds];
        if(!NSIsEmptyRect(r))[shade appendBezierPathWithRect:r];
        shade.windingRule=NSWindingRuleEvenOdd;
        [[[NSColor blackColor] colorWithAlphaComponent:0.36] setFill];[shade fill];
        if(!NSIsEmptyRect(r)) {
            [NSColor.controlAccentColor setStroke];NSBezierPath *border=[NSBezierPath bezierPathWithRect:r];border.lineWidth=1.5;[border stroke];
            for(int x=0;x<3;x++)for(int y=0;y<3;y++)if(x!=1||y!=1) {
                NSRect dot=NSMakeRect(r.origin.x+x*r.size.width/2-3,r.origin.y+y*r.size.height/2-3,6,6);
                [NSColor.whiteColor setFill];NSRectFill(dot);
                [NSColor.controlAccentColor setStroke];NSFrameRectWithWidth(dot,1.0);
            }
            NSRect badge=NSZeroRect;NSString *size=nil;
            if([self dimensionsBadgeForSelection:r rect:&badge text:&size]) {
                [[NSColor colorWithSRGBRed:0.08 green:0.10 blue:0.13 alpha:0.84] setFill];
                [[NSBezierPath bezierPathWithRoundedRect:badge xRadius:5 yRadius:5] fill];
                [size drawAtPoint:NSMakePoint(badge.origin.x+6,badge.origin.y+3) withAttributes:@{NSFontAttributeName:[NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightMedium],NSForegroundColorAttributeName:NSColor.whiteColor}];
            }
        }
        if(self.selecting || NSIsEmptyRect(doc.selection)) {
            NSPoint p=self.last;CGFloat side=108;
            NSRect magnifier=NSMakeRect(MIN(self.bounds.size.width-side-8,p.x+24),MIN(self.bounds.size.height-side-8,p.y+24),side,side);
            magnifier.origin.x=MAX(8,magnifier.origin.x);magnifier.origin.y=MAX(8,magnifier.origin.y);
            NSRect source=NSMakeRect(MAX(0,MIN(doc.canvasSize.width-18,p.x-9)),MAX(0,MIN(doc.canvasSize.height-18,doc.canvasSize.height-p.y-9)),18,18);
            [NSGraphicsContext saveGraphicsState];
            [NSBezierPath clipRect:magnifier];NSGraphicsContext.currentContext.imageInterpolation=NSImageInterpolationNone;
            [doc.image drawInRect:magnifier fromRect:source operation:NSCompositingOperationCopy fraction:1 respectFlipped:YES hints:nil];
            [NSColor.whiteColor setStroke];NSFrameRectWithWidth(magnifier,2);
            NSBezierPath *cross=[NSBezierPath new];[cross moveToPoint:NSMakePoint(NSMidX(magnifier)-9,NSMidY(magnifier))];[cross lineToPoint:NSMakePoint(NSMidX(magnifier)+9,NSMidY(magnifier))];
            [cross moveToPoint:NSMakePoint(NSMidX(magnifier),NSMidY(magnifier)-9)];[cross lineToPoint:NSMakePoint(NSMidX(magnifier),NSMidY(magnifier)+9)];[cross stroke];
            [NSGraphicsContext restoreGraphicsState];
        }
    }
}
- (NSButton *)button:(NSString *)title action:(SEL)action x:(CGFloat)x width:(CGFloat)width {
    NSButton *button=[NSButton buttonWithTitle:title target:self action:action];
    button.frame=NSMakeRect(x,6,width,26);button.bezelStyle=NSBezelStyleRounded;
    [self.toolbar addSubview:button];return button;
}
- (void)buildToolbar {
    [self.widthPopover close];self.widthPopover=nil;
    [self.toolbar removeFromSuperview];CGFloat width=497;
    BotCaptureSurface *toolbar=[[BotCaptureSurface alloc] initWithFrame:NSMakeRect(0,0,width,88)];
    self.toolbar=toolbar;toolbar.wantsLayer=YES;toolbar.fillColor=NSColor.windowBackgroundColor;
    toolbar.strokeColor=[NSColor.separatorColor colorWithAlphaComponent:0.65];
    toolbar.layer.cornerRadius=11;toolbar.layer.borderWidth=0.5;
    if(self.pinned) {
        if(!self.toolbarPanel)self.toolbarPanel=capturePanel(NSMakeRect(0,0,width,88),NO);
        ((BotCapturePanel *)self.toolbarPanel).captureCanvas=self;
        self.toolbarPanel.contentView=self.toolbar;[self.window addChildWindow:self.toolbarPanel ordered:NSWindowAbove];[self.toolbarPanel orderFront:nil];
    } else { ((BotCapturePanel *)self.window).captureCanvas=self;[self addSubview:self.toolbar]; }
    self.toolButtons=[NSMutableArray new];
    // Snipaste-style compact functional zones:
    // [Select & Annotation] | [Style] | [Undo/Redo] | [Cancel · Pin · Save · Copy]
    NSArray *symbols=@[@"@pointer",@"rectangle",@"arrow.up.right",@"@brush",@"@mosaic",@"eye.slash",@"@text"];
    NSArray *keys=@[@"select",@"rectangle",@"arrow",@"brush",@"mosaic",@"redact",@"text"];
    for(NSUInteger i=0;i<keys.count;i++) {
        BotCaptureToolbarButton *b=[self icon:symbols[i] key:[@"capture.tool." stringByAppendingString:keys[i]] fallback:keys[i] action:@selector(chooseTool:) x:8+i*30];
        b.identifier=keys[i];[self.toolButtons addObject:b];
    }
    [self separator:222];
    self.colorButton=[self icon:nil key:@"capture.color" fallback:@"Color" action:@selector(changeColor:) x:229];
    self.colorButton.identifier=@"color";
    self.widthButton=[self icon:nil key:@"capture.width" fallback:@"Stroke width" action:@selector(changeWidth:) x:259];
    [self separator:293];
    self.undoButton=[self icon:@"arrow.uturn.backward" key:@"capture.undo" fallback:@"Undo (⌘Z)" action:@selector(undoAction:) x:300];
    self.redoButton=[self icon:@"arrow.uturn.forward" key:@"capture.redo" fallback:@"Redo (⇧⌘Z)" action:@selector(redoAction:) x:330];
    [self separator:364];
    [self icon:@"xmark" key:@"capture.close" fallback:@"Cancel (Esc)" action:@selector(closeAction:) x:371];
    [self icon:@"pin" key:@"capture.pin" fallback:@"Pin (F3)" action:@selector(pinAction:) x:401];
    [self icon:@"@save" key:@"capture.save" fallback:@"Save (⌘S)" action:@selector(saveAction:) x:431];
    [self icon:@"doc.on.doc" key:@"capture.copy" fallback:@"Copy (⌘C)" action:@selector(copyAction:) x:461];
    BotCaptureSurface *composer=[[BotCaptureSurface alloc] initWithFrame:NSMakeRect(10,8,width-20,34)];composer.wantsLayer=YES;
    composer.layer.cornerRadius=8;composer.fillColor=NSColor.textBackgroundColor;
    composer.layer.borderWidth=0.5;composer.strokeColor=NSColor.separatorColor;
    [self.toolbar addSubview:composer];
    self.noteEditor=[[NSTextField alloc] initWithFrame:NSMakeRect(10,7,composer.bounds.size.width-122,20)];
    self.noteEditor.placeholderString=[self.owner text:@"capture.note" fallback:@"Add a note (optional)"];
    self.noteEditor.stringValue=self.document.note?:@"";self.noteEditor.font=[NSFont systemFontOfSize:13];self.noteEditor.delegate=self;
    self.noteEditor.editable=!self.document.identifier.length;
    self.noteEditor.bordered=NO;self.noteEditor.drawsBackground=NO;self.noteEditor.focusRingType=NSFocusRingTypeNone;
    [self.noteEditor setAccessibilityLabel:self.noteEditor.placeholderString];[composer addSubview:self.noteEditor];
    self.askButton=[[NSButton alloc] initWithFrame:NSZeroRect];self.askButton.cell=[BotCaptureAskCell new];
    self.askButton.target=self;self.askButton.action=@selector(askAction:);self.askButton.bordered=NO;
    self.askButton.image=[NSImage imageWithSystemSymbolName:@"sparkles" accessibilityDescription:nil];
    self.askButton.title=[self.owner text:@"capture.askButton" fallback:@"Ask Bot"];self.askButton.imagePosition=NSImageLeft;
    self.askButton.font=[NSFont systemFontOfSize:12 weight:NSFontWeightMedium];
    CGFloat askWidth=MAX(80,ceil([self.askButton.title sizeWithAttributes:@{NSFontAttributeName:self.askButton.font}].width)+43);
    self.askButton.frame=NSMakeRect(composer.bounds.size.width-askWidth-3,3,askWidth,28);
    self.askButton.wantsLayer=YES;self.askButton.layer.cornerRadius=6;[composer addSubview:self.askButton];
    [self.askButton setAccessibilityLabel:[self.owner text:@"capture.ask" fallback:@"Send to Bot"]];
    NSRect noteFrame=self.noteEditor.frame;noteFrame.size.width=NSMinX(self.askButton.frame)-18;self.noteEditor.frame=noteFrame;
    self.statusLabel=[NSTextField labelWithString:@""];self.statusLabel.frame=NSMakeRect(10,85,width-20,20);
    self.statusLabel.font=[NSFont systemFontOfSize:11];self.statusLabel.textColor=NSColor.secondaryLabelColor;
    [self.toolbar addSubview:self.statusLabel];
    [self updateAvailability];[self positionToolbar];[self updateTools];[self updateWidthPreview];
}
- (void)positionToolbar {
    if(!self.toolbar)return;
    CGFloat width=self.toolbar.frame.size.width;
    if(self.pinned) {
        NSRect frame=self.window.frame,visible=self.window.screen.visibleFrame;
        CGFloat x=MAX(NSMinX(visible)+8,MIN(NSMaxX(visible)-width-8,NSMaxX(frame)-width));
        CGFloat height=self.toolbar.frame.size.height;CGFloat y=frame.origin.y-height-8;if(y<NSMinY(visible))y=MIN(NSMaxY(visible)-height,NSMaxY(frame)+8);
        [self.toolbarPanel setFrameOrigin:NSMakePoint(x,y)];return;
    }
    NSRect r=self.document.selection;
    CGFloat x=MAX(8,MIN(self.bounds.size.width-width-8,NSMaxX(r)-width));
    CGFloat height=self.toolbar.frame.size.height;
    CGFloat y=NSMaxY(r)+10,above=NSMinY(r)-height-10;
    if(y+height>NSHeight(self.bounds)-8 && above>=8)y=above;
    y=MAX(8,MIN(NSHeight(self.bounds)-height-8,y));
    [self.toolbar setFrameOrigin:NSMakePoint(x,y)];
}
- (void)updateAvailability {
    BOOL pending=[self.document.outcome isEqual:@"unknown"]||[self.document.outcome isEqual:@"accepted"];
    BOOL supported=[self.owner.availability[@"state"] isEqual:@"supported"];
    self.askButton.enabled=supported&&!pending;
    self.askButton.contentTintColor=self.askButton.enabled?NSColor.controlAccentColor:NSColor.disabledControlTextColor;
    self.askButton.layer.backgroundColor=[NSColor.controlAccentColor colorWithAlphaComponent:self.askButton.enabled?0.16:0.04].CGColor;
    NSString *message=@"";
    if(pending)message=[self.owner text:@"capture.unknown" fallback:@"Delivery unconfirmed. Kept locally; will not resend."];
    else if([self.document.outcome isEqual:@"rejected"])message=[self.owner text:@"capture.rejected" fallback:@"Not sent. You can retry."];
    self.askButton.toolTip=self.askButton.enabled?[self.owner text:@"capture.ask" fallback:@"Send screenshot to Bot (Enter)"]:(message.length?message:self.owner.availability[@"message"]);
    [self showMessage:message];
}
- (void)showMessage:(NSString *)message {
    // Only delivery exceptions add another row.
    self.statusLabel.stringValue=message?:@"";self.statusLabel.hidden=!message.length;
    self.noteEditor.toolTip=message.length?message:nil;
    NSRect frame=self.toolbar.frame;frame.size.height=message.length?112:88;self.toolbar.frame=frame;
    if(self.pinned){NSRect panelFrame=self.toolbarPanel.frame;panelFrame.size.height=frame.size.height;[self.toolbarPanel setFrame:panelFrame display:YES];}
    [self positionToolbar];
    self.noteEditor.textColor=NSColor.labelColor;
}
- (void)chooseTool:(NSButton *)sender {
    if(self.document.identifier.length)return;
    [self commitText];self.tool=sender.identifier;self.selectedMarkIndex=-1;
    if(self.pinned){self.editing=YES;[self.window makeKeyWindow];}
    self.adjustingSelection=[self.tool isEqual:@"select"];
    [self updateTools];
    self.needsDisplay=YES;
    if(self.adjustingSelection||self.pinned)[self.window makeFirstResponder:self];else [self focusNote];
}
- (void)changeColor:(NSButton *)sender {
    NSArray *colors=@[NSColor.systemRedColor,NSColor.systemYellowColor,NSColor.systemBlueColor,NSColor.whiteColor,NSColor.blackColor];
    NSUInteger index=[colors indexOfObject:self.ink];
    if(index==NSNotFound)index=0;
    else index=(index+1)%colors.count;
    self.ink=colors[index];
    [self updateColorSwatch];
    [self updateWidthPreview];
    if(self.textEditor){
        self.textEditor.textColor=self.ink;
        self.textEditor.insertionPointColor=self.ink;
        self.textEditor.backgroundColor=botCaptureTextBackdropColor(self.ink);
        [self layoutTextEditor];
    }
}
- (void)changeWidth:(NSButton *)sender {
    if(self.widthPopover.shown){[self.widthPopover close];return;}
    NSViewController *controller=[NSViewController new];controller.view=[[NSView alloc] initWithFrame:NSMakeRect(0,0,228,108)];
    NSTextField *label=[NSTextField labelWithString:[self.owner text:@"capture.width" fallback:@"Stroke width"]];
    label.frame=NSMakeRect(16,76,150,18);label.font=[NSFont systemFontOfSize:12 weight:NSFontWeightMedium];[controller.view addSubview:label];
    self.widthValue=[NSTextField labelWithString:@""];self.widthValue.frame=NSMakeRect(164,76,48,18);
    self.widthValue.alignment=NSTextAlignmentRight;self.widthValue.font=[NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightRegular];[controller.view addSubview:self.widthValue];
    self.widthPreview=[[BotStrokePreview alloc] initWithFrame:NSMakeRect(16,38,196,28)];[controller.view addSubview:self.widthPreview];
    NSSlider *slider=[NSSlider sliderWithValue:self.stroke minValue:1 maxValue:16 target:self action:@selector(adjustWidth:)];
    slider.frame=NSMakeRect(16,10,196,22);slider.continuous=YES;slider.numberOfTickMarks=0;
    [slider setAccessibilityLabel:[self.owner text:@"capture.width" fallback:@"Stroke width"]];[controller.view addSubview:slider];
    self.widthPopover=[NSPopover new];self.widthPopover.contentViewController=controller;
    self.widthPopover.behavior=NSPopoverBehaviorTransient;self.widthPopover.animates=NO;
    [self updateWidthPreview];[self.widthPopover showRelativeToRect:sender.bounds ofView:sender preferredEdge:NSRectEdgeMaxY];
}
- (void)undoAction:(id)sender {if(self.document.identifier.length)return;[self commitText];self.selectedMarkIndex=-1;[self.document undo];[self updateHistoryButtons];self.needsDisplay=YES;}
- (void)redoAction:(id)sender {if(self.document.identifier.length)return;[self commitText];self.selectedMarkIndex=-1;[self.document redo];[self updateHistoryButtons];self.needsDisplay=YES;}

- (void)copyAction:(id)sender {[self copyImage];}
- (void)saveAction:(id)sender {[self save];}
- (void)pinAction:(id)sender {[self pin];}
- (void)askAction:(id)sender {
    if(self.gestureActive||!self.askButton.enabled)return;
    [self.widthPopover close];[self commitText];
    if(self.noteEditor)self.document.note=self.noteEditor.stringValue;[self.owner ask:self];
}
- (void)closeAction:(id)sender {
    [self.widthPopover close];
    [self cancelTextEdit];
    if(!self.pinned){[self.owner finish:YES];return;}
    [self.toolbarPanel orderOut:nil];[self.window orderOut:nil];
}
- (void)layoutTextEditor {
    if(!self.textEditor)return;
    NSRect region=self.pinned?self.document.selection:NSMakeRect(0,0,self.document.canvasSize.width,self.document.canvasSize.height);
    if(region.size.width<=0||region.size.height<=0)return;
    CGFloat sx=self.bounds.size.width/region.size.width,sy=self.bounds.size.height/region.size.height;
    CGFloat padX=kBotCaptureTextPadX*sx,padY=kBotCaptureTextPadY*sy;
    CGFloat fontSize=botCaptureTextFont(self.stroke).pointSize*sy;
    NSFont *font=[NSFont systemFontOfSize:fontSize weight:NSFontWeightSemibold];
    NSMutableParagraphStyle *style=[NSMutableParagraphStyle new];
    style.lineBreakMode=NSLineBreakByWordWrapping;
    NSDictionary *attrs=@{
        NSFontAttributeName:font,
        NSForegroundColorAttributeName:self.ink?:NSColor.systemRedColor,
        NSParagraphStyleAttributeName:style,
    };
    self.textEditor.font=font;
    self.textEditor.textColor=self.ink?:NSColor.systemRedColor;
    self.textEditor.insertionPointColor=self.ink?:NSColor.systemRedColor;
    self.textEditor.typingAttributes=attrs;
    NSTextStorage *storage=self.textEditor.textStorage;
    if(storage.length>0 && !self.textEditor.hasMarkedText) {
        [storage beginEditing];
        [storage addAttributes:attrs range:NSMakeRange(0,storage.length)];
        [storage endEditing];
    }
    NSRect sel=self.document.selection;
    CGFloat minViewW=MIN(kBotCaptureTextMinWidth,MAX(1.0,sel.size.width))*sx;
    CGFloat availW=MAX(1.0,(NSMaxX(sel)-self.textOrigin.x)*sx);
    CGFloat maxViewW=MIN(availW,MAX(1.0,self.textMaxWidth*sx));
    CGFloat contentLimit=MAX(1.0,maxViewW-padX*2.0);
    self.textEditor.textContainerInset=NSMakeSize(padX,padY);
    self.textEditor.textContainer.lineFragmentPadding=0;
    self.textEditor.textContainer.widthTracksTextView=NO;
    self.textEditor.textContainer.containerSize=NSMakeSize(contentLimit,CGFLOAT_MAX);
    NSLayoutManager *layout=self.textEditor.layoutManager;
    [layout ensureLayoutForTextContainer:self.textEditor.textContainer];
    NSRect used=[layout usedRectForTextContainer:self.textEditor.textContainer];
    NSRect extra=layout.extraLineFragmentRect;
    if(!NSIsEmptyRect(extra))used=NSUnionRect(used,extra);
    CGFloat minLineH=ceil([layout defaultLineHeightForFont:font]);
    CGFloat w=MIN(maxViewW,MAX(minViewW,ceil(used.size.width)+padX*2.0+4.0));
    CGFloat h=MAX(minLineH,ceil(used.size.height))+padY*2.0;
    CGFloat docH=h/sy;
    if(!NSIsEmptyRect(sel) && self.textOrigin.y+docH>NSMaxY(sel)) {
        CGFloat shiftedY=MAX(NSMinY(sel),NSMaxY(sel)-docH);
        if(shiftedY<self.textOrigin.y)self.textOrigin=NSMakePoint(self.textOrigin.x,shiftedY);
    }
    if(!NSIsEmptyRect(sel)) {
        CGFloat maxViewH=MAX(1.0,(NSMaxY(sel)-self.textOrigin.y)*sy);
        if(h>maxViewH)h=maxViewH;
    }
    CGFloat x=(self.textOrigin.x-region.origin.x)*sx;
    CGFloat y=(self.textOrigin.y-region.origin.y)*sy;
    self.textEditor.backgroundColor=botCaptureTextBackdropColor(self.ink);
    self.textEditor.frame=NSMakeRect(x,y,w,h);
    self.textEditor.layer.cornerRadius=kBotCaptureTextCornerRadius*sy;
}
- (void)beginTextEditAt:(NSPoint)point existingIndex:(NSInteger)index {
    [self commitText];
    NSRect sel=self.document.selection;
    NSString *initial=@"";
    if(index>=0 && index<(NSInteger)self.document.marks.count) {
        NSDictionary *mark=self.document.marks[index];
        self.editingMarkIndex=index;
        self.editingOriginalMark=[mark copy];
        self.document.hiddenMarkIndex=index;
        self.textOrigin=[mark[@"a"] pointValue];
        CGFloat avail=MAX(1.0,NSMaxX(sel)-self.textOrigin.x);
        CGFloat savedMax=[mark[@"maxWidth"] doubleValue];
        self.textMaxWidth=savedMax>0?MIN(savedMax,avail):avail;
        if(mark[@"color"])self.ink=mark[@"color"];
        if([mark[@"width"] doubleValue]>0)self.stroke=[mark[@"width"] doubleValue];
        initial=mark[@"text"]?:@"";
        [self updateColorSwatch];
        [self updateWidthPreview];
    } else {
        self.editingMarkIndex=-1;
        self.editingOriginalMark=nil;
        self.document.hiddenMarkIndex=-1;
        CGFloat minW=MIN(kBotCaptureTextMinWidth,MAX(1.0,sel.size.width));
        CGFloat minH=ceil(botCaptureTextFont(self.stroke).ascender-botCaptureTextFont(self.stroke).descender+botCaptureTextFont(self.stroke).leading)+kBotCaptureTextPadY*2.0;
        CGFloat clampedMinH=MIN(minH,MAX(1.0,sel.size.height));
        CGFloat ox=MAX(NSMinX(sel),MIN(point.x,NSMaxX(sel)-minW));
        CGFloat oy=MAX(NSMinY(sel),MIN(point.y,NSMaxY(sel)-clampedMinH));
        self.textOrigin=NSMakePoint(ox,oy);
        self.textMaxWidth=MAX(1.0,NSMaxX(sel)-ox);
    }
    BotCaptureTextView *editor=[[BotCaptureTextView alloc] initWithFrame:NSMakeRect(0,0,kBotCaptureTextMinWidth,32)];
    editor.captureCanvas=self;
    editor.richText=NO;
    editor.importsGraphics=NO;
    editor.allowsUndo=YES;
    editor.automaticQuoteSubstitutionEnabled=NO;
    editor.automaticDashSubstitutionEnabled=NO;
    editor.automaticTextReplacementEnabled=NO;
    editor.automaticSpellingCorrectionEnabled=NO;
    editor.verticallyResizable=NO;
    editor.horizontallyResizable=NO;
    editor.drawsBackground=YES;
    editor.wantsLayer=YES;
    editor.layer.borderWidth=1.0;
    [self.effectiveAppearance performAsCurrentDrawingAppearance:^{
        editor.backgroundColor=botCaptureTextBackdropColor(self.ink);
        editor.layer.borderColor=NSColor.controlAccentColor.CGColor;
    }];
    editor.string=initial;
    self.textEditor=editor;
    [self addSubview:editor];
    [self layoutTextEditor];
    [self.window makeKeyWindow];
    [self.window makeFirstResponder:editor];
    [editor setSelectedRange:NSMakeRange(editor.string.length,0)];
    self.needsDisplay=YES;
}
- (void)commitText {
    if(!self.textEditor)return;
    if(self.textEditor.hasMarkedText)[self.textEditor unmarkText];
    NSString *text=self.textEditor.string?:@"";
    NSString *trimmed=[text stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
    NSInteger editingIndex=self.editingMarkIndex;
    NSDictionary *original=self.editingOriginalMark;
    self.document.hiddenMarkIndex=-1;
    self.editingMarkIndex=-1;
    self.editingOriginalMark=nil;
    [self.textEditor removeFromSuperview];
    self.textEditor=nil;
    if(editingIndex>=0 && editingIndex<(NSInteger)self.document.marks.count) {
        if(trimmed.length>0) {
            NSDictionary *updated=@{
                @"kind":@"text",
                @"a":[NSValue valueWithPoint:self.textOrigin],
                @"b":[NSValue valueWithPoint:self.textOrigin],
                @"text":text,
                @"color":self.ink?:NSColor.systemRedColor,
                @"width":@(self.stroke),
                @"maxWidth":@(self.textMaxWidth),
            };
            BOOL unchanged=original &&
                NSEqualPoints([original[@"a"] pointValue],self.textOrigin) &&
                [original[@"text"] isEqual:text] &&
                [original[@"color"] isEqual:updated[@"color"]] &&
                fabs([original[@"width"] doubleValue]-self.stroke)<0.001 &&
                fabs([original[@"maxWidth"] doubleValue]-self.textMaxWidth)<0.001;
            if(!unchanged)[self.document replaceMarkAtIndex:(NSUInteger)editingIndex withMark:updated];
        } else {
            [self.document removeMarkAtIndex:(NSUInteger)editingIndex];
        }
    } else if(trimmed.length>0) {
        [self.document addMark:@{
            @"kind":@"text",
            @"a":[NSValue valueWithPoint:self.textOrigin],
            @"b":[NSValue valueWithPoint:self.textOrigin],
            @"text":text,
            @"color":self.ink?:NSColor.systemRedColor,
            @"width":@(self.stroke),
            @"maxWidth":@(self.textMaxWidth),
        }];
    }
    [self updateHistoryButtons];
    [self.window makeFirstResponder:self];
    self.needsDisplay=YES;
}
- (void)cancelTextEdit {
    if(!self.textEditor)return;
    self.document.hiddenMarkIndex=-1;
    self.editingMarkIndex=-1;
    self.editingOriginalMark=nil;
    [self.textEditor removeFromSuperview];
    self.textEditor=nil;
    [self.window makeFirstResponder:self];
    self.needsDisplay=YES;
}
- (NSInteger)resizeEdgesForPoint:(NSPoint)point selection:(NSRect)r tolerance:(CGFloat)tolerance {
    if(NSIsEmptyRect(r) || !NSPointInRect(point,NSInsetRect(r,-tolerance,-tolerance)))return 0;
    NSInteger edges=0;
    if(fabs(point.x-NSMinX(r))<=tolerance)edges|=1;
    else if(fabs(point.x-NSMaxX(r))<=tolerance)edges|=2;
    if(fabs(point.y-NSMinY(r))<=tolerance)edges|=4;
    else if(fabs(point.y-NSMaxY(r))<=tolerance)edges|=8;
    return edges;
}
- (void)updateCursorForPoint:(NSPoint)p {
    if(self.pinned && !self.editing){[NSCursor.arrowCursor set];return;}
    if(self.toolbar && !self.toolbar.hidden && !self.pinned) {
        NSPoint viewPt=p;
        if(NSPointInRect(viewPt,self.toolbar.frame)){[NSCursor.arrowCursor set];return;}
    }
    if([self.tool isEqual:@"text"]) {
        if(NSPointInRect(p,self.document.selection))[NSCursor.IBeamCursor set];
        else [NSCursor.arrowCursor set];
        return;
    }
    if(![self.tool isEqual:@"select"]) {
        if(NSPointInRect(p,self.document.selection))[NSCursor.crosshairCursor set];
        else [NSCursor.arrowCursor set];
        return;
    }
    if(!self.pinned && !NSIsEmptyRect(self.document.selection)) {
        NSInteger edges=[self resizeEdgesForPoint:p selection:self.document.selection tolerance:7.0];
        if(edges) {
            if((edges&3)!=0 && (edges&12)==0)[NSCursor.resizeLeftRightCursor set];
            else if((edges&12)!=0 && (edges&3)==0)[NSCursor.resizeUpDownCursor set];
            else [NSCursor.crosshairCursor set];
            return;
        }
        if(NSPointInRect(p,self.document.selection)) {
            if([self.document hitTestMarkAtPoint:p]>=0)[NSCursor.openHandCursor set];
            else [NSCursor.openHandCursor set];
            return;
        }
        [NSCursor.crosshairCursor set];
        return;
    }
    if(self.pinned && self.editing && NSPointInRect(p,self.document.selection)) {
        if([self.document hitTestMarkAtPoint:p]>=0)[NSCursor.openHandCursor set];
        else [NSCursor.arrowCursor set];
        return;
    }
    [NSCursor.crosshairCursor set];
}
- (void)mouseMoved:(NSEvent *)event {
    self.last=[self documentPoint:event];
    if(!self.pinned && NSIsEmptyRect(self.document.selection)) {
        self.hoverRect=NSZeroRect;
        for(NSValue *value in self.document.windows)if(NSPointInRect(self.last,value.rectValue)){self.hoverRect=value.rectValue;break;}
        self.needsDisplay=YES;
    }
    [self updateCursorForPoint:self.last];
}
- (void)mouseDown:(NSEvent *)event {
    BOOL hadTextEditor=self.textEditor!=nil;
    self.gestureActive=YES;[self.window makeFirstResponder:self];[self commitText];
    if(self.pinned&&!self.editing) {
        if(event.clickCount==2){self.gestureActive=NO;[self closeAction:nil];return;}
        [self.window performWindowDragWithEvent:event];self.gestureActive=NO;return;
    }
    if(self.document.identifier.length){self.gestureActive=NO;return;}
    self.start=self.last=[self documentPoint:event];
    self.originalSelection=self.document.selection;self.resizeEdges=0;self.moving=NO;self.selecting=NO;
    self.movingMark=NO;self.movedMarkDuringDrag=NO;self.movingOriginalMark=nil;self.movingPreviewMark=nil;
    if([self.tool isEqual:@"select"]) {
        // Preserve double-click to edit existing text annotations.
        if(event.clickCount==2 && NSPointInRect(self.start,self.document.selection)) {
            NSInteger hit=[self.document hitTestTextMarkAtPoint:self.start];
            if(hit>=0) {
                self.selectedMarkIndex=-1;
                self.tool=@"text";[self updateTools];
                [self beginTextEditAt:self.start existingIndex:hit];
                self.gestureActive=NO;return;
            }
        }
        // Explicit hit priority in Select mode:
        // 1. Selection corner/edge resize handles (overlay only)
        // 2. Topmost existing annotation inside the selection (select & drag)
        // 3. Selection interior (drag selection box, overlay only)
        // 4. Outside selection (drag a new selection, overlay only)
        NSRect r=self.document.selection;
        NSInteger edges=self.pinned?0:[self resizeEdgesForPoint:self.start selection:r tolerance:7.0];
        if(edges) {
            self.selectedMarkIndex=-1;
            self.resizeEdges=edges;
            self.toolbar.hidden=YES;
        } else if(!NSIsEmptyRect(r) && NSPointInRect(self.start,r)) {
            NSInteger hitMark=[self.document hitTestMarkAtPoint:self.start];
            if(hitMark>=0) {
                self.selectedMarkIndex=hitMark;
                self.movingMark=YES;
                self.movedMarkDuringDrag=NO;
                self.movingOriginalMark=self.document.marks[hitMark];
                self.movingPreviewMark=self.movingOriginalMark;
                [NSCursor.closedHandCursor set];
            } else if(!self.pinned) {
                self.selectedMarkIndex=-1;
                self.moving=YES;
                self.toolbar.hidden=YES;
                [NSCursor.closedHandCursor set];
            } else {
                self.selectedMarkIndex=-1;
                self.gestureActive=NO;
            }
        } else if(!self.pinned) {
            self.selectedMarkIndex=-1;
            self.selecting=YES;self.document.selection=NSZeroRect;[self.document clearMarks];[self updateHistoryButtons];
            self.toolbar.hidden=YES;
        } else {
            self.selectedMarkIndex=-1;
            self.gestureActive=NO;
        }
    } else if(NSPointInRect(self.start,self.document.selection)) {
        self.selectedMarkIndex=-1;
        if([self.tool isEqual:@"text"]) {
            NSInteger hit=[self.document hitTestTextMarkAtPoint:self.start];
            if(hit>=0) {
                [self beginTextEditAt:self.start existingIndex:hit];
            } else if(!hadTextEditor) {
                [self beginTextEditAt:self.start existingIndex:-1];
            }
            self.gestureActive=NO;
        } else if([self.tool isEqual:@"brush"]) {
            self.previewBrushPoints=[NSMutableArray arrayWithObject:[NSValue valueWithPoint:self.start]];
            self.previewMark=@{@"kind":@"brush",@"a":[NSValue valueWithPoint:self.start],@"b":[NSValue valueWithPoint:self.start],@"points":self.previewBrushPoints,@"width":@(self.stroke),@"color":self.ink};
        } else self.previewMark=@{@"kind":self.tool,@"a":[NSValue valueWithPoint:self.start],@"b":[NSValue valueWithPoint:self.start],@"width":@(self.stroke),@"color":self.ink};
    } else {
        self.gestureActive=NO;
    }
    self.needsDisplay=YES;
}
- (void)mouseDragged:(NSEvent *)event {
    if(self.document.identifier.length || self.pinned&&!self.editing)return;
    NSPoint p=[self documentPoint:event];self.last=p;
    NSRect bounds=NSMakeRect(0,0,self.document.canvasSize.width,self.document.canvasSize.height);
    if(self.selecting)self.document.selection=selectionBetween(self.start,p,bounds);
    else if(self.movingMark && self.movingOriginalMark) {
        NSDictionary *moved=[self.document translatedMark:self.movingOriginalMark dx:(p.x-self.start.x) dy:(p.y-self.start.y) withinRect:self.document.selection];
        if(moved) {
            NSPoint origA=[self.movingOriginalMark[@"a"] pointValue],movedA=[moved[@"a"] pointValue];
            if(fabs(movedA.x-origA.x)>0.01 || fabs(movedA.y-origA.y)>0.01)self.movedMarkDuringDrag=YES;
            self.movingPreviewMark=moved;
        }
    } else if(self.moving) {
        NSRect r=self.originalSelection;r.origin.x+=p.x-self.start.x;r.origin.y+=p.y-self.start.y;
        r.origin.x=MAX(0,MIN(bounds.size.width-r.size.width,r.origin.x));r.origin.y=MAX(0,MIN(bounds.size.height-r.size.height,r.origin.y));
        self.document.selection=r;
    } else if(self.resizeEdges) {
        NSRect r=self.originalSelection;NSPoint a=r.origin,b=NSMakePoint(NSMaxX(r),NSMaxY(r));
        if(self.resizeEdges&1)a.x=p.x;if(self.resizeEdges&2)b.x=p.x;
        if(self.resizeEdges&4)a.y=p.y;if(self.resizeEdges&8)b.y=p.y;
        NSRect resized=selectionBetween(a,b,bounds);
        if(resized.size.width>=4 && resized.size.height>=4)self.document.selection=resized;
    } else if(self.previewMark) {
        NSRect r=self.document.selection;p.x=MAX(NSMinX(r),MIN(NSMaxX(r),p.x));p.y=MAX(NSMinY(r),MIN(NSMaxY(r),p.y));
        if([self.previewMark[@"kind"] isEqual:@"brush"] && self.previewBrushPoints) {
            NSPoint prev=self.previewBrushPoints.lastObject.pointValue;
            if(hypot(p.x-prev.x,p.y-prev.y)>=1.0) {
                [self.previewBrushPoints addObject:[NSValue valueWithPoint:p]];
                NSMutableDictionary *mark=[self.previewMark mutableCopy];
                mark[@"b"]=[NSValue valueWithPoint:p];
                self.previewMark=mark;
            }
        } else {
            NSMutableDictionary *mark=[self.previewMark mutableCopy];mark[@"b"]=[NSValue valueWithPoint:p];self.previewMark=mark;
        }
    }
    self.needsDisplay=YES;
}
- (void)mouseUp:(NSEvent *)event {
    BOOL wasMarkInteraction=self.movingMark;
    if(self.selecting&&NSIsEmptyRect(self.document.selection)&&!NSIsEmptyRect(self.hoverRect))self.document.selection=self.hoverRect;
    if(self.movingMark) {
        if(self.movedMarkDuringDrag && self.movingPreviewMark && self.selectedMarkIndex>=0 && self.selectedMarkIndex<(NSInteger)self.document.marks.count) {
            [self.document replaceMarkAtIndex:(NSUInteger)self.selectedMarkIndex withMark:self.movingPreviewMark];
            [self updateHistoryButtons];
        }
        self.movingMark=NO;self.movedMarkDuringDrag=NO;self.movingOriginalMark=nil;self.movingPreviewMark=nil;
    }
    if(self.previewMark){
        NSDictionary *committed=self.previewMark;
        if([committed[@"kind"] isEqual:@"brush"] && self.previewBrushPoints) {
            NSPoint p=[self documentPoint:event];
            NSRect r=self.document.selection;
            p.x=MAX(NSMinX(r),MIN(NSMaxX(r),p.x));p.y=MAX(NSMinY(r),MIN(NSMaxY(r),p.y));
            NSPoint prev=self.previewBrushPoints.lastObject.pointValue;
            if(hypot(p.x-prev.x,p.y-prev.y)>=0.5)[self.previewBrushPoints addObject:[NSValue valueWithPoint:p]];
            NSMutableDictionary *copy=[committed mutableCopy];
            copy[@"points"]=[self.previewBrushPoints copy];
            copy[@"b"]=self.previewBrushPoints.lastObject;
            committed=[copy copy];
            self.previewBrushPoints=nil;
        }
        [self.document addMark:committed];self.previewMark=nil;[self updateHistoryButtons];
    }
    self.selecting=NO;self.moving=NO;self.resizeEdges=0;
    if(self.document.selection.size.width>=1 && self.document.selection.size.height>=1) {
        if(!self.toolbar)[self buildToolbar];self.toolbar.hidden=self.pinned&&!self.editing;[self positionToolbar];
    }
    self.needsDisplay=YES;
    self.gestureActive=NO;
    [self updateCursorForPoint:[self documentPoint:event]];
    if(!self.pinned&&!self.adjustingSelection&&!wasMarkInteraction&&![self.tool isEqual:@"select"])[self focusNote];
}
- (void)rightMouseDown:(NSEvent *)event {
    if(self.textEditor){[self commitText];return;}
    if(!self.pinned){self.tool=@"select";self.selectedMarkIndex=-1;[self updateTools];self.needsDisplay=YES;return;}
    NSMenu *menu=[NSMenu new];
    NSArray *names=@[[self.owner text:@"capture.copy" fallback:@"Copy"],[self.owner text:@"capture.save" fallback:@"Save"],[self.owner text:@"capture.edit" fallback:@"Annotate"],@"Ask Bot",[self.owner text:@"capture.hidePin" fallback:@"Hide"],[self.owner text:@"capture.closePin" fallback:@"Close"]];
    NSArray *actions=@[NSStringFromSelector(@selector(copyAction:)),NSStringFromSelector(@selector(saveAction:)),NSStringFromSelector(@selector(editPin:)),NSStringFromSelector(@selector(askAction:)),NSStringFromSelector(@selector(closeAction:)),NSStringFromSelector(@selector(destroyPin:))];
    menu.autoenablesItems=NO;
    for(NSUInteger i=0;i<names.count;i++){NSMenuItem *item=[menu addItemWithTitle:names[i] action:NSSelectorFromString(actions[i]) keyEquivalent:@""];item.target=self;if(i==3)item.enabled=[self.owner.availability[@"state"] isEqual:@"supported"]&&![self.document.outcome isEqual:@"unknown"];if(i==2)item.enabled=!self.document.identifier.length;}
    [NSMenu popUpContextMenu:menu withEvent:event forView:self];
}
- (void)editPin:(id)sender {
    if(self.document.identifier.length)return;
    self.editing=!self.editing;
    if(self.editing){[self buildToolbar];self.tool=@"arrow";[self updateTools];[self.window makeKeyWindow];}
    else {self.toolbar.hidden=YES;[self.toolbarPanel orderOut:nil];[self commitText];}
}
- (void)destroyPin:(id)sender {
    NSString *identifier=self.document.identifier;
    if(identifier.length && self.owner.handle && ![self.document.outcome isEqual:@"unknown"])
        desktopCaptureEvent(self.owner.handle,23,(char *)identifier.UTF8String);
    [self.widthPopover close];self.widthPopover=nil;
    NSWindow *pinWindow=self.window;
    if(self.toolbarPanel){[pinWindow removeChildWindow:self.toolbarPanel];self.toolbarPanel.contentView=nil;[self.toolbarPanel close];self.toolbarPanel=nil;}
    [self.owner.pins removeObject:(BotCapturePanel *)pinWindow];
    pinWindow.contentView=nil;[pinWindow close];
}
- (void)scrollWheel:(NSEvent *)event {
    if(!self.pinned||self.editing)return;
    CGFloat factor=event.scrollingDeltaY>0?1.08:0.92;
    NSRect frame=self.window.frame;NSSize available=self.window.screen.visibleFrame.size;
    CGFloat maxWidth=MIN(available.width,available.height*self.document.selection.size.width/self.document.selection.size.height);
    CGFloat width=MIN(maxWidth,MAX(80,frame.size.width*factor));
    CGFloat height=width*self.document.selection.size.height/self.document.selection.size.width;
    frame.origin.y+=frame.size.height-height;frame.size=NSMakeSize(width,height);
    NSRect visible=self.window.screen.visibleFrame;
    frame.origin.x=MAX(NSMinX(visible),MIN(NSMaxX(visible)-width,frame.origin.x));
    frame.origin.y=MAX(NSMinY(visible),MIN(NSMaxY(visible)-height,frame.origin.y));
    [self.window setFrame:frame display:YES];[self positionToolbar];
}
- (void)keyDown:(NSEvent *)event {
    if(event.isARepeat&&(event.keyCode==36||event.keyCode==76))return;
    if(event.keyCode==36||event.keyCode==76){[self askAction:nil];return;}
    if(!self.pinned&&[event.charactersIgnoringModifiers isEqual:@" "]){[self focusNote];return;}
    BOOL cmd=(event.modifierFlags&NSEventModifierFlagCommand)!=0;
    NSString *key=event.charactersIgnoringModifiers.lowercaseString;
    if(cmd&&[key isEqual:@"c"]){[self copyImage];return;}
    if(cmd&&[key isEqual:@"s"]){[self save];return;}
    if(cmd&&[key isEqual:@"z"]){if(event.modifierFlags&NSEventModifierFlagShift)[self redoAction:nil];else [self undoAction:nil];return;}
    if(event.keyCode==53){if(self.textEditor){[self cancelTextEdit];}else if(self.pinned&&self.editing)[self editPin:nil];else [self closeAction:nil];return;}
    if(self.pinned&&[key isEqual:@" "]){[self editPin:nil];return;}
    if((event.keyCode==51||event.keyCode==117)&&!self.document.identifier.length){
        if([self.tool isEqual:@"select"]&&self.selectedMarkIndex>=0&&self.selectedMarkIndex<(NSInteger)self.document.marks.count) {
            [self.document removeMarkAtIndex:(NSUInteger)self.selectedMarkIndex];
            self.selectedMarkIndex=-1;
            [self updateHistoryButtons];
            self.needsDisplay=YES;
            return;
        }
        [self undoAction:nil];return;
    }
    if(event.keyCode>=123&&event.keyCode<=126&&!self.pinned&&!self.document.identifier.length) {
        [self commitText];
        NSRect r=self.document.selection;double step=(event.modifierFlags&NSEventModifierFlagShift)?10:1/self.document.pixelScale;
        if(event.keyCode==123)r.origin.x-=step;if(event.keyCode==124)r.origin.x+=step;
        if(event.keyCode==125)r.origin.y+=step;if(event.keyCode==126)r.origin.y-=step;
        r.origin.x=MAX(0,MIN(self.document.canvasSize.width-r.size.width,r.origin.x));
        r.origin.y=MAX(0,MIN(self.document.canvasSize.height-r.size.height,r.origin.y));self.document.selection=r;
        [self positionToolbar];self.needsDisplay=YES;return;
    }
    [super keyDown:event];
}
// Standard responder selectors cover menu commands as well as keyDown.
- (void)copy:(id)sender {[self copyImage];}
- (void)saveDocument:(id)sender {[self save];}
- (void)undo:(id)sender {[self undoAction:sender];}
- (void)redo:(id)sender {[self redoAction:sender];}
- (BOOL)validateUserInterfaceItem:(id<NSValidatedUserInterfaceItem>)item {
    if(item.action==@selector(copy:)||item.action==@selector(saveDocument:))return !NSIsEmptyRect(self.document.selection);
    return YES;
}
- (void)copyImage {
    [self.widthPopover close];
    [self commitText];NSImage *image=imageFromBitmap([self.document renderWithMaximumEdge:0]);
    if(!image)return;
    [NSPasteboard.generalPasteboard clearContents];
    if([NSPasteboard.generalPasteboard writeObjects:@[image]]){if(!self.pinned)[self.owner finish:YES];else [self showMessage:[self.owner text:@"capture.copied" fallback:@"Copied"]];}
}
- (void)save {
    [self commitText];NSSavePanel *panel=[NSSavePanel savePanel];panel.allowedContentTypes=@[UTTypePNG];panel.nameFieldStringValue=@"Screenshot.png";
    [panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse response){
        if(response!=NSModalResponseOK)return;
        NSData *data=[[self.document renderWithMaximumEdge:0] representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
        NSError *error=nil;
        if(![data writeToURL:panel.URL options:NSDataWritingAtomic error:&error])[self showMessage:[self.owner text:@"capture.saveFailed" fallback:@"Could not save image"]];
        else if(!self.pinned)[self.owner finish:YES];
    }];
}
- (void)pin {
    [self commitText];if(self.pinned){[self editPin:nil];return;}
    NSRect r=self.document.selection;NSRect screen=self.window.frame;
    [self.owner pinDocument:self.document at:NSMakePoint(screen.origin.x+r.origin.x,NSMaxY(screen)-NSMaxY(r))];
    [self.owner finish:YES];
}
@end

@implementation BotCapture
- (instancetype)init {
    if((self=[super init])) {
        _enabled=YES;
        _includeBot=NO;
        _pins=[NSMutableArray new];_availability=@{@"state":@"unknown"};_language=@{};_excludedWindows=@[];_observers=[NSMutableArray new];
        __weak BotCapture *weak=self;
        _refreshTimer=[NSTimer scheduledTimerWithTimeInterval:3 repeats:YES block:^(NSTimer *timer){
            BotCapture *strong=weak;
            if(strong && (strong.overlay || strong.pins.count))[strong refresh];
        }];
        _keyMonitor=[NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown handler:^NSEvent *(NSEvent *event){
            BotCapture *owner=weak;if(!owner)return event;
            NSMutableArray *canvases=[NSMutableArray new];if(owner.canvas)[canvases addObject:owner.canvas];
            for(NSWindow *pin in owner.pins)[canvases addObject:pin.contentView];
            for(BotCaptureCanvas *canvas in canvases) {
                if(canvas.widthPopover.shown&&(event.keyCode==36||event.keyCode==76||event.keyCode==53)) {
                    [canvas.widthPopover close];
                    if(canvas.textEditor)[canvas.window makeFirstResponder:canvas.textEditor];
                    else [canvas focusNote];
                    return nil;
                }
            }
            if([event.window isKindOfClass:BotCapturePanel.class]&&event.isARepeat&&(event.keyCode==36||event.keyCode==76))return nil;
            return event;
        }];
        for(NSString *event in @[NSApplicationDidChangeScreenParametersNotification]) {
            id observer=[NSNotificationCenter.defaultCenter addObserverForName:event object:nil queue:NSOperationQueue.mainQueue usingBlock:^(NSNotification *note){
                BotCapture *strong=weak;[strong finish:NO];
                for(NSWindow *pin in strong.pins) {
                    BOOL visible=NO;for(NSScreen *screen in NSScreen.screens)if(NSIntersectsRect(screen.visibleFrame,pin.frame)){visible=YES;break;}
                    if(!visible && NSScreen.mainScreen)[pin setFrameOrigin:NSScreen.mainScreen.visibleFrame.origin];
                }
            }];[_observers addObject:observer];
        }
        id observer=[NSWorkspace.sharedWorkspace.notificationCenter addObserverForName:NSWorkspaceActiveSpaceDidChangeNotification object:nil queue:NSOperationQueue.mainQueue usingBlock:^(NSNotification *note){[weak finish:NO];}];
        [_observers addObject:observer];
    }return self;
}
- (NSString *)text:(NSString *)key fallback:(NSString *)fallback {return self.language[key]?:fallback;}
- (void)refresh {if(!self.stopped&&self.handle)desktopCaptureEvent(self.handle,20,"");}
- (void)setAvailability:(NSDictionary *)state {
    _availability=state?:@{@"state":@"unknown"};
    [self.canvas updateAvailability];for(NSWindow *pin in self.pins)[(BotCaptureCanvas *)pin.contentView updateAvailability];
}
- (NSSet<NSNumber *> *)excludedWindowNumbers {
    if(self.includeBot)return [NSSet set];
    NSMutableSet<NSNumber *> *excluded=[NSMutableSet new];
    for(NSWindow *window in self.excludedWindows) {
        if(window.windowNumber>0)[excluded addObject:@(window.windowNumber)];
    }
    if(self.excludedWindowProvider) {
        for(NSWindow *window in self.excludedWindowProvider()) {
            if([window isKindOfClass:NSWindow.class] && window.windowNumber>0)[excluded addObject:@(window.windowNumber)];
        }
    }
    return excluded;
}
- (void)capture {
    if(self.stopped||!self.enabled)return;
    if(self.overlay||self.preparing) {[self finish:YES];return;}
    [self refresh];
    self.previousApp=NSWorkspace.sharedWorkspace.frontmostApplication;
    if(bot_screen_capture_denied()) {
        NSAlert *alert=[NSAlert new];alert.messageText=[self text:@"capture.permission" fallback:@"Allow screen capture in Settings → Privacy & permissions, then try again."];
        [alert addButtonWithTitle:[self text:@"capture.ok" fallback:@"OK"]];[alert runModal];return;
    }
    if(@available(macOS 14.0,*)) {
        self.preparing=YES;NSUInteger generation=++self.generation;
        NSPoint pointer=NSEvent.mouseLocation;NSScreen *screen=NSScreen.mainScreen;
        for(NSScreen *candidate in NSScreen.screens)if(NSPointInRect(pointer,candidate.frame)){screen=candidate;break;}
        NSRect frame=screen.frame;CGDirectDisplayID displayID=[screen.deviceDescription[@"NSScreenNumber"] unsignedIntValue];
        NSString *application=self.previousApp.localizedName?:@"";
        pid_t pid=self.previousApp.processIdentifier;
        CGFloat mainHeight=NSScreen.screens.firstObject.frame.size.height;
        NSArray *windowInfo=CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly|kCGWindowListExcludeDesktopElements,kCGNullWindowID));
        NSMutableArray *rects=[NSMutableArray new];NSString *title=@"";
        for(NSDictionary *info in windowInfo) {
            if([info[(id)kCGWindowLayer] intValue]!=0)continue;
            CGRect cg; if(!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)info[(id)kCGWindowBounds],&cg))continue;
            NSRect local=NSMakeRect(cg.origin.x-frame.origin.x,cg.origin.y-(mainHeight-NSMaxY(frame)),cg.size.width,cg.size.height);
            local=NSIntersectionRect(local,NSMakeRect(0,0,frame.size.width,frame.size.height));
            if(local.size.width>20 && local.size.height>20)[rects addObject:[NSValue valueWithRect:local]];
            if(!title.length && [info[(id)kCGWindowOwnerPID] intValue]==pid)title=info[(id)kCGWindowName]?:@"";
        }
        NSSet<NSNumber *> *excluded=[self excludedWindowNumbers];
        __weak BotCapture *weak=self;
        // This path is entered only by an explicit F1/menu action. Let the
        // capture framework request first-use consent here; preflight alone
        // cannot distinguish a new installation from a previously denied one.
        [SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:YES completionHandler:^(SCShareableContent *content,NSError *error) {
            dispatch_async(dispatch_get_main_queue(), ^{
                BotCapture *strong=weak;if(!strong || strong.stopped||generation!=strong.generation)return;
                SCDisplay *display=nil;for(SCDisplay *d in content.displays)if(d.displayID==displayID){display=d;break;}
                if(error||!display){
                    strong.preparing=NO;
                    if([error.domain isEqualToString:SCStreamErrorDomain]&&error.code==SCStreamErrorUserDeclined) {
                        bot_screen_capture_set_denied(1);
                        return; // Respect the OS decision without a second alert.
                    }
                    [strong captureError];return;
                }
                NSMutableArray *exclude=[NSMutableArray new];for(SCWindow *w in content.windows)if([excluded containsObject:@(w.windowID)])[exclude addObject:w];
                SCContentFilter *filter=[[SCContentFilter alloc] initWithDisplay:display excludingWindows:exclude];
                SCStreamConfiguration *config=[SCStreamConfiguration new];
                config.width=MAX(1,llround(frame.size.width*screen.backingScaleFactor));config.height=MAX(1,llround(frame.size.height*screen.backingScaleFactor));config.showsCursor=NO;
                [SCScreenshotManager captureImageWithFilter:filter configuration:config completionHandler:^(CGImageRef image,NSError *failure) {
                    NSImage *still=image?[[NSImage alloc] initWithCGImage:image size:frame.size]:nil;
                    CGFloat scale=image?(CGFloat)CGImageGetWidth(image)/frame.size.width:1;
                    dispatch_async(dispatch_get_main_queue(), ^{
                        BotCapture *owner=weak;if(!owner || owner.stopped||generation!=owner.generation)return;
                        owner.preparing=NO;
                        if(failure||!still){[owner captureError];return;}
                        BotCaptureDocument *doc=[BotCaptureDocument new];doc.image=still;doc.canvasSize=frame.size;doc.pixelScale=scale;doc.capturedAt=[[NSISO8601DateFormatter new] stringFromDate:NSDate.date];
                        doc.windows=rects;doc.applicationName=application;doc.windowTitle=title;
                        owner.overlay=capturePanel(frame,YES);owner.canvas=[[BotCaptureCanvas alloc] initWithFrame:NSMakeRect(0,0,frame.size.width,frame.size.height)];
                        owner.canvas.owner=owner;owner.canvas.document=doc;owner.canvas.last=NSMakePoint(pointer.x-frame.origin.x,NSMaxY(frame)-pointer.y);
                        owner.overlay.contentView=owner.canvas;[owner.overlay makeKeyAndOrderFront:nil];[owner.overlay makeFirstResponder:owner.canvas];
                    });
                }];
            });
        }];
    } else {
        NSAlert *alert=[NSAlert new];alert.messageText=[self text:@"capture.unsupported" fallback:@"Screen capture requires macOS 14 or later."];[alert runModal];
    }
}
- (void)captureError {
    NSAlert *alert=[NSAlert new];alert.messageText=[self text:@"capture.failed" fallback:@"Could not capture this display. Check screen access and try again."];[alert runModal];
}
- (void)finish:(BOOL)restoreFocus {
    ++self.generation;self.preparing=NO;
    [self.canvas.widthPopover close];self.canvas.widthPopover=nil;
    BOOL wasKey=self.overlay.keyWindow;
    [self.overlay orderOut:nil];self.overlay.contentView=nil;[self.overlay close];self.overlay=nil;self.canvas=nil;
    if(restoreFocus&&wasKey&&self.previousApp&&!self.previousApp.terminated)[self.previousApp activateWithOptions:0];
    self.previousApp=nil;
}
- (void)pinDocument:(BotCaptureDocument *)document at:(NSPoint)point {
    // Pin retains original context in its document; crop presentation uses a
    // separate view transform without replacing the full capture.
    NSBitmapImageRep *rep=[document renderWithMaximumEdge:0];if(!rep)return;
    NSScreen *screen=NSScreen.mainScreen;
    for(NSScreen *candidate in NSScreen.screens)if(NSPointInRect(point,candidate.frame)){screen=candidate;break;}
    NSRect available=screen.visibleFrame;
    CGFloat scale=MIN(1,MIN(available.size.width*0.8/document.selection.size.width,available.size.height*0.8/document.selection.size.height));
    CGFloat width=MAX(1,document.selection.size.width*scale),height=MAX(1,document.selection.size.height*scale);
    point.x=MAX(NSMinX(available),MIN(NSMaxX(available)-width,point.x));point.y=MAX(NSMinY(available),MIN(NSMaxY(available)-height,point.y));
    BotCapturePanel *pin=capturePanel(NSMakeRect(point.x,point.y,width,height),NO);
    BotCaptureCanvas *canvas=[[BotCaptureCanvas alloc] initWithFrame:NSMakeRect(0,0,pin.frame.size.width,pin.frame.size.height)];
    canvas.owner=self;canvas.document=document;canvas.pinned=YES;
    pin.contentView=canvas;pin.captureCanvas=canvas;canvas.autoresizingMask=NSViewWidthSizable|NSViewHeightSizable;
    [self.pins addObject:pin];[pin orderFrontRegardless];
}
- (void)paste {
    if(!self.enabled)return;
    if(self.overlay){[self.canvas pin];return;}
    if(self.stopped)return;
    NSImage *image=[[NSImage alloc] initWithPasteboard:NSPasteboard.generalPasteboard];if(!image)return;
    NSRect rect=NSMakeRect(0,0,image.size.width,image.size.height);
    if(rect.size.width<1||rect.size.height<1||rect.size.width>16384||rect.size.height>16384)return;
    BotCaptureDocument *doc=[BotCaptureDocument new];doc.image=image;doc.canvasSize=image.size;doc.selection=rect;
    for(NSImageRep *rep in image.representations)if(rep.pixelsWide>0)doc.pixelScale=MAX(doc.pixelScale,(CGFloat)rep.pixelsWide/image.size.width);
    doc.source=@"clipboard";
    [self pinDocument:doc at:NSEvent.mouseLocation];[self refresh];
}
- (void)togglePins {
    if(!self.enabled)return;
    BOOL any=NO;for(NSWindow *pin in self.pins)if(pin.visible)any=YES;
    for(NSWindow *pin in self.pins){if(any){[((BotCaptureCanvas *)pin.contentView).toolbarPanel orderOut:nil];[pin orderOut:nil];}else [pin orderFrontRegardless];}
}
- (void)ask:(BotCaptureCanvas *)canvas {
    if(!self.enabled)return;
    if(![self.availability[@"state"] isEqual:@"supported"]){[canvas updateAvailability];return;}
    BotCaptureDocument *doc=canvas.document;
    if([doc.outcome isEqual:@"unknown"]||[doc.outcome isEqual:@"accepted"]||NSIsEmptyRect(doc.selection))return;
    if(![doc noteWithinLimit]) {
        [canvas showMessage:[self text:@"capture.noteTooLong" fallback:@"Note is too long (maximum 4096 UTF-8 bytes). Shorten it and try again."]];return;
    }
    if(!canvas.restored) {
        NSError *error=nil;NSString *previousID=doc.identifier;
        if(![doc writeToRoot:self.root error:&error]){
            if(!previousID.length&&doc.identifier.length){
                NSString *partial=[self.root stringByAppendingPathComponent:doc.identifier];
                [NSFileManager.defaultManager removeItemAtPath:partial error:nil];doc.identifier=nil;
            }
            [canvas showMessage:[self text:@"capture.saveFailed" fallback:@"Could not save image"]];return;
        }
    }
    doc.outcome=@"unknown";
    if(!canvas.pinned){[self pinDocument:doc at:NSMakePoint(NSMidX(self.overlay.frame),NSMidY(self.overlay.frame))];[self finish:YES];}
    for(NSWindow *pin in self.pins) {
        BotCaptureCanvas *view=(BotCaptureCanvas *)pin.contentView;
        if(view.document==doc){[view buildToolbar];[view updateAvailability];}
    }
    if(self.handle)desktopCaptureEvent(self.handle,21,(char *)doc.identifier.UTF8String);
}
- (void)closePinWindow:(BotCapturePanel *)pin {
    BotCaptureCanvas *canvas=(BotCaptureCanvas *)pin.contentView;
    [canvas.widthPopover close];canvas.widthPopover=nil;
    if(canvas.toolbarPanel){[pin removeChildWindow:canvas.toolbarPanel];canvas.toolbarPanel.contentView=nil;[canvas.toolbarPanel close];canvas.toolbarPanel=nil;}
    pin.contentView=nil;[pin close];
}
- (void)receipt:(NSDictionary *)result {
    for(BotCapturePanel *pin in self.pins.copy) {
        BotCaptureCanvas *canvas=(BotCaptureCanvas *)pin.contentView;
        if(![canvas.document.identifier isEqual:result[@"id"]])continue;
        canvas.document.outcome=result[@"outcome"];
        if([result[@"outcome"] isEqual:@"draft"]) {
            canvas.document.identifier=nil;
            // Restored documents only retain the rendered selection in memory.
            if(canvas.restored){canvas.restored=NO;}
            [canvas buildToolbar];
        }
        if([result[@"outcome"] isEqual:@"accepted"]){[self.pins removeObject:pin];[self closePinWindow:pin];}
        else {[canvas updateAvailability];[canvas showMessage:result[@"message"]];}
    }
}
- (void)restore:(NSArray *)records {
    if(!self.enabled)return;
    for(NSDictionary *record in records) {
        NSDictionary *meta=record[@"snapshot"];NSString *identifier=meta[@"id"];
        BOOL exists=NO;for(NSWindow *pin in self.pins)if([((BotCaptureCanvas *)pin.contentView).document.identifier isEqual:identifier])exists=YES;
        if(exists)continue;
        NSString *path=[[self.root stringByAppendingPathComponent:identifier] stringByAppendingPathComponent:@"selection.png"];
        NSImage *image=[[NSImage alloc] initWithContentsOfFile:path];if(!image)continue;
        BotCaptureDocument *doc=[BotCaptureDocument new];doc.image=image;doc.canvasSize=image.size;doc.selection=NSMakeRect(0,0,image.size.width,image.size.height);
        doc.source=@"clipboard";doc.identifier=identifier;doc.outcome=record[@"outcome"];doc.note=meta[@"note"]?:@"";
        [self pinDocument:doc at:NSScreen.mainScreen.visibleFrame.origin];
        BotCaptureCanvas *canvas=(BotCaptureCanvas *)self.pins.lastObject.contentView;canvas.restored=YES;[canvas buildToolbar];
    }
}
- (void)stop {
    self.stopped=YES;self.handle=0;if(self.keyMonitor){[NSEvent removeMonitor:self.keyMonitor];self.keyMonitor=nil;}[self.refreshTimer invalidate];[self finish:NO];
    for(BotCapturePanel *pin in self.pins.copy)[self closePinWindow:pin];[self.pins removeAllObjects];
    for(id observer in self.observers){[NSNotificationCenter.defaultCenter removeObserver:observer];[NSWorkspace.sharedWorkspace.notificationCenter removeObserver:observer];}
    [self.observers removeAllObjects];
}
- (void)setEnabled:(BOOL)enabled {
    if(_enabled==enabled)return;
    _enabled=enabled;
    if(!enabled){
        [self finish:NO];
        for(BotCapturePanel *pin in self.pins.copy)[self closePinWindow:pin];
        [self.pins removeAllObjects];
    }
}
@end

static id captureJSON(const char *json) {return [NSJSONSerialization JSONObjectWithData:[[NSString stringWithUTF8String:json] dataUsingEncoding:NSUTF8StringEncoding] options:0 error:nil];}
void *bot_capture_create(uintptr_t handle,const char *root) {BotCapture *c=[BotCapture new];c.handle=handle;c.root=[NSString stringWithUTF8String:root];return (__bridge_retained void *)c;}
void bot_capture_command(void *pointer,int command) {BotCapture *c=(__bridge BotCapture *)pointer;if(command==0)[c capture];else if(command==1)[c paste];else [c togglePins];}
void bot_capture_availability(void *pointer,const char *json) {[( __bridge BotCapture *)pointer setAvailability:captureJSON(json)];}
void bot_capture_receipt(void *pointer,const char *json) {[( __bridge BotCapture *)pointer receipt:captureJSON(json)];}
void bot_capture_restore(void *pointer,const char *json) {[( __bridge BotCapture *)pointer restore:captureJSON(json)];}
void bot_capture_stop(void *pointer) {BotCapture *c=(__bridge_transfer BotCapture *)pointer;[c stop];}

int bot_copy_image(const void *bytes,int length) {
    if(!bytes||length<=0||length>20*1024*1024)return 0;
    NSData *data=[NSData dataWithBytes:bytes length:length];
    NSImage *image=[[NSImage alloc] initWithData:data];
    if(!image||!image.isValid)return 0;
    NSPasteboard *pasteboard=NSPasteboard.generalPasteboard;
    const unsigned char pngSignature[]={137,80,78,71,13,10,26,10};
    if(length>=sizeof(pngSignature)&&memcmp(bytes,pngSignature,sizeof(pngSignature))==0){
        NSPasteboardItem *item=[NSPasteboardItem new];
        [item setData:data forType:NSPasteboardTypePNG];
        NSData *tiff=image.TIFFRepresentation;
        if(tiff)[item setData:tiff forType:NSPasteboardTypeTIFF];
        [pasteboard clearContents];
        return [pasteboard writeObjects:@[item]];
    }
    [pasteboard clearContents];
    return [pasteboard writeObjects:@[image]];
}
