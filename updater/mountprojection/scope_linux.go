//go:build linux

package mountprojection

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	tx "telecloud/updater/transaction"
)

const etc = "/etc/drivecloud-updater"

// Read through a pinned process root, never through a caller-provided source.
// Every containing directory is root-owned, not group/world writable and
// opened without following links. Reopen the leaf to detect replacement.
func protected(root int, path string, public bool) ([]byte, error) {
	return protectedLimit(root, path, public, 65536)
}

func protectedLimit(root int, path string, public bool, max int64) ([]byte, error) {
	if max < 1 || max > 512<<10 || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, hold
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	d, e := unix.Dup(root)
	if e != nil {
		return nil, hold
	}
	defer func() { unix.Close(d) }()
	for _, c := range parts[:len(parts)-1] {
		n, e := safeAt(d, c, dirs)
		if e != nil {
			return nil, e
		}
		unix.Close(d)
		d = n
		var s unix.Stat_t
		if unix.Fstat(d, &s) != nil || s.Uid != 0 || s.Gid != 0 || s.Mode&0022 != 0 {
			return nil, hold
		}
	}
	name := parts[len(parts)-1]
	fd, e := safeAt(d, name, unix.O_NOFOLLOW|unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), "protected updater receipt")
	defer f.Close()
	var z, after, now unix.Stat_t
	if unix.Fstat(fd, &z) != nil || z.Size < 1 || z.Size > max || z.Mode&unix.S_IFMT != unix.S_IFREG || z.Nlink != 1 || z.Uid != 0 || z.Gid != 0 || z.Mode&07777 != 0400 && (!public || z.Mode&07777 != 0444) {
		return nil, hold
	}
	b, e := io.ReadAll(io.LimitReader(f, z.Size+1))
	if e != nil || int64(len(b)) != z.Size || unix.Fstat(fd, &after) != nil || unix.Fstatat(d, name, &now, unix.AT_SYMLINK_NOFOLLOW) != nil || z.Ctim != after.Ctim || z.Ctim != now.Ctim || z.Dev != now.Dev || z.Ino != now.Ino {
		return nil, hold
	}
	return b, nil
}
func hexN(s string, n int) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(s) == n && hex.EncodeToString(b) == s
}

type readProtected func(string) ([]byte, error)

func decode(read readProtected, path, sha string, v any) error {
	b, e := read(path)
	if e != nil {
		return hold
	}
	if sha != "" {
		sum := sha256.Sum256(b)
		if !hexN(sha, 64) || hex.EncodeToString(sum[:]) != sha {
			return hold
		}
	}
	if json.Unmarshal(b, v) != nil {
		return hold
	}
	return nil
}

// Returns only a protected, already provisioned pin for the existing stock
// daemon authenticator. Does not infer a digest from a running executable.
func DaemonDigest() (string, error) {
	r, e := unix.Open("/", dirs, 0)
	if e != nil {
		return "", hold
	}
	defer unix.Close(r)
	b, e := protected(r, etc+"/docker-daemon.json", true)
	var x struct {
		Format           int
		ExecutableSHA256 string
	}
	if e != nil || json.Unmarshal(b, &x) != nil || x.Format != 1 || !hexN(x.ExecutableSHA256, 64) {
		return "", hold
	}
	return x.ExecutableSHA256, nil
}

type extension struct {
	Format                 int
	Purpose, CapabilitySHA string
	Base, FirstB           tx.Identity
}
type capability struct {
	Format                        int
	PoolID, PoolSHA, ProvisionSHA string
	FirstB                        tx.Identity
}
type slot struct{ Dev, Ino, MountID, Capacity uint64 }
type pool struct {
	Version      int
	Purpose, ID  string
	NSDev, NSIno uint64
	Slots        []slot
}
type provision struct {
	Version                                                          int
	Purpose                                                          string
	Target                                                           tx.Identity
	NamespaceDev, NamespaceInode, StageDev, StageInode, StageMountID uint64
}

