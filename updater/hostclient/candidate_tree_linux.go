//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	tx "telecloud/updater/transaction"
	"time"
)

// Re-attest all bytes and protected metadata of the disposable writable clone
// immediately before its first start. Never run a checker from the clone.
func CheckDormantClone(ctx context.Context, x RuntimeIntent, p tx.SnapshotProof, private bool, hold CandidateCheck) error {
	if os.Geteuid() != 0 || os.Getegid() != 0 || hold == nil || !p.OK(x.Old.Identity) || hold(ctx) != nil {
		return ErrRuntime
	}
	z, e := CandidateDataPin(x, private)
	if e != nil {
		return ErrRuntime
	}
	f, e := z.pin(false)
	if e != nil {
		return ErrRuntime
	}
	defer f.Close()
	// Never permit a digest-only test to admit a substituted database after a
	// successful snapshot. The secure walk covers all bytes and root metadata.
	const check = "\ntry:\n r=walk(3,None,{(0,0),(65532,65532),(0,65532)},mirror=False)\n print(enc(r).decode('ascii'),end='')\nexcept Exception:raise SystemExit(2)\n"
	runner := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-S", "-B", "-c", snapshotPrimitive+check)
	runner.Dir = "/"
	runner.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "HOME=/nonexistent"}
	runner.Stderr = io.Discard
	runner.ExtraFiles = []*os.File{f}
	runner.WaitDelay = 5 * time.Second
	var b boundedTree
	runner.Stdout = &b
	if runner.Run() != nil || ctx.Err() != nil || hold(ctx) != nil {
		return ErrRuntime
	}
	var v struct {
		Tree, Key, Asset, Worker, Config string
		Entries, Bytes                   int64
	}
	if json.Unmarshal(b, &v) != nil || v.Entries < 2 || v.Bytes < 64 || v.Tree != p.Database || v.Key != p.Key || v.Asset != p.Assets || v.Worker != p.Worker || v.Config != p.Config {
		return ErrRuntime
	}
	zz, e := CandidateDataPin(x, private)
	if e != nil || zz != z {
		return ErrRuntime
	}
	return nil
}

type boundedTree []byte

func (b *boundedTree) Write(p []byte) (int, error) {
	if len(*b)+len(p) > 1024 {
		return 0, ErrRuntime
	}
	*b = append(*b, p...)
	return len(p), nil
}

// Fixed per-transaction protected path, fsynced, canonical root-owned prior
// provenance; block ambiguous or incomplete cross-job lookup at startup.
func StoreCurrentIndex(job string, i tx.Identity) error {
	if !canonHex(job, 32) || !i.Valid() {
		return ErrRuntime
	}
	v := struct {
		Job      string
		Identity tx.Identity
	}{job, i}
	return writeOnce(jobRoot, "release-"+i.ArtifactSHA256+".json", v)
}
func PriorRuntime(i tx.Identity) (RuntimeBinding, error) {
	if !i.Valid() {
		return RuntimeBinding{}, ErrRuntime
	}
	var v struct {
		Job      string
		Identity tx.Identity
	}
	if readOnce(jobRoot, "release-"+i.ArtifactSHA256+".json", &v) != nil || v.Identity != i || !canonHex(v.Job, 32) {
		return RuntimeBinding{}, ErrRuntime
	}
	return LoadPromotedRuntime(v.Job, i)
}
func PredictedControl(x RuntimeIntent, private bool) string {
	d, e := jobDir(x.Job)
	if e != nil {
		return ""
	}
	if private {
		return filepath.Join(d, "private-control")
	}
	return filepath.Join(d, "trial-control")
}
func SocketPin() (FileID, error) {
	s, e := os.Lstat("/run/drivecloud-updater/control.sock")
	if e != nil || s.Mode()&os.ModeSocket == 0 || s.Mode().Perm() != 0660 {
		return FileID{}, ErrRuntime
	}
	u := s.Sys().(*syscall.Stat_t)
	if u.Uid != 0 || u.Gid != 65532 || u.Nlink != 1 {
		return FileID{}, ErrRuntime
	}
	return FileID{uint64(u.Dev), u.Ino}, nil
}
