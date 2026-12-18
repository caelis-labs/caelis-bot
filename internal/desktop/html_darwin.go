//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
#include <stdlib.h>
#include <string.h>

static char *default_browser_path(void) {
 @autoreleasepool {
   NSURL *url = [NSURL URLWithString:@"https://example.invalid/"];
   NSURL *app = [NSWorkspace.sharedWorkspace URLForApplicationToOpenURL:url];
   return app.isFileURL ? strdup(app.fileSystemRepresentation) : NULL;
 }
}
*/
import "C"

import (
	"os/exec"
	"unsafe"
)

func macOpenHTMLFile(path string) error {
	// Query Launch Services without navigating. A bare open could start a text editor.
	app := C.default_browser_path()
	if app == nil {
		return errLocalChatFile
	}
	defer C.free(unsafe.Pointer(app))
	return exec.Command("/usr/bin/open", "-a", C.GoString(app), path).Run()
}
