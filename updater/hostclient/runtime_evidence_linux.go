//go:build linux

package hostclient

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"telecloud/updater/transaction"
)

type FileID struct{ Dev, Ino uint64 }
type DBFiles [4]FileID
type RuntimeBinding struct {
	Identity transaction.Identity
	Run      OptionsPin
	Data     DirPin
	Seen     Observed
	DB       FileID
}

var dbSuffix = [4]string{"", "-wal", "-shm", "-journal"}

func idsFrom(base string) (DBFiles, error) {
	var out DBFiles
	for i, s := range dbSuffix {
		z, e := os.Lstat(filepath.Join(base, "database.db"+s))
		if i > 0 && os.IsNotExist(e) {
			continue
		}
		if e != nil || !z.Mode().IsRegular() || z.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || z.Mode().Perm()&0002 != 0 {
			return DBFiles{}, ErrRuntime
		}
		u := z.Sys().(*syscall.Stat_t)
		if u.Nlink != 1 || (u.Uid != 0 && u.Uid != 65532) || u.Ino == 0 {
			return DBFiles{}, ErrRuntime
		}
		out[i] = FileID{uint64(u.Dev), u.Ino}
	}
	return out, nil
}
func (b RuntimeBinding) basic(i transaction.Identity) bool {
	return i.Valid() && b.Identity == i && b.Run.Valid() && b.Run.ArtifactSHA == i.ArtifactSHA256 && b.Run.Bytes == i.ArtifactBytes && b.Data.Path == b.Run.Data && b.Data.Dev == b.DB.Dev && b.DB.Ino != 0 && b.Seen.CID == b.Run.CID && b.Seen.ArtifactSHA == b.Run.ArtifactSHA && b.Seen.SpecSHA == b.Run.SpecSHA
}
func (d *Docker) boundDB(ctx context.Context, p OptionsPin, src DirPin, obs Observed) (DBFiles, error) {
	f, e := src.pin(false)
	if e != nil {
		return DBFiles{}, ErrRuntime
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return DBFiles{}, ErrRuntime
	}
	parts := strings.SplitN(obs.Process, "/", 3)
	if len(parts) != 3 {
		return DBFiles{}, ErrRuntime
	}
	pid, e := strconv.Atoi(parts[0])
	if e != nil || pid < 2 {
		return DBFiles{}, ErrRuntime
	}
	c, e := d.inspect(ctx, p.CID)
	if e != nil || !c.matches(p) || c.State.Pid != pid || !c.State.Running || p.Data != src.Path {
		return DBFiles{}, ErrRuntime
	}
	live := filepath.Join(d.proc, strconv.Itoa(pid), "root/app/data")
	in, e := os.Stat(live)
	if e != nil || !os.SameFile(st, in) {
		return DBFiles{}, ErrRuntime
	}
	// Reject a more-specific per-file/per-directory mount under the data mount;
	// otherwise a clone on the same device could be misidentified as the auth DB.
	for _, m := range c.Mounts {
		if strings.HasPrefix(m.Destination, "/app/data/") {
			return DBFiles{}, ErrRuntime
		}
	}
	a, e := idsFrom(src.Path)
	if e != nil {
		return DBFiles{}, ErrRuntime
	}
	v, e := idsFrom(live)
	if e != nil || a != v || a[0].Dev != src.Dev {
		return DBFiles{}, ErrRuntime
	}
	for _, x := range a {
		if x.Ino != 0 && x.Dev != src.Dev {
			return DBFiles{}, ErrRuntime
		}
	}
	seen, e := d.Observe(ctx, p)
	if e != nil || obs != seen {
		return DBFiles{}, ErrRuntime
	}
	return a, nil
}

// BindLiveDB must be called when BOTH the installed ledger and signed manifest
// pin the current exact process. It never discovers trust from an arbitrary
// container or a filepath from the app. Persist this before closing ingress.
func (d *Docker) BindLiveDB(ctx context.Context, i transaction.Identity, p OptionsPin, src DirPin, approvedDB FileID) (RuntimeBinding, error) {
	if !i.Valid() || !p.Valid() || p.ArtifactSHA != i.ArtifactSHA256 || i.ArtifactBytes != p.Bytes || !filepath.IsAbs(p.Data) || p.Data != src.Path || approvedDB.Ino == 0 || approvedDB.Dev != src.Dev {
		return RuntimeBinding{}, ErrRuntime
	}
	o, e := d.Observe(ctx, p)
	if e != nil {
		return RuntimeBinding{}, ErrRuntime
	}
	ids, e := d.boundDB(ctx, p, src, o)
	if e != nil || ids[0] != approvedDB {
		return RuntimeBinding{}, ErrRuntime
	}
	return RuntimeBinding{i, p, src, o, ids[0]}, nil
}

// ResolveAuthData ties every privileged eligibility probe to production's real
// data mount, never a test/rollback clone. The stopped path is allowed only by
// the root journal for this exact preactivation job, with fresh all-writer seal.
func (d *Docker) ResolveAuthData(ctx context.Context, i transaction.Identity, b RuntimeBinding, sealed SourceSealer) (string, string, error) {
	if !b.basic(i) {
		return "", "", ErrRuntime
	}
	obs, e := d.Observe(ctx, b.Run)
	if e == nil {
		if obs != b.Seen {
			return "", "", ErrRuntime
		}
		a, e := d.boundDB(ctx, b.Run, b.Data, obs)
		if e != nil || a[0] != b.DB {
			return "", "", ErrRuntime
		}
	} else {
		if sealed == nil || sealed(ctx) != nil || d.Seal(ctx, b.Run) != nil {
			return "", "", ErrRuntime
		}
		f, e := b.Data.pin(false)
		if e != nil {
			return "", "", ErrRuntime
		}
		defer f.Close()
		v, e := idsFrom(b.Data.Path)
		if e != nil || v[0] != b.DB {
			return "", "", ErrRuntime
		}
		for _, x := range v {
			if x.Ino != 0 && x.Dev != b.DB.Dev {
				return "", "", ErrRuntime
			}
		}
		if sealed(ctx) != nil || d.Seal(ctx, b.Run) != nil {
			return "", "", ErrRuntime
		}
	}
	return b.Data.Path, "database.db", nil
}
