//go:build linux

package backuparm

import (
	"context"

	hc "telecloud/updater/hostclient"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
)

// mode 1 stock. mode 2 only the direct installed host/cap's exact firstB9.
// mode 3 is for already-qualified Carry, always strict single-row, never
// a new first-B scope. No caller path/boolean, and zero is invalid.
type mountDomain struct {
	kind uint8
	host *ht.HostAuthority
}

func stockMount() mountDomain { return mountDomain{kind: 1} }
func NewDirect(cfg Config, h *ht.HostAuthority) (*Boundary, error) {
	if h == nil || cfg.HostMount == nil || cfg.Select == nil || h.RequireHost(context.Background(), ht.GateBackupSelection) != nil {
		return nil, ErrUnavailable
	}
	return &Boundary{cfg: cfg, roots: roots{operatorBase, jobsBase}, domain: mountDomain{kind: 2, host: h}}, nil
}
func (d mountDomain) source(c context.Context, expected tx.Identity) (*ht.FirstB9ScopeAuthority, error) {
	if d.kind != 2 || d.host == nil || expected != d.host.Target() || !ht.DirectFirstB9Target(expected) {
		return nil, ErrUnavailable
	}
	v, e := ht.ReadFirstB9Scope(c, d.host)
	if e != nil || v == nil || v.Target() != expected {
		return nil, ErrUnavailable
	}
	return v, nil
}
func (d mountDomain) check(c context.Context, expected tx.Identity) error {
	switch d.kind {
	case 1:
		if d.host == nil {
			return nil
		}
	case 2:
		_, e := d.source(c, expected)
		return e
	case 3:
		if d.host == nil || !expected.Valid() || !ht.DirectFirstB9Target(d.host.Target()) || expected.Sequence <= d.host.Target().Sequence || expected.Schema != d.host.Target().Schema {
			return ErrUnavailable
		}
		sc, e := ht.ReadFirstB9Scope(c, d.host)
		if e == nil && sc != nil && sc.Base() == d.host.Base() && sc.Target() == d.host.Target() && sc.HostInstallSHA() == d.host.HostInstallSHA() && sc.Require(c) == nil {
			return nil
		}
	}
	return ErrUnavailable
}
func (d mountDomain) mount(c context.Context, raw []byte, path string, pid int, id tx.Identity) (uint64, error) {
	switch d.kind {
	case 1:
		if d.host == nil {
			return supervisorMountID(raw, path, pid, id)
		}
	case 2:
		sc, e := d.source(c, id)
		if e != nil {
			return 0, ErrUnavailable
		}
		n, e := mountID(raw, path)
		if e != nil {
			n, e = hc.ProjectedMountIDFirstB9(c, raw, path, pid, id, sc)
		}
		if e == nil && n > 0 && sc.Require(c) == nil {
			return n, nil
		}
	case 3:
		if d.check(c, id) != nil {
			return 0, ErrUnavailable
		}
		n, e := mountID(raw, path)
		if e == nil && n > 0 && d.check(c, id) == nil {
			return n, nil
		}
	}
	return 0, ErrUnavailable
}
