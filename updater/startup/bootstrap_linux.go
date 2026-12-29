//go:build linux

package startup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

// rootPath refuses symlinks, writable ancestry, hardlinks,
// and unexpected owners/modes. Only the root installer can create these fixed
// paths; the web app has no write permission to policy, journal or config.
func rootPath(path string, dir bool, perm os.FileMode) (os.FileInfo, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errStartup
	}
	for p := filepath.Dir(path); ; p = filepath.Dir(p) {
		st, e := os.Lstat(p)
		if e != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 {
			return nil, errStartup
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok || sys.Uid != 0 {
			return nil, errStartup
		}
		if p == "/" {
			break
		}
	}
	st, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || sys.Uid != 0 || sys.Gid != 0 || st.Mode().Perm() != perm ||
		st.Mode()&(os.ModeSymlink|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 ||
		(dir && !st.IsDir()) || (!dir && (!st.Mode().IsRegular() || sys.Nlink != 1)) {
		return nil, errStartup
	}
	return st, nil
}

func rootRead(path string, limit int64, perm os.FileMode) ([]byte, error) {
	st, e := rootPath(path, false, perm)
	if e != nil || st.Size() < 1 || st.Size() > limit {
		return nil, errStartup
	}
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if e != nil {
		return nil, errStartup
	}
	f := os.NewFile(uintptr(fd), "protected")
	defer f.Close()
	r, e := f.Stat()
	if e != nil || !os.SameFile(st, r) {
		return nil, errStartup
	}
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(b)) != r.Size() || int64(len(b)) > limit {
		return nil, errStartup
	}
	return b, nil
}

func localFilesystem(path string) bool {
	var fs unix.Statfs_t
	if unix.Statfs(path, &fs) != nil {
		return false
	}
	switch fs.Type {
	case unix.EXT4_SUPER_MAGIC, unix.XFS_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC:
		return true
	default:
		return false
	}
}

type stateLayout struct {
	root, metadata, transactions, admission, claim, receipt string
}

func fixedLayout() stateLayout {
	return stateLayout{StateDir, MetadataDir, TransactionDir, AdmissionDir, BootstrapClaim, BootstrapReceipt}
}

func localStateDir(path string, empty bool) error {
	if _, e := rootPath(path, true, 0700); e != nil {
		return errStartup
	}
	// Explicitly restrict durable host state to local supported filesystems;
	// reject NFS, CIFS, tmpfs, overlay/container and network-backed FUSE.
	if !localFilesystem(path) {
		return errStartup
	}
	if empty {
		f, e := os.Open(path)
		if e != nil {
			return errStartup
		}
		names, e := f.Readdirnames(1)
		ce := f.Close()
		if !errors.Is(e, io.EOF) || ce != nil || len(names) != 0 {
			return errStartup
		}
	}
	return nil
}
func syncParent(path string) error {
	d, e := os.Open(filepath.Dir(path))
	if e != nil {
		return errStartup
	}
	defer d.Close()
	if d.Sync() != nil {
		return errStartup
	}
	return nil
}
func writeNew(path string, raw []byte, mode os.FileMode) error {
	// No overwrite or cleanup on partial failure; a consumed enrollment claim
	// must be reviewed manually. Parent directories are already trusted.
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if e != nil {
		return errStartup
	}
	n, e := f.Write(raw)
	if e != nil || n != len(raw) {
		f.Close()
		return errStartup
	}
	if e = f.Chmod(mode); e != nil {
		f.Close()
		return errStartup
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return errStartup
	}
	if f.Close() != nil || syncParent(path) != nil {
		return errStartup
	}
	return nil
}
func pins() (up.Policy, []byte, error) {
	if os.Geteuid() != 0 || runtime.GOARCH != "arm64" || !localFilesystem(filepath.Dir(PolicyFile)) {
		return up.Policy{}, nil, errStartup
	}
	pRaw, e := rootRead(PolicyFile, 16384, 0400)
	if e != nil {
		return up.Policy{}, nil, errStartup
	}
	p, e := up.DecodePolicy(pRaw)
	if e != nil || p.StateDir != MetadataDir {
		return p, nil, errStartup
	}
	env, e := rootRead(GenesisEnvelope, up.MaxEnvelopeBytes, 0400)
	if e != nil {
		return p, nil, errStartup
	}
	return p, env, nil
}
func (d stateLayout) directories(empty bool) error {
	if localStateDir(d.root, false) != nil {
		return errStartup
	}
	for _, p := range []string{d.metadata, d.transactions, d.admission} {
		if localStateDir(p, empty) != nil {
			return errStartup
		}
	}
	return nil
}
func notExist(path string) bool { _, e := os.Lstat(path); return errors.Is(e, os.ErrNotExist) }

