//go:build linux

package writers

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Run only on an explicitly selected disposable native fixture as root. The
// unprivileged child sees an empty chroot with its own control bind and ELF,
// never the host /app/control. This package doesn't import application storage.
func TestNativeFixtureChild(t *testing.T) {
	if os.Getenv("DC_SYNTHETIC_FENCE_CHILD") != "1" {
		t.Skip("child only")
	}
	if os.Getuid() != 65532 || os.Getgid() != 65532 {
		t.Fatal("child uid")
	}
	if e := InitFromEnv(); e != nil {
		t.Fatal(e)
	}
	ConfigureHooks(func() bool { return true }, func() bool { return true })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if e := StartControl(ctx); e != nil {
		t.Fatal(e)
	}
	var b [1]byte
	if _, e := io.ReadFull(os.Stdin, b[:]); e != nil || b[0] != 'x' {
		t.Fatal("control pipe")
	}
	cancel()
	stop := time.Now().Add(4 * time.Second)
	for time.Now().Before(stop) {
		if _, e := os.Lstat(Socket); os.IsNotExist(e) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("control socket not released")
}
func TestNativeRootServicePeerAndDurableRestart(t *testing.T) {
	if os.Getenv("DC_SYNTHETIC_FENCE_ROOT") != "1" || os.Geteuid() != 0 {
		t.Skip("explicit root fixture required")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "app", "control")
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(dir, 0, 65532); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0770); err != nil {
		t.Fatal(err)
	}
	markerPath := filepath.Join(dir, "writers-state.json")
	if err := os.WriteFile(markerPath, []byte("{\"protocol\":1,\"current\":{\"job_id\":\"\",\"artifact_sha256\":\"\"},\"consumed\":[]}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(markerPath, 65532, 65532); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "fixture"), exe, 0755); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "writers.sock")
	start := func() func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		cmd := exec.CommandContext(ctx, "/fixture", "-test.run=^TestNativeFixtureChild$", "-test.v")
		cmd.Dir = "/"
		cmd.Env = []string{"DRIVE_WRITER_CONTROL=1", "DC_SYNTHETIC_FENCE_CHILD=1"}
		cmd.SysProcAttr = &syscall.SysProcAttr{Chroot: root, Cloneflags: syscall.CLONE_NEWPID, Credential: &syscall.Credential{Uid: 65532, Gid: 65532, Groups: []uint32{65532}}}
		var log bytes.Buffer
		cmd.Stdout = &log
		cmd.Stderr = &log
		in, err := cmd.StdinPipe()
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if err = cmd.Start(); err != nil {
			cancel()
			t.Fatal(err)
		}
		finished := false
		cleanup := func() {
			if finished {
				return
			}
			finished = true
			fmt.Fprint(in, "x")
			in.Close()
			e := cmd.Wait()
			cancel()
			if e != nil {
				t.Errorf("fixture: %v %s", e, log.String())
			}
		}
		t.Cleanup(cleanup)
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			if x, e := os.Lstat(sock); e == nil && x.Mode()&os.ModeSocket != 0 && x.Mode().Perm() == 0660 {
				return cleanup
			}
			time.Sleep(10 * time.Millisecond)
		}
		cleanup()
		t.Fatalf("no ready listener: %s", log.String())
		return nil
	}
	call := func(r Request) Response {
		c, e := net.DialTimeout("unix", sock, 2*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		var hdr [4]byte
		raw, _ := json.Marshal(r)
		binary.BigEndian.PutUint32(hdr[:], uint32(len(raw)))
		if _, e = c.Write(append(hdr[:], raw...)); e != nil {
			t.Fatal(e)
		}
		if _, e = io.ReadFull(c, hdr[:]); e != nil {
			t.Fatal(e)
		}
		n := binary.BigEndian.Uint32(hdr[:])
		if n == 0 || n > 4096 {
			t.Fatal("frame")
		}
		b := make([]byte, n)
		if _, e = io.ReadFull(c, b); e != nil {
			t.Fatal(e)
		}
		var x Response
		if e = json.Unmarshal(b, &x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	stop := start()
	id := strings.Repeat("a", 32)
	sha := strings.Repeat("b", 64)
	if s := call(Request{1, "status", "", ""}); !s.OK || s.Fenced {
		t.Fatal(s)
	}
	if s := call(Request{1, "fence", id, sha}); !s.OK || !s.Fenced {
		t.Fatal(s)
	}
	if s := call(Request{1, "status", id, sha}); !s.OK || !s.ReadyToStop || !s.TelegramSessionMayFlush || s.Coverage[Telegram] {
		t.Fatal(s)
	}
	stop()
	stop = start()
	if s := call(Request{1, "status", id, sha}); !s.OK || !s.Fenced || !s.ReadyToStop {
		t.Fatal(s)
	}
	if s := call(Request{1, "release", id, sha}); !s.OK || s.Fenced {
		t.Fatal(s)
	}
	stop()
	stop = start()
	if s := call(Request{1, "fence", id, sha}); s.OK || s.Error != "writer_job_replay" {
		t.Fatal(s)
	}
	stop()
}
