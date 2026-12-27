//go:build linux

package authevidence

import (
	"errors"
	"golang.org/x/sys/unix"
	"path/filepath"
)

var Err = errors.New("auth_source_identity_unverified")
var suffixes = [4]string{"", "-wal", "-shm", "-journal"}

func fileID(s *unix.Stat_t) FileID { return FileID{uint64(s.Dev), s.Ino} }
func stamp(s *unix.Stat_t) DirectoryStamp {
	return DirectoryStamp{int64(s.Ctim.Sec), int64(s.Ctim.Nsec), int64(s.Mtim.Sec), int64(s.Mtim.Nsec)}
}
func owned(s *unix.Stat_t, uid uint32) bool { return s.Uid == 0 || s.Uid == uid }
func validDir(s *unix.Stat_t, uid uint32) bool {
	return s.Mode&unix.S_IFMT == unix.S_IFDIR && s.Mode&0022 == 0 && owned(s, uid) && fileID(s).valid() && stamp(s).valid()
}
func sameDir(a, b *unix.Stat_t, uid uint32) bool {
	return validDir(a, uid) && validDir(b, uid) && fileID(a) == fileID(b) && stamp(a) == stamp(b)
}
func validFile(s *unix.Stat_t, device uint64, uid uint32) bool {
	return s.Mode&unix.S_IFMT == unix.S_IFREG && s.Mode&(unix.S_ISUID|unix.S_ISGID|unix.S_ISVTX|0002) == 0 && owned(s, uid) && s.Nlink == 1 && fileID(s).valid() && uint64(s.Dev) == device
}

// Capture uses only metadata. The caller must independently establish the
// actual authorized runtime/DB mount (or the sealed stopped generation), then
// compare every pinned ID to this result. In production only root or the
// application UID may own the protected directory or SQLite files.
func Capture(dir, name string, stopped bool) (Source, error) {
	return capture(dir, name, stopped, 65532)
}

func capture(dir, name string, stopped bool, owner uint32) (Source, error) {
	fail := func() (Source, error) { return Source{}, Err }
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == filepath.Dir(dir) || !namePattern.MatchString(name) {
		return fail()
	}
	fd, e := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if e != nil {
		return fail()
	}
	defer unix.Close(fd)
	var before, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || unix.Fstatat(unix.AT_FDCWD, dir, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameDir(&before, &named, owner) {
		return fail()
	}
	s := Source{Dir: dir, Name: name, Directory: fileID(&before), DirectoryStamp: stamp(&before), Stopped: stopped}
	// Open relative to the exact directory handle. O_PATH obtains metadata only;
	// O_NOFOLLOW and Fstat reject symlink/hardlinked/nonregular files.
	for i, suffix := range suffixes {
		n := name + suffix
		f, e := unix.Openat(fd, n, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if e != nil {
			var a unix.Stat_t
			if i > 0 && errors.Is(e, unix.ENOENT) && errors.Is(unix.Fstatat(fd, n, &a, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT) {
				continue
			}
			return fail()
		}
		var a, b unix.Stat_t
		ok := unix.Fstat(f, &a) == nil && unix.Fstatat(fd, n, &b, unix.AT_SYMLINK_NOFOLLOW) == nil && validFile(&a, s.Directory.Dev, owner) && validFile(&b, s.Directory.Dev, owner) && fileID(&a) == fileID(&b)
		unix.Close(f)
		if !ok {
			return fail()
		}
		s.Files[i] = fileID(&a)
	}
	var after, again unix.Stat_t
	if unix.Fstat(fd, &after) != nil || unix.Fstatat(unix.AT_FDCWD, dir, &again, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameDir(&before, &after, owner) || !sameDir(&before, &again, owner) || !s.Valid() {
		return fail()
	}
	return s, nil
}