// Bootstrap performs a separately approved, one-time installation of signed A
// metadata only. It never generates a key, fetches a public key from GitHub,
// starts/stops a service, opens the gateway, edits Docker, or clears a ledger.
// The operator must provision all directories, signed policy, envelope, and
// actual independently approved runtime/config pins before this command.
func Bootstrap(ctx context.Context, fp, manifestSHA string, prove func(context.Context, tx.Identity) error) error {
	if ctx == nil || ctx.Err() != nil || prove == nil || os.Geteuid() != 0 ||
		os.Getenv("LISTEN_PID") != "" || os.Getenv("LISTEN_FDS") != "" || os.Getenv("LISTEN_FDNAMES") != "" {
		return errStartup
	}
	if !forwardAbsent() {
		return errStartup
	}
	p, env, e := pins()
	if e != nil {
		return errStartup
	}
	return initialize(ctx, fixedLayout(), p, env, fp, manifestSHA, prove)
}

// Production supplies only fixedLayout. Kept separate to exercise exactly the
// durable initialization path with isolated Linux test data and no live inputs.
func initialize(ctx context.Context, d stateLayout, p up.Policy, env []byte, fp, manifestSHA string, prove func(context.Context, tx.Identity) error) error {
	if p.StateDir != d.metadata || d.directories(true) != nil || !notExist(d.claim) || !notExist(d.receipt) ||
		!localFilesystem(filepath.Dir(d.claim)) || !localFilesystem(filepath.Dir(d.receipt)) {
		return errStartup
	}
	rec, e := recordFor(p, env, fp, manifestSHA, time.Now())
	if e != nil || prove(ctx, rec.Identity) != nil || ctx.Err() != nil {
		return errStartup
	}
	raw, _ := json.Marshal(rec)
	// Durable externally stored claim before any mutable anti-replay state.
	// An interrupted/partial operation may not be silently rerun, even if the
	// entire transaction directory later disappears.
	if writeNew(d.claim, raw, 0400) != nil || d.directories(true) != nil {
		return errStartup
	}
	store, e := tx.OpenDiskStore(d.transactions)
	if e != nil {
		return errStartup
	}
	defer store.Close()
	if store.Initialize(rec.Identity) != nil {
		return errStartup
	}
	ledger, _ := json.Marshal(initialLedger(p, env, rec))
	if writeNew(filepath.Join(d.metadata, "ledger.json"), ledger, 0600) != nil ||
		writeNew(filepath.Join(d.admission, "admission-rate.json"), []byte(`{"window":0,"count":0}`), 0600) != nil {
		return errStartup
	}
	st, e := store.Load()
	if e != nil || st.Revision != 1 || st.Job != nil || st.Installed != rec.Identity || st.Highest != rec.Identity {
		return errStartup
	}
	l, e := up.LoadLedger(p, time.Now())
	if e != nil || !floorOK(st, l, rec.Identity) || !bytes.Equal(l.Envelope, env) || prove(ctx, rec.Identity) != nil || ctx.Err() != nil {
		return errStartup
	}
	// Brand new enrollment must still have a currently valid A immediately
	// before completion, not only at the earlier durable claim.
	if _, e = recordFor(p, env, fp, manifestSHA, time.Now()); e != nil {
		return errStartup
	}
	if writeNew(d.receipt, raw, 0400) != nil {
		return errStartup
	}
	return nil
}

// Open validates durable enrollment and both ledgers. No missing file is
// initialized at daemon startup and no previous job is replayed automatically.
func Open() (p up.Policy, store *tx.DiskStore, st tx.State, err error) {
	p, env, e := pins()
	if e != nil {
		return p, nil, st, errStartup
	}
	if !forwardAbsent() {
		store, st, err = openForward(p, env)
		return p, store, st, err
	}
	store, st, err = openState(fixedLayout(), p, env)
	return p, store, st, err
}

func openState(d stateLayout, p up.Policy, env []byte) (store *tx.DiskStore, st tx.State, err error) {
	if p.StateDir != d.metadata || d.directories(false) != nil {
		return nil, st, errStartup
	}
	claim, e := rootRead(d.claim, 4096, 0400)
	if e != nil {
		return nil, st, errStartup
	}
	receipt, e := rootRead(d.receipt, 4096, 0400)
	var rec bootstrapRecord
	if e != nil || !bytes.Equal(claim, receipt) || up.CanonicalDecode(receipt, &rec) != nil ||
		!savedRecordOK(p, env, rec, time.Now()) {
		return nil, st, errStartup
	}
	raw, e := rootRead(filepath.Join(d.transactions, "state-00000000000000000001.json"), 16384, 0400)
	if e != nil || !firstRowOK(raw, rec.Identity) {
		return nil, st, errStartup
	}
	store, e = tx.OpenDiskStore(d.transactions)
	if e != nil {
		return nil, st, errStartup
	}
	defer func() {
		if err != nil {
			store.Close()
			store = nil
		}
	}()
	st, e = store.Load()
	if e != nil {
		return store, st, errStartup
	}
	cur := currentPolicy(p, st.Installed)
	l, e := up.LoadLedger(cur, time.Now())
	if e != nil || !floorOK(st, l, rec.Identity) {
		return store, st, errStartup
	}
	if _, e = rootRead(filepath.Join(d.admission, "admission-rate.json"), 128, 0600); e != nil {
		return store, st, errStartup
	}
	return store, st, nil
}
