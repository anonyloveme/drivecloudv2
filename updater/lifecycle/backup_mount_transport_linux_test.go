//go:build linux

package lifecycle

import (
	"encoding/json"
	"strings"
	up "telecloud/updater"
	b "telecloud/updater/backuparm"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
	"testing"
)

func TestBackupMountTransportActions(t *testing.T) {
	h := strings.Repeat("a", 64)
	j := strings.Repeat("b", 32)
	target := tx.Identity{Sequence: 8, Version: "2.0.8", Commit: strings.Repeat("c", 40), Schema: 1, ManifestSHA256: h, ArtifactSHA256: h, ArtifactBytes: 1024}
	binding := projectionBinding{StateSHA: h, ProfileSHA: h, ExtensionSHA: h, ActorSHA: h, CredentialSHA: h, BootID: "00000000-0000-0000-0000-000000000000", SupervisorSHA: h, Revision: 1, SupervisorDev: 1, SupervisorIno: 1, Job: j, Phase: string(tx.Preparing)}
	r := backupMountTransportRequest{1, binding, backupMountParent{99, 1, 1, 1}, b.HostMountRequest{Kind: b.HostMountVisibility, Job: j, Target: target}, h, 100, 120}
	if !backupMountRequestOK(r, 101) {
		t.Fatal("visibility")
	}
	r.Binding.Phase = string(tx.Accepted)
	if backupMountRequestOK(r, 101) {
		t.Fatal("visibility before Preparing")
	}
	r.Binding.Phase = string(tx.Preparing)
	r.Request.Kind = b.HostMountCarry
	if !backupMountRequestOK(r, 101) {
		t.Fatal("carry")
	}
	r.Request.Kind = b.HostMountStage
	if backupMountRequestOK(r, 101) {
		t.Fatal("wrong phase")
	}
	r.Binding.Phase = string(tx.TrialPending)
	if !backupMountRequestOK(r, 101) {
		t.Fatal("trial stage")
	}
	if backupMountRequestOK(r, 120) {
		t.Fatal("expired")
	}
	r.Request.Job = strings.Repeat("c", 32)
	if backupMountRequestOK(r, 101) {
		t.Fatal("other job")
	}
	r.Request.Job = j
	raw, _ := json.Marshal(r)
	raw = append(raw[:len(raw)-1], []byte(`,"Path":"/arbitrary"}`)...)
	var got backupMountTransportRequest
	if up.CanonicalDecode(raw, &got) == nil {
		t.Fatal("unknown path field")
	}
}

func TestStageGrantBindsRuntimeIntentData(t *testing.T) {
	h := strings.Repeat("a", 64)
	target := tx.Identity{Sequence: 8, Version: "2.0.8", Commit: strings.Repeat("c", 40), Schema: 1, ManifestSHA256: h, ArtifactSHA256: h, ArtifactBytes: 1024}
	intent := hc.RuntimeIntent{Next: target, Old: hc.RuntimeBinding{Data: hc.DirPin{Path: "/var/lib/example/data", Dev: 11, Ino: 12}}}
	base := b.Provision{Target: target, DBPath: "/var/lib/example/data", DBDev: 11, DBInode: 12}
	if !stageGrantMatches(intent, base) {
		t.Fatal("matching protected identity rejected")
	}
	for name, change := range map[string]func(*b.Provision){
		"path":   func(g *b.Provision) { g.DBPath += "-other" },
		"device": func(g *b.Provision) { g.DBDev++ },
		"inode":  func(g *b.Provision) { g.DBInode++ },
		"target": func(g *b.Provision) { g.Target.Version = "2.0.9" },
	} {
		t.Run(name, func(t *testing.T) {
			g := base
			change(&g)
			if stageGrantMatches(intent, g) {
				t.Fatal("mismatched grant accepted")
			}
		})
	}
}
