//go:build linux

package hostclient

import (
	"strings"
	"testing"
)

func TestDaemonSelectionRequiresActualRootServiceGeneration(t *testing.T) {
	s := "Id=docker.service\nLoadState=loaded\nActiveState=active\nSubState=running\nNeedDaemonReload=no\nMainPID=123\nInvocationID=" + strings.Repeat("a", 32)
	if p, _, e := daemonUnit(s); e != nil || p != 123 {
		t.Fatal("active service")
	}
	for _, v := range []string{strings.Replace(s, "MainPID=123", "MainPID=1", 1), strings.Replace(s, "NeedDaemonReload=no", "NeedDaemonReload=yes", 1), s + "\nMainPID=123", strings.Replace(s, "docker.service", "other.service", 1), strings.Replace(s, "SubState=running", "SubState=exited", 1)} {
		if _, _, e := daemonUnit(v); e == nil {
			t.Fatal("untrusted daemon")
		}
	}
}
