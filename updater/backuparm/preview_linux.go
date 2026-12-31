//go:build linux

package backuparm

import (
	"context"
	"golang.org/x/sys/unix"
	"path/filepath"
	"strconv"
	tx "telecloud/updater/transaction"
	"time"
)

// Preview is advisory: no mkdir, file create/write/rename, flock, mount, open_tree,
// job selection, resource claim or Telegram operation. Preflight, not Preview,
// must be used after an authorized click and before entering maintenance.
func stageReadOnly(c context.Context, md mountDomain, daemon func(context.Context) (DockerMountPeer, error), base string, g Provision, wantClean, allowProjection bool) error {
	if c == nil || c.Err() != nil || daemon == nil || !g.valid(g.Target, time.Now().Unix()) {
		return ErrUnavailable
	}
	d, _, e := checkedDir(base, 0, 0, 0700)
	if e != nil {
		return e
	}
	d.Close()
	f, _, e := checkedDir(filepath.Join(base, "volume"), 65532, 65532, 0700)
	if e != nil {
		return e
	}
	defer f.Close()
	if checkDataMode(c, md, g, int(f.Fd()), true, base, allowProjection) != nil || wantClean && !cleanVolume(int(f.Fd())) {
		return ErrUnavailable
	}
	p, e := daemon(c)
	if e != nil {
		return ErrUnavailable
	}
	h, e := unix.PidfdOpen(p.PID, 0)
	if e != nil {
		return ErrUnavailable
	}
	defer unix.Close(h)
	if !peerView(p, filepath.Join(base, "volume"), g.StageDev, g.StageInode) || unix.PidfdSendSignal(h, 0, nil, 0) != nil {
		return ErrUnavailable
	}
	return nil
}
func (w *Boundary) Preview(c context.Context, n tx.Identity) error {
	s, e := w.choice(c, n)
	if e != nil || s.Standard {
		return e
	}
	p, dir, e := loadGrant(w.roots.res, s)
	if e != nil {
		return e
	}
	owner, e := claimRead(dir)
	if e != nil || owner != "" {
		return ErrUnavailable
	}
	return stageReadOnly(c, w.domain, w.cfg.Daemon, dir, p, true, true)
}
func (w *CarryBoundary) Preview(c context.Context, n tx.Identity) error {
	p, s, pr, e := w.rootCheck(c, n)
	if e != nil {
		return e
	}
	f, e := w.Cfg.Before(c, s, p)
	if e != nil {
		return e
	}
	f, e = w.Cfg.ObservePrior(c, f)
	if e != nil || !sameSlotFact(p, s, f) || f.PreviousArmed && w.Cfg.Rebind == nil {
		return ErrUnavailable
	}
	src := filepath.Join(pr, "slot"+strconv.Itoa(int(f.NextSlot)))
	tail, e := slotTail(src)
	if e != nil || !eligibleTail(f, tail) {
		return ErrUnavailable
	}
	// The actual click repeats this exact comparison under the slot lock.
	if e := checkSuccessorMark(src, s, f); e != nil {
		return e
	}
	slot := p.Slots[f.NextSlot]
	now := time.Now().Unix()
	g := Provision{Version: 1, Purpose: "dedicated-release-B-staging", Target: n, DBPath: f.Current.Data.Path, DBDev: f.Current.Data.Dev, DBInode: f.Current.Data.Ino, StageDev: slot.Dev, StageInode: slot.Ino, StageMountID: slot.MountID, NamespaceDev: p.NSDev, NamespaceInode: p.NSIno, CapacityBytes: slot.Capacity, DBMaxBytes: p.DBMax, WALReserveBytes: p.WALReserve, ChunkBytes: p.Chunk, Issued: now - 1, Expires: now + 60}
	return stageReadOnly(c, stockMount(), w.Cfg.Daemon, src, g, true, false)
}

// VerifyBootstrapPool ensures the first B reservation matches the actual
// pre-authorized two-slot capability before B can be advertised/installed.
// It checks both live roots and both hard physical quotas without mounting.
func (w *Boundary) VerifyBootstrapPool(c context.Context, n tx.Identity, sel CarrySelection) error {
	return w.bootstrapPool(c, n, sel, poolDir)
}
func (w *Boundary) bootstrapPool(c context.Context, n tx.Identity, sel CarrySelection, pools string) error {
	if sel.Target != n {
		return ErrUnavailable
	}
	s, e := w.choice(c, n)
	if e != nil || s.Standard {
		return ErrUnavailable
	}
	g, dir, e := loadGrant(w.roots.res, s)
	if e != nil {
		return e
	}
	if stageReadOnly(c, w.domain, w.cfg.Daemon, dir, g, true, true) != nil {
		return ErrUnavailable
	}
	r := CarryBoundary{Cfg: CarryConfig{Resolve: func(context.Context, tx.Identity) (CarrySelection, error) { return sel, nil }}, poolRoot: pools}
	p, _, src, e := r.rootCheck(c, n)
	if e != nil || g.StageDev != p.Slots[0].Dev || g.StageInode != p.Slots[0].Ino || g.CapacityBytes != p.Slots[0].Capacity || g.DBMaxBytes != p.DBMax || g.ChunkBytes != p.Chunk || g.WALReserveBytes != p.WALReserve || g.NamespaceDev != p.NSDev || g.NamespaceInode != p.NSIno {
		return ErrUnavailable
	}
	for i, v := range p.Slots {
		copy := g
		copy.StageDev = v.Dev
		copy.StageInode = v.Ino
		copy.StageMountID = v.MountID
		copy.CapacityBytes = v.Capacity
		if e = stageReadOnly(c, w.domain, w.cfg.Daemon, filepath.Join(src, "slot"+strconv.Itoa(i)), copy, true, true); e != nil {
			return e
		}
	}
	return nil
}
