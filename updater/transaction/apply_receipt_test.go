package transaction

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestApplyReceiptBindsHistoricalJobAndCannotChange(t *testing.T) {
	old, next := id(1), id(2)
	j := Job{ID: "1234567890abcdef0123456789abcdef", Old: old, Next: next, Phase: Accepted, UpdatedUnix: 100}
	route := RouteEvidence{"enrolled_connector_https_v1", "https://fixture.example", strings.Repeat("a", 64), 90, 180}
	r, e := NewApplyReceipt(j, strings.Repeat("b", 64), strings.Repeat("c", 64), route)
	if e != nil || !r.ValidFor(j) {
		t.Fatal("valid receipt refused")
	}
	j.ApplyReceipt = r
	s := State{Format: 1, Revision: 2, Installed: old, Highest: next, Job: &j}
	base := State{Format: 1, Revision: 1, Installed: old, Highest: old}
	if !legal(base, s) {
		t.Fatal("acceptance refused")
	}
	j2 := j
	j2.Phase, j2.UpdatedUnix = Preparing, 1000 // ingress ticket expired; historical receipt remains valid
	two := s
	two.Revision++
	two.Job = &j2
	if !legal(s, two) {
		t.Fatal("historical receipt lost")
	}
	j2.ApplyReceipt = nil
	if legal(s, two) {
		t.Fatal("receipt removed")
	}
	swap := *r
	swap.ActorSHA = strings.Repeat("d", 64)
	swap.ReceiptSHA = swap.calculatedSHA()
	j2.ApplyReceipt = &swap
	if !swap.ValidFor(j2) || legal(s, two) {
		t.Fatal("rehashed mutation accepted")
	}
	j2.ApplyReceipt = r
	j2.ID = "abcdef1234567890abcdef1234567890"
	if r.ValidFor(j2) {
		t.Fatal("cross-job receipt accepted")
	}
	j2 = j
	j2.Next.ArtifactSHA256 = strings.Repeat("d", 64)
	if r.ValidFor(j2) {
		t.Fatal("wrong target receipt accepted")
	}
	j.ApplyReceipt = nil
	body, _ := json.Marshal(j)
	if strings.Contains(string(body), "ApplyReceipt") {
		t.Fatal("legacy canonical journal changed")
	}
}

func TestRouteEvidenceRejectsUntrustedSyntaxAndFreshness(t *testing.T) {
	base := RouteEvidence{"direct_tls_https_v1", "https://fixture.example", strings.Repeat("a", 64), 90, 180}
	if !base.ValidAt(100) {
		t.Fatal("good fixture invalid")
	}
	for _, origin := range []string{"http://fixture.example", "https://fixture.example/", "https://fixture.example:443", "https://user@fixture.example", "https://FIXTURE.example", "https://127.0.0.1", "https://fixture.example?x", "https://f..example"} {
		v := base
		v.Origin = origin
		if v.ValidAt(100) {
			t.Fatalf("bad origin accepted: %q", origin)
		}
	}
	v := base
	v.Kind = "header_only"
	if v.ValidAt(100) || base.ValidAt(180) || base.ValidAt(89) {
		t.Fatal("invalid kind/time")
	}
	v = base
	v.ExpiresUnix = 211
	if v.ValidAt(100) {
		t.Fatal("long-lived ticket")
	}
	v = base
	v.ProofSHA = strings.Repeat("0", 64)
	if v.ValidAt(100) {
		t.Fatal("empty proof")
	}
}
