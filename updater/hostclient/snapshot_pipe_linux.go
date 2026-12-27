//go:build linux

package hostclient

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"

	"io"
	"os"
	"os/exec"
	"path/filepath"

	"syscall"
	"telecloud/updater/transaction"
	"time"
)

//go:embed closed_snapshot.py
var snapshotPrimitive string

//go:embed snapshot_pipe.py
var snapshotEntry string

type DirPin struct {
	Path     string
	Dev, Ino uint64
}

func (z DirPin) pin(root bool) (*os.File, error) {
	if !filepath.IsAbs(z.Path) || z.Path == "/" || filepath.Clean(z.Path) != z.Path || z.Ino == 0 {
		return nil, ErrRuntime
	}
	// User-owned or symlinked ancestors must never select the live dataset.
	for a := filepath.Dir(z.Path); ; a = filepath.Dir(a) {
		s, e := os.Lstat(a)
		if e != nil || !s.IsDir() || s.Mode().Perm()&0022 != 0 || s.Sys().(*syscall.Stat_t).Uid != 0 {
			return nil, ErrRuntime
		}
		if a == "/" {
			break
		}
	}
	fd, e := syscall.Open(z.Path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return nil, ErrRuntime
	}
	f := os.NewFile(uintptr(fd), z.Path)
	s, e := f.Stat()
	if e != nil {
		f.Close()
		return nil, ErrRuntime
	}
	v := s.Sys().(*syscall.Stat_t)
	if uint64(v.Dev) != z.Dev || v.Ino != z.Ino || !s.IsDir() || s.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || s.Mode().Perm()&0002 != 0 || root && (v.Uid != 0 || v.Gid != 0 || s.Mode().Perm() != 0700) {
		f.Close()
		return nil, ErrRuntime
	}
	return f, nil
}

// SnapshotClonePipe retains partials on failure. output is a newly allocated,
// empty, private subdirectory, NOT the artifact stage directory. The callback
// MUST prove all admission sources still fenced, clean exact app exit and no
// host/namespace writer aliases; a row count or old receipt is not sufficient.
func SnapshotClonePipe(ctx context.Context, source, output DirPin, old transaction.Identity, seal SourceSealer) (transaction.SnapshotProof, error) {
	if os.Geteuid() != 0 || os.Getegid() != 0 || seal == nil || !old.Valid() || overlaps(source.Path, output.Path) || (source.Ino == output.Ino && source.Dev == output.Dev) || seal(ctx) != nil {
		return transaction.SnapshotProof{}, ErrRuntime
	}
	src, e := source.pin(false)
	if e != nil {
		return transaction.SnapshotProof{}, ErrRuntime
	}
	defer src.Close()
	out, e := output.pin(true)
	if e != nil {
		return transaction.SnapshotProof{}, ErrRuntime
	}
	defer out.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-B", "-S", "-c", snapshotPrimitive+"\n"+snapshotEntry)
	cmd.Dir = "/"
	cmd.ExtraFiles = []*os.File{src, out}
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "HOME=/nonexistent"}
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 5 * time.Second
	from, e := cmd.StdoutPipe()
	if e != nil {
		return transaction.SnapshotProof{}, ErrRuntime
	}
	to, e := cmd.StdinPipe()
	if e != nil {
		return transaction.SnapshotProof{}, ErrRuntime
	}
	if cmd.Start() != nil {
		return transaction.SnapshotProof{}, ErrRuntime
	}
	sealed := func(c context.Context) error {
		for _, x := range []struct {
			p    DirPin
			root bool
		}{{source, false}, {output, true}} {
			f, e := x.p.pin(x.root)
			if e != nil {
				return e
			}
			f.Close()
		}
		return seal(c)
	}
	p, e := runSnapshotProtocol(ctx, from, to, sealed, old)
	to.Close()
	if e != nil {
		cancel()
	}
	we := cmd.Wait()
	if we != nil || e != nil || ctx.Err() != nil || sealed(ctx) != nil {
		return transaction.SnapshotProof{}, ErrRuntime
	}
	return p, nil
}
func SnapshotCodeDigest() string {
	h := sha256.Sum256([]byte(snapshotPrimitive + "\n" + snapshotEntry))
	return hex.EncodeToString(h[:])
}
