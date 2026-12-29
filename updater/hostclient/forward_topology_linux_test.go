//go:build linux

package hostclient

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestForwardTopologyCanonicalMounts(t *testing.T) {
	a := namedVolumeMount{dcMount: dcMount{Type: "bind", Source: "/home/example/a", Destination: "/a", Propagation: "rprivate", RW: false}}
	b := namedVolumeMount{dcMount: dcMount{Type: "volume", Source: "", Destination: "/b", RW: true}, Name: "v"}
	one, e := canonicalTopologyMounts([]namedVolumeMount{b, a})
	two, e2 := canonicalTopologyMounts([]namedVolumeMount{a, b})
	if e != nil || e2 != nil || !reflect.DeepEqual(one, two) || !reflect.DeepEqual(one, []namedVolumeMount{a, b}) {
		t.Fatal("unordered mount observations must canonicalize without altering any descriptor")
	}
	if _, e := canonicalTopologyMounts([]namedVolumeMount{a, a}); e == nil {
		t.Fatal("duplicate destination accepted")
	}
	bad := a
	bad.Destination = "/q/../a"
	if _, e := canonicalTopologyMounts([]namedVolumeMount{bad}); e == nil {
		t.Fatal("noncanonical destination accepted")
	}
	bad = a
	bad.Source = "relative"
	if _, e := canonicalTopologyMounts([]namedVolumeMount{bad}); e == nil {
		t.Fatal("invalid source accepted")
	}
	got, _ := canonicalTopologyMounts([]namedVolumeMount{a})
	changed := a
	changed.RW = true
	other, _ := canonicalTopologyMounts([]namedVolumeMount{changed})
	if reflect.DeepEqual(got, other) {
		t.Fatal("changed mount write flag ignored")
	}
}

func TestForwardTopologyRejectsUnboundProof(t *testing.T) {
	now := time.Now()
	h := strings.Repeat("1", 64)
	p := ForwardTopologyProof{Format: 1, ContextSHA: h, PlanSHA: h, RuntimeSHA: h, InventorySHA: h, AliasSHA: h, IssuedUnix: now.Unix(), ExpiresUnix: now.Unix() + 120}
	if validTopologyProof(RuntimeBinding{}, h, h, p, now) {
		t.Fatal("proof without signed runtime binding accepted")
	}
	if VerifyForwardTopologyProof(nil, nil, RuntimeBinding{}, h, h, p, now) == nil {
		t.Fatal("invalid proof accepted")
	}
	if VerifyForwardTopologyPeer(nil, nil, RuntimeBinding{}, h, h, p, now) == nil {
		t.Fatal("invalid peer proof accepted")
	}
}

func TestForwardTopologyRestartingNoInit(t *testing.T) {
	good := dcState{Status: "restarting", Running: true, Restarting: true, Pid: 0, StartedAt: "old", FinishedAt: "finished"}
	if !restartingWithoutInit("restarting", good) {
		t.Fatal("stock restarting shape with no live init rejected")
	}
	fresh := good
	fresh.Pid = 27
	if restartingWithoutInit("restarting", fresh) {
		t.Fatal("live init skipped")
	}
	fresh = good
	fresh.Restarting = false
	if restartingWithoutInit("restarting", fresh) {
		t.Fatal("unexpected detached shape accepted")
	}
	fresh = good
	fresh.Dead = true
	if restartingWithoutInit("restarting", fresh) {
		t.Fatal("dead transition accepted")
	}
	if restartingWithoutInit("running", good) {
		t.Fatal("mismatched list state accepted")
	}
}
