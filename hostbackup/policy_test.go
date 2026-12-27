package hostbackup

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

type fake struct {
	p, a []byte
	s    observed
	exe  string
}

func (f *fake) policy() ([]byte, []byte, error)            { return f.p, f.a, nil }
func (f *fake) executable() (string, error)                { return f.exe, nil }
func (f *fake) observe(db, stage string) (observed, error) { return f.s, nil }
func fixture(t *testing.T) (*Bound, *fake) {
	t.Helper()
	mark := strings.Repeat("c", 64)
	a := Acceptance{Version: 1, ArtifactSHA: mark, ContainerID: mark, EvidenceSHA: mark, Account: 135, Peer: 246, PeerKind: "channel", Synthetic: true, SingleSession: true, Capped: true, Encrypted: true, Exact: true, Fresh: true, Key: true, Metadata: true, Source: true}
	ab, _ := json.Marshal(a)
	p := Policy{Version: 1, Generation: mark[:32], ContainerID: mark, SpecSHA: mark, ArtifactSHA: mark, ReportSHA: digest(ab), NSInode: 10, StartTicks: 11, BootID: "12345678-1234-4123-a234-123456789012", SourceDev: 8, SourceIno: 2, StageDev: 9, StageMount: 12, StagePath: filepath.Join(t.TempDir(), "stage"), DedicatedVolume: true, StageMax: 128 << 20, DBMax: 2 << 20, Chunk: 4096, Account: 135, Peer: 246, PeerKind: "channel"}
	pb, _ := json.Marshal(p)
	f := &fake{p: pb, a: ab, exe: mark, s: observed{boot: p.BootID, ns: 10, ticks: 11, srcDev: 8, srcIno: 2, stageDev: 9, stageMount: 12, capacity: 128 << 20, free: 120 << 20, srcFree: 2 << 30}}
	b, e := open("synthetic", f)
	if e != nil {
		t.Fatal(e)
	}
	return b, f
}
func TestHeldWriterVsLostAuthority(t *testing.T) {
	b, f := fixture(t)
	on := true
	n := 0
	gate := func() bool { return on }
	if !b.Admitted(gate) {
		t.Fatal("expected admitted")
	}
	lease, e := b.Acquire(context.Background(), func() (func(), bool) { return func() { n++ }, on })
	if e != nil {
		t.Fatal(e)
	}
	on = false
	if b.Admitted(gate) || !lease.Valid() {
		t.Fatal("drain must only prevent new entry")
	}
	f.s.stageMount++
	if lease.Valid() {
		t.Fatal("lost mount")
	}
	lease.Release()
	lease.Release()
	if n != 1 || lease.Valid() {
		t.Fatal("lease lifetime")
	}
}
func TestDenyWrongEvidence(t *testing.T) {
	tests := []struct {
		name   string
		change func(*fake)
	}{{"binary", func(f *fake) { f.exe = strings.Repeat("a", 64) }}, {"scope", func(f *fake) { f.a = []byte(strings.Replace(string(f.a), "246", "247", 1)) }}, {"forged fixture", func(f *fake) {
		var a Acceptance
		json.Unmarshal(f.a, &a)
		a.Synthetic = false
		f.a, _ = json.Marshal(a)
		var p Policy
		json.Unmarshal(f.p, &p)
		p.ReportSHA = digest(f.a)
		f.p, _ = json.Marshal(p)
	}}, {"pid-reuse", func(f *fake) { f.s.ticks++ }}, {"root-fs", func(f *fake) { f.s.stageDev = f.s.srcDev }}, {"over-limit", func(f *fake) { f.s.capacity++ }}, {"stage-full", func(f *fake) { f.s.free = 1 }}, {"source-WAL", func(f *fake) { f.s.srcFree = 1 }}, {"db-replacement", func(f *fake) { f.s.srcIno++ }}, {"lost-ns", func(f *fake) { f.s.ns++ }}, {"unknown-key", func(f *fake) { f.p = []byte(strings.Replace(string(f.p), "{", "{\"live_override\":true,", 1)) }}}
	for _, x := range tests {
		t.Run(x.name, func(t *testing.T) {
			_, f := fixture(t)
			x.change(f)
			if _, e := open("synthetic", f); e == nil {
				t.Fatal("unsafe activation")
			}
		})
	}
}
func TestRevokeAndCancel(t *testing.T) {
	b, f := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l, e := b.Acquire(ctx, func() (func(), bool) { return func() {}, true })
	if e != nil {
		t.Fatal(e)
	}
	f.p = append(f.p, ' ')
	if l.Valid() {
		t.Fatal("operator replaced policy")
	}
	l.Release()
	_, f = fixture(t)
	b, e = open("synthetic", f)
	if e != nil {
		t.Fatal(e)
	}
	l, e = b.Acquire(ctx, func() (func(), bool) { return func() {}, true })
	if e != nil {
		t.Fatal(e)
	}
	cancel()
	if l.Valid() {
		t.Fatal("lost app context")
	}
	l.Release()
}
