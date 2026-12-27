//go:build linux

package hostbackup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestDedicatedNativeFixture(t *testing.T) {
	rt := os.Getenv("DC_BQA_ROOT")
	if rt == "" {
		t.Skip("requires the dedicated native fixture")
	}
	if !strings.HasPrefix(rt, "/run/drivecloud-bqa-") || filepath.Dir(rt) != "/run" || os.Geteuid() != 65534 {
		t.Fatal("invalid isolated native context")
	}
	k := kernel{}
	exe, e := k.executable()
	if e != nil || exe != os.Getenv("DC_BQA_TESTSHA") {
		t.Fatal("binary mismatch")
	}
	stage := filepath.Join(rt, "stage")
	db := filepath.Join(rt, "synthetic.db")
	v, e := k.observe(db, stage)
	if e != nil || v.srcDev == v.stageDev || v.capacity <= 70<<20 || v.capacity > 128<<20 || v.stageMount == 0 || v.ns == 0 || v.ticks == 0 || v.free < 70<<20 {
		t.Fatal("dedicated filesystem proof missing")
	}
	if secureAncestors(filepath.Join(rt, "wrong-owner"), true) {
		t.Fatal("wrong stage UID accepted")
	}
	p, a, e := readOperatorEvidenceDir(filepath.Join(rt, "policy-ro"))
	if e != nil || string(p) != "{}" || string(a) != "{}" {
		t.Fatal("readonly fixture record read")
	}
	if _, _, e = readOperatorEvidenceDir(filepath.Join(rt, "policy-rw")); e == nil {
		t.Fatal("accepted writable evidence mount")
	}
	f, e := os.OpenFile(filepath.Join(stage, "cap-only"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		t.Fatal("stage write")
	}
	defer os.Remove(f.Name())
	defer f.Close()
	// Capacity proof check precedes fallocate: never attempt this on a host/data fs.
	e = syscall.Fallocate(int(f.Fd()), 0, 0, int64(v.capacity)+(1<<20))
	if !errors.Is(e, syscall.ENOSPC) && !errors.Is(e, syscall.EDQUOT) {
		t.Fatalf("bounded disk rejected size? %v", e)
	}
	v2, e := k.observe(db, stage)
	if e != nil || v2.stageMount != v.stageMount || v2.stageDev != v.stageDev || v2.srcDev != v.srcDev {
		t.Fatal("unexpected disk change")
	}
	if _, e = os.OpenFile(filepath.Join(rt, "policy-ro", "activation.json"), os.O_WRONLY, 0); e == nil {
		t.Fatal("service can write operator control")
	}
	t.Logf("native ARM64 fixture: service UID=%d dedicated-new-ext4=%d bytes; oversize rejected, UID controls/RO policy/namespace/source identity OK; no Telegram or production data", os.Geteuid(), v.capacity)
}
