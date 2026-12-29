//go:build linux

package forwardhost

import (
	"strings"
	hc "telecloud/updater/hostclient"
	"testing"
)

func TestProtectedTopologyCacheExact(t *testing.T) {
	h := strings.Repeat("1", 64)
	q := strings.Repeat("2", 64)
	p := hc.ForwardTopologyProof{Format: 1, ContextSHA: h, PlanSHA: h, RuntimeSHA: h, InventorySHA: h, AliasSHA: h, IssuedUnix: 100, ExpiresUnix: 200}
	cache := protectedTopologyCache{planSHA: h, proof: p}
	if !cache.matches(h, p) {
		t.Fatal("exact verified cache rejected")
	}
	if cache.matches(q, p) {
		t.Fatal("changed plan pin accepted")
	}
	changed := p
	changed.AliasSHA = q
	if cache.matches(h, changed) {
		t.Fatal("changed alias evidence accepted")
	}
	changed = p
	changed.InventorySHA = q
	if cache.matches(h, changed) {
		t.Fatal("changed live inventory digest accepted")
	}
	changed = p
	changed.ExpiresUnix++
	if cache.matches(h, changed) {
		t.Fatal("changed horizon accepted")
	}
	changed = p
	changed.ContextSHA = q
	if cache.matches(h, changed) {
		t.Fatal("changed context accepted")
	}
	if (protectedTopologyCache{}).matches("", hc.ForwardTopologyProof{}) {
		t.Fatal("zero witness accepted")
	}
}
