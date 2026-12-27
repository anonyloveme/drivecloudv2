//go:build linux

package backuparm

import (
	"bufio"
	"context"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func TestNamespacePeerHelper(t *testing.T) {
	if os.Getenv("DC_VIS_HELP") != "1" {
		t.Skip("child")
	}
	os.Stdout.WriteString("READY\n")
	io.Copy(io.Discard, os.Stdin)
}
func daemonFixture(t *testing.T, base string, private bool) func(context.Context) (DockerMountPeer, error) {
	t.Helper()
	exe := base + "/dockerd"
	args := []string{"-test.run", "^TestNamespacePeerHelper$"}
	var cmd *exec.Cmd
	if private {
		cmd = exec.Command("/usr/bin/unshare", append([]string{"--mount", "--propagation", "private", exe}, args...)...)
	} else {
		cmd = exec.Command(exe, args...)
	}
	cmd.Env = []string{"DC_VIS_HELP=1", "PATH=/usr/bin:/bin", "GOMAXPROCS=1"}
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	out, e := cmd.StdoutPipe()
	if e != nil || cmd.Start() != nil {
		t.Fatal("daemon fixture spawn")
	}
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	ln, e := bufio.NewReader(out).ReadString('\n')
	if e != nil || ln != "READY\n" {
		t.Fatal("daemon fixture readiness")
	}
	var z unix.Stat_t
	if unix.Stat(exe, &z) != nil {
		t.Fatal("stat exe")
	}
	pid := cmd.Process.Pid
	bb, e := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if e != nil {
		t.Fatal(e)
	}
	a := strings.Fields(string(bb[strings.LastIndexByte(string(bb), ')')+1:]))
	k, _ := strconv.ParseUint(a[19], 10, 64)
	p := DockerMountPeer{pid, k, uint64(z.Dev), z.Ino}
	return func(context.Context) (DockerMountPeer, error) { return p, nil }
}
