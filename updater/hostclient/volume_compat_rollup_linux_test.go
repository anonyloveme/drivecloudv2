//go:build linux

package hostclient

import "testing"

func TestKernelMountRootNSFS(t *testing.T) {
	row := []string{"1", "2", "0:4", "net:[4026531840]", "/run/docker/netns/test", "rw", "-", "nsfs", "nsfs", "rw"}
	r, e := KernelMountRoot(row)
	if e != nil || r != row[3] {
		t.Fatal("canonical namespace refused", e)
	}
	for _, bad := range []string{"net:[0]", "net:[01]", "net:[-1]", "net:[x]", "net:[18446744073709551616]", "unknown:[1]"} {
		row[3] = bad
		if _, e := KernelMountRoot(row); e == nil {
			t.Fatal("ambiguous namespace accepted")
		}
	}
	row[3] = "net:[1]"
	row[7] = "ext4"
	if _, e := KernelMountRoot(row); e == nil {
		t.Fatal("non-nsfs opaque root accepted")
	}
	m := map[string]bool{}
	if ObserveKernelMountKind(m, "0:4", "net:[1]") != nil || ObserveKernelMountKind(m, "0:4", "/") == nil {
		t.Fatal("mixed namespace/device mapping accepted")
	}
}

func TestCanonicalNamedInspectMounts(t *testing.T) {
	a := namedVolumeMount{dcMount: dcMount{Type: "volume", Source: "/test/a", Destination: "/a", RW: true}, Name: "alpha"}
	b := namedVolumeMount{dcMount: dcMount{Type: "volume", Source: "/test/b", Destination: "/b", RW: true}, Name: "beta"}
	if !canonicalNamedInspectMountsEqual([]namedVolumeMount{a, b}, []namedVolumeMount{b, a}) {
		t.Fatal("reordered Docker mount inventory rejected")
	}
	x := a
	x.Name = "changed"
	if canonicalNamedInspectMountsEqual([]namedVolumeMount{a, b}, []namedVolumeMount{x, b}) {
		t.Fatal("changed name accepted")
	}
	if canonicalNamedInspectMountsEqual([]namedVolumeMount{a, a}, []namedVolumeMount{a, a}) {
		t.Fatal("ambiguous destination accepted")
	}
}
