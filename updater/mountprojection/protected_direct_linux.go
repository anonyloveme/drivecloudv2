//go:build linux

package mountprojection

import (
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Read the exact recovery capability in each independently retained root.
// O_PATH and fstat classify the final object BEFORE any data-open; only the
// same still-held regular descriptor is reopened via genuine procfs. Never
// open a malformed device/FIFO/socket or follow a caller symlink. The legacy
// stock reader is untouched semantically.
func protectedDirectLimit(root int, path string, max int64) ([]byte, error) {
	if root < 0 || max < 1 || max > 512<<10 || !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return nil, hold
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	type pinnedDir struct {
		fd   int
		pin  unix.Stat_t
		name string
	}
	var held []pinnedDir
	defer func() {
		for i := len(held) - 1; i >= 0; i-- {
			unix.Close(held[i].fd)
		}
	}()
	d, e := unix.Dup(root)
	if e != nil {
		return nil, hold
	}
	var a unix.Stat_t
	held = append(held, pinnedDir{fd: d})
	dirOK := func(s unix.Stat_t) bool {
		return s.Mode&unix.S_IFMT == unix.S_IFDIR && s.Uid == 0 && s.Gid == 0 && s.Mode&0022 == 0
	}
	if unix.Fstat(d, &a) != nil || !dirOK(a) {
		return nil, hold
	}
	held[0].pin = a
	for _, part := range parts[:len(parts)-1] {
		nd, e := safeAt(d, part, dirs|unix.O_NOFOLLOW)
		if e != nil {
			return nil, e
		}
		held = append(held, pinnedDir{fd: nd, name: part})
		if unix.Fstat(nd, &a) != nil || !dirOK(a) {
			return nil, hold
		}
		held[len(held)-1].pin = a
		d = nd
	}
	name := parts[len(parts)-1]
	fd, e := safeAt(d, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC)
	if e != nil {
		return nil, e
	}
	defer unix.Close(fd)
	var initial, z, now unix.Stat_t
	same := func(a, b unix.Stat_t) bool {
		return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid && a.Nlink == b.Nlink && a.Size == b.Size && a.Ctim == b.Ctim && a.Mtim == b.Mtim
	}
	if unix.Fstat(fd, &initial) != nil || initial.Mode != unix.S_IFREG|0400 || initial.Uid != 0 || initial.Gid != 0 || initial.Nlink != 1 ||
		initial.Size < 1 || initial.Size > max || unix.Fstatat(d, name, &z, unix.AT_SYMLINK_NOFOLLOW) != nil || !same(initial, z) {
		return nil, hold
	}
	proc, e := unix.Open("/proc/self/fd", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, hold
	}
	defer unix.Close(proc)
	var fs unix.Statfs_t
	if unix.Fstatfs(proc, &fs) != nil || fs.Type != unix.PROC_SUPER_MAGIC {
		return nil, hold
	}
	data, e := unix.Openat(proc, strconv.Itoa(fd), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, hold
	}
	f := os.NewFile(uintptr(data), "pinned recovery capability")
	defer f.Close()
	if unix.Fstat(data, &z) != nil || !same(initial, z) {
		return nil, hold
	}
	b, e := io.ReadAll(io.LimitReader(f, initial.Size+1))
	if e != nil || int64(len(b)) != initial.Size || unix.Fstat(data, &z) != nil || unix.Fstat(fd, &now) != nil ||
		!same(initial, z) || !same(initial, now) || unix.Fstatat(d, name, &z, unix.AT_SYMLINK_NOFOLLOW) != nil || !same(initial, z) {
		return nil, hold
	}
	// Every retained parent must still be the exact path under the preceding
	// retained descriptor; root view identity is also rechecked by stock caller.
	for i, v := range held {
		if unix.Fstat(v.fd, &z) != nil || !dirOK(z) || z.Dev != v.pin.Dev || z.Ino != v.pin.Ino || z.Mode != v.pin.Mode {
			return nil, hold
		}
		if i > 0 && (unix.Fstatat(held[i-1].fd, v.name, &now, unix.AT_SYMLINK_NOFOLLOW) != nil || !dirOK(now) || now.Dev != z.Dev || now.Ino != z.Ino || now.Mode != z.Mode) {
			return nil, hold
		}
	}
	return b, nil
}
