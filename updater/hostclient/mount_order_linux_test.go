//go:build linux

package hostclient

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// Docker GetMountPoints returned a map iteration order until Moby #53534.
// Same independently captured exact mount set must have one pin; no other
// runtime field may be normalized away.
func TestObservedMountSetCanonical(t *testing.T) {
	variants := []CandidatePlan{testCandidate(false), testCandidate(true), testCandidate(true)}
	p := &variants[2]
	p.Backup = CandidateBackupCaps{Enabled: true, ArtifactSHA: p.ArtifactSHA, StageDev: 3, StageInode: 4, StageMountID: 5, CapacityBytes: 128 << 20, DBMaxBytes: 8 << 20, WALReserveBytes: 72 << 20, ChunkBytes: 1 << 20, PolicyDev: 1, PolicyInode: 7}
	for _, p := range variants {
		c := mockInspectCandidate(&p)
		if !p.valid() || !(CandidatePin{p, c.ID}).matches(c) {
			t.Fatal("bad original candidate")
		}
		orig := slices.Clone(c.Mounts)
		if len(orig) != 3 && len(orig) != 6 && len(orig) != 8 {
			t.Fatal("bad test mount count")
		}
		// All rotations, also reversed. No mutation of caller-owned input,
		// and every observed permutation still passes full independent pins.
		for i := 0; i < len(orig); i++ {
			for _, reverse := range []bool{false, true} {
				w := c
				w.Mounts = append(slices.Clone(orig[i:]), orig[:i]...)
				if reverse {
					slices.Reverse(w.Mounts)
				}
				saved := slices.Clone(w.Mounts)
				if got, e := w.digest(); e != nil || got != p.SpecSHA || !(CandidatePin{p, w.ID}).matches(w) || !slices.Equal(saved, w.Mounts) || !slices.Equal(orig, c.Mounts) {
					t.Fatalf("only observation order changed: %d/%t", i, reverse)
				}
			}
		}
		for _, mut := range []string{"source", "type", "rw", "propagation", "destination", "config", "configured-order", "argv", "missing", "extra"} {
			w := c
			w.Mounts = slices.Clone(orig)
			switch mut {
			case "source":
				w.Mounts[0].Source += "-other"
			case "type":
				w.Mounts[0].Type = "volume"
			case "rw":
				w.Mounts[0].RW = !w.Mounts[0].RW
			case "propagation":
				w.Mounts[0].Propagation = "rshared"
			case "destination":
				w.Mounts[0].Destination += "-other"
			case "config":
				var x map[string]any
				if json.Unmarshal(w.Config, &x) != nil {
					t.Fatal("fixture")
				}
				x["WorkingDir"] = "/other"
				w.Config, _ = json.Marshal(x)
			case "configured-order":
				var x map[string]any
				if json.Unmarshal(w.HostConfig, &x) != nil {
					t.Fatal("fixture")
				}
				m := x["Mounts"].([]any)
				slices.Reverse(m)
				w.HostConfig, _ = json.Marshal(x)
			case "argv":
				w.Args = append(slices.Clone(w.Args), "--other")
			case "missing":
				w.Mounts = w.Mounts[1:]
			case "extra":
				w.Mounts = append(w.Mounts, dcMount{Type: "bind", Source: "/var/other", Destination: "/unexpected", Propagation: "rprivate", RW: true})
			}
			got, e := w.digest()
			if e == nil && got == p.SpecSHA || (CandidatePin{p, w.ID}).matches(w) {
				t.Errorf("mutation passed: %s", mut)
			}
		}
		for _, bad := range []string{orig[0].Destination, orig[0].Destination + "/nested", "/app", "/", "relative", "/app//unclean", "/app/../root", "/app/" + string(rune(0))} {
			w := c
			w.Mounts = append(slices.Clone(orig), dcMount{Type: "bind", Source: "/var/other", Destination: bad, Propagation: "rprivate", RW: true})
			if h, e := w.digest(); e == nil || h != "" {
				t.Errorf("ambiguous destination accepted: %q", bad)
			}
		}
		// Similar prefix without a path separation is not nested.
		w := c
		w.Mounts = append(slices.Clone(orig), dcMount{Type: "bind", Source: "/other", Destination: orig[0].Destination + "-sibling", RW: true, Propagation: "rprivate"})
		if h, e := w.digest(); e != nil || h == p.SpecSHA || strings.TrimSpace(h) == "" {
			t.Fatal("distinct mount mishandled")
		}
	}
}