func stockScope(root int, target string, expected tx.Identity) (scope, error) {
	return scopeFrom(func(path string) ([]byte, error) { return protected(root, path, false) }, target, expected)
}
func FirstBTarget(expected tx.Identity) bool {
	return expected.Valid() && expected.Sequence == 8 && expected.Version == "2.0.8"
}
func scopeFrom(read readProtected, target string, expected tx.Identity) (out scope, err error) {
	if !FirstBTarget(expected) {
		return out, hold
	}
	var x extension
	var c capability
	var db pool
	var r provision
	if decode(read, etc+"/first-b-capability-extension.json", "", &x) != nil || x.Format != 1 || x.Purpose != "signed_first_b_backup_capability_v1" || !x.Base.Valid() || x.Base.Sequence != 2 || x.Base.Version != "2.0.2" || x.FirstB != expected || x.Base.Schema != x.FirstB.Schema || !hexN(x.CapabilitySHA, 64) {
		return out, hold
	}
	if decode(read, etc+"/backup-capability.json", x.CapabilitySHA, &c) != nil || c.Format != 1 || c.FirstB != x.FirstB || !hexN(c.PoolID, 32) || !hexN(c.PoolSHA, 64) || !hexN(c.ProvisionSHA, 64) {
		return out, hold
	}
	base := State + "/backup-v2/pools/" + c.PoolID
	res := State + "/backup-v2/reserved/" + x.FirstB.ManifestSHA256
	if decode(read, base+"/pool.json", c.PoolSHA, &db) != nil || db.ID != c.PoolID || db.Version != 1 || db.Purpose != "reusable-two-slot-backup" || len(db.Slots) != 2 || db.Slots[0].Dev == db.Slots[1].Dev || db.Slots[0].MountID == db.Slots[1].MountID || db.NSDev == 0 || db.NSIno == 0 {
		return out, hold
	}
	if decode(read, res+"/provision.json", c.ProvisionSHA, &r) != nil || r.Version != 1 || r.Purpose != "dedicated-release-B-staging" || r.Target != x.FirstB || r.NamespaceDev != db.NSDev || r.NamespaceInode != db.NSIno || r.StageDev != db.Slots[0].Dev || r.StageInode != db.Slots[0].Ino || r.StageMountID == 0 || r.StageMountID == db.Slots[0].MountID {
		return out, hold
	}
	return finishScope(read, target, expected, base, res, db, r)
}

func finishScope(read readProtected, target string, expected tx.Identity, base, res string, db pool, r provision) (out scope, err error) {
	out = scope{nsDev: db.NSDev, nsIno: db.NSIno, pins: map[string]Pin{}}
	for i, s := range db.Slots {
		if s.Dev == 0 || s.Ino == 0 || s.MountID == 0 {
			return out, hold
		}
		p := base + "/slot" + strconv.Itoa(i) + "/volume"
		out.pins[p] = Pin{s.Dev, s.Ino, s.MountID}
		out.required = append(out.required, p)
	}
	out.pins[res+"/volume"] = Pin{r.StageDev, r.StageInode, r.StageMountID}
	out.required = append(out.required, res+"/volume")
	b, e := read(res + "/claimed-job")
	switch {
	case e == nil:
		if !hexN(string(b), 32) {
			return out, hold
		}
		out.pins[State+"/jobs/"+string(b)+"/backup-stage"] = Pin{r.StageDev, r.StageInode, 0}
	case errors.Is(e, unix.ENOENT):
		marker := State + "/jobs/.backup-view-" + expected.ManifestSHA256
		if target == marker {
			out.pins[marker] = Pin{r.StageDev, r.StageInode, 0}
		}
	default:
		return out, hold
	}
	if _, ok := out.pins[target]; !ok {
		return out, hold
	}
	return out, nil
}
