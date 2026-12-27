package main

import (
	"bytes"
	"context"
	"testing"
)

func TestPinnedAuthDeniesChangedEvidenceAndClearsVerifier(t *testing.T) {
	ctx := context.Background()
	r := leaseRequest{Name: "database.db", Reauth: true}
	calls, reads := 0, 0
	fixture := []byte("fixture verifier only")
	query := func(context.Context, string, string, bool, bool) (binding, error) {
		reads++
		return binding{Verifier: fixture}, nil
	}
	got, e := readPinned(ctx, r, func(leaseRequest) bool { calls++; return calls == 1 }, query)
	if e == nil || len(got.Verifier) != 0 || reads != 1 || calls != 2 || !bytes.Equal(fixture, make([]byte, len(fixture))) {
		t.Fatal("changed evidence escaped a verifier or skipped root recheck")
	}
	calls, reads = 0, 0
	if _, e := readPinned(ctx, r, func(leaseRequest) bool { calls++; return false }, query); e == nil || calls != 1 || reads != 0 {
		t.Fatal("query ran before evidence")
	}
	calls, reads = 0, 0
	fixture = []byte("fixture verifier only")
	got, e = readPinned(ctx, r, func(leaseRequest) bool { calls++; return true }, query)
	if e != nil || !bytes.Equal(got.Verifier, fixture) || calls != 2 || reads != 1 {
		t.Fatal("unchanged evidence rejected")
	}
	clear(got.Verifier)
}
