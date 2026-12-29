//go:build (!darwin || !cgo) && !windows

package desktop

import (
	"context"
)

func systemPermissionState() SystemPermissionState {
	return SystemPermissionState{Permissions: []SystemPermission{}}
}
func requestSystemPermission(context.Context, string) (PermissionRequestResult, error) {
	return PermissionRequestResult{}, errPermissionUnsupported
}
func openSystemPermissionSettings(string) error           { return errPermissionUnsupported }
func resetSystemPermission(context.Context, string) error { return errPermissionUnsupported }
func revealPermissionApp() error                          { return errPermissionUnsupported }
