// Interactive fixture for the native stack, with synthetic task data only.
#import <Cocoa/Cocoa.h>
#include "task_dock_darwin.m"

@interface TaskDockPreview : NSObject <NSWindowDelegate>
@property BotTaskDock *dock;
@property NSWindow *controls;
@property NSTextField *selection;
@end

@implementation TaskDockPreview
- (void)place {
    NSRect frame=self.controls.frame;
    NSRect pet=NSMakeRect(NSMidX(frame)-90,NSMinY(frame)-42,180,240);
    [self.dock placeWithPet:pet bounds:self.controls.screen.visibleFrame visible:YES];
}
- (void)windowDidMove:(NSNotification *)notice { [self place]; }
- (void)windowWillClose:(NSNotification *)notice { [self.dock stop];[NSApp terminate:nil]; }
- (void)theme:(NSSegmentedControl *)sender { [self.dock setDisplayMode:sender.selectedSegment==0?2:1]; }
- (void)toggle { [self.dock toggle]; }
- (void)start {
    self.controls=[[NSWindow alloc] initWithContentRect:NSMakeRect(0,0,490,128) styleMask:NSWindowStyleMaskTitled|NSWindowStyleMaskClosable backing:NSBackingStoreBuffered defer:NO];
    self.controls.title=@"Caelis Bot · 任务堆叠";
    self.controls.delegate=self;
    self.selection=[NSTextField labelWithString:@"点击任务条查看打开的任务"];
    self.selection.frame=NSMakeRect(20,74,450,22);
    [self.controls.contentView addSubview:self.selection];
    NSSegmentedControl *theme=[NSSegmentedControl segmentedControlWithLabels:@[@"浅色",@"深色"] trackingMode:NSSegmentSwitchTrackingSelectOne target:self action:@selector(theme:)];
    theme.frame=NSMakeRect(20,24,125,26);theme.selectedSegment=0;
    [self.controls.contentView addSubview:theme];
    NSButton *toggle=[NSButton buttonWithTitle:@"展开 / 收起" target:self action:@selector(toggle)];
    toggle.frame=NSMakeRect(164,24,110,26);
    [self.controls.contentView addSubview:toggle];
    self.dock=[BotTaskDock new];
    NSString *path=[NSBundle.mainBundle pathForResource:@"native" ofType:@"json"];
    self.dock.language=[NSJSONSerialization JSONObjectWithData:[NSData dataWithContentsOfFile:path] options:0 error:nil];
    __weak TaskDockPreview *weak=self;
    self.dock.openTask=^(NSString *identifier){weak.selection.stringValue=[NSString stringWithFormat:@"打开 %@",identifier];};
    [self.dock setDisplayMode:2];
    [self.dock setTasks:@[
        @{@"id":@"检查跨时区测试报告",@"prompt":@"检查跨时区测试报告与剩余构建产物，整理隔离验证结果",@"status":@"running"},
        @{@"id":@"复核远端构建",@"prompt":@"复核远端构建",@"status":@"completed",@"targetLabel":@"隔离远端"}
    ]];
    [self.controls center];[self.controls makeKeyAndOrderFront:nil];
    [self place];[self.dock toggle];
}
@end

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        TaskDockPreview *preview=[TaskDockPreview new];
        [preview start];
        [NSApp run];
    }
    return 0;
}
