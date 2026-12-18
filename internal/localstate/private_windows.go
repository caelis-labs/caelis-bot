package localstate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func EnsurePrivateDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return ProtectDirectory(path)
}

// Open the final object itself, never a reparse target. Protect/check through
// that handle so replacing the path cannot redirect the security operation.
func privateHandle(path string, write bool) (windows.Handle, *windows.Tokenuser, error) {
	if !filepath.IsAbs(path) {
		return 0, nil, errors.New("private path must be absolute")
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, nil, err
	}
	token := windows.GetCurrentProcessToken()
	elevated := write && token.IsElevated()
	access := uint32(windows.READ_CONTROL | windows.FILE_READ_ATTRIBUTES)
	if write {
		access |= windows.WRITE_DAC
	}
	if elevated {
		access |= windows.WRITE_OWNER
	}
	h, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return 0, nil, err
	}
	fail := func(err error) (windows.Handle, *windows.Tokenuser, error) {
		windows.CloseHandle(h)
		return 0, nil, err
	}
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return fail(err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.NumberOfLinks > 1 {
		return fail(errors.New("private path is redirected or multiply linked"))
	}
	user, err := token.GetTokenUser()
	if err != nil {
		return fail(err)
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fail(err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return fail(errors.New("private path owner mismatch"))
	}
	if !owner.Equals(user.User.Sid) {
		// Elevated Windows processes can create objects owned by the token's
		// default Administrators group rather than TokenUser. Only protection
		// may normalize that exact default owner, through this checked handle.
		// Read-only attestation still requires the individual user's SID.
		var buffer [256]byte // TOKEN_OWNER pointer and its SID (at most 68 bytes).
		var size uint32
		if !elevated || windows.GetTokenInformation(token, windows.TokenOwner, &buffer[0], uint32(len(buffer)), &size) != nil ||
			!claimablePrivateOwner(owner, *(**windows.SID)(unsafe.Pointer(&buffer[0]))) {
			return fail(errors.New("private path owner mismatch"))
		}
		if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, user.User.Sid, nil, nil, nil); err != nil {
			return fail(err)
		}
	}
	return h, user, nil
}

func claimablePrivateOwner(owner, defaultOwner *windows.SID) bool {
	return owner != nil && defaultOwner != nil && owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) && owner.Equals(defaultOwner)
}

func protectPath(path string, directory bool) error {
	return ensureProtection(path, directory, applyProtection)
}
func ensureProtection(path string, directory bool, apply func(string, bool) error) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if directory != info.IsDir() || (!directory && !info.Mode().IsRegular()) {
		return errors.New("invalid private object type")
	}
	// Re-attest through a fresh read-only handle on every call. Do not cache
	// path names or request WRITE_DAC on an already protected object.
	if checkPrivate(path, directory) == nil {
		return nil
	}
	return apply(path, directory)
}

func applyProtection(path string, directory bool) error {
	h, user, err := privateHandle(path, true)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	inheritance := ""
	if directory {
		inheritance = "OICI"
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;" + inheritance + ";FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return err
	}
	// Filesystems without persistent ACLs cannot host private Bot state.
	return checkPrivate(path, directory)
}

func ProtectDirectory(path string) error  { return protectPath(path, true) }
func ProtectFile(path string) error       { return protectPath(path, false) }
func ProtectOpenFile(file *os.File) error { return ProtectFile(file.Name()) }

// CheckPrivate requires an owned protected DACL with exactly one effective
// full-control grant to the current user. Report Win32 failures separately
// from an ACL that was read successfully and failed this check.
func CheckPrivate(path string) error { return checkPrivate(path, false) }

func IsPrivate(path string) bool { return CheckPrivate(path) == nil }

// IsPrivateDirectory also requires the inheritance established by ProtectDirectory.
func IsPrivateDirectory(path string) bool { return checkPrivate(path, true) == nil }

func checkPrivate(path string, directory bool) error {
	h, user, err := privateHandle(path, false)
	if err != nil {
		return fmt.Errorf("open owned private object: %w", err)
	}
	defer windows.CloseHandle(h)
	if directory {
		var info windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(h, &info); err != nil {
			return fmt.Errorf("read private directory attributes: %w", err)
		}
		if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
			return errors.New("private object is not a directory")
		}
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read private DACL: %w", err)
	}
	control, _, err := sd.Control()
	if err != nil {
		return fmt.Errorf("read private DACL control: %w", err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		return errors.New("DACL is not protected from inheritance")
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read private DACL entries: %w", err)
	}
	if acl == nil || acl.AceCount != 1 {
		return errors.New("expected a single private DACL entry")
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(acl, 0, &ace); err != nil {
		return fmt.Errorf("read private DACL entry: %w", err)
	}
	if ace == nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
		ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 || ace.Mask != 0x1f01ff ||
		!(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid) {
		return errors.New("expected effective full control for the current user")
	}
	if directory && ace.Header.AceFlags != windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE {
		return errors.New("private directory grant must inherit to files and subdirectories")
	}
	return nil
}

func HasPrivateMode(path string, _ os.FileInfo, _ os.FileMode) bool { return IsPrivate(path) }
func RestrictedAccess(path string, _ os.FileInfo) bool              { return IsPrivate(path) }
