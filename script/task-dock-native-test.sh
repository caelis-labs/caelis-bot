#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/env.sh"
[[ "$(uname -s)" == Darwin ]] || exit 0

if [[ "${BOT_TASK_DOCK_LIVE:-}" == 1 ]]; then
  bundle="${BOT_TASK_PREVIEW_ROOT:-$BOT_ROOT/dist}/Caelis Task Preview.app"
  for pid in $(pgrep -x fixture || true); do
    if [[ "$(ps -ww -p "$pid" -o comm=)" == "$bundle/Contents/MacOS/fixture" ]]; then
      kill -TERM "$pid"
    fi
  done
  mkdir -p "$bundle/Contents/MacOS" "$bundle/Contents/Resources"
  clang -fobjc-arc -fblocks -I "$BOT_ROOT/internal/desktop" -framework Cocoa -framework QuartzCore "$BOT_ROOT/script/task-dock-preview.m" -o "$bundle/Contents/MacOS/fixture"
  cp "$BOT_ROOT/internal/i18n/locales/zh-CN/native.json" "$bundle/Contents/Resources/native.json"
  cat > "$bundle/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>CFBundleExecutable</key><string>fixture</string><key>CFBundleIdentifier</key><string>dev.caelis.task-preview</string><key>CFBundleName</key><string>Caelis Task Preview</string><key>CFBundlePackageType</key><string>APPL</string><key>LSUIElement</key><true/></dict></plist>
PLIST
  codesign --force --sign - "$bundle"
  printf '%s\n' "$bundle"
  exec /usr/bin/open "$bundle"
fi

directory=$(mktemp -d "${TMPDIR:-/tmp}/bot-task-dock.XXXXXX")
trap 'rm -rf "$directory"' EXIT
cat > "$directory/main.m" <<'OBJC'
#import <Cocoa/Cocoa.h>
#include "task_dock_darwin.m"
#include <assert.h>

