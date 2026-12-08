#import <Cocoa/Cocoa.h>
#include <assert.h>
#import <objc/runtime.h>
#import "../internal/desktop/capture_darwin.m"
static NSUInteger deliveries;
static NSString *deliveredID;
static NSUInteger permissionRequests;
API_AVAILABLE(macos(12.3))
@interface BotCaptureConsentFixture : NSObject
+ (void)getShareableContentExcludingDesktopWindows:(BOOL)exclude onScreenWindowsOnly:(BOOL)only completionHandler:(void (^)(SCShareableContent *,NSError *))completion;
@end
@implementation BotCaptureConsentFixture
+ (void)getShareableContentExcludingDesktopWindows:(BOOL)exclude onScreenWindowsOnly:(BOOL)only completionHandler:(void (^)(SCShareableContent *,NSError *))completion {
    permissionRequests++;
    completion(nil,[NSError errorWithDomain:SCStreamErrorDomain code:SCStreamErrorUserDeclined userInfo:nil]);
}
@end
static void checkConsentAtUse(void) {
    if(@available(macOS 14.0,*)) {
        SEL selector=@selector(getShareableContentExcludingDesktopWindows:onScreenWindowsOnly:completionHandler:);
        Method original=class_getClassMethod(SCShareableContent.class,selector);
        Method fixture=class_getClassMethod(BotCaptureConsentFixture.class,selector);
        method_exchangeImplementations(original,fixture);
        BotCapture *capture=[BotCapture new];
        assert(permissionRequests==0); // Construction must not ask for access.
        capture.enabled=NO;[capture capture];assert(permissionRequests==0);
        capture.enabled=YES;bot_screen_capture_set_denied(0);
        [capture capture];assert(permissionRequests==1);
        NSDate *deadline=[NSDate dateWithTimeIntervalSinceNow:1];
        while(capture.preparing&&deadline.timeIntervalSinceNow>0)
            [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
        assert(!capture.preparing&&!capture.overlay&&bot_screen_capture_denied());
        [capture stop];bot_screen_capture_set_denied(0);
        method_exchangeImplementations(original,fixture);
    }
}
void desktopCaptureEvent(uintptr_t handle,int kind,char *text) {
    if(kind==21){deliveries++;deliveredID=[NSString stringWithUTF8String:text];}
}
static BotCaptureDocument *fixtureDocument(void) {
    NSImage *image=[[NSImage alloc] initWithSize:NSMakeSize(1280,800)];
    [image lockFocusFlipped:YES];
    [[NSColor colorWithCalibratedWhite:0.94 alpha:1] setFill];NSRectFill(NSMakeRect(0,0,1280,800));
    [NSColor.whiteColor setFill];NSRectFill(NSMakeRect(230,100,930,620));
    [@"Discussion · Synthetic screen input" drawAtPoint:NSMakePoint(270,135) withAttributes:@{NSFontAttributeName:[NSFont systemFontOfSize:25 weight:NSFontWeightSemibold],NSForegroundColorAttributeName:NSColor.blackColor}];
    [@"A place to ask questions and share what you learn." drawAtPoint:NSMakePoint(270,185) withAttributes:@{NSFontAttributeName:[NSFont systemFontOfSize:16],NSForegroundColorAttributeName:NSColor.darkGrayColor}];
    [@"I used to translate every paragraph manually.\nNow I select the part I want to understand\nand ask my assistant for help." drawInRect:NSMakeRect(360,275,550,120) withAttributes:@{NSFontAttributeName:[NSFont systemFontOfSize:23],NSForegroundColorAttributeName:NSColor.blackColor}];
    [@"synthetic@example.test" drawAtPoint:NSMakePoint(610,422) withAttributes:@{NSFontAttributeName:[NSFont systemFontOfSize:15],NSForegroundColorAttributeName:NSColor.blackColor}];
    [image unlockFocus];
    BotCaptureDocument *doc=[BotCaptureDocument new];doc.image=image;doc.canvasSize=image.size;doc.pixelScale=2;
    doc.applicationName=@"Example browser";doc.windowTitle=@"Synthetic discussion";doc.selection=NSMakeRect(340,250,600,230);
    [doc addMark:@{@"kind":@"arrow",@"a":[NSValue valueWithPoint:NSMakePoint(380,400)],@"b":[NSValue valueWithPoint:NSMakePoint(480,360)],@"color":NSColor.systemRedColor,@"width":@3}];
    [doc addMark:@{@"kind":@"redact",@"a":[NSValue valueWithPoint:NSMakePoint(600,410)],@"b":[NSValue valueWithPoint:NSMakePoint(820,445)],@"color":NSColor.blackColor,@"width":@3}];
    [doc addMark:@{@"kind":@"mosaic",@"a":[NSValue valueWithPoint:NSMakePoint(600,410)],@"b":[NSValue valueWithPoint:NSMakePoint(820,445)],@"color":NSColor.blackColor,@"width":@3}];
    return doc;
}
static NSEvent *testKey(NSString *characters,unsigned short code,NSEventModifierFlags flags,NSWindow *window) {
    return [NSEvent keyEventWithType:NSEventTypeKeyDown location:NSZeroPoint modifierFlags:flags timestamp:0 windowNumber:window.windowNumber context:nil characters:characters charactersIgnoringModifiers:characters isARepeat:NO keyCode:code];
}
static void checkInteraction(NSString *root) {
    NSUInteger before=deliveries;
    BotCapture *owner=[BotCapture new];owner.root=root;owner.handle=1;
    [owner setAvailability:@{@"state":@"supported"}];
    owner.overlay=capturePanel(NSMakeRect(100,100,1280,800),YES);
    owner.canvas=[[BotCaptureCanvas alloc] initWithFrame:NSMakeRect(0,0,1280,800)];
    BotCaptureCanvas *canvas=owner.canvas;canvas.owner=owner;canvas.document=fixtureDocument();
    owner.overlay.contentView=canvas;[canvas buildToolbar];[owner.overlay makeKeyAndOrderFront:nil];
    canvas.document.identifier=@"receipt-locked";canvas.document.outcome=@"unknown";[canvas updateAvailability];
    assert(!canvas.askButton.enabled);
    canvas.document.identifier=nil;canvas.document.outcome=@"draft";[canvas updateAvailability];
    [canvas focusNote];
    BotCaptureFieldEditor *editor=(BotCaptureFieldEditor *)canvas.noteEditor.currentEditor;
    assert([editor isKindOfClass:BotCaptureFieldEditor.class]);
    canvas.noteEditor.stringValue=@"Translate this";
    editor.interpretingMarkedText=YES;
    [canvas control:canvas.noteEditor textView:editor doCommandBySelector:@selector(insertNewline:)];
    assert(deliveries==before&&owner.overlay);
    editor.interpretingMarkedText=NO;
    // Selected text owns Cmd+C even though the image is ready.
    [editor setString:@"Translate this"];[editor setSelectedRange:NSMakeRange(0,9)];
    assert([owner.overlay performKeyEquivalent:testKey(@"c",8,NSEventModifierFlagCommand,owner.overlay)]);
    assert([[NSPasteboard.generalPasteboard stringForType:NSPasteboardTypeString] isEqual:@"Translate"]&&owner.overlay);
    // Overlay must stay below NSPopUpMenuWindowLevel so macOS IME candidate windows stay visible.
    assert(owner.overlay.level < NSPopUpMenuWindowLevel);
    // Multiline Chinese IME annotation: marked text protects Return/Esc, Return inserts newline,
    // Cmd+Return commits without sending, and clicking/double-clicking existing text re-edits it.
    canvas.tool=@"text";[canvas updateTools];
    NSUInteger count=canvas.document.marks.count;
    [canvas beginTextEditAt:NSMakePoint(380,285) existingIndex:-1];
    assert([canvas.textEditor isKindOfClass:BotCaptureTextView.class]);
    assert(owner.overlay.firstResponder==canvas.textEditor);
    [canvas.textEditor setMarkedText:@"zhongwen" selectedRange:NSMakeRange(8,0) replacementRange:NSMakeRange(0,0)];
    assert(canvas.textEditor.hasMarkedText);
    canvas.textEditor.interpretingMarkedText=YES;
    [canvas.textEditor doCommandBySelector:@selector(insertNewline:)];
    [canvas.textEditor doCommandBySelector:@selector(cancelOperation:)];
    canvas.textEditor.interpretingMarkedText=NO;
    assert(canvas.textEditor&&canvas.document.marks.count==count&&deliveries==before);
    [canvas.textEditor insertText:@"中文标注" replacementRange:NSMakeRange(0,8)];
    assert(!canvas.textEditor.hasMarkedText);
    CGFloat singleLineHeight=canvas.textEditor.frame.size.height;
    [canvas.textEditor doCommandBySelector:@selector(insertNewline:)];
    [canvas.textEditor insertText:@"第二行" replacementRange:canvas.textEditor.selectedRange];
    assert(canvas.textEditor&&[canvas.textEditor.string isEqual:@"中文标注\n第二行"]);
    assert(canvas.textEditor.frame.size.height>singleLineHeight);
    assert([owner.overlay performKeyEquivalent:testKey(@"\r",36,NSEventModifierFlagCommand,owner.overlay)]);
    assert(!canvas.textEditor&&canvas.document.marks.count==count+1&&canvas.noteEditor.currentEditor&&deliveries==before);
    assert([canvas.document.marks.lastObject[@"text"] isEqual:@"中文标注\n第二行"]);
    // Re-editing existing text via click in text tool: Esc cancels and preserves original mark.
    NSPoint textHit=NSMakePoint(395,300);
    NSEvent *(^clickAt)(NSPoint,NSInteger)=^NSEvent *(NSPoint p,NSInteger clicks){
        return [NSEvent mouseEventWithType:NSEventTypeLeftMouseDown location:[canvas convertPoint:p toView:nil] modifierFlags:0 timestamp:0 windowNumber:owner.overlay.windowNumber context:nil eventNumber:0 clickCount:clicks pressure:1];
    };
    canvas.tool=@"text";[canvas mouseDown:clickAt(textHit,1)];
    assert(canvas.textEditor&&canvas.document.hiddenMarkIndex==(NSInteger)count&&[canvas.textEditor.string isEqual:@"中文标注\n第二行"]);
    [canvas.textEditor setString:@"临时改动"];
    [canvas.textEditor doCommandBySelector:@selector(cancelOperation:)];
    assert(!canvas.textEditor&&canvas.document.hiddenMarkIndex==-1);
    assert([canvas.document.marks[count][@"text"] isEqual:@"中文标注\n第二行"]);
    // Re-editing via double-click in select tool replaces mark in place and supports undo/redo.
    canvas.tool=@"select";[canvas mouseDown:clickAt(textHit,2)];
    assert([canvas.tool isEqual:@"text"]&&canvas.textEditor&&canvas.document.hiddenMarkIndex==(NSInteger)count);
    [canvas.textEditor setString:@"中文标注-已修改\n第二行"];
    [canvas mouseDown:clickAt(NSMakePoint(350,450),1)];
    assert(!canvas.textEditor&&canvas.document.marks.count==count+1);
    assert([canvas.document.marks[count][@"text"] isEqual:@"中文标注-已修改\n第二行"]);
    [canvas undoAction:nil];assert([canvas.document.marks[count][@"text"] isEqual:@"中文标注\n第二行"]);
    [canvas redoAction:nil];assert([canvas.document.marks[count][@"text"] isEqual:@"中文标注-已修改\n第二行"]);
    // Clearing all text on re-edit deletes the mark, and Undo restores it.
    [canvas mouseDown:clickAt(textHit,1)];assert(canvas.textEditor);
    [canvas.textEditor setString:@"   \n  "];[canvas commitText];
    assert(canvas.document.marks.count==count);
    [canvas undoAction:nil];assert(canvas.document.marks.count==count+1&&[canvas.document.marks[count][@"text"] isEqual:@"中文标注-已修改\n第二行"]);
    // Verify tool order: pointer select, rectangle, arrow, brush, mosaic, redact, text.
    NSArray *expectedTools=@[@"select",@"rectangle",@"arrow",@"brush",@"mosaic",@"redact",@"text"];
    assert(canvas.toolButtons.count==expectedTools.count);
    for(NSUInteger i=0;i<expectedTools.count;i++)assert([canvas.toolButtons[i].identifier isEqual:expectedTools[i]]);
    // Nudging selection with arrow keys while textEditor is open commits first so draft never detaches.
    canvas.tool=@"text";[canvas beginTextEditAt:NSMakePoint(400,320) existingIndex:-1];
    [canvas.textEditor setString:@"选区微调提交"];
    NSUInteger beforeMoveCount=canvas.document.marks.count;
    [canvas keyDown:testKey(@"",124,0,owner.overlay)];
    assert(!canvas.textEditor && canvas.document.marks.count==beforeMoveCount+1);
    [canvas undoAction:nil];
    assert(canvas.document.marks.count==beforeMoveCount);
    [canvas focusNote];
    // Continuous values reach the actual annotation width and visible preview.
    [canvas changeWidth:canvas.widthButton];NSSlider *slider=nil;
    for(NSView *view in canvas.widthPopover.contentViewController.view.subviews)if([view isKindOfClass:NSSlider.class])slider=(NSSlider *)view;
    assert(slider&&slider.continuous&&slider.numberOfTickMarks==0);slider.doubleValue=8.4;[canvas adjustWidth:slider];
    assert(fabs(canvas.stroke-8.4)<0.01&&[canvas.widthValue.stringValue containsString:@"8.4"]);
    [canvas.widthPopover close];[canvas focusNote];
    [owner setAvailability:@{@"state":@"unsupported"}];
    [canvas control:canvas.noteEditor textView:(NSTextView *)canvas.noteEditor.currentEditor doCommandBySelector:@selector(insertNewline:)];
    assert(deliveries==before&&owner.overlay);
    [owner setAvailability:@{@"state":@"supported"}];
    [canvas control:canvas.noteEditor textView:(NSTextView *)canvas.noteEditor.currentEditor doCommandBySelector:@selector(insertNewline:)];
    assert(deliveries==before+1&&!owner.overlay&&owner.pins.count==1);
    [owner stop];
    // Non-text Cmd+Enter must not be swallowed, and non-text Cmd+C must copy the image (not treat nil==nil as textEditor).
    owner=[BotCapture new];owner.root=root;owner.handle=1;[owner setAvailability:@{@"state":@"supported"}];
    owner.overlay=capturePanel(NSMakeRect(100,100,1280,800),YES);
    owner.canvas=[[BotCaptureCanvas alloc] initWithFrame:NSMakeRect(0,0,1280,800)];
    canvas=owner.canvas;canvas.owner=owner;canvas.document=fixtureDocument();
    owner.overlay.contentView=canvas;[canvas buildToolbar];[owner.overlay makeKeyAndOrderFront:nil];
    [owner.overlay makeFirstResponder:canvas];
    assert(!canvas.textEditor && owner.overlay.firstResponder==canvas);
    assert(![owner.overlay performKeyEquivalent:testKey(@"\r",36,NSEventModifierFlagCommand,owner.overlay)]);
    assert(owner.overlay.firstResponder==canvas);
    [NSPasteboard.generalPasteboard clearContents];
    assert([owner.overlay performKeyEquivalent:testKey(@"c",8,NSEventModifierFlagCommand,owner.overlay)]);
    assert(!owner.overlay);
    NSImage *copied=[[NSImage alloc] initWithPasteboard:NSPasteboard.generalPasteboard];
    assert(copied && copied.size.width>0 && copied.size.height>0);
    [owner stop];
    // Repeat capture cancels both preparing and selected states without sending.
    owner=[BotCapture new];owner.preparing=YES;[owner capture];assert(!owner.preparing&&!owner.overlay);
    owner.overlay=capturePanel(NSMakeRect(100,100,800,600),YES);[owner capture];assert(!owner.overlay&&deliveries==before+1);
    [owner stop];deliveries=before;
    // Disabling the manual tool cancels selection and blocks every native entry.
    owner=[BotCapture new];owner.overlay=capturePanel(NSMakeRect(100,100,800,600),YES);
    owner.preparing=YES;NSUInteger generation=owner.generation;
    [owner setEnabled:NO];assert(!owner.overlay&&!owner.preparing&&owner.generation>generation);
    [owner capture];[owner paste];[owner togglePins];assert(!owner.overlay&&owner.pins.count==0&&deliveries==before);
    [owner stop];
}
static void checkToolbarPosition(BotCaptureCanvas *canvas) {
    BotCaptureDocument *original=canvas.document;
    canvas.document=fixtureDocument();canvas.document.canvasSize=canvas.bounds.size;
    NSRect selections[]={NSMakeRect(300,100,700,300),NSMakeRect(1150,700,100,90),NSMakeRect(0,0,20,20),canvas.bounds};
    for(int i=0;i<4;i++) {
        canvas.document.selection=selections[i];[canvas positionToolbar];
        NSRect frame=canvas.toolbar.frame;
        assert(NSContainsRect(NSInsetRect(canvas.bounds,8,8),frame));
        if(i==0)assert(NSMaxX(frame)==NSMaxX(selections[i])&&NSMinY(frame)==NSMaxY(selections[i])+10);
        if(i==1)assert(NSMaxX(frame)==NSMaxX(selections[i])&&NSMaxY(frame)==NSMinY(selections[i])-10);
        if(i==3)assert(NSMaxX(frame)==NSMaxX(canvas.bounds)-8&&NSMaxY(frame)==NSMaxY(canvas.bounds)-8);
    }
    for(int reverse=0;reverse<2;reverse++) {
        NSPoint start=reverse?NSMakePoint(1000,400):NSMakePoint(300,100),end=reverse?NSMakePoint(300,100):NSMakePoint(1000,400);
        canvas.document.selection=NSZeroRect;canvas.adjustingSelection=YES;
        NSEvent *(^mouse)(NSEventType,NSPoint)=^NSEvent *(NSEventType type,NSPoint point){return [NSEvent mouseEventWithType:type location:[canvas convertPoint:point toView:nil] modifierFlags:0 timestamp:0 windowNumber:canvas.window.windowNumber context:nil eventNumber:0 clickCount:1 pressure:1];};
        [canvas mouseDown:mouse(NSEventTypeLeftMouseDown,start)];[canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,end)];[canvas mouseUp:mouse(NSEventTypeLeftMouseUp,end)];
        assert(NSEqualRects(canvas.document.selection,NSMakeRect(300,100,700,300)));
        assert(NSMaxX(canvas.toolbar.frame)==1000);
    }
    canvas.document=original;[canvas positionToolbar];
}
static void checkRedaction(NSBitmapImageRep *rep,NSInteger x,NSInteger y) {
    NSColor *color=[[rep colorAtX:x y:y] colorUsingColorSpace:NSColorSpace.deviceRGBColorSpace];
    if(color.redComponent>0.12||color.greenComponent>0.12||color.blueComponent>0.12){
        fprintf(stderr,"redaction mismatch at %ld,%ld: %.2f %.2f %.2f\n",(long)x,(long)y,color.redComponent,color.greenComponent,color.blueComponent);abort();
    }
}
static void checkToolbarAppearance(BotCaptureCanvas *canvas, NSString *output) {
    NSAppearance *original=canvas.window.appearance;
    for(NSString *name in @[NSAppearanceNameAqua,NSAppearanceNameDarkAqua,NSAppearanceNameAqua]) {
        BOOL dark=[name isEqual:NSAppearanceNameDarkAqua];
        canvas.window.appearance=[NSAppearance appearanceNamed:name];
        [canvas.window displayIfNeeded];[canvas.toolbar displayIfNeeded];
        NSColor *background=[[NSColor colorWithCGColor:canvas.toolbar.layer.backgroundColor] colorUsingColorSpace:NSColorSpace.deviceRGBColorSpace];
        assert(dark?background.redComponent<0.35:background.redComponent>0.7);
        NSView *composer=canvas.noteEditor.superview;
        NSColor *input=[[NSColor colorWithCGColor:composer.layer.backgroundColor] colorUsingColorSpace:NSColorSpace.deviceRGBColorSpace];
        assert(dark?input.redComponent<0.35:input.redComponent>0.7);
        __block NSColor *ink=nil;
        [canvas.toolbar.effectiveAppearance performAsCurrentDrawingAppearance:^{ink=[canvas.toolButtons[1].contentTintColor colorUsingColorSpace:NSColorSpace.deviceRGBColorSpace];}];
        assert(ink&&(dark?ink.redComponent>0.7:ink.redComponent<0.35));
        assert(CGColorGetAlpha(canvas.toolButtons[0].layer.backgroundColor)>0.1);
        assert(!canvas.redoButton.enabled && canvas.redoButton.alphaValue < 0.5);
        NSBitmapImageRep *image=[canvas.toolbar bitmapImageRepForCachingDisplayInRect:canvas.toolbar.bounds];
        [canvas.toolbar cacheDisplayInRect:canvas.toolbar.bounds toBitmapImageRep:image];
        if(output.length)[[image representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[output stringByAppendingString:dark?@".dark-toolbar.png":@".light-toolbar.png"] atomically:YES];
    }
    canvas.window.appearance=original;
}
static NSRect redInkBoundsInBitmap(NSBitmapImageRep *rep, NSRect regionPx, CGFloat docWidth, CGFloat docHeight) {
    NSInteger minX=NSIntegerMax,minY=NSIntegerMax,maxX=-1,maxY=-1;
    NSInteger x0=MAX(0,(NSInteger)floor(regionPx.origin.x));
    NSInteger y0=MAX(0,(NSInteger)floor(regionPx.origin.y));
    NSInteger x1=MIN(rep.pixelsWide,(NSInteger)ceil(NSMaxX(regionPx)));
    NSInteger y1=MIN(rep.pixelsHigh,(NSInteger)ceil(NSMaxY(regionPx)));
    for(NSInteger y=y0;y<y1;y++) {
        for(NSInteger x=x0;x<x1;x++) {
            NSColor *c=[[rep colorAtX:x y:y] colorUsingColorSpace:NSColorSpace.deviceRGBColorSpace];
            if(c && (c.redComponent-c.greenComponent)>0.35 && (c.redComponent-c.blueComponent)>0.35) {
                if(x<minX)minX=x;
                if(x>maxX)maxX=x;
                if(y<minY)minY=y;
                if(y>maxY)maxY=y;
            }
        }
    }
    assert(maxX>=minX && maxY>=minY);
    CGFloat sx=docWidth/regionPx.size.width;
    CGFloat sy=docHeight/regionPx.size.height;
    return NSMakeRect((minX-regionPx.origin.x)*sx,(minY-regionPx.origin.y)*sy,(maxX-minX+1)*sx,(maxY-minY+1)*sy);
}

static void checkTextPositionAlignment(NSString *output) {
    NSImage *image=[[NSImage alloc] initWithSize:NSMakeSize(1280,800)];
    [image lockFocusFlipped:YES];
    [NSColor.whiteColor setFill];NSRectFill(NSMakeRect(0,0,1280,800));
    [image unlockFocus];
    BotCaptureDocument *doc=[BotCaptureDocument new];
    doc.image=image;doc.canvasSize=image.size;doc.pixelScale=2;
    doc.selection=NSMakeRect(340,250,600,230);
    BotCapture *owner=[BotCapture new];
    owner.overlay=capturePanel(NSMakeRect(100,100,1280,800),YES);
    owner.canvas=[[BotCaptureCanvas alloc] initWithFrame:NSMakeRect(0,0,1280,800)];
    owner.canvas.owner=owner;owner.canvas.document=doc;
    owner.canvas.ink=[NSColor colorWithSRGBRed:0.9 green:0.1 blue:0.1 alpha:1.0];
    owner.canvas.stroke=3.5;
    owner.overlay.contentView=owner.canvas;[owner.canvas buildToolbar];
    [owner.overlay makeKeyAndOrderFront:nil];
    owner.canvas.tool=@"text";[owner.canvas updateTools];
    [owner.canvas beginTextEditAt:NSMakePoint(410,290) existingIndex:-1];
    [owner.canvas.textEditor insertText:@"中文标注第一行" replacementRange:NSMakeRange(0,0)];
    [owner.canvas.textEditor doCommandBySelector:@selector(insertNewline:)];
    [owner.canvas.textEditor insertText:@"Second line 第二行" replacementRange:owner.canvas.textEditor.selectedRange];
    [owner.canvas displayIfNeeded];
    NSBitmapImageRep *liveRep=[owner.canvas bitmapImageRepForCachingDisplayInRect:owner.canvas.bounds];
    [owner.canvas cacheDisplayInRect:owner.canvas.bounds toBitmapImageRep:liveRep];
    CGFloat liveScaleX=(CGFloat)liveRep.pixelsWide/owner.canvas.bounds.size.width;
    CGFloat liveScaleY=(CGFloat)liveRep.pixelsHigh/owner.canvas.bounds.size.height;
    NSRect selLivePx=NSMakeRect(doc.selection.origin.x*liveScaleX,doc.selection.origin.y*liveScaleY,doc.selection.size.width*liveScaleX,doc.selection.size.height*liveScaleY);
    NSRect liveBox=redInkBoundsInBitmap(liveRep,selLivePx,doc.selection.size.width,doc.selection.size.height);

    [owner.canvas commitText];
    [owner.canvas displayIfNeeded];
    NSBitmapImageRep *previewRep=[owner.canvas bitmapImageRepForCachingDisplayInRect:owner.canvas.bounds];
    [owner.canvas cacheDisplayInRect:owner.canvas.bounds toBitmapImageRep:previewRep];
    if(output.length)[[previewRep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[output stringByAppendingString:@".text-preview.png"] atomically:YES];
    NSRect previewBox=redInkBoundsInBitmap(previewRep,selLivePx,doc.selection.size.width,doc.selection.size.height);

    NSBitmapImageRep *exportRep=[doc renderWithMaximumEdge:0];
    NSRect exportBox=redInkBoundsInBitmap(exportRep,NSMakeRect(0,0,exportRep.pixelsWide,exportRep.pixelsHigh),doc.selection.size.width,doc.selection.size.height);

    [owner.canvas pin];assert(owner.pins.count==1);
    BotCaptureCanvas *pin=(BotCaptureCanvas *)owner.pins.firstObject.contentView;
    [pin displayIfNeeded];
    NSBitmapImageRep *pinRep=[pin bitmapImageRepForCachingDisplayInRect:pin.bounds];
    [pin cacheDisplayInRect:pin.bounds toBitmapImageRep:pinRep];
    if(output.length)[[pinRep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[output stringByAppendingString:@".text-pin.png"] atomically:YES];
    NSRect pinBox=redInkBoundsInBitmap(pinRep,NSMakeRect(0,0,pinRep.pixelsWide,pinRep.pixelsHigh),doc.selection.size.width,doc.selection.size.height);

    // Also verify zoomed pin window keeps identical relative text coordinates.
    NSRect scaledFrame=pin.window.frame;
    scaledFrame.size.width*=0.7;scaledFrame.size.height*=0.7;
    [pin.window setFrame:scaledFrame display:YES];
    [pin displayIfNeeded];
    NSBitmapImageRep *scaledPinRep=[pin bitmapImageRepForCachingDisplayInRect:pin.bounds];
    [pin cacheDisplayInRect:pin.bounds toBitmapImageRep:scaledPinRep];
    NSRect scaledPinBox=redInkBoundsInBitmap(scaledPinRep,NSMakeRect(0,0,scaledPinRep.pixelsWide,scaledPinRep.pixelsHigh),doc.selection.size.width,doc.selection.size.height);

    printf("TEXT ALIGNMENT: live=(%.1f,%.1f %.1fx%.1f) preview=(%.1f,%.1f %.1fx%.1f) pin=(%.1f,%.1f %.1fx%.1f) scaledPin=(%.1f,%.1f %.1fx%.1f) export=(%.1f,%.1f %.1fx%.1f)\n",
        liveBox.origin.x,liveBox.origin.y,liveBox.size.width,liveBox.size.height,
        previewBox.origin.x,previewBox.origin.y,previewBox.size.width,previewBox.size.height,
        pinBox.origin.x,pinBox.origin.y,pinBox.size.width,pinBox.size.height,
        scaledPinBox.origin.x,scaledPinBox.origin.y,scaledPinBox.size.width,scaledPinBox.size.height,
        exportBox.origin.x,exportBox.origin.y,exportBox.size.width,exportBox.size.height);
    assert(fabs(liveBox.origin.x-previewBox.origin.x)<=2.5 && fabs(liveBox.origin.y-previewBox.origin.y)<=2.5);
    assert(fabs(previewBox.origin.x-pinBox.origin.x)<=1.5 && fabs(previewBox.origin.y-pinBox.origin.y)<=1.5);
    assert(fabs(previewBox.size.width-pinBox.size.width)<=2.0 && fabs(previewBox.size.height-pinBox.size.height)<=2.0);
    assert(fabs(previewBox.origin.x-scaledPinBox.origin.x)<=2.5 && fabs(previewBox.origin.y-scaledPinBox.origin.y)<=2.5);
    assert(fabs(previewBox.origin.x-exportBox.origin.x)<=1.5 && fabs(previewBox.origin.y-exportBox.origin.y)<=1.5);
    assert(fabs(previewBox.size.width-exportBox.size.width)<=2.0 && fabs(previewBox.size.height-exportBox.size.height)<=2.0);
    [owner stop];
}

static double relativeLuminance(NSColor *color) {
    NSColor *srgb=[color colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
    double (^linear)(double)=^double(double c){ return c<=0.03928?(c/12.92):pow((c+0.055)/1.055,2.4); };
    return 0.2126*linear(srgb.redComponent)+0.7152*linear(srgb.greenComponent)+0.0722*linear(srgb.blueComponent);
}
static double contrastRatio(NSColor *a, NSColor *b) {
    double la=relativeLuminance(a),lb=relativeLuminance(b);
    return (MAX(la,lb)+0.05)/(MIN(la,lb)+0.05);
}
static void checkTextContrast(NSString *output) {
    // High-contrast backdrop must adapt to ink luminance regardless of system Light/Dark appearance.
    assert(contrastRatio(NSColor.whiteColor,botCaptureTextBackdropColor(NSColor.whiteColor))>=10.0);
    assert(contrastRatio(NSColor.blackColor,botCaptureTextBackdropColor(NSColor.blackColor))>=14.0);
    assert(contrastRatio(NSColor.systemYellowColor,botCaptureTextBackdropColor(NSColor.systemYellowColor))>=8.0);
    for(NSString *appearance in @[NSAppearanceNameAqua,NSAppearanceNameDarkAqua]) {
        BOOL dark=[appearance isEqual:NSAppearanceNameDarkAqua];
        NSImage *bg=[[NSImage alloc] initWithSize:NSMakeSize(600,260)];
        [bg lockFocusFlipped:YES];
        [(dark?[NSColor colorWithSRGBRed:0.12 green:0.13 blue:0.16 alpha:1]:[NSColor colorWithSRGBRed:0.95 green:0.96 blue:0.98 alpha:1]) setFill];
        NSRectFill(NSMakeRect(0,0,600,260));
        [bg unlockFocus];
        BotCaptureDocument *doc=[BotCaptureDocument new];
        doc.image=bg;doc.canvasSize=bg.size;doc.pixelScale=2;doc.selection=NSMakeRect(20,20,560,220);
        BotCapture *owner=[BotCapture new];
        owner.overlay=capturePanel(NSMakeRect(120,120,600,260),YES);
        owner.overlay.appearance=[NSAppearance appearanceNamed:appearance];
        owner.canvas=[[BotCaptureCanvas alloc] initWithFrame:NSMakeRect(0,0,600,260)];
        owner.canvas.owner=owner;owner.canvas.document=doc;
        owner.overlay.contentView=owner.canvas;
        // Test white ink in Light mode and black ink in Dark mode — both live editor and rendered output.
        NSColor *ink=dark?NSColor.blackColor:NSColor.whiteColor;
        owner.canvas.ink=ink;owner.canvas.stroke=3.5;
        [owner.canvas beginTextEditAt:NSMakePoint(40,40) existingIndex:-1];
        [owner.canvas.textEditor insertText:dark?@"深色模式黑字\nDark + Black":@"浅色模式白字\nLight + White" replacementRange:NSMakeRange(0,0)];
        assert(contrastRatio(ink,owner.canvas.textEditor.backgroundColor)>=10.0);
        [owner.canvas commitText];
        // Also add the opposite ink + red + yellow for visual verification.
        [doc addMark:@{@"kind":@"text",@"a":[NSValue valueWithPoint:NSMakePoint(310,40)],@"b":[NSValue valueWithPoint:NSMakePoint(310,40)],@"text":dark?@"深色模式白字\nDark + White":@"浅色模式黑字\nLight + Black",@"color":dark?NSColor.whiteColor:NSColor.blackColor,@"width":@3.5,@"maxWidth":@250}];
        [doc addMark:@{@"kind":@"text",@"a":[NSValue valueWithPoint:NSMakePoint(40,140)],@"b":[NSValue valueWithPoint:NSMakePoint(40,140)],@"text":@"中文红字标注 · Red",@"color":NSColor.systemRedColor,@"width":@3.5,@"maxWidth":@250}];
        [doc addMark:@{@"kind":@"text",@"a":[NSValue valueWithPoint:NSMakePoint(310,140)],@"b":[NSValue valueWithPoint:NSMakePoint(310,140)],@"text":@"中文黄字标注 · Yellow",@"color":NSColor.systemYellowColor,@"width":@3.5,@"maxWidth":@250}];
        NSBitmapImageRep *rendered=[doc renderWithMaximumEdge:0];
        // Sample the pill backdrop corner inside the first mark (offset 2pt from origin -> 4px at 2x).
        NSColor *pillPixel=[rendered colorAtX:(NSInteger)((40-20+2)*2) y:(NSInteger)((40-20+2)*2)];
        double actualContrast=contrastRatio(ink,pillPixel);
        printf("TEXT CONTRAST (%s, %s ink): ratio=%.2f\n",dark?"dark":"light",dark?"black":"white",actualContrast);
        assert(actualContrast>=9.0);
        if(output.length)[[rendered representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[output stringByAppendingString:dark?@".contrast-dark.png":@".contrast-light.png"] atomically:YES];
        [owner stop];
    }
}

static void checkReleaseAfterClose(void) {
    __weak BotCaptureCanvas *weakCanvas=nil;
    __weak BotCaptureDocument *weakDoc=nil;
    BotCapture *owner=[BotCapture new];
    @autoreleasepool {
        BotCaptureDocument *doc=fixtureDocument();
        owner.overlay=capturePanel(NSMakeRect(100,100,800,600),YES);
        owner.canvas=[[BotCaptureCanvas alloc] initWithFrame:NSMakeRect(0,0,800,600)];
        owner.canvas.owner=owner;owner.canvas.document=doc;
        owner.overlay.contentView=owner.canvas;[owner.canvas buildToolbar];
        [owner.canvas changeColor:owner.canvas.colorButton];
        [owner.canvas displayIfNeeded];
        weakCanvas=owner.canvas;
        weakDoc=doc;
        [owner finish:NO];
    }
    [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.05]];
    assert(weakCanvas==nil && weakDoc==nil);
    // Also verify pin + edit toolbar teardown releases both canvas and document.
    __weak BotCaptureCanvas *weakPinCanvas=nil;
    __weak BotCaptureDocument *weakPinDoc=nil;
    @autoreleasepool {
        BotCaptureDocument *pinDoc=fixtureDocument();
        [owner pinDocument:pinDoc at:NSMakePoint(120,120)];
        BotCaptureCanvas *pinCanvas=(BotCaptureCanvas *)owner.pins.firstObject.contentView;
        [pinCanvas editPin:nil];
        [pinCanvas changeColor:pinCanvas.colorButton];
        [pinCanvas displayIfNeeded];
        weakPinCanvas=pinCanvas;
        weakPinDoc=pinDoc;
        [pinCanvas destroyPin:nil];
    }
    [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.05]];
    assert(weakPinCanvas==nil && weakPinDoc==nil);
    [owner stop];
}

static void checkBoundaryAndBadge(NSString *output) {
    NSImage *image=[[NSImage alloc] initWithSize:NSMakeSize(1280,800)];
    [image lockFocusFlipped:YES];
    [NSColor.whiteColor setFill];NSRectFill(NSMakeRect(0,0,1280,800));
    [image unlockFocus];
    BotCapture *owner=[BotCapture new];
    owner.overlay=capturePanel(NSMakeRect(100,100,1280,800),YES);
    owner.canvas=[[BotCaptureCanvas alloc] initWithFrame:NSMakeRect(0,0,1280,800)];
    owner.canvas.owner=owner;
    owner.canvas.ink=[NSColor colorWithSRGBRed:0.9 green:0.1 blue:0.1 alpha:1.0];
    owner.canvas.stroke=3.0;
    owner.overlay.contentView=owner.canvas;

    // 1. Dimensions badge placement & collision rules.
    BotCaptureDocument *badgeDoc=[BotCaptureDocument new];
    badgeDoc.image=image;badgeDoc.canvasSize=image.size;badgeDoc.pixelScale=2;
    badgeDoc.selection=NSMakeRect(300,100,300,200);
    owner.canvas.document=badgeDoc;[owner.canvas buildToolbar];
    NSRect badgeRect=NSZeroRect;NSString *badgeText=nil;
    assert([owner.canvas dimensionsBadgeForSelection:badgeDoc.selection rect:&badgeRect text:&badgeText]);
    assert([badgeText isEqual:@"600 × 400"] && fabs(NSMaxY(badgeRect)-(100.0-6.0))<1.0);
    // Top-edge selection lacks space above -> badge hidden.
    badgeDoc.selection=NSMakeRect(300,10,300,200);[owner.canvas positionToolbar];
    assert(![owner.canvas dimensionsBadgeForSelection:badgeDoc.selection rect:&badgeRect text:&badgeText]);
    // Near-bottom selection causes toolbar to flip above and collide with badge -> badge hidden.
    badgeDoc.selection=NSMakeRect(300,680,480,100);[owner.canvas positionToolbar];
    assert(NSMaxY(owner.canvas.toolbar.frame)<NSMinY(badgeDoc.selection));
    assert(![owner.canvas dimensionsBadgeForSelection:badgeDoc.selection rect:&badgeRect text:&badgeText]);

    // 2. Narrow (<80pt) selection: width 56pt wraps inside selection, preview/pin/export match.
    BotCaptureDocument *narrowDoc=[BotCaptureDocument new];
    narrowDoc.image=image;narrowDoc.canvasSize=image.size;narrowDoc.pixelScale=2;
    narrowDoc.selection=NSMakeRect(200,180,56,160);
    owner.canvas.document=narrowDoc;[owner.canvas buildToolbar];
    [owner.canvas beginTextEditAt:NSMakePoint(220,190) existingIndex:-1];
    [owner.canvas.textEditor insertText:@"中文窄\nabcd" replacementRange:NSMakeRange(0,0)];
    assert(NSMaxX(owner.canvas.textEditor.frame)<=NSMaxX(narrowDoc.selection)+0.5);
    [owner.canvas commitText];
    NSBitmapImageRep *narrowExport=[narrowDoc renderWithMaximumEdge:0];
    [owner.canvas displayIfNeeded];
    NSBitmapImageRep *narrowPreview=[owner.canvas bitmapImageRepForCachingDisplayInRect:owner.canvas.bounds];
    [owner.canvas cacheDisplayInRect:owner.canvas.bounds toBitmapImageRep:narrowPreview];
    CGFloat nsx=(CGFloat)narrowPreview.pixelsWide/owner.canvas.bounds.size.width;
    CGFloat nsy=(CGFloat)narrowPreview.pixelsHigh/owner.canvas.bounds.size.height;
    NSRect narrowPrevBox=redInkBoundsInBitmap(narrowPreview,NSMakeRect(200*nsx,180*nsy,56*nsx,160*nsy),56,160);
    NSRect narrowExpBox=redInkBoundsInBitmap(narrowExport,NSMakeRect(0,0,narrowExport.pixelsWide,narrowExport.pixelsHigh),56,160);
    assert(fabs(narrowPrevBox.origin.x-narrowExpBox.origin.x)<=1.5 && fabs(narrowPrevBox.origin.y-narrowExpBox.origin.y)<=1.5);
    assert(fabs(narrowPrevBox.size.width-narrowExpBox.size.width)<=2.0 && fabs(narrowPrevBox.size.height-narrowExpBox.size.height)<=2.0);

    // 3. Bottom-edge multiline text: auto-shifts upward inside selection so preview, pin & export all keep every line.
    BotCaptureDocument *bottomDoc=[BotCaptureDocument new];
    bottomDoc.image=image;bottomDoc.canvasSize=image.size;bottomDoc.pixelScale=2;
    bottomDoc.selection=NSMakeRect(340,240,320,150);
    owner.canvas.document=bottomDoc;[owner.canvas buildToolbar];
    [owner.canvas beginTextEditAt:NSMakePoint(356,376) existingIndex:-1];
    [owner.canvas.textEditor insertText:@"靠下第一行" replacementRange:NSMakeRange(0,0)];
    [owner.canvas.textEditor doCommandBySelector:@selector(insertNewline:)];
    [owner.canvas.textEditor insertText:@"靠下第二行" replacementRange:owner.canvas.textEditor.selectedRange];
    [owner.canvas.textEditor doCommandBySelector:@selector(insertNewline:)];
    [owner.canvas.textEditor insertText:@"靠下第三行" replacementRange:owner.canvas.textEditor.selectedRange];
    assert(NSMaxY(owner.canvas.textEditor.frame)<=NSMaxY(bottomDoc.selection)+0.5);
    assert(NSMinY(owner.canvas.textEditor.frame)>=NSMinY(bottomDoc.selection)-0.5);
    [owner.canvas commitText];
    [owner.canvas displayIfNeeded];
    NSBitmapImageRep *bottomPreview=[owner.canvas bitmapImageRepForCachingDisplayInRect:owner.canvas.bounds];
    [owner.canvas cacheDisplayInRect:owner.canvas.bounds toBitmapImageRep:bottomPreview];
    if(output.length)[[bottomPreview representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[output stringByAppendingString:@".boundary-preview.png"] atomically:YES];
    NSRect bottomPrevBox=redInkBoundsInBitmap(bottomPreview,NSMakeRect(340*nsx,240*nsy,320*nsx,150*nsy),320,150);
    NSBitmapImageRep *bottomExport=[bottomDoc renderWithMaximumEdge:0];
    NSRect bottomExpBox=redInkBoundsInBitmap(bottomExport,NSMakeRect(0,0,bottomExport.pixelsWide,bottomExport.pixelsHigh),320,150);
    [owner.canvas pin];assert(owner.pins.count==1);
    BotCaptureCanvas *bPin=(BotCaptureCanvas *)owner.pins.firstObject.contentView;
    [bPin displayIfNeeded];
    NSBitmapImageRep *bottomPinRep=[bPin bitmapImageRepForCachingDisplayInRect:bPin.bounds];
    [bPin cacheDisplayInRect:bPin.bounds toBitmapImageRep:bottomPinRep];
    if(output.length)[[bottomPinRep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[output stringByAppendingString:@".boundary-pin.png"] atomically:YES];
    NSRect bottomPinBox=redInkBoundsInBitmap(bottomPinRep,NSMakeRect(0,0,bottomPinRep.pixelsWide,bottomPinRep.pixelsHigh),320,150);
    printf("BOUNDARY ALIGNMENT: narrow prev=(%.1f,%.1f %.1fx%.1f) exp=(%.1f,%.1f %.1fx%.1f) | bottom prev=(%.1f,%.1f %.1fx%.1f) pin=(%.1f,%.1f %.1fx%.1f) exp=(%.1f,%.1f %.1fx%.1f)\n",
        narrowPrevBox.origin.x,narrowPrevBox.origin.y,narrowPrevBox.size.width,narrowPrevBox.size.height,
        narrowExpBox.origin.x,narrowExpBox.origin.y,narrowExpBox.size.width,narrowExpBox.size.height,
        bottomPrevBox.origin.x,bottomPrevBox.origin.y,bottomPrevBox.size.width,bottomPrevBox.size.height,
        bottomPinBox.origin.x,bottomPinBox.origin.y,bottomPinBox.size.width,bottomPinBox.size.height,
        bottomExpBox.origin.x,bottomExpBox.origin.y,bottomExpBox.size.width,bottomExpBox.size.height);
    assert(fabs(bottomPrevBox.origin.x-bottomPinBox.origin.x)<=1.5 && fabs(bottomPrevBox.origin.y-bottomPinBox.origin.y)<=1.5);
    assert(fabs(bottomPrevBox.size.height-bottomPinBox.size.height)<=2.0);
    assert(fabs(bottomPrevBox.origin.x-bottomExpBox.origin.x)<=1.5 && fabs(bottomPrevBox.origin.y-bottomExpBox.origin.y)<=1.5);
    assert(fabs(bottomPrevBox.size.height-bottomExpBox.size.height)<=2.0);
    [owner stop];
}

static void checkIncludeBotExclusion(NSString *output, BOOL fixtureOnly) {
    NSScreen *screen=NSScreen.mainScreen;
    NSRect visible=screen.visibleFrame;
    NSRect petRect=NSMakeRect(floor(NSMidX(visible)-90),floor(NSMidY(visible)-60),180,120);
    NSPanel *petPanel=[[NSPanel alloc] initWithContentRect:petRect styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
    petPanel.level=NSStatusWindowLevel;petPanel.hidesOnDeactivate=NO;petPanel.collectionBehavior=captureBehavior();
    petPanel.opaque=YES;petPanel.backgroundColor=[NSColor colorWithSRGBRed:1 green:0 blue:1 alpha:1];
    petPanel.contentView.wantsLayer=YES;petPanel.contentView.layer.backgroundColor=[NSColor colorWithSRGBRed:1 green:0 blue:1 alpha:1].CGColor;
    [petPanel orderFrontRegardless];[petPanel display];
    NSPanel *promptPanel=[[NSPanel alloc] initWithContentRect:NSMakeRect(petRect.origin.x+200,petRect.origin.y,100,80) styleMask:NSWindowStyleMaskBorderless|NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
    promptPanel.level=NSStatusWindowLevel;promptPanel.hidesOnDeactivate=NO;promptPanel.collectionBehavior=captureBehavior();
    promptPanel.opaque=YES;promptPanel.backgroundColor=[NSColor colorWithSRGBRed:0 green:1 blue:1 alpha:1];
    promptPanel.contentView.wantsLayer=YES;promptPanel.contentView.layer.backgroundColor=[NSColor colorWithSRGBRed:0 green:1 blue:1 alpha:1].CGColor;
    [promptPanel orderFrontRegardless];[promptPanel display];
    [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.2]];

    BotCapture *capture=[BotCapture new];
    capture.excludedWindows=@[petPanel];
    capture.excludedWindowProvider=^NSArray<NSWindow *> *{ return @[promptPanel]; };
    assert(!capture.includeBot);
    NSSet<NSNumber *> *excludedOff=[capture excludedWindowNumbers];
    assert([excludedOff containsObject:@(petPanel.windowNumber)] && [excludedOff containsObject:@(promptPanel.windowNumber)]);
    capture.includeBot=YES;
    assert([capture excludedWindowNumbers].count==0);
    capture.includeBot=NO;

    if(fixtureOnly) {
        puts("SYNTHETIC INCLUDE-BOT EXCLUSION PASSED");
    } else if(@available(macOS 14.0,*)) {
        if(!CGPreflightScreenCaptureAccess()) {
            puts("LIVE INCLUDE-BOT SCREENSHOTS SKIPPED: Screen Recording permission not granted in this session");
        } else {
        CGDirectDisplayID displayID=[screen.deviceDescription[@"NSScreenNumber"] unsignedIntValue];
        NSRect screenFrame=screen.frame;
        __block SCShareableContent *shareContent=nil;
        __block NSError *shareError=nil;
        __block BOOL done=NO;
        [SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:YES completionHandler:^(SCShareableContent *content,NSError *error){
            shareContent=content;shareError=error;done=YES;
        }];
        NSDate *deadline=[NSDate dateWithTimeIntervalSinceNow:3];
        while(!done && deadline.timeIntervalSinceNow>0)[NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.02]];
        SCDisplay *display=nil;
        for(SCDisplay *d in shareContent.displays)if(d.displayID==displayID){display=d;break;}
        if(!shareError && display) {
            NSInteger (^captureMagentaCount)(BOOL,NSString *) = ^NSInteger(BOOL includeBot, NSString *suffix) {
                capture.includeBot=includeBot;
                NSSet<NSNumber *> *excluded=[capture excludedWindowNumbers];
                NSMutableArray *exclude=[NSMutableArray new];
                for(SCWindow *w in shareContent.windows)if([excluded containsObject:@(w.windowID)])[exclude addObject:w];
                SCContentFilter *filter=[[SCContentFilter alloc] initWithDisplay:display excludingWindows:exclude];
                SCStreamConfiguration *config=[SCStreamConfiguration new];
                config.width=MAX(1,llround(screenFrame.size.width));config.height=MAX(1,llround(screenFrame.size.height));config.showsCursor=NO;
                __block CGImageRef grabbed=NULL;
                __block BOOL shotDone=NO;
                [SCScreenshotManager captureImageWithFilter:filter configuration:config completionHandler:^(CGImageRef img,NSError *err){
                    if(img)grabbed=CGImageRetain(img);
                    shotDone=YES;
                }];
                NSDate *shotDeadline=[NSDate dateWithTimeIntervalSinceNow:3];
                while(!shotDone && shotDeadline.timeIntervalSinceNow>0)[NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.02]];
                if(!grabbed)return -1;
                NSBitmapImageRep *rep=[[NSBitmapImageRep alloc] initWithCGImage:grabbed];
                CGImageRelease(grabbed);
                NSInteger rx=MAX(0,(NSInteger)llround((petRect.origin.x-screenFrame.origin.x)*rep.pixelsWide/screenFrame.size.width));
                NSInteger ry=MAX(0,(NSInteger)llround((NSMaxY(screenFrame)-NSMaxY(petRect))*rep.pixelsHigh/screenFrame.size.height));
                NSInteger rw=MIN(rep.pixelsWide-rx,(NSInteger)llround(petRect.size.width*rep.pixelsWide/screenFrame.size.width));
                NSInteger rh=MIN(rep.pixelsHigh-ry,(NSInteger)llround(petRect.size.height*rep.pixelsHigh/screenFrame.size.height));
                if(output.length) {
                    NSRect clip=NSInsetRect(NSUnionRect(petRect,promptPanel.frame),-24,-24);
                    NSInteger cx=MAX(0,(NSInteger)llround((clip.origin.x-screenFrame.origin.x)*rep.pixelsWide/screenFrame.size.width));
                    NSInteger cy=MAX(0,(NSInteger)llround((NSMaxY(screenFrame)-NSMaxY(clip))*rep.pixelsHigh/screenFrame.size.height));
                    NSInteger cw=MIN(rep.pixelsWide-cx,(NSInteger)llround(clip.size.width*rep.pixelsWide/screenFrame.size.width));
                    NSInteger ch=MIN(rep.pixelsHigh-cy,(NSInteger)llround(clip.size.height*rep.pixelsHigh/screenFrame.size.height));
                    CGImageRef sub=CGImageCreateWithImageInRect(rep.CGImage,CGRectMake(cx,cy,cw,ch));
                    if(sub) {
                        NSBitmapImageRep *cropRep=[[NSBitmapImageRep alloc] initWithCGImage:sub];
                        CGImageRelease(sub);
                        [[cropRep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[output stringByAppendingString:suffix] atomically:YES];
                    }
                }
                NSInteger magenta=0;
                for(NSInteger y=ry;y<ry+rh;y+=2)for(NSInteger x=rx;x<rx+rw;x+=2) {
                    NSColor *c=[[rep colorAtX:x y:y] colorUsingColorSpace:NSColorSpace.deviceRGBColorSpace];
                    if(c && c.redComponent>0.75 && c.blueComponent>0.75 && (c.redComponent-c.greenComponent)>0.45)magenta++;
                }
                return magenta;
            };
            NSInteger offMagenta=captureMagentaCount(NO,@".include-bot-off.png");
            NSInteger onMagenta=captureMagentaCount(YES,@".include-bot-on.png");
            printf("LIVE INCLUDE-BOT SCREENSHOTS: offMagenta=%ld onMagenta=%ld\n",(long)offMagenta,(long)onMagenta);
            assert(offMagenta==0 && onMagenta>500);
        } else {
            printf("LIVE INCLUDE-BOT SCREENSHOTS SKIPPED: ScreenCaptureKit unavailable (%s)\n",shareError.localizedDescription.UTF8String?:"no display");
        }
        }
    }
    [capture stop];
    [petPanel close];[promptPanel close];
}

static void checkBrushAndPointerEditing(NSString *output) {
    NSImage *image=[[NSImage alloc] initWithSize:NSMakeSize(1280,800)];
    [image lockFocusFlipped:YES];
    [NSColor.whiteColor setFill];NSRectFill(NSMakeRect(0,0,1280,800));
    [image unlockFocus];
    BotCaptureDocument *doc=[BotCaptureDocument new];
    doc.image=image;doc.canvasSize=image.size;doc.pixelScale=2;
    doc.selection=NSMakeRect(300,200,560,300);
    BotCapture *owner=[BotCapture new];
    owner.overlay=capturePanel(NSMakeRect(100,100,1280,800),YES);
    owner.canvas=[[BotCaptureCanvas alloc] initWithFrame:NSMakeRect(0,0,1280,800)];
    BotCaptureCanvas *canvas=owner.canvas;
    canvas.owner=owner;canvas.document=doc;
    canvas.ink=[NSColor colorWithSRGBRed:0.9 green:0.1 blue:0.1 alpha:1.0];
    canvas.stroke=4.0;
    owner.overlay.contentView=canvas;[canvas buildToolbar];
    [owner.overlay makeKeyAndOrderFront:nil];

    NSEvent *(^mouse)(NSEventType,NSPoint,NSInteger)=^NSEvent *(NSEventType type,NSPoint p,NSInteger clicks){
        return [NSEvent mouseEventWithType:type location:[canvas convertPoint:p toView:nil] modifierFlags:0 timestamp:0 windowNumber:owner.overlay.windowNumber context:nil eventNumber:0 clickCount:clicks pressure:1];
    };

    // 1. Draw two independent freehand brush strokes and verify undo/redo.
    canvas.tool=@"brush";[canvas updateTools];
    [canvas mouseDown:mouse(NSEventTypeLeftMouseDown,NSMakePoint(340,250),1)];
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(375,275),1)];
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(420,260),1)];
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(455,295),1)];
    [canvas mouseUp:mouse(NSEventTypeLeftMouseUp,NSMakePoint(455,295),1)];
    [canvas mouseDown:mouse(NSEventTypeLeftMouseDown,NSMakePoint(350,340),1)];
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(400,360),1)];
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(440,345),1)];
    [canvas mouseUp:mouse(NSEventTypeLeftMouseUp,NSMakePoint(440,345),1)];
    assert(doc.marks.count==2);
    assert([doc.marks[0][@"kind"] isEqual:@"brush"] && [doc.marks[0][@"points"] count]>=4);
    assert([doc.marks[1][@"kind"] isEqual:@"brush"] && [doc.marks[1][@"points"] count]>=3);
    [canvas undoAction:nil];assert(doc.marks.count==1);
    [canvas redoAction:nil];assert(doc.marks.count==2);

    // 2. Add an arrow and a text mark, then switch to pointer select tool.
    canvas.tool=@"arrow";[canvas updateTools];
    [canvas mouseDown:mouse(NSEventTypeLeftMouseDown,NSMakePoint(520,260),1)];
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(640,310),1)];
    [canvas mouseUp:mouse(NSEventTypeLeftMouseUp,NSMakePoint(640,310),1)];
    canvas.tool=@"text";[canvas updateTools];
    [canvas beginTextEditAt:NSMakePoint(540,360) existingIndex:-1];
    [canvas.textEditor insertText:@"可拖动文字" replacementRange:NSMakeRange(0,0)];
    [canvas commitText];
    assert(doc.marks.count==4);

    // 3. Pointer tool selects and drags arrow, text, and brush marks with single-step undo.
    canvas.tool=@"select";[canvas updateTools];
    NSPoint arrowBeforeA=[doc.marks[2][@"a"] pointValue];
    [canvas mouseDown:mouse(NSEventTypeLeftMouseDown,NSMakePoint(580,285),1)];
    assert(canvas.selectedMarkIndex==2 && canvas.movingMark && !canvas.toolbar.hidden);
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(620,305),1)];
    [canvas mouseUp:mouse(NSEventTypeLeftMouseUp,NSMakePoint(620,305),1)];
    NSPoint arrowAfterA=[doc.marks[2][@"a"] pointValue];
    assert(fabs((arrowAfterA.x-arrowBeforeA.x)-40.0)<1.0 && fabs((arrowAfterA.y-arrowBeforeA.y)-20.0)<1.0);
    [canvas undoAction:nil];
    assert(fabs([doc.marks[2][@"a"] pointValue].x-arrowBeforeA.x)<0.5);
    [canvas redoAction:nil];
    assert(fabs([doc.marks[2][@"a"] pointValue].x-arrowAfterA.x)<0.5);

    NSPoint textBefore=[doc.marks[3][@"a"] pointValue];
    [canvas mouseDown:mouse(NSEventTypeLeftMouseDown,NSMakePoint(565,375),1)];
    assert(canvas.selectedMarkIndex==3 && canvas.movingMark);
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(615,395),1)];
    [canvas mouseUp:mouse(NSEventTypeLeftMouseUp,NSMakePoint(615,395),1)];
    NSPoint textAfter=[doc.marks[3][@"a"] pointValue];
    assert(fabs((textAfter.x-textBefore.x)-50.0)<1.0 && fabs((textAfter.y-textBefore.y)-20.0)<1.0);

    NSPoint brushBefore=[doc.marks[0][@"a"] pointValue];
    [canvas mouseDown:mouse(NSEventTypeLeftMouseDown,NSMakePoint(375,275),1)];
    assert(canvas.selectedMarkIndex==0 && canvas.movingMark);
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(395,295),1)];
    [canvas mouseUp:mouse(NSEventTypeLeftMouseUp,NSMakePoint(395,295),1)];
    NSPoint brushAfter=[doc.marks[0][@"a"] pointValue];
    assert(fabs((brushAfter.x-brushBefore.x)-20.0)<1.0 && fabs((brushAfter.y-brushBefore.y)-20.0)<1.0);

    // 4. Hit priority: empty selection interior drags selection; corner handle resizes selection, preserving marks.
    NSRect selBefore=doc.selection;
    [canvas mouseDown:mouse(NSEventTypeLeftMouseDown,NSMakePoint(800,450),1)];
    assert(canvas.moving && !canvas.movingMark && canvas.selectedMarkIndex==-1);
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(820,465),1)];
    [canvas mouseUp:mouse(NSEventTypeLeftMouseUp,NSMakePoint(820,465),1)];
    assert(fabs(doc.selection.origin.x-(selBefore.origin.x+20.0))<1.0 && fabs(doc.selection.origin.y-(selBefore.origin.y+15.0))<1.0);
    assert(doc.marks.count==4);

    // Corner resize beats mark touching the corner.
    NSPoint brCorner=NSMakePoint(NSMaxX(doc.selection),NSMaxY(doc.selection));
    [canvas mouseDown:mouse(NSEventTypeLeftMouseDown,brCorner,1)];
    assert(canvas.resizeEdges==(2|8) && !canvas.movingMark);
    [canvas mouseDragged:mouse(NSEventTypeLeftMouseDragged,NSMakePoint(brCorner.x+40,brCorner.y+30),1)];
    [canvas mouseUp:mouse(NSEventTypeLeftMouseUp,NSMakePoint(brCorner.x+40,brCorner.y+30),1)];
    assert(fabs(doc.selection.size.width-(selBefore.size.width+40.0))<1.0 && fabs(doc.selection.size.height-(selBefore.size.height+30.0))<1.0);
    assert(doc.marks.count==4);

    // 5. Verify pixel-level alignment between preview and exported PNG for brush strokes + moved arrow + moved text.
    canvas.selectedMarkIndex=-1;
    [canvas displayIfNeeded];
    NSBitmapImageRep *previewRep=[canvas bitmapImageRepForCachingDisplayInRect:canvas.bounds];
    [canvas cacheDisplayInRect:canvas.bounds toBitmapImageRep:previewRep];
    if(output.length)[[previewRep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[output stringByAppendingString:@".brush-pointer-preview.png"] atomically:YES];
    CGFloat psx=(CGFloat)previewRep.pixelsWide/canvas.bounds.size.width;
    CGFloat psy=(CGFloat)previewRep.pixelsHigh/canvas.bounds.size.height;
    NSRect selPreviewPx=NSMakeRect(doc.selection.origin.x*psx,doc.selection.origin.y*psy,doc.selection.size.width*psx,doc.selection.size.height*psy);
    NSRect prevBox=redInkBoundsInBitmap(previewRep,selPreviewPx,doc.selection.size.width,doc.selection.size.height);

    NSBitmapImageRep *exportRep=[doc renderWithMaximumEdge:0];
    if(output.length)[[exportRep representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[output stringByAppendingString:@".brush-pointer-export.png"] atomically:YES];
    NSRect expBox=redInkBoundsInBitmap(exportRep,NSMakeRect(0,0,exportRep.pixelsWide,exportRep.pixelsHigh),doc.selection.size.width,doc.selection.size.height);
    printf("BRUSH+POINTER ALIGNMENT: preview=(%.1f,%.1f %.1fx%.1f) export=(%.1f,%.1f %.1fx%.1f)\n",
        prevBox.origin.x,prevBox.origin.y,prevBox.size.width,prevBox.size.height,
        expBox.origin.x,expBox.origin.y,expBox.size.width,expBox.size.height);
    assert(fabs(prevBox.origin.x-expBox.origin.x)<=1.5 && fabs(prevBox.origin.y-expBox.origin.y)<=1.5);
    assert(fabs(prevBox.size.width-expBox.size.width)<=2.0 && fabs(prevBox.size.height-expBox.size.height)<=2.0);

    // 6. Backspace deletes selected mark cleanly and Undo restores it.
    [canvas mouseDown:mouse(NSEventTypeLeftMouseDown,NSMakePoint(620,305),1)];
    [canvas mouseUp:mouse(NSEventTypeLeftMouseUp,NSMakePoint(620,305),1)];
    assert(canvas.selectedMarkIndex==2);
    [canvas keyDown:testKey(@"\x7f",51,0,owner.overlay)];
    assert(doc.marks.count==3 && canvas.selectedMarkIndex==-1);
    [canvas undoAction:nil];
    assert(doc.marks.count==4);

    [owner stop];
}

int main(int argc,char **argv) {
    @autoreleasepool {
        [NSApplication sharedApplication];[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        BOOL live=argc>1&&strcmp(argv[1],"--live")==0;
        NSString *root=[NSTemporaryDirectory() stringByAppendingPathComponent:NSUUID.UUID.UUIDString];
        BotCapture *owner=[BotCapture new];owner.handle=1;owner.root=root;
        [owner setAvailability:@{@"state":@"supported"}];
        BotCaptureDocument *doc=fixtureDocument();
        NSBitmapImageRep *crop=[doc renderWithMaximumEdge:0];
        assert(crop.pixelsWide==1200&&crop.pixelsHigh==460);
        checkRedaction(crop,600,340);
        NSError *error=nil;NSDictionary *metadata=[doc writeToRoot:root error:&error];
        assert(metadata&&!metadata[@"background"]);
        assert(![NSFileManager.defaultManager fileExistsAtPath:[[root stringByAppendingPathComponent:doc.identifier] stringByAppendingPathComponent:@"context.jpg"]]);
        doc.identifier=nil;
        NSUInteger count=doc.marks.count;[doc undo];assert(doc.marks.count==count-1);[doc redo];assert(doc.marks.count==count);
        NSRect visible=NSScreen.mainScreen.visibleFrame;
        NSRect frame=NSMakeRect(NSMidX(visible)-640,NSMidY(visible)-400,1280,800);
        owner.overlay=capturePanel(frame,YES);owner.overlay.level=NSFloatingWindowLevel;
        owner.canvas=[[BotCaptureCanvas alloc] initWithFrame:NSMakeRect(0,0,1280,800)];
        owner.canvas.owner=owner;owner.canvas.document=doc;
        owner.overlay.contentView=owner.canvas;[owner.canvas buildToolbar];
        [owner.overlay makeKeyAndOrderFront:nil];[owner.overlay makeFirstResponder:owner.canvas];[NSApp activateIgnoringOtherApps:YES];
        [owner setAvailability:@{@"state":@"unsupported",@"message":@"Ask Bot unavailable: text-only model"}];assert(!owner.canvas.askButton.enabled);
        [owner ask:owner.canvas];assert(deliveries==0);
        [owner setAvailability:@{@"state":@"supported"}];assert(owner.canvas.askButton.enabled);
        if(live){[NSApp run];return 0;}
        NSString *outputPath=argc>1?[NSString stringWithUTF8String:argv[1]]:nil;
        checkToolbarPosition(owner.canvas);
        checkToolbarAppearance(owner.canvas,outputPath);
        checkInteraction(root);
        checkBrushAndPointerEditing(outputPath);
        checkTextPositionAlignment(outputPath);
        checkTextContrast(outputPath);
        checkReleaseAfterClose();
        checkBoundaryAndBadge(outputPath);
        BOOL fixtureOnly=argc>2&&strcmp(argv[2],"--fixture-only")==0;
        checkIncludeBotExclusion(outputPath, fixtureOnly);
        checkConsentAtUse();
        [owner.overlay makeKeyAndOrderFront:nil];
        [owner.canvas displayIfNeeded];
        NSBitmapImageRep *preview=[owner.canvas bitmapImageRepForCachingDisplayInRect:owner.canvas.bounds];
        [owner.canvas cacheDisplayInRect:owner.canvas.bounds toBitmapImageRep:preview];
        if(argc>1)[[preview representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[NSString stringWithUTF8String:argv[1]] atomically:YES];
        [owner.canvas pin];assert(owner.pins.count==1 && !owner.overlay);
        BotCaptureCanvas *pin=(BotCaptureCanvas *)owner.pins.firstObject.contentView;
        assert(pin.document==doc && NSWidth(pin.bounds)/NSHeight(pin.bounds)>2.6);
        [pin displayIfNeeded];
        NSBitmapImageRep *pinPreview=[pin bitmapImageRepForCachingDisplayInRect:pin.bounds];
        [pin cacheDisplayInRect:pin.bounds toBitmapImageRep:pinPreview];
        checkRedaction(pinPreview,(NSInteger)(pinPreview.pixelsWide*0.5),(NSInteger)(pinPreview.pixelsHigh*0.74));
        [owner ask:pin];assert(deliveries==1 && deliveredID.length);
        [owner ask:pin];assert(deliveries==1);
        [owner receipt:@{@"id":doc.identifier,@"outcome":@"unknown",@"message":@"Unknown"}];assert(owner.pins.count==1);
        [owner receipt:@{@"id":doc.identifier,@"outcome":@"accepted",@"message":@"Accepted"}];assert(owner.pins.count==0);
        // UTF-8 note limits must reject before allocating an ID or closing the editor.
        for(NSString *note in @[[ @"" stringByPaddingToLength:4097 withString:@"a" startingAtIndex:0],[@"" stringByPaddingToLength:1366 withString:@"汉" startingAtIndex:0]]) {
            BotCaptureDocument *invalid=fixtureDocument();[owner pinDocument:invalid at:frame.origin];
            BotCaptureCanvas *view=(BotCaptureCanvas *)owner.pins.lastObject.contentView;
            [view buildToolbar];view.noteEditor.stringValue=note;
            [view askAction:nil];
            assert(deliveries==1&&!invalid.identifier.length&&view.noteEditor.editable&&[invalid.outcome isEqual:@"draft"]);
            assert([view.statusLabel.stringValue containsString:@"4096"]);
            assert([invalid.note isEqual:note]);
            error=nil;assert(![invalid writeToRoot:root error:&error]&&error&&!invalid.identifier.length);
            [view destroyPin:nil];
        }
        // Boundary notes survive unchanged; optional OS text truncates at UTF-8 boundaries.
        for(NSString *note in @[[ @"" stringByPaddingToLength:4096 withString:@"a" startingAtIndex:0],[@"" stringByPaddingToLength:1365 withString:@"汉" startingAtIndex:0]]) {
            BotCaptureDocument *bounded=fixtureDocument();bounded.note=note;
            bounded.applicationName=[@"" stringByPaddingToLength:1000 withString:@"汉" startingAtIndex:0];
            bounded.windowTitle=[@"" stringByPaddingToLength:1000 withString:@"汉" startingAtIndex:0];
            NSDictionary *saved=[bounded writeToRoot:root error:&error];assert(saved&&[saved[@"note"] isEqual:note]);
            assert([saved[@"application"] lengthOfBytesUsingEncoding:NSUTF8StringEncoding]==510);
            assert([saved[@"windowTitle"] lengthOfBytesUsingEncoding:NSUTF8StringEncoding]==2046);
        }
        // A proven pre-dispatch failure unlocks the same in-memory selection and note.
        BotCaptureDocument *retry=fixtureDocument();retry.note=@"Please translate this";
        [owner pinDocument:retry at:frame.origin];BotCaptureCanvas *retryPin=(BotCaptureCanvas *)owner.pins.lastObject.contentView;
        [owner ask:retryPin];assert(deliveries==2&&!retryPin.noteEditor.editable);
        NSString *failedID=retry.identifier;
        [owner receipt:@{@"id":failedID,@"outcome":@"draft",@"message":@"Prepare again"}];
        assert(!retry.identifier.length&&retryPin.noteEditor.editable);
        assert([retryPin.noteEditor.stringValue isEqual:@"Please translate this"]&&retry.marks.count==3);
        retryPin.noteEditor.stringValue=@"Translate the selected paragraph";[retryPin askAction:nil];
        assert(deliveries==3&&![retry.identifier isEqual:failedID]);
        assert([retry.note isEqual:@"Translate the selected paragraph"]);
        [owner receipt:@{@"id":retry.identifier,@"outcome":@"accepted",@"message":@"Accepted"}];
        // Failed persistence must leave editing available and never deliver.
        [@"blocked" writeToFile:[root stringByAppendingPathComponent:@"blocked"] atomically:YES encoding:NSUTF8StringEncoding error:nil];
        owner.root=[root stringByAppendingPathComponent:@"blocked"];
        BotCaptureDocument *unsaved=fixtureDocument();[owner pinDocument:unsaved at:frame.origin];
        BotCaptureCanvas *unsavedPin=(BotCaptureCanvas *)owner.pins.lastObject.contentView;
        [owner ask:unsavedPin];assert(deliveries==3&&!unsaved.identifier.length&&[unsaved.outcome isEqual:@"draft"]);
        [owner stop];[[NSFileManager defaultManager] removeItemAtPath:root error:nil];
        puts("CAPTURE NATIVE PASS: selection-only export, lower-right panel, reverse drag, redaction, pin viewport, capability gate and receipt lifecycle");
    }
    return 0;
}
