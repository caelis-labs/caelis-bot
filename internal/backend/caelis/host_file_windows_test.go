package caelis

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func protectHostFixture(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;FA;;;SY)(A;;FA;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, user.User.Sid, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsHostCredentialACLContract(t *testing.T) {
	file := filepath.Join(t.TempDir(), "auth.token")
	if err := os.WriteFile(file, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	protectHostFixture(t, file)
	if body, err := readHostFile(file, 64); err != nil || string(body) != "synthetic" {
		t.Fatal("Core-owned ACL not accepted", err)
	}
	if _, err := readHostFile(file, 2); err == nil {
		t.Fatal("unbounded read")
	}
	alias := filepath.Join(filepath.Dir(file), "alias")
	if err := os.Link(file, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := readHostFile(file, 64); err == nil {
		t.Fatal("multiply linked token accepted")
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	// A read grant to Everyone must be rejected even when the owner and the
	// existing Core grants are unchanged. This requires no symlink privilege.
	user, _ := windows.GetCurrentProcessToken().GetTokenUser()
	sd, _ := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;WD)")
	acl, _, _ := sd.DACL()
	if err := windows.SetNamedSecurityInfo(file, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := readHostFile(file, 64); err == nil {
		t.Fatal("public token accepted")
	}
}

func TestWindowsHostDiscoveryWaitsForPublisher(t *testing.T) {
	path := filepath.Join(t.TempDir(), "discovery.json")
	if _, err := readDiscoveryFile(path, 64); !os.IsNotExist(err) {
		t.Fatal("missing Host looked ready", err)
	}
	if _, err := os.Stat(path + ".lock"); !os.IsNotExist(err) {
		t.Fatal("cold read created a lock", err)
	}
	next := path + ".staged"
	for name, contents := range map[string]string{path: "first", next: "second"} {
		if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		protectHostFixture(t, name)
	}
	if data, err := readDiscoveryFile(path, 64); err != nil || string(data) != "first" {
		t.Fatal("legacy reader", err)
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	h := windows.Handle(lock.Fd())
	var off windows.Overlapped
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &off); err != nil {
		t.Fatal(err)
	}
	type result struct {
		body []byte
		err  error
	}
	done := make(chan result, 1)
	go func() { data, err := readDiscoveryFile(path, 64); done <- result{data, err} }()
	select {
	case r := <-done:
		t.Fatalf("observed a Host during publication: %v", r.err)
	case <-time.After(35 * time.Millisecond):
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal("poll prevented publication", err)
	}
	if err := windows.UnlockFileEx(h, 0, 1, 0, &off); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.err != nil || string(r.body) != "second" {
		t.Fatal("replacement unreadable", r.err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal("discovery read blocked removal", err)
	}
}
