//go:build linux

package hostclient

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestCandidateGoldenTrust(t *testing.T) {
	a := testCandidate(false)
	c := mockInspectCandidate(&a)
	g, _ := json.Marshal(c)
	g = bytes.ReplaceAll(g, []byte(a.Job), []byte("@JOB@"))
	g = bytes.ReplaceAll(g, []byte(a.ArtifactSHA), []byte("@ARTIFACT_SHA@"))
	got, e := RenderCandidateSpec(a, g, sha(g))
	if e != nil || got.SpecSHA != a.SpecSHA {
		t.Fatal("unexpected trusted render", e)
	}
	if _, e = RenderCandidateSpec(a, g, strings.Repeat("a", 64)); e == nil {
		t.Fatal("accepted different template")
	}
	bad := bytes.ReplaceAll(g, []byte("@JOB@"), []byte("@ARBITRARY@"))
	if _, e = RenderCandidateSpec(a, bad, sha(bad)); e == nil {
		t.Fatal("accepted unrecognized substitution")
	}
	b := a
	b.Job = strings.Repeat("b", 32)
	b.Control = b.root() + "/trial-control"
	next, e := RenderCandidateSpec(b, g, sha(g))
	if e != nil || next.SpecSHA == a.SpecSHA {
		t.Fatal("runtime not bound to next job", e)
	}
}
