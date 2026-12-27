//go:build linux

package transaction

// This is positive proof of the exact target becoming the installed generation,
// not a cached hint based on an old CID/no longer running Docker container.
func (s *DiskStore) WasCompleted(job string, old, next Identity) error {
	if s == nil || !hex32.MatchString(job) || !old.Valid() || !next.Valid() || old.Sequence >= next.Sequence {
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
		if j.Phase != Complete || !j.Irreversible || j.Old != old || j.Next != next || r.State.Installed != next {
			return ErrState
		}
		return nil
	}
	return ErrState
}
