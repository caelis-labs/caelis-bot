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
        [dock expand];
        BotTaskStack *stack=(BotTaskStack *)dock.window.contentView.subviews.firstObject;
        BotTaskButton *first=dock.buttons[0],*second=dock.buttons[1];
        assert(NSHeight(first.frame)==36 && NSIntersectsRect(first.frame,second.frame));
        assert(first.prominent && first.loading && !first.spinner.hidden);
        assert(!second.prominent && [second.statusSymbol isEqual:@"checkmark.circle.fill"]);
        assert([first.toolTip isEqual:title] && [first.accessibilityLabel isEqual:title]);
        assert([second.accessibilityValue containsString:@"隔离远端"]);
        assert(!first.subviews.count && !second.subviews.count && !first.menu && !second.menu);

        NSPoint edge=NSMakePoint(NSMaxX(second.frame)-20,NSMidY(second.frame));
        [stack mouseMoved:mouse(dock.window,NSEventTypeMouseMoved,edge)];
        assert(second.prominent && !first.prominent && first.spinner.hidden);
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
        [dock updateHitAt:[dock.window convertPointToScreen:left]];
        assert(!dock.window.ignoresMouseEvents);

        for(int mode=1;mode<=2;mode++){
            [dock setDisplayMode:mode];
            assert([first dark]==(mode==1));
        }
        first.reducedMotion=YES;[first updateProgress];
        assert(!first.spinner.hidden && ![first.spinner animationForKey:@"spin"]);

        NSMutableArray *many=[NSMutableArray new];
        for(int i=0;i<100;i++)[many addObject:task([NSString stringWithFormat:@"task-%d",i],@"横跨多个字符的任务", @"working")];
        NSRect areas[]={screen,NSMakeRect(-900,-600,800,600)};
        for (NSUInteger i=0;i<2;i++) for(int side=0;side<2;side++) {
            NSRect area=areas[i];
            NSRect anchor=side?NSMakeRect(NSMinX(area),NSMinY(area),180,240):NSMakeRect(NSMidX(area)-90,NSMidY(area),180,240);
            BotTaskDockPlacement placement=taskDockPlacement(anchor,area,many.count,YES);
            assert(NSContainsRect(NSInsetRect(area,8,8),placement.frame) && placement.vertical==side);
            for (NSUInteger index=0;index<many.count;index++) {
                NSRect r=taskDockCardFrame(placement.frame.size,many.count,index,placement.vertical,placement.growsUp);
                assert(NSHeight(r)==36 && NSContainsRect((NSRect){NSZeroPoint,placement.frame.size},r));
            }
        }
        [dock collapse];
        assert([dock.tasks[0][@"id"] isEqual:@"remote"]);
        [dock placeWithPet:pet bounds:screen visible:NO];
        assert(!dock.window.visible);
        [dock setShortcutHeld:YES];
        assert(dock.window.visible && dock.expanded);
        [dock stop];
        puts("AppKit: overlapping pills, both task IDs, status and themes, stable hover, transparent corners, drag inert, shortcut and bounded layout passed.");
    }
    return 0;
}
OBJC
clang -fobjc-arc -fblocks -I "$BOT_ROOT/internal/desktop" -framework Cocoa -framework QuartzCore "$directory/main.m" -o "$directory/fixture"
"$directory/fixture" "$BOT_ROOT/internal/i18n/locales/zh-CN/native.json"
