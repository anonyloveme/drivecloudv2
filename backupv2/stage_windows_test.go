//go:build windows

package backupv2

import (
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestStageRejectsWindowsDirectAndParentJunction(t *testing.T) {
	p := t.TempDir()
	target := filepath.Join(p, "target")
	if e := os.Mkdir(target, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(filepath.Join(target, "child"), 0700); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(p, "junction")
	// Creation only, in the synthetic G-owned test fixture. Removal uses Go
	// and removes the exact junction path, never follows or recursively deletes.
	if e := exec.Command("cmd.exe", "/c", "mklink", "/J", link, target).Run(); e != nil {
		t.Skip("junction creation unavailable")
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	for _, path := range []string{link, filepath.Join(link, "child")} {
		if s, e := NewStage(path); e == nil {
			_ = s.Close()
			t.Fatal("junction accepted")
		}
	}
}
func TestStageWindowsProtectedACL(t *testing.T) {
	s := newStage(t)
	sd, e := windows.GetNamedSecurityInfo(s.path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		t.Fatal(e)
	}
	c, _, e := sd.Control()
	if e != nil || c&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("staging ACL not protected")
	}
}
