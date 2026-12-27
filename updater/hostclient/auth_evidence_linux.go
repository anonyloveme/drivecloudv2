//go:build linux

package hostclient

import (
	"context"
	ae "telecloud/updater/authevidence"
	tx "telecloud/updater/transaction"
)

func sameAuthSource(a ae.Source, b RuntimeBinding, ids DBFiles, stopped bool) bool {
	if a.Stopped != stopped || a.Dir != b.Data.Path || a.Name != "database.db" || a.Directory.Dev != b.Data.Dev || a.Directory.Ino != b.Data.Ino || ids[0] != b.DB || ids[0].Ino == 0 {
		return false
	}
	for k, v := range ids {
		if a.Files[k].Dev != v.Dev || a.Files[k].Ino != v.Ino || v.Ino != 0 && v.Dev != b.Data.Dev {
			return false
		}
	}
	return true
}

// Capture the exact data directory, DB, WAL/SHM/journal and active runtime
// across the independent jailed read. Never accept a same-device clone. The
// stopped path is a separate authority; never infer it from inspect failure.
func (d *Docker) FreshAuthEvidence(c context.Context, id tx.Identity, b RuntimeBinding, stopped bool, seal SourceSealer) (ae.Source, error) {
	var no ae.Source
	if c == nil || c.Err() != nil || !b.basic(id) || stopped != (seal != nil) {
		return no, ErrRuntime
	}
	evidence := func() (DBFiles, error) {
		if !stopped {
			obs, e := d.Observe(c, b.Run)
			if e != nil || obs != b.Seen {
				return DBFiles{}, ErrRuntime
			}
			return d.boundDB(c, b.Run, b.Data, obs)
		}
		if seal(c) != nil || d.Seal(c, b.Run) != nil {
			return DBFiles{}, ErrRuntime
		}
		f, e := b.Data.pin(false)
		if e != nil {
			return DBFiles{}, ErrRuntime
		}
		defer f.Close()
		return idsFrom(b.Data.Path)
	}
	v, e := evidence()
	if e != nil {
		return no, e
	}
	s, e := ae.Capture(b.Data.Path, "database.db", stopped)
	if e != nil || !sameAuthSource(s, b, v, stopped) {
		return no, ErrRuntime
	}
	v2, e := evidence()
	if e != nil || v2 != v {
		return no, ErrRuntime
	}
	again, e := ae.Capture(b.Data.Path, "database.db", stopped)
	if e != nil || again != s {
		return no, ErrRuntime
	}
	return s, nil
}
func (h *HostDriver) OldEvidence(c context.Context, job string, id tx.Identity) (ae.Source, error) {
	x, e := h.intent(job, id, false)
	if e != nil {
		return ae.Source{}, e
	}
	return h.Docker.FreshAuthEvidence(c, id, x.Old, true, func(ctx context.Context) error { return h.sealed(ctx, x) })
}
