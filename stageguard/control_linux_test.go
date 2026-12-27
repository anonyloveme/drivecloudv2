//go:build linux

package stageguard

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStageGuardActualUnixPeerRootOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.sock")
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	accepted := make(chan *net.UnixConn, 1)
	go func() {
		c, e := l.AcceptUnix()
		if e == nil {
			accepted <- c
		}
	}()
	c, e := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	select {
	case v := <-accepted:
		defer v.Close()
		if rootPeer(v) != (os.Geteuid() == 0 && os.Getegid() == 0) {
			t.Fatal("peer credential mismatch")
		}
	case <-time.After(time.Second):
		t.Fatal("accept timeout")
	}
}
