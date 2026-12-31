package hosttransition

import (
	"encoding/json"
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func TestDirectFirstB9ClassificationNeverAuthorizes(t *testing.T) {
	n := base2()
	n.Sequence, n.Version = 10, "2.0.10"
	n.Commit = "1111111111111111111111111111111111111111"
	n.ArtifactSHA256 = "2222222222222222222222222222222222222222222222222222222222222222"
	n.ManifestSHA256 = "3333333333333333333333333333333333333333333333333333333333333333"
	if !DirectFirstB9Target(n) {
		t.Fatal("exact ten was not classified")
	}
	for _, x := range []tx.Identity{{}, base2(), host7(), func() tx.Identity { q := n; q.Sequence = 8; q.Version = "2.0.8"; return q }(),
		func() tx.Identity { q := n; q.Sequence = 9; q.Version = "2.0.9"; return q }(),
		func() tx.Identity { q := n; q.Version = "2.0.8"; return q }(),
		func() tx.Identity { q := n; q.Commit = public8Commit; return q }(),
		func() tx.Identity { q := n; q.ArtifactSHA256 = public8ArtifactSHA; return q }(),
		func() tx.Identity { q := n; q.Commit = public9Commit; return q }(),
		func() tx.Identity { q := n; q.ArtifactSHA256 = public9ArtifactSHA; return q }(),
		func() tx.Identity { q := n; q.Schema++; return q }()} {
		if DirectFirstB9Target(x) {
			t.Fatalf("wrong identity admitted: %+v", x)
		}
	}
}
func TestDirectFirstB9WireNoLegacyFallback(t *testing.T) {
	now := time.Unix(1799000000, 0)
	for _, b := range [][]byte{nil, []byte("{}"), []byte("{\"Format\":1}"), make([]byte, 65537)} {
		x, c, e := inspectFirstB9Scope(b, b, b, b, now)
		if e == nil || x != (firstB9Extension{}) || c != (firstB9Capability{}) {
			t.Fatal("legacy/invalid wire admitted")
		}
	}
	x := firstB9Extension{Format: 2, Purpose: firstB9ExtensionPurpose, Base: base2()}
	b, _ := json.Marshal(x)
	if _, _, e := inspectFirstB9Scope(b, b, b, b, now); e == nil {
		t.Fatal("missing completion/restore admitted")
	}
}
