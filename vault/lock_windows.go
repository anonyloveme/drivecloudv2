//go:build windows

package vault

import (
	"golang.org/x/sys/windows"
	"os"
	"sort"
	"strings"
)

func lockFile(f *os.File) error {
	var ov windows.Overlapped
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov)
}
func unlockFile(f *os.File) error {
	var ov windows.Overlapped
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &ov)
}

func reparsePath(path string) (bool, error) {
	ptr, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return false, e
	}
	attrs, e := windows.GetFileAttributes(ptr)
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0, e
}
func privateDirectory(path string) error {
	token, e := windows.OpenCurrentProcessToken()
	if e != nil {
		return e
	}
	defer token.Close()
	user, e := token.GetTokenUser()
	if e != nil {
		return e
	}
	sid := user.User.Sid.String()
	if sid == "" {
		return ErrDisk
	}
	desired, e := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + sid + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if e != nil {
		return e
	}
	acl, _, e := desired.DACL()
	if e != nil || acl == nil {
		return ErrDisk
	}
	aceList := func(s string) []string {
		i := strings.Index(s, "(")
		if i < 0 {
			return nil
		}
		list := strings.Split(strings.Trim(s[i:], "()"), ")(")
		sort.Strings(list)
		return list
	}
	matches := func() bool {
		actual, e := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if e != nil {
			return false
		}
		control, _, e := actual.Control()
		if e != nil || control&windows.SE_DACL_PROTECTED == 0 {
			return false
		}
		have, want := aceList(actual.String()), aceList(desired.String())
		return len(have) == len(want) && strings.Join(have, "|") == strings.Join(want, "|")
	}
	// Don't rewrite ACLs already verified, particularly while another instance
	// holds the stage lock. A new dedicated directory gets a protected DACL.
	if matches() {
		return nil
	}
	e = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	if e != nil {
		return e
	}
	if !matches() {
		return ErrDisk
	}
	return nil
}
