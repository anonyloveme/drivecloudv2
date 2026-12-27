//go:build linux

package stageguard

import (
	"bufio"
	"bytes"
	"context"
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

func nativeStageExchange(path string, req Request) (Response, error) {
	var out Response
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		return out, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	raw, err := json.Marshal(req)
	if err != nil {
		return out, err
	}
	if _, err = conn.Write(append(raw, '\n')); err != nil {
		return out, err
	}
	raw, err = bufio.NewReaderSize(conn, 8193).ReadSlice('\n')
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(raw, &out)
	return out, err
}

func TestNativeStageFixtureChild(t *testing.T) {
	if os.Getenv("DC_SYNTHETIC_STAGE_CHILD") != "1" {
		t.Skip("child only")
	}
	if os.Getuid() != 65532 || os.Getgid() != 65532 {
		t.Fatal("child uid")
	}
	if os.Getpid() != 1 {
		t.Fatal("isolated pid namespace required")
	}
	id := Identity{Version: "synthetic", Commit: "fixture", MigrationDigest: strings.Repeat("b", 64)}
	// These booleans are synthetic; this binary has no application/TG storage.
	gate, err := New(id, func(context.Context) Evidence { return Evidence{} }, func(context.Context) error { return fmt.Errorf("fixture never promotes") })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	control, err := StartControl(ctx, gate)
	if err != nil {
		t.Fatal(err)
	}
	// Service UID is permitted filesystem socket access, but is not root.
	if _, err = nativeStageExchange(ControlSocket, Request{Command: "status"}); err == nil {
		t.Fatal("unprivileged service received response")
	}
	var b [1]byte
	if _, err = io.ReadFull(os.Stdin, b[:]); err != nil || b[0] != 'x' {
		t.Fatal("control pipe")
	}
	cancel()
	control.Close()
	stopCtx, done := context.WithTimeout(context.Background(), 3*time.Second)
	defer done()
	if err = control.Wait(stopCtx); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(ControlSocket); !os.IsNotExist(err) {
		t.Fatal("socket left behind")
	}
}

func TestNativeStageRootAcrossPIDNamespace(t *testing.T) {
	if os.Getenv("DC_SYNTHETIC_FENCE_ROOT") != "1" || os.Geteuid() != 0 {
		t.Skip("explicit root fixture required")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "app", "control")
	if e := os.Chmod(root, 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(dir, 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(filepath.Dir(dir), 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.Chown(dir, 0, 65532); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(dir, 0770); e != nil {
		t.Fatal(e)
	}
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(self)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "fixture"), b, 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(filepath.Join(root, "fixture"), 0755); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/fixture", "-test.run=^TestNativeStageFixtureChild$", "-test.v")
	cmd.Dir = "/"
	cmd.Env = []string{"DC_SYNTHETIC_STAGE_CHILD=1"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Chroot: root, Cloneflags: syscall.CLONE_NEWPID, Credential: &syscall.Credential{Uid: 65532, Gid: 65532, Groups: []uint32{65532}}}
	var log bytes.Buffer
	cmd.Stdout = &log
	cmd.Stderr = &log
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	finished := false
	defer func() {
		if !finished {
			cancel()
			in.Close()
			cmd.Wait()
		}
	}()
	sock := filepath.Join(dir, "stage.sock")
	ready := false
	for t0 := time.Now(); time.Since(t0) < 5*time.Second; {
		if info, e := os.Lstat(sock); e == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0660 {
			ready = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ready {
		t.Fatal("fixture listener not ready")
	}
	response, e := nativeStageExchange(sock, Request{Command: "status"})
	if e != nil || !response.OK || response.Status.Phase != "staged_closed" || response.Status.ReadyForPrivatePromotion || response.Status.PublicHTTPAdmitted {
		t.Fatal("root peer status did not preserve staged closed state", e)
	}
	fmt.Fprint(in, "x")
	in.Close()
	e = cmd.Wait()
	finished = true
	if e != nil {
		t.Fatal(e, log.String())
	}
}
