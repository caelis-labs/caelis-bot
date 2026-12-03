#import <Cocoa/Cocoa.h>
#include <math.h>

// AppKit coordinates grow upwards. The task order starts at the pet's feet,
// even when the column has to grow upwards beside a bottom-edge pet.
typedef struct {
    NSRect frame;
    BOOL growsUp;
} BotTaskDockPlacement;

static const CGFloat taskDockWidth=248, taskDockHeight=36, taskDockGap=6;

static CGFloat taskDockClamp(CGFloat value, CGFloat lower, CGFloat upper) {
    return MAX(lower,MIN(value,MAX(lower,upper)));
}
static BotTaskDockPlacement taskDockPlacement(NSRect pet, NSRect visible, NSUInteger count, BOOL expanded) {
    // Before the first native screen observation the view is not displayed.
    if(visible.size.width<=16 || visible.size.height<=16)visible=NSMakeRect(0,0,800,600);
    NSRect safe=NSInsetRect(visible,8,8);
    CGFloat start=NSMinY(pet)+44*NSHeight(pet)/240-8;
    CGFloat width=MIN(expanded?taskDockWidth:62,NSWidth(safe));
    CGFloat x=taskDockClamp(NSMidX(pet)-width/2,NSMinX(safe),NSMaxX(safe)-width);
    if(!expanded) {
        CGFloat height=MIN(28,NSHeight(safe));
        return (BotTaskDockPlacement){NSMakeRect(x,taskDockClamp(start-height,NSMinY(safe),NSMaxY(safe)-height),width,height),NO};
    }

    CGFloat height=MIN(MIN(360,NSHeight(safe)),taskDockHeight+(taskDockHeight+taskDockGap)*MAX(0,(NSInteger)count-1));
    CGFloat below=MAX(0,start-NSMinY(safe));
    CGFloat left=NSMinX(pet)-8-NSMinX(safe),right=NSMaxX(safe)-NSMaxX(pet)-8;
    CGFloat threeRows=taskDockHeight+2*(taskDockHeight+taskDockGap);
    // Choose the side from pet placement, independent of the number of tasks.
    if(below<threeRows && MAX(left,right)>=MIN(width,160)) {
        // Keep the nearest pill aligned with the feet and use the free side.
        width=MIN(width,MAX(left,right));
        x=right>=left?NSMaxX(pet)+8:NSMinX(pet)-8-width;
        CGFloat anchor=taskDockClamp(start-taskDockHeight,NSMinY(safe),NSMaxY(safe)-height);
        return (BotTaskDockPlacement){NSMakeRect(x,anchor,width,height),YES};
    }
    if(below>=taskDockHeight) {
        height=MIN(height,below);
        return (BotTaskDockPlacement){NSMakeRect(x,taskDockClamp(start-height,NSMinY(safe),NSMaxY(safe)-height),width,height),NO};
    }
    // A very narrow work area may have neither a full row below nor room
    // beside the pet. Keep the column usable inside the work area.
    return (BotTaskDockPlacement){NSMakeRect(x,NSMinY(safe),width,height),YES};
}

static CGFloat taskDockCardStride(CGFloat height, NSUInteger count) {
    return count>1?MAX(0,height-taskDockHeight)/(count-1):0;
}
static NSRect taskDockCardFrame(NSSize size, NSUInteger count, NSUInteger index, BOOL growsUp) {
    CGFloat height=MIN(taskDockHeight,size.height), span=size.height-height;
    CGFloat offset=index*taskDockCardStride(size.height,count);
    CGFloat y=growsUp?offset:span-offset;
    return NSMakeRect(0,taskDockClamp(y,0,span),size.width,height);
}

static NSUInteger taskDockIndexAtY(CGFloat y, CGFloat firstCenter, CGFloat stride, BOOL growsUp, NSUInteger count) {
    if(stride<=0)return 0;
    CGFloat offset=growsUp?y-firstCenter:firstCenter-y;
    return (NSUInteger)taskDockClamp(floor(offset/stride+0.5),0,count-1);
}

// Keep the reader off the stack so any capsule can still be hovered or clicked.
static NSRect taskDockPromptFrame(NSRect visible, NSRect dock, NSRect card, CGFloat preferredHeight) {
    NSRect safe=NSInsetRect(visible,8,8);
    CGFloat gap=6;
    CGFloat left=NSMinX(dock)-NSMinX(safe)-gap, right=NSMaxX(safe)-NSMaxX(dock)-gap;
    CGFloat below=NSMinY(dock)-NSMinY(safe)-gap, above=NSMaxY(safe)-NSMaxY(dock)-gap;
    if(MAX(left,right)>=200 || MAX(below,above)<44) {
        CGFloat width=MIN(380,MAX(left,right)), height=MIN(preferredHeight,NSHeight(safe));
        if(width<=0)return NSZeroRect;
        CGFloat x=right>=left?NSMaxX(dock)+gap:NSMinX(dock)-gap-width;
        CGFloat y=taskDockClamp(NSMidY(card)-height/2,NSMinY(safe),NSMaxY(safe)-height);
        return NSMakeRect(x,y,width,height);
    }
    CGFloat height=MIN(preferredHeight,MAX(below,above)), width=MIN(380,NSWidth(safe));
    if(height<=0)return NSZeroRect;
    CGFloat x=taskDockClamp(NSMidX(card)-width/2,NSMinX(safe),NSMaxX(safe)-width);
    return NSMakeRect(x,above>=below?NSMaxY(dock)+gap:NSMinY(dock)-gap-height,width,height);
}
