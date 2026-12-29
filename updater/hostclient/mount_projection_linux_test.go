//go:build linux

package hostclient

import (
	"strings"
	"testing"
)

func mockProjectedEntry(t *testing.T, s projectionSource, backing string) MountProjectionEntry {
	t.Helper()
	hash, parents, e := backingHashes(backing)
	if e != nil {
		t.Fatal(e)
	}
	return MountProjectionEntry{s.container, sha([]byte(s.mount.Destination)), sha([]byte(s.mount.Source)), "8:1", hash, parents, linuxDev(8, 1), 123}
}
func TestProjectedComponentOverlap(t *testing.T) {
	s := projectionSource{container: strings.Repeat("a", 64), mount: namedVolumeMount{dcMount: dcMount{Source: "/var/a", Destination: "/data"}}}
	target := mockProjectedEntry(t, s, "/root/app")
	for _, tc := range []struct {
		path string
		want bool
	}{{"/", true}, {"/root", true}, {"/root/app", true}, {"/root/app/db", true}, {"/root/apple", false}, {"/other", false}} {
		got := mockProjectedEntry(t, s, tc.path)
		if projectedOverlap(target, got) != tc.want {
			t.Fatal(tc.path)
		}
		got.Dev = "8:2"
		if projectedOverlap(target, got) {
			t.Fatal("different device")
		}
	}
}
func TestProjectionExactCompleteEntries(t *testing.T) {
	m := namedVolumeMount{dcMount: dcMount{Type: "bind", Source: "/home/opaque", Destination: "/mnt"}}
	id := strings.Repeat("a", 64)
	rows := []topologyRow{{ID: id, State: "running", InspectMounts: []namedVolumeMount{m}}}
	digest := strings.Repeat("b", 64)
	good := mockProjectedEntry(t, projectionSource{id, m, false}, "/opaque")
	for _, tc := range []struct {
		name   string
		mutate func(*MountProjection)
	}{
		{"valid", func(*MountProjection) {}},
		{"missing", func(p *MountProjection) { p.Entries = []MountProjectionEntry{} }},
		{"extra", func(p *MountProjection) { p.Entries = append(p.Entries, good) }},
		{"digest", func(p *MountProjection) { p.InventorySHA = strings.Repeat("c", 64) }},
		{"source", func(p *MountProjection) { p.Entries[0].SourceSHA = strings.Repeat("c", 64) }},
		{"destination", func(p *MountProjection) { p.Entries[0].DestinationSHA = strings.Repeat("c", 64) }},
		{"inode", func(p *MountProjection) { p.Entries[0].Inode = 0 }},
		{"wrong dev", func(p *MountProjection) { p.Entries[0].Dev = "8:2" }},
		{"invalid ancestry", func(p *MountProjection) { p.Entries[0].BackingAncestors = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := MountProjection{1, digest, []MountProjectionEntry{good}}
			tc.mutate(&p)
			_, e := validateProjection(rows, digest, p)
			if (e == nil) != (tc.name == "valid") {
				t.Fatalf("unexpected result: %v", e)
			}
		})
	}
}
func TestProjectionInactiveAndOmittedVolumeState(t *testing.T) {
	m := namedVolumeMount{dcMount: dcMount{Type: "volume", Source: "/var/lib/docker/volumes/x/_data", Destination: "/data"}, Name: "x"}
	rows := []topologyRow{{ID: strings.Repeat("a", 64), State: "exited", InspectMounts: []namedVolumeMount{m}}}
	if src, e := inventorySources(rows); e != nil || len(src) != 0 {
		t.Fatal("inactive explicit must not resolve")
	}
	rows[0].OmittedVolumeDestinations = []string{"/data"}
	if _, e := inventorySources(rows); e == nil {
		t.Fatal("missing stock generation")
	}
	rows[0].InspectState.StartedAt = "1970-01-01T00:00:00Z"
	if src, e := inventorySources(rows); e != nil || len(src) != 1 || !src[0].omitted {
		t.Fatal("inactive omitted witness dropped")
	}
	rows[0].State = "running"
	rows[0].OmittedVolumeDestinations = nil
	if src, e := inventorySources(rows); e != nil || len(src) != 1 {
		t.Fatal("active mount dropped")
	}
	rows[0].InspectMounts[0].Source = ""
	if _, e := inventorySources(rows); e == nil {
		t.Fatal("empty active source accepted")
	}
}
