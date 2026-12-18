package desktop

import (
	"crypto/rand"
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsInstanceMustAcceptActivation(t *testing.T) {
	id := "bot-test-" + rand.Text()
	requests := make(chan string, 1)
	release, stage, err := acquireInstance(id, "test-profile", nil, requests)
	if err != nil || release == nil {
		t.Fatal(stage, err)
	}
	defer release()
	if other, _, err := acquireInstance(id, "other-profile", nil, requests); other != nil || !errors.Is(err, errNoInstanceWindow) {
		t.Fatal("forwarded across profiles", err)
	}
	// Same UI thread so SendMessage can dispatch synchronously without sleeps.
	other, stage, err := acquireInstance(id, "test-profile", []string{"ignored-private-text", "--chat"}, requests)
	if other != nil || stage != "instance_notify" || err != nil {
		t.Fatal(stage, err)
	}
	if other, _, err = acquireInstance(id, "test-profile", nil, requests); other != nil || !errors.Is(err, errNoInstanceAck) {
		t.Fatal("no room to accept activation", err)
	}
	if action := <-requests; action != "--chat" {
		t.Fatal(action)
	}
}

func TestWindowsInstanceLockFailureDoesNotActivate(t *testing.T) {
	id := "bot-test-" + rand.Text()
	name := windows.StringToUTF16Ptr("wails-app-" + id + "-sim")
	// An event sharing the name causes ERROR_INVALID_HANDLE, not a duplicate.
	handle, err := windows.CreateEvent(nil, 0, 0, name)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	if release, stage, err := acquireInstance(id, "test-profile", nil, nil); release != nil || stage != "instance_lock" || !errors.Is(err, windows.ERROR_INVALID_HANDLE) {
		t.Fatal(stage, err)
	}
}

func TestWindowsInstanceMissingReceiverIsNotSuccess(t *testing.T) {
	id := "bot-test-" + rand.Text()
	handle, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr("wails-app-"+id+"-sim"))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	if release, stage, err := acquireInstance(id, "test-profile", nil, nil); release != nil || stage != "instance_notify" || !errors.Is(err, errNoInstanceWindow) {
		t.Fatal(stage, err)
	}
}
