//go:build linux

package transaction

import (
	"os"
	"testing"
)

func TestHistoricalRollbackOnlyAfterPositiveComplete(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	s, e := openStore(dir, uint32(os.Geteuid()))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	old, n := id(1), id(2)
	if e = s.Initialize(old); e != nil {
		t.Fatal(e)
	}
	unlock, e := s.Lock()
	if e != nil {
		t.Fatal(e)
	}
	defer unlock()
	state, e := s.Load()
	if e != nil {
		t.Fatal(e)
	}
	job := "ab1234567890abcdef0123456789abcd"
	j := &Job{ID: job, Old: old, Next: n, UpdatedUnix: 5}
	state.Job = j
	state.Highest = n
	for _, phase := range []Phase{Accepted, Preparing, MaintPending, Draining, StopPending, RollbackPending, RolledBack} {
		j.Phase = phase
		state.Revision++
		if e = s.Save(state); e != nil {
			t.Fatal(e)
		}
		e = s.WasRolledBack(job, old)
		if (e == nil) != (phase == RolledBack) {
			t.Fatal("settlement mismatch", phase, e)
		}
	}
	if s.WasRolledBack(job, n) == nil {
		t.Fatal("wrong installed identity")
	}
	j2 := &Job{ID: "cd1234567890abcdef0123456789abcd", Old: old, Next: n, UpdatedUnix: 9, Phase: Accepted}
	state.Job = j2
	state.Revision++
	if e = s.Save(state); e != nil {
		t.Fatal(e)
	}
	if s.WasRolledBack(job, old) != nil || s.WasRolledBack(j2.ID, old) == nil {
		t.Fatal("cross-job chain seal")
	}
}
