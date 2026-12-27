//go:build windows

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"
)

var bad = errors.New("signer refused operation")

const keyName = "seed.dpapi"
const namespace = "DriveCloudV2-Stable-Release-Signer-v1"
const scope = "DriveCloud Release Signer v1|drivecloud-v2|anonyloveme/drivecloudv2|stable"

type vault struct {
	path       string
	dirhandles []windows.Handle
	lock       windows.Handle
	sa         *windows.SecurityAttributes
	sid        *windows.SID
}

func localPath(p string) bool {
	v := filepath.VolumeName(p)
	return len(v) == 2 && v[1] == ':' && filepath.IsAbs(p) && filepath.Clean(p) == p && !strings.Contains(p[2:], ":")
}

// Require a direct drive-letter binding to a local, fixed NTFS volume, not
// merely a DOS path. Mapped drives, SUBST aliases, removable media and network
// redirected profiles are not appropriate homes for private release keys.
func directLocalDevice(device string) bool {
	const prefix = `\Device\HarddiskVolume`
	if len(device) <= len(prefix) || !strings.EqualFold(device[:len(prefix)], prefix) {
		return false
	}
	for _, c := range device[len(prefix):] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func fixedNTFSMedia(driveType uint32, device, filesystem string, flags uint32) bool {
	const required = windows.FILE_PERSISTENT_ACLS | windows.FILE_SUPPORTS_HARD_LINKS | windows.FILE_SUPPORTS_REPARSE_POINTS
	return driveType == windows.DRIVE_FIXED && directLocalDevice(device) &&
		strings.EqualFold(filesystem, "NTFS") && flags&required == required &&
		flags&windows.FILE_READ_ONLY_VOLUME == 0
}

func vaultDrive(base string) (string, uint32, error) {
	if !localPath(base) {
		return "", 0, bad
	}
	letter := filepath.VolumeName(base)
	root, e := windows.UTF16PtrFromString(letter + `\`)
	if e != nil {
		return "", 0, bad
	}
	driveType := windows.GetDriveType(root)
	if driveType != windows.DRIVE_FIXED {
		return "", 0, bad // Don't inspect/open a remote mapped volume.
	}
	dosName, e := windows.UTF16PtrFromString(letter)
	if e != nil {
		return "", 0, bad
	}
	var targets [4096]uint16
	n, e := windows.QueryDosDevice(dosName, &targets[0], uint32(len(targets)))
	if e != nil || n == 0 || n >= uint32(len(targets)) {
		return "", 0, bad
	}
	// QueryDosDevice returns a MULTI_SZ; the first string is the current mapping.
	device := windows.UTF16ToString(targets[:n])
	if !directLocalDevice(device) {
		return "", 0, bad
	}
	return device, driveType, nil
}

func checkVaultRoot(h windows.Handle, device string, driveType uint32) error {
	// Validate the actual opened root handle, not just drive-letter metadata.
	// VOLUME_NAME_NT = 0x2, FILE_NAME_NORMALIZED = 0.
	var path [4096]uint16
	n, e := windows.GetFinalPathNameByHandle(h, &path[0], uint32(len(path)), 0x2)
	if e != nil || n == 0 || n >= uint32(len(path)) ||
		!strings.EqualFold(strings.TrimSuffix(windows.UTF16ToString(path[:n]), `\`), device) {
		return bad
	}
	var filesystem [64]uint16
	var flags uint32
	if windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, &filesystem[0], uint32(len(filesystem))) != nil ||
		!fixedNTFSMedia(driveType, device, windows.UTF16ToString(filesystem[:]), flags) {
		return bad
	}
	return nil
}
func inspect(h windows.Handle, dir bool, own *windows.SID) error {
	var i windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &i) != nil || i.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || ((i.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir) || (!dir && i.NumberOfLinks != 1) {
		return bad
	}
	if own == nil {
		return nil
	}
	sd, e := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return bad
	}
	owner, _, e := sd.Owner()
	if e != nil || owner == nil || !owner.Equals(own) {
		return bad
	}
	ctrl, _, e := sd.Control()
	if e != nil || ctrl&windows.SE_DACL_PROTECTED == 0 {
		return bad
	}
	acl, _, e := sd.DACL()
	if e != nil || acl == nil || acl.AceCount != 1 {
		return bad
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if windows.GetAce(acl, 0, &ace) != nil || ace == nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != 0 || ace.Mask != 0x1f01ff || !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(own) {
		return bad
	}
	return nil
}
func dirhandle(p string, own *windows.SID) (windows.Handle, error) {
	path, e := windows.UTF16PtrFromString(p)
	if e != nil {
		return 0, bad
	}
	var access uint32 = windows.FILE_READ_ATTRIBUTES
	if own != nil {
		access |= windows.READ_CONTROL
	}
	h, e := windows.CreateFile(path, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return 0, e
	}
	if e = inspect(h, true, own); e != nil {
		windows.CloseHandle(h)
		return 0, e
	}
	return h, nil
}
func (v *vault) close() {
	if v.lock != 0 {
		windows.CloseHandle(v.lock)
	}
	for j := len(v.dirhandles) - 1; j >= 0; j-- {
		windows.CloseHandle(v.dirhandles[j])
	}
}
func openVault(base string, init bool) (v *vault, err error) {
	device, driveType, e := vaultDrive(base)
	if e != nil {
		return nil, e
	}
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return nil, bad
	}
	sid := user.User.Sid
	sd, e := windows.SecurityDescriptorFromString("O:" + sid.String() + "D:P(A;;FA;;;" + sid.String() + ")")
	if e != nil {
		return nil, bad
	}
	sa := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	w := &vault{path: filepath.Join(base, namespace), sa: sa, sid: sid}
	defer func() {
		if err != nil {
			w.close()
		}
	}()
	// Hold ancestors without FILE_SHARE_DELETE against pathname replacement.
	parents := []string{base}
	for p := base; filepath.Dir(p) != p; {
		p = filepath.Dir(p)
		parents = append(parents, p)
	}
	for j := len(parents) - 1; j >= 0; j-- {
		h, e := dirhandle(parents[j], nil)
		if e != nil {
			return nil, e
		}
		w.dirhandles = append(w.dirhandles, h)
		// The first ancestor is the real drive root. All subsequent
		// ancestors are opened with OPEN_REPARSE_POINT and held no-delete.
		if j == len(parents)-1 {
			if e := checkVaultRoot(h, device, driveType); e != nil {
				return nil, e
			}
		}
	}
	if init {
		p, _ := windows.UTF16PtrFromString(w.path)
		if e = windows.CreateDirectory(p, sa); e != nil {
			return nil, e
		}
	}
	h, e := dirhandle(w.path, sid)
	if e != nil {
		return nil, e
	}
	w.dirhandles = append(w.dirhandles, h)
	disp := uint32(windows.OPEN_EXISTING)
	if init {
		disp = windows.CREATE_NEW
	}
	p, _ := windows.UTF16PtrFromString(filepath.Join(w.path, "signer.lock"))
	h, e = windows.CreateFile(p, windows.GENERIC_READ|windows.READ_CONTROL, 0, sa, disp, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	w.lock = h
	if e = inspect(h, false, sid); e != nil {
		return nil, e
	}
	return w, nil
}
func (v *vault) file(name string, write bool) (*os.File, error) {
	if filepath.Base(name) != name || strings.ContainsAny(name, ":/\\") {
		return nil, bad
	}
	p, e := windows.UTF16PtrFromString(filepath.Join(v.path, name))
	if e != nil {
		return nil, bad
	}
	acc := uint32(windows.GENERIC_READ | windows.READ_CONTROL)
	disp := uint32(windows.OPEN_EXISTING)
	if write {
		acc |= windows.GENERIC_WRITE
		disp = windows.CREATE_NEW
	}
	h, e := windows.CreateFile(p, acc, windows.FILE_SHARE_READ, v.sa, disp, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	if e = inspect(h, false, v.sid); e != nil {
		windows.CloseHandle(h)
		return nil, e
	}
	return os.NewFile(uintptr(h), name), nil
}
func (v *vault) get(name string, limit int64) ([]byte, error) {
	f, e := v.file(name, false)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || len(b) == 0 || int64(len(b)) > limit {
		return nil, bad
	}
	return b, nil
}
func (v *vault) put(name string, b []byte) error {
	f, e := v.file(name, true)
	if e != nil {
		return e
	}
	n, e := f.Write(b)
	if e == nil && n == len(b) {
		e = f.Sync()
	} else if e == nil {
		e = io.ErrShortWrite
	}
	ee := f.Close()
	if e != nil || ee != nil {
		return bad
	}
	return nil
}
func blob(b []byte) *windows.DataBlob { return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]} }
func dpapi(in []byte, protect bool) ([]byte, error) {
	if len(in) == 0 || len(in) > 16384 {
		return nil, bad
	}
	entropy := []byte(scope)
	var result windows.DataBlob
	var e error
	if protect {
		e = windows.CryptProtectData(blob(in), nil, blob(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &result)
	} else {
		e = windows.CryptUnprotectData(blob(in), nil, blob(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &result)
	}
	runtime.KeepAlive(in)
	runtime.KeepAlive(entropy)
	if e != nil {
		return nil, bad
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(result.Data)))
	if result.Size == 0 || result.Size > 16384 {
		return nil, bad
	}
	out := unsafe.Slice(result.Data, int(result.Size))
	defer clear(out)
	return append([]byte(nil), out...), nil
}
func (v *vault) enroll() error {
	seed := make([]byte, ed25519.SeedSize)
	defer clear(seed)
	if _, e := rand.Read(seed); e != nil {
		return bad
	}
	box, e := dpapi(seed, true)
	if e != nil {
		return bad
	}
	return v.put(keyName, box)
}
func (v *vault) key() (ed25519.PrivateKey, error) {
	b, e := v.get(keyName, 16384)
	if e != nil {
		return nil, bad
	}
	seed, e := dpapi(b, false)
	defer clear(seed)
	if e != nil || len(seed) != ed25519.SeedSize {
		return nil, bad
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
