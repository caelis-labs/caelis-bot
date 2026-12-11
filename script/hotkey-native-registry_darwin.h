#import "../internal/desktop/hotkey_darwin.h"

// Process-local registration handles for the production callback and slot tests.
typedef struct {
    UInt32 code;
    UInt32 modifiers;
    BOOL active;
} FixtureRegistration;
static FixtureRegistration fixtureRegistrations[8];
static char fixtureTarget, fixtureHandler;

static EventTargetRef fixtureEventTarget(void) {
    return (EventTargetRef)&fixtureTarget;
}

static OSStatus fixtureInstallHandler(EventTargetRef target, EventHandlerUPP callback,
                                      ItemCount count, const EventTypeSpec *types,
                                      void *context, EventHandlerRef *handler) {
    *handler = (EventHandlerRef)&fixtureHandler;
    return noErr;
}

static OSStatus fixtureRemoveHandler(EventHandlerRef handler) {
    return handler == (EventHandlerRef)&fixtureHandler ? noErr : paramErr;
}

static OSStatus fixtureSymbolicHotkeys(CFArrayRef *hotkeys) {
    *hotkeys = NULL;
    return noErr;
}

static OSStatus fixtureRegisterHotkey(UInt32 code, UInt32 modifiers, EventHotKeyID id,
                                     EventTargetRef target, OptionBits options, EventHotKeyRef *ref) {
    FixtureRegistration *available = NULL;
    for (NSUInteger i = 0; i < sizeof(fixtureRegistrations)/sizeof(fixtureRegistrations[0]); i++) {
        if (fixtureRegistrations[i].active) {
            if (fixtureRegistrations[i].code == code && fixtureRegistrations[i].modifiers == modifiers) {
                return eventHotKeyExistsErr;
            }
        } else if (!available) {
            available = &fixtureRegistrations[i];
        }
    }
    if (!available) return memFullErr;
    *available = (FixtureRegistration){code, modifiers, YES};
    *ref = (EventHotKeyRef)available;
    return noErr;
}

static OSStatus fixtureUnregisterHotkey(EventHotKeyRef ref) {
    for (NSUInteger i = 0; i < sizeof(fixtureRegistrations)/sizeof(fixtureRegistrations[0]); i++) {
        if (ref != (EventHotKeyRef)&fixtureRegistrations[i] || !fixtureRegistrations[i].active) continue;
        fixtureRegistrations[i].active = NO;
        return noErr;
    }
    return paramErr;
}

static bool fixtureKeyDown(CGEventSourceStateID state, CGKeyCode code) {
    return false;
}

#define GetApplicationEventTarget fixtureEventTarget
#define InstallEventHandler fixtureInstallHandler
#define RemoveEventHandler fixtureRemoveHandler
#define CopySymbolicHotKeys fixtureSymbolicHotkeys
#define RegisterEventHotKey fixtureRegisterHotkey
#define UnregisterEventHotKey fixtureUnregisterHotkey
#define CGEventSourceKeyState fixtureKeyDown
