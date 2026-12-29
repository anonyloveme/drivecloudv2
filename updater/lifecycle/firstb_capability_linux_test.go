//go:build linux

package lifecycle

import (
	"encoding/base64"
	"strings"
	tx "telecloud/updater/transaction"
	"testing"
)

func firstBTestFixture() firstBCapabilityExtension {
	base := tx.Identity{Sequence: 2, Version: "2.0.2", Commit: h(40, "a"), Schema: 1, ManifestSHA256: h(64, "a"), ArtifactSHA256: h(64, "b"), ArtifactBytes: 65536}
	target := tx.Identity{Sequence: 8, Version: "2.0.8", Commit: h(40, "c"), Schema: 1, ManifestSHA256: h(64, "c"), ArtifactSHA256: h(64, "d"), ArtifactBytes: 65536}
	return firstBCapabilityExtension{Format: 1, Purpose: "signed_first_b_backup_capability_v1", Base: base, FirstB: target, ForwardRecordSHA: h(64, "1"), ForwardOpenSHA: h(64, "2"), HostProfileSHA: h(64, "3"), GenesisRuntimeSHA: h(64, "4"), PrecedingHostSHA: h(64, "5"), HostInstallSHA: h(64, "6"), TemplateSHA: h(64, "7"), CapabilitySHA: h(64, "8"), ObservedUnix: 100}
}
func TestFirstBExtensionShapeAndTarget(t *testing.T) {
	x := firstBTestFixture()
	if !validFirstBExtension(x) {
		t.Fatal("exact extension shape refused")
	}
	for _, f := range []func(*firstBCapabilityExtension){
		func(v *firstBCapabilityExtension) { v.FirstB.Sequence = 7 },
		func(v *firstBCapabilityExtension) { v.FirstB.Schema++ },
		func(v *firstBCapabilityExtension) { v.ForwardOpenSHA = v.ForwardRecordSHA },
		func(v *firstBCapabilityExtension) { v.HostInstallSHA = "" },
		func(v *firstBCapabilityExtension) { v.ObservedUnix = 0 },
	} {
		y := x
		f(&y)
		if validFirstBExtension(y) {
			t.Fatal("invalid extension accepted")
		}
	}
}
func TestFirstBSelectionRequiresValidatedExtensionAndExactTarget(t *testing.T) {
	x := firstBTestFixture()
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))
	cap := approvedCapability{Format: 1, Repository: "example/drivecloud", Channel: "stable", SignerSHA: trustKey(key), FirstB: x.FirstB, ProvisionSHA: h(64, "9")}
	if _, e := capSelection(x.Base, x.Base, x.FirstB, cap, cap.Repository, cap.Channel, key, false); e == nil {
		t.Fatal("unextended ordinary sequence accepted")
	}
	if s, e := capSelection(x.Base, x.Base, x.FirstB, cap, cap.Repository, cap.Channel, key, true); e != nil || s.Standard || s.Target != x.FirstB || s.ProvisionSHA != cap.ProvisionSHA {
		t.Fatal("validated exact first B refused")
	}
	other := x.FirstB
	other.ArtifactSHA256 = h(64, "e")
	if _, e := capSelection(x.Base, x.Base, other, cap, cap.Repository, cap.Channel, key, true); e == nil {
		t.Fatal("substituted target accepted")
	}
	if _, e := capSelection(x.Base, x.FirstB, other, cap, cap.Repository, cap.Channel, key, true); e == nil {
		t.Fatal("first-B authority reused after promotion")
	}
}
