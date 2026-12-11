// Direct callback fixtures below do not synthesize physical keyboard input.
#ifdef BOT_SYNTHETIC_HOTKEYS
#import "hotkey-native-registry_darwin.h"
#endif
#import "../internal/desktop/hotkey_darwin.m"
#include <stdio.h>

#ifdef BOT_SYNTHETIC_HOTKEYS
@interface TestHotkeys : BotHotkeys
@property BOOL physicalDown;
@end
@implementation TestHotkeys
- (BOOL)keyIsDown:(BotHotkeySlot *)slot { return self.physicalDown; }
@end
static void require(BOOL value,NSString *message) {
    if(!value){fprintf(stderr,"FAIL: %s\n",message.UTF8String);exit(1);}
}
static OSStatus event(TestHotkeys *keys,NSUInteger slot,BOOL down,UInt32 revision) {
    EventRef value=NULL;
    CreateEvent(NULL,kEventClassKeyboard,down?kEventHotKeyPressed:kEventHotKeyReleased,0,kEventAttributeNone,&value);
    EventHotKeyID id={'Cael',((UInt32)slot<<28)|revision};
    SetEventParameter(value,kEventParamDirectObject,typeEventHotKeyID,sizeof(id),&id);
    OSStatus result=[keys receive:value];ReleaseEvent(value);return result;
}
#endif

#ifndef BOT_SYNTHETIC_HOTKEYS
static void reportRegistration(BotHotkeys *keys, NSString *key, int flags) {
    OSStatus status = [keys configureKey:key flags:flags enabled:YES slot:2];
    printf("%d\n", (int)status);
    fflush(stdout);
}

int main(int argc, char **argv) {@autoreleasepool {
    NSString *mode = argc > 1 ? @(argv[1]) : @"registry";
    BotHotkeys *keys = [BotHotkeys new];
    if ([mode isEqual:@"probe-f1"]) {
        reportRegistration(keys, @"F1", 0);
        getchar();
    } else {
        reportRegistration(keys, @"F12", 11);
        // The parent signals a retry only after the original owner has exited.
        if (getchar() == '\n') {
            reportRegistration(keys, @"F12", 11);
            getchar();
        }
    }
    [keys invalidate];
    return 0;
}}
#else
static void verifyRegistryLifecycle(void) {
    BotHotkeys *owner = [BotHotkeys new];
    BotHotkeys *contender = [BotHotkeys new];
    require([owner configureKey:@"F12" flags:11 enabled:YES slot:2] == noErr, @"synthetic owner registration");
    require([contender configureKey:@"F12" flags:11 enabled:YES slot:2] == eventHotKeyExistsErr, @"synthetic conflict");
    require(!contender.slots[2].registration && contender.slots[2].revision == 0, @"failed registration must preserve the slot");
    [owner invalidate];
    require([contender configureKey:@"F12" flags:11 enabled:YES slot:2] == noErr, @"synthetic reacquisition after release");
    [contender invalidate];
    puts("PASS synthetic_registry: acquire, conflict, release, reacquire");
}

int main(void) {@autoreleasepool {
    verifyRegistryLifecycle();
    TestHotkeys *keys=[TestHotkeys new];
    __block int presses=0,releases=0;
    keys.action=^(NSUInteger slot,BOOL down){if(down)presses++;else releases++;};
    require([keys configureKey:@"F12" flags:11 enabled:YES slot:2]==noErr,@"initial registration");
    UInt32 rev=keys.slots[2].revision;presses=releases=0;
    keys.physicalDown=YES;
    for(int i=0;i<20;i++){event(keys,2,YES,rev);[keys reconcileReleases];}
    require(presses==1&&releases==0,@"long hold/repeats must emit one press");
    keys.physicalDown=NO;[keys reconcileReleases];
    require(releases==1&&!keys.slots[2].down,@"missing key-up must clear the latch");
    keys.physicalDown=YES;event(keys,2,YES,rev);
    require(presses==2,@"first new press after missing release must work");
    event(keys,2,NO,rev);event(keys,2,NO,rev);
    require(releases==2,@"duplicate release");
    require([keys configureKey:@"F11" flags:11 enabled:YES slot:2]==noErr,@"remap");
    require(event(keys,2,YES,rev)==eventNotHandledErr&&presses==2,@"stale generation event");
    rev=keys.slots[2].revision;
    require([keys configureKey:@"F11" flags:11 enabled:NO slot:2]==noErr,@"disable");
    require(event(keys,2,YES,rev)==eventNotHandledErr&&presses==2,@"disabled event");
    [keys invalidate];require(!keys.releaseTimer&&!keys.handler,@"shutdown cleanup");
    puts("PASS synthetic_callbacks: held repeat, missing release, next press, remap revision, disabled, shutdown");
    return 0;
}}
#endif
