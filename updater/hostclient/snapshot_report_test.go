package hostclient

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"telecloud/updater/transaction"
	"testing"
)

func snapIdentity() transaction.Identity {
	return transaction.Identity{Sequence: 1, Version: "2.0.0", Commit: strings.Repeat("c", 40), Schema: 1, ManifestSHA256: strings.Repeat("a", 64), ArtifactSHA256: strings.Repeat("b", 64), ArtifactBytes: 4096}
}
func snapLines() string {
	h := strings.Repeat("e", 64)
	return "SEAL 1\nSEAL 2\nSEAL 3\nSEAL 4\nSEAL 5\nSEAL 6\nRESULT " + fmt.Sprintf("{\"archive\":{\"tree\":%q,\"entries\":115,\"bytes\":16898,\"key\":%q,\"asset\":%q,\"worker\":%q,\"config\":%q},\"database\":{\"schema\":%q,\"rows\":%q,\"sessions\":%q,\"tables\":2,\"records\":8}}", h, h, h, h, h, h, h, h) + "\n"
}
func TestSnapshotFreshSeals(t *testing.T) {
	b := snapLines()
	var out bytes.Buffer
	n := 0
	s := func(context.Context) error { n++; return nil }
	p, e := runSnapshotProtocol(context.Background(), strings.NewReader(b), &out, s, snapIdentity())
	if e != nil || n != 6 || !p.OK(snapIdentity()) || strings.Count(out.String(), " OK\n") != 6 {
		t.Fatal("did not require all fresh proofs")
	}
	for _, bad := range []string{strings.Replace(b, "SEAL 2", "SEAL 1", 1), strings.Replace(b, "SEAL 4\n", "", 1), b + "another\n", strings.Replace(b, "\"records\":8", "\"records\":-1", 1), strings.Replace(b, "\"bytes\":16898", "\"bytes\":1", 1)} {
		if _, e := runSnapshotProtocol(context.Background(), strings.NewReader(bad), &out, s, snapIdentity()); e == nil {
			t.Fatal("accepted malformed proof")
		}
	}
	n = 0
	_, e = runSnapshotProtocol(context.Background(), strings.NewReader(b), &out, func(context.Context) error {
		n++
		if n == 4 {
			return errWriter
		}
		return nil
	}, snapIdentity())
	if e == nil || n != 4 {
		t.Fatal("continued after lost proof")
	}
}
