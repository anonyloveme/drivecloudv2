//go:build linux

package writers

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDurableStateRequiresCanonicalAndNonreplayedJobs(t *testing.T) {
	m := marker{1, identity{strings.Repeat("a", 32), strings.Repeat("b", 64)}, []identity{}}
	b, _ := json.Marshal(m)
	if x, e := stateFrom(b); e != nil || x.Current != m.Current {
		t.Fatal(x, e)
	}
	if _, e := stateFrom(append(b, '\n')); e == nil {
		t.Fatal("accepted noncanonical")
	}
	m.Consumed = append(m.Consumed, m.Current)
	b, _ = json.Marshal(m)
	if _, e := stateFrom(b); e == nil {
		t.Fatal("accepted reused job")
	}
	m.Consumed = nil
	b, _ = json.Marshal(m)
	if _, e := stateFrom(b); e == nil {
		t.Fatal("accepted missing history")
	}
}

func TestPeerCredentialActuallyRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sock")
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	c, e := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	p, e := l.AcceptUnix()
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	if rootPeer(p) != (os.Geteuid() == 0 && os.Getegid() == 0) {
		t.Fatal("peer UID enforced incorrectly")
	}
}
