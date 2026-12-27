//go:build linux

package transaction

// WasRolledBack requires a positive, independently chained completed rollback
// for precisely this old release and transaction, including later operations.
// It neither performs nor requests recovery.
func (s *DiskStore) WasRolledBack(job string, old Identity) error {
	if s == nil || !hex32.MatchString(job) || !old.Valid() {
		return ErrState
	}
	tail, ok, e := s.latest()
	if e != nil || !ok || tail.State.Revision > 100000 {
		return ErrState
	}
	for n := tail.State.Revision; n > 0; n-- {
		r, e := s.read(name(n))
		if e != nil {
			return ErrState
		}
		j := r.State.Job
		if j == nil || j.ID != job {
			continue
		}
		if j.Phase == RolledBack && j.Old == old && r.State.Installed == old && !j.Irreversible {
			return nil
		}
		return ErrState
	}
	return ErrState
}
