//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices -framework Security
#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Security/Security.h>
#include <stdlib.h>
#include "permission_capture_darwin.h"

static char *permission_app_path(void) { return strdup(NSBundle.mainBundle.bundlePath.UTF8String); }
static char *permission_app_id(void) { return strdup((NSBundle.mainBundle.bundleIdentifier?:@"").UTF8String); }
static int screen_recording_status(void) {
 if (@available(macOS 14.0,*)) return !bot_screen_capture_denied() && CGPreflightScreenCaptureAccess()?2:1;
 return 0;
}
static int permission_development(void) {
 @autoreleasepool {
 SecCodeRef code=NULL;CFDictionaryRef info=NULL;int result=1;
 if(SecCodeCopySelf(kSecCSDefaultFlags,&code)==errSecSuccess &&
    SecCodeCopySigningInformation(code,kSecCSSigningInformation,&info)==errSecSuccess) {
   NSNumber *flags=((__bridge NSDictionary *)info)[(__bridge NSString *)kSecCodeInfoFlags];
   result=!flags || (flags.unsignedIntValue & kSecCodeSignatureAdhoc)!=0;
 }
 if(info)CFRelease(info);if(code)CFRelease(code);return result;
 }
}
static int permission_settings(const char *category) {
 NSString *url=[@"x-apple.systempreferences:com.apple.preference.security?Privacy_" stringByAppendingString:[NSString stringWithUTF8String:category]];
 return [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:url]];
}
static int permission_notification_settings(void) {
 return [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.Notifications-Settings.extension"]];
}
static void permission_reveal(void) {
 [NSWorkspace.sharedWorkspace activateFileViewerSelectingURLs:@[NSBundle.mainBundle.bundleURL]];
}
*/
import "C"

import (
	"context"
	"errors"
	"log"
	"os/exec"
	"time"
	"unsafe"

	"github.com/caelis-labs/caelis-bot/internal/taskterminal"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func systemPermissionState() SystemPermissionState {
	state := SystemPermissionState{Supported: true}
	// A code-signing query is process-invariant and may wait on Security services;
	// it does not need to occupy AppKit while Settings reads current permissions.
	state.Development = C.permission_development() != 0
	application.InvokeSync(func() {
		v := C.permission_app_path()
		defer C.free(unsafe.Pointer(v))
		state.AppPath = C.GoString(v)
	})
	state.Permissions = macPermissionRows(int(C.screen_recording_status()))
	return state
}

// DTW checks Accessibility in its own execution context. This process cannot
// report a grant for it. Terminal Apple Events are managed per target by macOS.
func macPermissionRows(screenStatus int) []SystemPermission {
	capture := "unsupported"
	switch screenStatus {
	case 1:
		capture = "permissionRequired"
	case 2:
		capture = "authorized"
	}
	return []SystemPermission{
		{ID: "screenCapture", Status: capture},
		{ID: "automation", Status: "managed"},
	}
}

func requestSystemPermission(ctx context.Context, id string) (PermissionRequestResult, error) {
	if err := ctx.Err(); err != nil {
		return PermissionRequestResult{}, err
	}
	if id != "screenCapture" {
		return PermissionRequestResult{}, errors.New("unsupported permission")
	}
	if C.screen_recording_status() == 0 {
		return PermissionRequestResult{}, taskterminal.ErrWindowUnsupported
	}
	// This is intentionally not CGRequestScreenCaptureAccess. ScreenCaptureKit
	// registers consent without capturing pixels, starting a stream or a worker.
	log.Print("System permission request: screenCapture started")
	handle := C.bot_screen_permission_request()
	defer C.bot_screen_permission_release(handle)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	result, err := waitScreenPermission(ctx, func() (int, int64) {
		var code C.long
		status := C.bot_screen_permission_poll(handle, &code)
		return int(status), int64(code)
	})
	log.Printf("System permission request: screenCapture state=%s error=%v", result.State, err)
	return result, err
}

func openSystemPermissionSettings(id string) error {
	category := map[string]string{"screenCapture": "ScreenCapture", "automation": "Automation"}[id]
	if category == "" && id != "notifications" {
		return errors.New("unsupported permission")
	}
	opened := application.InvokeSyncWithResult(func() bool {
		if id == "notifications" {
			return C.permission_notification_settings() != 0
		}
		value := C.CString(category)
		defer C.free(unsafe.Pointer(value))
		return C.permission_settings(value) != 0
	})
	if !opened {
		return errors.New("system permission settings could not open")
	}
	return nil
}

func resetSystemPermission(ctx context.Context, service string) error {
	id := application.InvokeSyncWithResult(func() string { v := C.permission_app_id(); defer C.free(unsafe.Pointer(v)); return C.GoString(v) })
	_, expectedID := applicationIdentity()
	if id != expectedID {
		return errors.New("permission reset requires the Caelis Bot application bundle")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// No shell, sudo, broad All, other bundle IDs or direct TCC database access.
	if err := exec.CommandContext(ctx, "/usr/bin/tccutil", "reset", service, id).Run(); err != nil {
		return errors.New("system permission reset failed")
	}
	return nil
}
func revealPermissionApp() error {
	application.InvokeSync(func() { C.permission_reveal() })
	return nil
}
