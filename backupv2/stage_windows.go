//go:build windows

package backupv2

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func holdRealDirectory(path string) (func(), error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, ErrDisk
	}
	h, e := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, ErrDisk
	}
	var info windows.ByHandleFileInformation
	if e = windows.GetFileInformationByHandle(h, &info); e != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		_ = windows.CloseHandle(h)
		return nil, ErrDisk
	}
	return func() { _ = windows.CloseHandle(h) }, nil
}
func holdRealParent(path string) (func(), error) {
	var releases []func()
	release := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}
	// Hold all parent directories without FILE_SHARE_DELETE so a junction/
	// rename cannot replace a verified staging path during SQLite path access.
	var paths []string
	for p := path; ; p = filepath.Dir(p) {
		paths = append(paths, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	for i := len(paths) - 1; i >= 0; i-- {
		r, e := holdRealDirectory(paths[i])
		if e != nil {
			release()
			return nil, e
		}
		releases = append(releases, r)
	}
	return release, nil
}
func createPrivateDirectory(path string) error {
	token, e := windows.OpenCurrentProcessToken()
	if e != nil {
		return ErrDisk
	}
	defer token.Close()
	user, e := token.GetTokenUser()
	if e != nil {
		return ErrDisk
	}
	sid := user.User.Sid.String()
	if sid == "" {
		return ErrDisk
	}
	desired, e := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + sid + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if e != nil {
		return ErrDisk
	}
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return ErrDisk
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: desired}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if e = windows.CreateDirectory(p, &sa); e != nil {
		return ErrDisk
	}
	// Verify the private inherited-files DACL before any sensitive content.
	if e = verifyPrivateDirectory(path); e != nil {
		_ = os.Remove(path)
		return e
	}
	return nil
}
func verifyPrivateDirectory(path string) error {
	token, e := windows.OpenCurrentProcessToken()
	if e != nil {
		return ErrDisk
	}
	defer token.Close()
	user, e := token.GetTokenUser()
	if e != nil {
		return ErrDisk
	}
	sid := user.User.Sid.String()
	if sid == "" {
		return ErrDisk
	}
	desired, e := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + sid + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if e != nil {
		return ErrDisk
	}
	actual, e := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if e != nil {

		return ErrDisk
	}
	control, _, e := actual.Control()
	ace := func(s string) string {
		i := strings.Index(s, "(")
		if i < 0 {
			return ""
		}
		l := strings.Split(strings.Trim(s[i:], "()"), ")(")
		sort.Strings(l)
		return strings.Join(l, "|")
	}
	if e != nil || control&windows.SE_DACL_PROTECTED == 0 || ace(desired.String()) == "" || ace(actual.String()) != ace(desired.String()) {

		return ErrDisk
	}
	return nil
}

func isReparse(path string) bool {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return true
	}
	attrs, e := windows.GetFileAttributes(p)
	return e != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
func lockCatalog(f *os.File) error {
	if f == nil {
		return ErrDisk
	}
	var o windows.Overlapped
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &o)
}
func unlockCatalog(f *os.File) error {
	if f == nil {
		return ErrDisk
	}
	var o windows.Overlapped
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &o)
}

func freeAvailable(path string) (uint64, error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return 0, ErrDisk
	}
	var n uint64
	if e = windows.GetDiskFreeSpaceEx(p, &n, nil, nil); e != nil {
		return 0, ErrDisk
	}
	return n, nil
}

func singleLinkRegular(path string) bool {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return false
	}
	h, e := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(h, &info) == nil && info.NumberOfLinks == 1 && info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) == 0
}