static NSEvent *mouse(NSWindow *window, NSEventType type, NSPoint point) {
    return [NSEvent mouseEventWithType:type location:point modifierFlags:0 timestamp:0
         windowNumber:window.windowNumber context:nil eventNumber:0 clickCount:1 pressure:1];
}
static NSDictionary *task(NSString *identifier, NSString *title, NSString *state) {
    return @{@"id":identifier, @"prompt":title, @"status":state};
}
int main(int argc, char **argv) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        BotTaskDock *dock=[BotTaskDock new];
        dock.language=[NSJSONSerialization JSONObjectWithData:[NSData dataWithContentsOfFile:@(argv[1])] options:0 error:nil];
        NSRect screen=NSMakeRect(0,0,1200,900), pet=NSMakeRect(480,450,180,240);
        [dock placeWithPet:pet bounds:screen visible:YES];
        NSString *title=@"整理回归测试报告并检查跨时区输出与运行状态，继续核对跨平台构建\n重复条目";
        NSDictionary *local=task(@"local",title,@"running");
        NSDictionary *remote=@{@"id":@"remote",@"prompt":@"核对远端构建",@"status":@"completed",@"targetLabel":@"隔离远端"};
        [dock setTasks:@[local,remote]];
        assert(dock.window.visible && dock.buttons.count==1);
        BotTaskButton *entry=dock.buttons.firstObject;
        NSPoint entryCenter=NSMakePoint(NSMidX(entry.frame),NSMidY(entry.frame));
        [dock updateHitAt:[dock.window convertPointToScreen:NSMakePoint(1,1)]];
        assert(dock.window.ignoresMouseEvents);
        [dock updateHitAt:[dock.window convertPointToScreen:entryCenter]];
        assert(!dock.window.ignoresMouseEvents && [dock.window.contentView hitTest:entryCenter]==entry);
        NSBitmapImageRep *entryImage=[entry bitmapImageRepForCachingDisplayInRect:entry.bounds];
        [entry cacheDisplayInRect:entry.bounds toBitmapImageRep:entryImage];
        assert(entryImage && [entryImage colorAtX:entryImage.pixelsWide/5 y:entryImage.pixelsHigh/2].alphaComponent==0);
        assert(entry.dots.count==3 && entry.loading);
        for(int reduced=0;reduced<=1;reduced++) {
            entry.reducedMotion=reduced;
            [entry updateProgress];
            for(CALayer *dot in entry.dots) {
                CAAnimationGroup *pulse=(CAAnimationGroup *)[dot animationForKey:reduced?@"quiet-pulse":@"pulse"];
                assert(pulse.animations.count==(reduced?1:2));
                assert([((CAPropertyAnimation *)pulse.animations.lastObject).keyPath isEqual:@"opacity"]);
                if(!reduced) assert([((CAPropertyAnimation *)pulse.animations.firstObject).keyPath isEqual:@"transform.translation.y"]);
            }
        }
        [entry performClick:nil];
        assert(dock.expanded);
        BotTaskStack *stack=(BotTaskStack *)dock.window.contentView.subviews.firstObject;
        BotTaskButton *first=dock.buttons[0],*second=dock.buttons[1];
        assert(NSHeight(first.frame)==36 && NSHeight(dock.window.frame)==78);
        assert(NSMinY(first.frame)-NSMaxY(second.frame)==6 && NSMinX(first.frame)==NSMinX(second.frame));
        assert(first.unobscured && second.unobscured);
        assert(first.prominent && first.loading && !first.spinner.hidden);
        assert(!second.prominent && [second.statusSymbol isEqual:@"checkmark.circle.fill"]);
        assert(!first.toolTip && [first.accessibilityLabel isEqual:title]);
        assert([second.accessibilityValue containsString:@"隔离远端"]);
        assert(!first.subviews.count && !second.subviews.count && !first.menu && !second.menu);

        NSPoint edge=NSMakePoint(NSMaxX(second.frame)-20,NSMidY(second.frame));
        [stack mouseMoved:mouse(dock.window,NSEventTypeMouseMoved,edge)];
        assert(second.prominent && !first.prominent && !first.spinner.hidden);
        NSRect retained=second.frame;
        [dock setTasks:@[remote,local]];
        assert(second==dock.buttons[1] && second.prominent && NSEqualRects(retained,second.frame));
        __block NSMutableArray *opened=[NSMutableArray new];
        dock.openTask=^(NSString *identifier){[opened addObject:identifier];};
        [second mouseDown:mouse(dock.window,NSEventTypeLeftMouseDown,edge)];
        [second mouseUp:mouse(dock.window,NSEventTypeLeftMouseUp,edge)];
        NSPoint left=NSMakePoint(20,NSMidY(first.frame));
        [stack mouseMoved:mouse(dock.window,NSEventTypeMouseMoved,left)];
        assert(first.prominent && !second.prominent);
        [first mouseDown:mouse(dock.window,NSEventTypeLeftMouseDown,left)];
        [first mouseUp:mouse(dock.window,NSEventTypeLeftMouseUp,left)];
        assert(([opened isEqual:@[@"remote",@"local"]]));
        [first mouseDown:mouse(dock.window,NSEventTypeLeftMouseDown,left)];
        [first mouseDragged:mouse(dock.window,NSEventTypeLeftMouseDragged,edge)];
        [first mouseUp:mouse(dock.window,NSEventTypeLeftMouseUp,edge)];
        assert(opened.count==2);

        NSPoint transparent=NSMakePoint(1,1),screenPoint=[dock.window convertPointToScreen:transparent];
        assert([stack hitTest:transparent]==stack);
        [dock updateHitAt:screenPoint];
        assert(dock.window.ignoresMouseEvents);
        [dock updateHitAt:[dock.window convertPointToScreen:NSMakePoint(NSMidX(first.frame),NSMinY(first.frame)-3)]];
        assert(dock.window.ignoresMouseEvents); // Gap between two unoverlapped pills.
        [dock updateHitAt:[dock.window convertPointToScreen:left]];
        assert(!dock.window.ignoresMouseEvents);

        for(int mode=1;mode<=2;mode++){
            [dock setDisplayMode:mode];
            assert([first dark]==(mode==1));
        }
        first.reducedMotion=YES;[first updateProgress];
        assert(!first.spinner.hidden && ![first.spinner animationForKey:@"spin"]);

        NSMutableArray *many=[NSMutableArray new];
        NSString *longPrompt=[[[title stringByAppendingString:@"\n\n"] stringByPaddingToLength:4800 withString:@"很长的原始任务描述以及连续的标识符\n" startingAtIndex:0] stringByAppendingString:@"\n最后一行"];
        for(int i=0;i<100;i++)[many addObject:task([NSString stringWithFormat:@"task-%d",i],i==9?longPrompt:title,i==9?@"running":@"completed")];
        NSRect areas[]={screen,NSMakeRect(-900,-600,800,600)};
        for (NSUInteger i=0;i<2;i++) for(int side=0;side<2;side++) {
            NSRect area=areas[i];
            NSRect anchor=side?NSMakeRect(NSMinX(area),NSMinY(area),180,240):NSMakeRect(NSMidX(area)-90,NSMidY(area),180,240);
            BotTaskDockPlacement placement=taskDockPlacement(anchor,area,many.count,YES);
            assert(NSContainsRect(NSInsetRect(area,8,8),placement.frame) && placement.growsUp==side);
            for (NSUInteger index=0;index<many.count;index++) {
                NSRect r=taskDockCardFrame(placement.frame.size,many.count,index,placement.growsUp);
                assert(NSHeight(r)==36 && NSContainsRect((NSRect){NSZeroPoint,placement.frame.size},r));
            }
        }
        [dock collapse];
        assert([dock.tasks[0][@"id"] isEqual:@"remote"]);
        // Exercise both below-feet and bottom-edge columns. Repeatedly cross
        // a middle band in both directions, then click through NSWindow.
        for(int nearEdge=0;nearEdge<2;nearEdge++) {
            NSRect anchor=nearEdge?NSMakeRect(1018,1,180,240):pet;
            [dock placeWithPet:anchor bounds:screen visible:YES];
            [dock setTasks:[many subarrayWithRange:NSMakeRange(0,20)]];[dock expand];
            stack=(BotTaskStack *)dock.window.contentView.subviews.firstObject;
            assert(NSHeight(dock.window.frame)==360 && dock.stackUp==nearEdge);
            if(nearEdge)assert(NSMaxX(dock.window.frame)<NSMinX(anchor));
            BotTaskButton *middle=dock.buttons[9],*neighbor=dock.buttons[10];
            assert(!middle.unobscured && NSIntersectsRect(middle.frame,neighbor.frame));
            NSPoint position=NSMakePoint(NSMidX(middle.frame),NSMidY(middle.frame));
            for(int pass=0;pass<4;pass++) {
                for(int k=0;k<20;k++) {
                    int index=pass%2 ? 19-k : k;
                    BotTaskButton *expected=dock.buttons[index];
                    NSPoint center=NSMakePoint(NSMidX(expected.frame),NSMidY(expected.frame));
                    [stack mouseMoved:mouse(dock.window,NSEventTypeMouseMoved,center)];
                    assert(stack.front==expected && [stack hitTest:center]==expected);
                }
            }
            [stack mouseMoved:mouse(dock.window,NSEventTypeMouseMoved,position)];
            [dock.promptTimer fire];
            assert(dock.promptWindow.visible && [dock.promptID isEqual:middle.identifier]);
            assert([dock.promptText.string isEqual:longPrompt]);
            assert(NSContainsRect(NSInsetRect(screen,8,8),dock.promptWindow.frame));
            assert(!NSIntersectsRect(dock.window.frame,dock.promptWindow.frame));
            NSScrollView *reader=dock.promptText.enclosingScrollView;
            [dock.promptText scrollRangeToVisible:NSMakeRange(longPrompt.length-1,1)];
            assert(reader.contentView.bounds.origin.y>0);
            [dock setTasks:[many subarrayWithRange:NSMakeRange(0,20)]];
            assert(dock.promptWindow.visible && reader.contentView.bounds.origin.y>0);
            CGFloat boundary=(NSMidY(middle.frame)+NSMidY(neighbor.frame))/2;
            for(int k=0;k<10;k++) {
                NSPoint jitter=NSMakePoint(position.x,boundary+(k%2?0.5:-0.5));
                [stack mouseMoved:mouse(dock.window,NSEventTypeMouseMoved,jitter)];
                assert(stack.front==middle && [stack hitTest:jitter]==middle);
            }
            [dock updateHitAt:[dock.window convertPointToScreen:position]];
            [dock.window sendEvent:mouse(dock.window,NSEventTypeLeftMouseDown,position)];
            [dock.window sendEvent:mouse(dock.window,NSEventTypeLeftMouseUp,position)];
            assert([opened.lastObject isEqual:@"task-9"]);
            NSPoint next=NSMakePoint(NSMidX(neighbor.frame),NSMidY(neighbor.frame));
            [stack mouseMoved:mouse(dock.window,NSEventTypeMouseMoved,next)];
            [dock.promptTimer fire];
            assert(dock.promptWindow.visible && [dock.promptID isEqual:neighbor.identifier]);
            assert([dock.promptText.string isEqual:title] && [neighbor.statusSymbol isEqual:@"checkmark.circle.fill"]);
            if(nearEdge) {
                for(int mode=1;mode<=2;mode++) {
                    [dock setDisplayMode:mode];
                    [reader.effectiveAppearance performAsCurrentDrawingAppearance:^{
                        NSColor *fill=[reader.backgroundColor colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
                        NSColor *expected=dockColor(mode==1,0xffffff,0x212127,1);
                        assert(fabs(fill.redComponent-expected.redComponent)<.001);
                        assert(fabs(fill.greenComponent-expected.greenComponent)<.001);
                        assert(fabs(fill.blueComponent-expected.blueComponent)<.001);
                        assert(fill.alphaComponent==1);
                    }];
                    assert(dock.promptWindow.visible && [dock.promptText.string isEqual:title]);
                }
            }
            if(nearEdge && NSProcessInfo.processInfo.environment[@"BOT_TASK_PROMPT_CAPTURE"]) {
                NSView *view=dock.promptWindow.contentView;
                NSBitmapImageRep *image=[view bitmapImageRepForCachingDisplayInRect:view.bounds];
                [view cacheDisplayInRect:view.bounds toBitmapImageRep:image];
                assert([[image representationUsingType:NSBitmapImageFileTypePNG properties:@{}]
                    writeToFile:NSProcessInfo.processInfo.environment[@"BOT_TASK_PROMPT_CAPTURE"] atomically:YES]);
            }
            [dock collapse];
            assert(!dock.promptWindow.visible);
        }
        assert(opened.count==4);
        [dock placeWithPet:pet bounds:screen visible:NO];
        assert(!dock.window.visible);
        NSMutableArray *notices=[NSMutableArray new];
        dock.notice=^(NSString *identifier,NSString *message,BOOL pending){
            [notices addObject:@[identifier,message,@(pending)]];
        };
        [dock setOpening:@"task-9" message:@"Opening"];
        NSTimer *stale=dock.openingTimer;
        [dock setOpening:@"task-10" message:@"Closing"];
        [stale fire];
        assert(!stale.valid && notices.count==2);
        [dock.openingTimer fire];
        assert(([notices.lastObject isEqual:@[@"task-10",@"Closing",@YES]]));
        [dock setOpening:@"" message:@""];
        assert(([notices.lastObject isEqual:@[@"",@"",@YES]]));
        [dock showFailure:@"Unavailable"];
        assert(([notices.lastObject isEqual:@[@"",@"Unavailable",@NO]]));
        assert(opened.count==4);
        [dock setShortcutHeld:YES];
        assert(dock.window.visible && dock.expanded);
        [dock stop];
        puts("AppKit: dots hit/expand, standard/reduced motion, spaced and capped columns, bottom-edge placement, stable middle hover and click IDs, transparent gap/corners, local/remote status, themes and shortcut passed.");
    }
    return 0;
}
OBJC
clang -fobjc-arc -fblocks -I "$BOT_ROOT/internal/desktop" -framework Cocoa -framework QuartzCore "$directory/main.m" -o "$directory/fixture"
"$directory/fixture" "$BOT_ROOT/internal/i18n/locales/zh-CN/native.json"
