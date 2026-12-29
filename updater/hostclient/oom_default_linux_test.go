//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOOMDefaultRepresentation(t *testing.T) {
	for _, private := range []bool{false, true} {
		p := testCandidate(private)
		created := mockInspectCandidate(&p)
		pin := CandidatePin{p, created.ID}
		if !pin.matches(created) {
			t.Fatal("bad created fixture")
		}
		type change struct {
			key    string
			value  any
			delete bool
			valid  bool
		}
		cases := []change{
			{"OomKillDisable", nil, false, true},
			{"OomKillDisable", false, false, true},
			{"OomKillDisable", true, false, false},
			{"OomKillDisable", "false", false, false},
			{"OomKillDisable", 0, false, false},
			{"OomKillDisable", []any{false}, false, false},
			{"OomKillDisable", map[string]any{"Enabled": false}, false, false},
			{"OomKillDisable", nil, true, false},
			{"OomScoreAdj", -1000, false, false},
			// The separately approved private profile is unlimited; the offline
			// profile remains hard-limited, and neither permits a changed value.
			{"Memory", 0, false, private},
			{"Memory", 1, false, false},
			{"MemorySwap", -1, false, false},
			{"MemorySwap", 0, false, private},
			{"MemorySwap", 1, false, false},
			{"NanoCpus", 0, false, private},
			{"NanoCpus", 1, false, false},
			{"PidsLimit", 0, false, false},
			{"PidsLimit", 128, false, !private},
			{"PidsLimit", 256, false, private},
			{"ReadonlyRootfs", false, false, false},
			{"Privileged", true, false, false},
		}
		for _, tc := range cases {
			var h map[string]any
			if json.Unmarshal(created.HostConfig, &h) != nil {
				t.Fatal("fixture")
			}
			if tc.delete {
				delete(h, tc.key)
			} else {
				h[tc.key] = tc.value
			}
			w := created
			w.HostConfig, _ = json.Marshal(h)
			dg, e := w.digest()
			if (e == nil && dg == p.SpecSHA && pin.matches(w)) != tc.valid {
				t.Errorf("unexpected transition %s %v", tc.key, tc.value)
			}
			if tc.key == "OomKillDisable" && !tc.valid && (e == nil || dg != "") {
				t.Errorf("invalid OOM setting got a digest: %v", tc.value)
			}
		}
		for _, key := range []string{"OomKillDisable", "oomkilldisable", "OOMKillDisable"} {
			w := created
			w.HostConfig = json.RawMessage(strings.TrimSuffix(string(created.HostConfig), "}") + "," + strconv.Quote(key) + ":true}")
			if _, e := w.digest(); e == nil || pin.matches(w) {
				t.Fatal("duplicate variant accepted", key)
			}
		}
		// Non-canonical key alone is not a valid present field.
		w := created
		w.HostConfig = json.RawMessage(strings.Replace(string(created.HostConfig), `"OomKillDisable"`, `"oomkilldisable"`, 1))
		if _, e := w.digest(); e == nil || pin.matches(w) {
			t.Fatal("case alias accepted")
		}
	}
}

func TestObserveAllowsOnlyOOMDefaultTransition(t *testing.T) {
	f := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	before, e := f.d.Observe(ctx, f.p)
	if e != nil {
		t.Fatal("created fixture", e)
	}
	f.mu.Lock()
	f.c.HostConfig = json.RawMessage(strings.Replace(string(f.c.HostConfig), `"OomKillDisable":false`, `"OomKillDisable":null`, 1))
	f.mu.Unlock()
	if after, e := f.d.Observe(ctx, f.p); e != nil || after != before {
		t.Fatal("running default transition rejected", e)
	}
	f.mu.Lock()
	f.c.HostConfig = json.RawMessage(strings.Replace(string(f.c.HostConfig), `"OomKillDisable":null`, `"OomKillDisable":true`, 1))
	f.mu.Unlock()
	if _, e := f.d.Observe(ctx, f.p); e == nil {
		t.Fatal("disabled OOM killer allowed")
	}
}
