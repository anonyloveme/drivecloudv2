package admission

import (
	"context"
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func TestSignedCandidateNotActionableWithoutHostProvision(t *testing.T) {
	old, next := identity(1), identity(2)
	st := tx.State{Format: 1, Revision: 1, Installed: old, Highest: old}
	s := &Service{current: func(context.Context) (tx.Identity, error) { return old, nil }, catalog: &testCatalog{r: Release{Identity: next, Expires: time.Now().Add(time.Hour).Unix()}}, readyFor: func(context.Context, tx.Identity, tx.Identity) error { return tx.ErrControl }}
	v, e := s.view(context.Background(), st, true)
	if e != nil || v.Candidate == nil || v.CanApply {
		t.Fatal("incomplete provisioning incorrectly actionable")
	}
	s.readyFor = nil
	v, e = s.view(context.Background(), st, false)
	if e != nil || v.CanApply {
		t.Fatal("missing hardware check allowed apply")
	}
}
