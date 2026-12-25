package vault

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const stageSignature = "drivecloud-base64-vault-stage-v1\n"

var stagePattern = regexp.MustCompile("^vault-stage-[0-9]+$")

// The configured staging directory must be a direct, real directory below its
// existing temp root. Reject symlink/junction/reparse traversal at every ancestor.
func prepareStageDirectory(dir string) (string, error) {
	abs, e := filepath.Abs(dir)
	if e != nil {
		return "", ErrDisk
	}
	abs = filepath.Clean(abs)
	parent := filepath.Dir(abs)
	if parent == abs {
		return "", ErrDisk
	}
	check := func(p string) error {
		info, e := os.Lstat(p)
		if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return ErrDisk
		}
		reparse, e := reparsePath(p)
		if e != nil || reparse {
			return ErrDisk
		}
		return nil
	}
	for current := parent; ; current = filepath.Dir(current) {
		if e := check(current); e != nil {
			return "", e
		}
		if filepath.Dir(current) == current {
			break
		}
	}
	if e := os.Mkdir(abs, 0700); e != nil {
		if !os.IsExist(e) {
			return "", ErrDisk
		}
		if e := check(abs); e != nil {
			return "", ErrDisk
		}
		entries, e := os.ReadDir(abs)
		if e != nil {
			return "", ErrDisk
		}
		if len(entries) > 0 {
			found := false
			for _, entry := range entries {
				if entry.Name() == "vault-stage.lock" && !entry.IsDir() {
					found = true
					break
				}
			}
			if !found {
				return "", ErrDisk
			}
		}
	}
	if e := check(abs); e != nil {
		return "", e
	}
	resolved, e := filepath.EvalSymlinks(abs)
	if e != nil || !strings.EqualFold(filepath.Clean(resolved), abs) {
		return "", ErrDisk
	}
	if e = privateDirectory(abs); e != nil {
		return "", ErrDisk
	}
	return abs, nil
}
func acquireStageLock(dir string) (*os.File, error) {
	if info, e := os.Lstat(dir); e != nil || !info.IsDir() {
		return nil, ErrDisk
	}
	path := filepath.Join(dir, "vault-stage.lock")
	if info, e := os.Lstat(path); e == nil {
		reparse, e := reparsePath(path)
		if e != nil || reparse || !info.Mode().IsRegular() {
			return nil, ErrDisk
		}
	} else if !os.IsNotExist(e) {
		return nil, ErrDisk
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, ErrDisk
	}
	if e = lockFile(f); e != nil {
		_ = f.Close()
		return nil, ErrBusy
	}
	fail := func() (*os.File, error) { _ = unlockFile(f); _ = f.Close(); return nil, ErrDisk }
	bytes, e := io.ReadAll(io.LimitReader(f, 256))
	if e != nil {
		return fail()
	}
	if len(bytes) == 0 {
		if _, e = f.WriteAt([]byte(stageSignature), 0); e != nil {
			return fail()
		}
		if e = f.Sync(); e != nil {
			return fail()
		}
	} else if string(bytes) != stageSignature {
		return fail()
	}
	// Only a successfully locked, marked, private staging directory is eligible.
	// Retained Telegram originals/DB rows are never touched. Unknown files and
	// symlinks are not removed. No recursive deletion.
	if len(bytes) != 0 {
		entries, e := os.ReadDir(dir)
		if e != nil {
			return fail()
		}
		for _, entry := range entries {
			if !stagePattern.MatchString(entry.Name()) || entry.IsDir() {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			info, e := os.Lstat(path)
			if e != nil || !info.Mode().IsRegular() {
				continue
			}
			if reparse, e := reparsePath(path); e != nil || reparse {
				continue
			}
			// Ensure the path is still a direct child; never use an arbitrary path.
			if !strings.EqualFold(filepath.Dir(path), filepath.Clean(dir)) {
				return fail()
			}
			if e = os.Remove(path); e != nil {
				return fail()
			}
		}
	}
	return f, nil
}
func releaseStageLock(f *os.File) {
	if f != nil {
		_ = unlockFile(f)
		_ = f.Close()
	}
}
