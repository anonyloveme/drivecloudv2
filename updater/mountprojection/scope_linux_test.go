//go:build linux

package mountprojection

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"golang.org/x/sys/unix"
	"strings"
	tx "telecloud/updater/transaction"
	"testing"
)

func TestExactFirstBScope(t *testing.T) {
	hashes := func(c string, n int) string { return strings.Repeat(c, n) }
	b := tx.Identity{Sequence: 2, Version: "2.0.2", Schema: 1, Commit: hashes("a", 40), ManifestSHA256: hashes("b", 64), ArtifactSHA256: hashes("c", 64), ArtifactBytes: 128}
	a := tx.Identity{Sequence: 8, Version: "2.0.8", Schema: 1, Commit: hashes("d", 40), ManifestSHA256: hashes("e", 64), ArtifactSHA256: hashes("f", 64), ArtifactBytes: 128}
	id := hashes("3", 32)
	dummy := map[string][]byte{}
	put := func(path string, v any) string {
		body, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		dummy[path] = body
		h := sha256.Sum256(body)
		return hex.EncodeToString(h[:])
	}
	read := func(path string) ([]byte, error) {
		if v, ok := dummy[path]; ok {
			return v, nil
		}
		return nil, unix.ENOENT
	}
	base := State + "/backup-v2/pools/" + id
	res := State + "/backup-v2/reserved/" + a.ManifestSHA256
	claimed := res + "/claimed-job"
	marker := State + "/jobs/.backup-view-" + a.ManifestSHA256
	job := hashes("4", 32)
	stage := State + "/jobs/" + job + "/backup-stage"
	slot0 := base + "/slot0/volume"
	slot1 := base + "/slot1/volume"
	rv := res + "/volume"
	s := pool{Version: 1, Purpose: "reusable-two-slot-backup", ID: id, NSDev: 4, NSIno: 8, Slots: []slot{{1792, 2, 267, 1 << 30}, {1793, 2, 335, 1 << 30}}}
	p := provision{Version: 1, Purpose: "dedicated-release-B-staging", Target: a, NamespaceDev: 4, NamespaceInode: 8, StageDev: 1792, StageInode: 2, StageMountID: 278}
	cap := capability{Format: 1, FirstB: a, PoolID: id, PoolSHA: put(base+"/pool.json", s), ProvisionSHA: put(res+"/provision.json", p)}
	ext := extension{1, "signed_first_b_backup_capability_v1", put(etc+"/backup-capability.json", cap), b, a}
	put(etc+"/first-b-capability-extension.json", ext)
	q, e := scopeFrom(read, rv, a)
	if e != nil || len(q.pins) != 3 || q.pins[slot0] != (Pin{1792, 2, 267}) || q.pins[slot1] != (Pin{1793, 2, 335}) || q.pins[rv] != (Pin{1792, 2, 278}) || len(q.required) != 3 {
		t.Fatal("exact durable scope", q, e)
	}
	if _, e = scopeFrom(read, stage, a); e == nil {
		t.Fatal("no job claim")
	}
	if q, e = scopeFrom(read, marker, a); e != nil || len(q.pins) != 4 {
		t.Fatal("exact visibility marker", e)
	}
	dummy[claimed] = []byte(job)
	if _, e = scopeFrom(read, marker, a); e == nil {
		t.Fatal("visibility after claim")
	}
	if q, e = scopeFrom(read, stage, a); e != nil || len(q.pins) != 4 || q.pins[stage] != (Pin{1792, 2, 0}) {
		t.Fatal("claimed job stage", q, e)
	}
	for _, wrong := range []string{State + "/jobs/" + hashes("5", 32) + "/backup-stage", res + "/other", base + "/slot2/volume"} {
		if _, e = scopeFrom(read, wrong, a); e == nil {
			t.Fatal("unexpected alias", wrong)
		}
	}
	// Even the exact slot paths cannot qualify a different transaction identity.
	future := a
	future.Sequence = 9
	future.Version = "2.0.9"
	for _, path := range []string{slot0, slot1, stage, rv} {
		if _, e = scopeFrom(read, path, future); e == nil {
			t.Fatal("future release accepted existing first-B alias", path)
		}
	}
	changed := a
	changed.Commit = hashes("8", 40)
	if _, e = scopeFrom(read, slot1, changed); e == nil {
		t.Fatal("same sequence/version with distinct identity")
	}
	dummy[claimed] = []byte("../" + job)
	if _, e = scopeFrom(read, rv, a); e == nil {
		t.Fatal("malformed claim")
	}
	delete(dummy, claimed)
	s.Slots[0].MountID++
	put(base+"/pool.json", s)
	if _, e = scopeFrom(read, rv, a); e == nil {
		t.Fatal("changed protected pool")
	}
}
