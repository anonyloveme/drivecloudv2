//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorkerFencePersistent(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0750); e != nil {
		t.Fatal(e)
	}
	v := workerFence{dir, uint32(os.Getuid()), false}
	c := context.Background()
	if e := os.WriteFile(filepath.Join(dir, "lock"), nil, 0444); e != nil {
		t.Fatal(e)
	}
	// Match the real provisioner: restrictive inherited umask may have made
	// the fixture lock 0400. Never relax the production mode check.
	if e := os.Chmod(filepath.Join(dir, "lock"), 0444); e != nil {
		t.Fatal(e)
	}
	if v.locked(c, false, func(fenceRecord) error { return nil }) == nil {
		t.Fatal("missing state accepted")
	}
	if e := v.write(fenceRecord{V: 1}); e != nil {
		t.Fatal(e)
	}
	job := strings.Repeat("a", 32)
	artifact := strings.Repeat("b", 64)
	idle := func(context.Context) error { return nil }
	busy := errors.New("not idle")
	if !errors.Is(v.transition(c, job, artifact, true, func(context.Context) error { return busy }), busy) {
		t.Fatal("ignored unresolved receipt")
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- v.locked(c, false, func(fenceRecord) error { close(entered); <-release; return nil }) }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("no lease")
	}
	if v.transition(c, job, artifact, true, idle) == nil {
		t.Fatal("fenced over active writer")
	}
	close(release)
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if e := v.transition(c, job, artifact, true, idle); e != nil {
		t.Fatal(e)
	}
	again := workerFence{dir, uint32(os.Getuid()), false}
	st, e := again.load()
	if e != nil || !st.Closed || st.Job != job {
		t.Fatal("lost persistent fence")
	}
	if again.transition(c, job, strings.Repeat("c", 64), false, nil) == nil || again.transition(c, strings.Repeat("d", 32), artifact, true, idle) == nil {
		t.Fatal("stole fence")
	}
	if !errors.Is(again.transition(c, job, artifact, true, func(context.Context) error { return busy }), busy) {
		t.Fatal("idempotence skipped fresh proof")
	}
	if again.transition(c, job, artifact, true, idle) != nil || again.transition(c, job, artifact, false, nil) != nil || again.transition(c, job, artifact, false, nil) != nil || again.transition(c, job, artifact, true, idle) == nil {
		t.Fatal("bad idempotence/replay gate")
	}
}
func testCandidate(private bool) CandidatePlan {
	p := CandidatePlan{Job: strings.Repeat("a", 32), Private: private, NetworkID: strings.Repeat("1", 64), Original: "/srv/drivecloud-test/base", SpecSHA: strings.Repeat("b", 64), Image: "sha256:" + strings.Repeat("c", 64), ArtifactSHA: strings.Repeat("d", 64), Bytes: 4096, DataDevice: 1, DataInode: 2}
	p.Control = filepath.Join(p.root(), "trial-control")
	if private {
		p.Control = filepath.Join(p.root(), "private-control")
		p.LoopbackPort = 18091
		p.PublicOrigin = "https://example.invalid"
		p.UpdatePeerDevice = 5
		p.UpdatePeerInode = 6
		p.DenyHosts = "fixture.invalid"
		p.DenyCIDRs = "192.0.2.1/32"
	}
	return p
}
func mockInspectCandidate(p *CandidatePlan) dcInspect {
	raw, _ := p.body()
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	var host map[string]any
	_ = json.Unmarshal(fields["HostConfig"], &host)
	// Real Docker inspect supplies the default false pointer even though
	// the create recipe has no explicit OOM-disable request.
	host["OomKillDisable"] = false
	fields["HostConfig"], _ = json.Marshal(host)
	c := dcInspect{ID: strings.Repeat("f", 64), Name: "/" + p.name(), Image: p.Image, Path: "/app/telecloud", Args: p.args(), Config: raw, HostConfig: fields["HostConfig"], State: dcState{Status: "created"}}
	for _, m := range p.mounts() {
		c.Mounts = append(c.Mounts, dcMount{Type: "bind", Source: m.Source, Destination: m.Target, RW: !m.ReadOnly, Propagation: "rprivate"})
	}
	p.SpecSHA, _ = c.digest()
	return c
}
func TestCandidateModeBindings(t *testing.T) {
	for _, private := range []bool{false, true} {
		p := testCandidate(private)
		c := mockInspectCandidate(&p)
		pin := CandidatePin{p, c.ID}
		if !pin.matches(c) {
			t.Fatal("valid spec rejected", private)
		}
		if !private && strings.Contains(string(c.Config), "/run/drive-worker") {
			t.Fatal("offline worker socket")
		}
		for _, k := range []string{"host-network", "port", "mount", "duplicate", "executable", "wrong-name", "stale-digest", "starts"} {
			t.Run(p.name()+k, func(t *testing.T) {
				w := c
				w.Mounts = append([]dcMount{}, c.Mounts...)
				var h map[string]any
				json.Unmarshal(w.HostConfig, &h)
				switch k {
				case "host-network":
					h["NetworkMode"] = "host"
				case "port":
					h["PortBindings"] = map[string]any{"8091/tcp": []map[string]string{{"HostIp": "0.0.0.0", "HostPort": "18091"}}}
				case "mount":
					w.Mounts[0].Source = p.Original
				case "duplicate":
					w.Mounts = append(w.Mounts, w.Mounts[0])
				case "executable":
					w.Mounts[2].RW = true
				case "wrong-name":
					w.Name += "-x"
				case "stale-digest":
					h["Dns"] = []string{"127.0.0.1"}
				case "starts":
					w.RestartCount++
				}
				w.HostConfig, _ = json.Marshal(h)
				if pin.matches(w) {
					t.Fatal("stale/unsafe candidate accepted")
				}
			})
		}
		if e := new(Docker).StopCandidate(context.Background(), CandidatePin{Plan: testCandidate(true)}, Observed{}, nil); e == nil {
			t.Fatal("private rollback permitted")
		}
	}
}
func TestCandidatePlanSeparation(t *testing.T) {
	a, b := testCandidate(false), testCandidate(true)
	if a.data() == b.data() || overlaps(a.data(), b.data()) || overlaps(a.data(), filepath.Join(a.root(), "snapshot", "backup")) || a.Control == b.Control {
		t.Fatal("overlapping work copies")
	}
	a.Original = a.data()
	if a.valid() {
		t.Fatal("authoritative source accepted")
	}
	a = testCandidate(false)
	a.LoopbackPort = 18191
	if a.valid() {
		t.Fatal("offline port allowed")
	}
}
