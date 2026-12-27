//go:build linux

package hostclient

import (
	"strings"
	"testing"
)

func TestOldStageRequiresExactExpectedIdentityAndAllEvidence(t *testing.T) {
	i := OldStageIdentity{"2.0.1", strings.Repeat("a", 40), strings.Repeat("b", 64)}
	e := oldStageEvidence{true, true, true, true, true, true, true, true, true, true, true, true, true, true, true, true}
	s := oldStageStatus{Phase: "staged_closed", Identity: i, Challenge: strings.Repeat("c", 64), Ready: true, Evidence: e}
	if !freshOldStage(s, i) {
		t.Fatal("valid stage fixture")
	}
	s.Evidence.RemoteWorkerParked = false
	if freshOldStage(s, i) {
		t.Fatal("missing parked worker")
	}
	s.Evidence = e
	s.Writes = true
	if freshOldStage(s, i) {
		t.Fatal("premature writes")
	}
	s.Writes = false
	s.Identity.Commit = strings.Repeat("d", 40)
	if freshOldStage(s, i) {
		t.Fatal("foreign generation")
	}
	s.Identity = i
	s.Phase = "promoted"
	s.Challenge = ""
	s.Ready = false
	s.Public = true
	s.Writes = true
	s.Boundary = strings.Repeat("e", 64)
	if !promotedOldStage(s, i, s.Boundary) || promotedOldStage(s, i, strings.Repeat("f", 64)) {
		t.Fatal("promotion receipt identity")
	}
}
func TestRestoredGenerationIndexPinsBirthAndArtifact(t *testing.T) {
	a := Observed{strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), "100/2/2026-01-01"}
	if restoredGenerationName(a) != restoredGenerationName(a) {
		t.Fatal("unstable")
	}
	b := a
	b.Process = "100/3/2026-01-01"
	c := a
	c.ArtifactSHA = strings.Repeat("d", 64)
	if restoredGenerationName(a) == restoredGenerationName(b) || restoredGenerationName(a) == restoredGenerationName(c) {
		t.Fatal("generation mismatch")
	}
}
