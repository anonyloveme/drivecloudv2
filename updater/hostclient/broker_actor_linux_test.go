//go:build linux

package hostclient

import "testing"

func TestWorkerNamespaceAndHeldFDIdentity(t *testing.T) {
	a, b, c, old := FileID{1, 10}, FileID{1, 11}, FileID{1, 12}, FileID{1, 99}
	all := []FileID{a, b, c}
	for _, x := range []struct {
		want, seen, fd []FileID
		ok             bool
	}{{all, all, []FileID{c, a, b}, true}, {[]FileID{a}, []FileID{a}, []FileID{a}, true}, {all, []FileID{old, b, c}, all, false}, {all, all, []FileID{old, b, c}, false}, {all, all, []FileID{a, b}, false}, {[]FileID{a, a}, []FileID{a, a}, []FileID{a}, false}, {[]FileID{{}}, []FileID{{}}, []FileID{{}}, false}, {nil, nil, nil, false}} {
		if allWorkerRootsHeld(x.want, x.seen, x.fd) != x.ok {
			t.Fatal("stale or aliased worker root acceptance")
		}
	}
}
