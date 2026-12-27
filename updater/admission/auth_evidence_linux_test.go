//go:build linux

package admission

import (
	"context"
	"telecloud/updater/authevidence"
	tx "telecloud/updater/transaction"
	"testing"
)

func TestAuthSourceMustMatchBeforeAndAfterRootObservation(t *testing.T) {
	base := authevidence.Source{Dir: "/protected/fixture", Name: "database.db", Directory: authevidence.FileID{Dev: 1, Ino: 2}, Files: [4]authevidence.FileID{{Dev: 1, Ino: 3}, {Dev: 1, Ino: 4}}, DirectoryStamp: authevidence.DirectoryStamp{CtimeSec: 1, CtimeNsec: 1, MtimeSec: 1, MtimeNsec: 1}}
	check := func(s authevidence.Source) bool { return s.Valid() }
	ctx := context.Background()
	var id tx.Identity
	fixed := func(context.Context, tx.Identity) (authevidence.Source, error) { return base, nil }
	if !sameAuthSource(ctx, id, base, fixed, check) || !matchesCaptured(base, func(string, string, bool) (authevidence.Source, error) { return base, nil }) {
		t.Fatal("valid unchanged source")
	}
	for _, mut := range []func(*authevidence.Source){func(s *authevidence.Source) { s.Files[0].Ino++ }, func(s *authevidence.Source) { s.Files[1] = authevidence.FileID{} }, func(s *authevidence.Source) { s.Files[2] = authevidence.FileID{Dev: 1, Ino: 7} }, func(s *authevidence.Source) { s.Directory.Ino++ }, func(s *authevidence.Source) { s.DirectoryStamp.CtimeNsec++ }, func(s *authevidence.Source) { s.Stopped = true }, func(s *authevidence.Source) { s.Dir += "-other" }} {
		changed := base
		mut(&changed)
		if sameAuthSource(ctx, id, base, func(context.Context, tx.Identity) (authevidence.Source, error) { return changed, nil }, check) || matchesCaptured(base, func(string, string, bool) (authevidence.Source, error) { return changed, nil }) {
			t.Fatal("changed authorization source accepted")
		}
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if sameAuthSource(canceled, id, base, fixed, check) {
		t.Fatal("cancelled root observation")
	}
	if sameAuthSource(ctx, id, base, fixed, func(authevidence.Source) bool { return false }) {
		t.Fatal("root helper response bypassed fresh evidence")
	}
}
