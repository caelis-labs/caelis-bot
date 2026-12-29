//go:build darwin && cgo

package desktop

import (
	"reflect"
	"slices"
	"testing"
)

func TestMacPermissionRowsOnlyReportBotAccess(t *testing.T) {
	for status, capture := range []string{"unsupported", "permissionRequired", "authorized"} {
		want := []SystemPermission{
			{ID: "screenCapture", Status: capture},
		}
		if got := macPermissionRows(status); !slices.Equal(got, want) {
			t.Fatalf("screen status %d: got %v, want %v", status, got, want)
		}
	}
}

func TestWorkerDetailsExposeTaskActionsWithoutExternalTerminal(t *testing.T) {
	methods := reflect.TypeFor[rendererMethods]()
	for _, name := range []string{"WorkerTerminalAvailable", "WorkerTerminalChoices", "OpenWorkerTerminal", "OpenTaskTerminal"} {
		if _, ok := methods.MethodByName(name); ok {
			t.Fatalf("retired method %s exposed", name)
		}
	}
	for _, name := range []string{"OpenWorkerTask", "ToggleWorkerTask"} {
		if _, ok := methods.MethodByName(name); !ok {
			t.Fatalf("missing worker operation %s", name)
		}
	}
}
