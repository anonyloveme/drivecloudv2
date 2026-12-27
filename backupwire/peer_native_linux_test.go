//go:build linux

package backupwire

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestNativeScopedPeers(t *testing.T) {
	rt := os.Getenv("DC_BQA_ROOT")
	if rt == "" {
		t.Skip("needs private disposable fixture")
	}
	if !strings.HasPrefix(rt, "/run/drivecloud-bqa-") || filepath.Dir(rt) != "/run" {
		t.Fatal("unexpected fixture path")
	}
	sock := filepath.Join(rt, "peer-test", "backup-operator.sock")
	mode := os.Getenv("DC_PEER_MODE")
	if mode == "server" {
		if os.Geteuid() != 65532 {
			return
		}
		l, e := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
		if e != nil {
			t.Fatal(e)
		}
		defer l.Close()
		os.Chmod(sock, 0660)
		for n := 0; n < 2; n++ {
			l.SetDeadline(time.Now().Add(12 * time.Second))
			c, e := l.AcceptUnix()
			if e != nil {
				t.Fatal(e)
			}
			c.SetDeadline(time.Now().Add(4 * time.Second))
			if !RootPeer(c) {
				c.Close()
				continue
			}
			e = Serve(context.Background(), c, func() bool { return true }, Actions{State: func() string { return "ready" }})
			c.Close()
			if e != nil {
				t.Fatal(e)
			}
		}
		return
	}
	if mode == "client" {
		c, e := net.DialUnix("unix", nil, &net.UnixAddr{Name: sock, Net: "unix"})
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		if _, e = State(c, func() bool { return true }); e == nil {
			t.Fatal("unprivileged peer admitted")
		}
		return
	}
	if os.Geteuid() != 0 {
		t.Fatal("only private root orchestrator")
	}
	dir := filepath.Dir(sock)
	if e := os.Mkdir(dir, 0770); e != nil {
		t.Fatal(e)
	}
	defer os.Remove(dir)
	if os.Chown(dir, 0, 65532) != nil || os.Chmod(dir, 0770) != nil {
		t.Fatal("fixture permission")
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	spawn := func(mode string) *exec.Cmd {
		cmd := exec.Command(exe, "-test.run", "^TestNativeScopedPeers$")
		cmd.Env = append(os.Environ(), "DC_PEER_MODE="+mode)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65532, Gid: 65532, NoSetGroups: false}}
		return cmd
	}
	server := spawn("server")
	if e = server.Start(); e != nil {
		t.Fatal(e)
	}
	defer server.Process.Kill()
	end := time.Now().Add(4 * time.Second)
	for {
		st, e := os.Lstat(sock)
		if e == nil && st.Mode()&os.ModeSocket != 0 && st.Mode().Perm() == 0660 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("no fixture socket")
		}
		time.Sleep(20 * time.Millisecond)
	}
	c, e := net.DialUnix("unix", nil, &net.UnixAddr{Name: sock, Net: "unix"})
	if e != nil {
		t.Fatal(e)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if !ExactServicePeer(c, server.Process.Pid, 65532, 65532) || ExactServicePeer(c, os.Getpid(), 65532, 65532) {
		t.Fatal("wrong kernel PID acceptance")
	}
	if state, e := State(c, func() bool { return true }); e != nil || state != "ready" {
		t.Fatal("root-only handshake")
	}
	c.Close()
	if out, e := spawn("client").CombinedOutput(); e != nil {
		t.Fatalf("unprivileged check: %v %s", e, out)
	}
	if e = server.Wait(); e != nil {
		t.Fatal(e)
	}
	t.Log("kernel-pinned PID+UID+GID matched, wrong PID refused, same group non-root client denied; no production sockets")
}
