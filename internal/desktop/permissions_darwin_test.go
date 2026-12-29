//go:build darwin && cgo

package desktop

import (
	"slices"
	"testing"
)

func TestMacPermissionRowsOnlyReportBotAccess(t *testing.T) {
	for status, capture := range []string{"unsupported", "permissionRequired", "authorized"} {
		want := []SystemPermission{
			{ID: "screenCapture", Status: capture},
			{ID: "automation", Status: "managed"},
		}
		if got := macPermissionRows(status); !slices.Equal(got, want) {
			t.Fatalf("screen status %d: got %v, want %v", status, got, want)
		}
	}
}
