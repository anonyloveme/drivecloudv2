//go:build linux

package lifecycle

import (
	"context"
	"testing"

	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
)

func TestDirectDomainNeverDefaultsToLegacy(t *testing.T) {
	c := context.Background()
	for _, d := range []recoveryDomain{{}, {kind: 2}, {kind: 2, host: &ht.HostAuthority{}}, {kind: 3}} {
		if d.allowed(c, ht.GateFactory) {
			t.Fatal("invalid mode passed")
		}
		if _, e := d.binding(c, nil); e == nil {
			t.Fatal("missing host binding allowed")
		}
		if _, _, e := d.gold(c, Profile{}, true, true); e == nil {
			t.Fatal("missing receipt used legacy backup template")
		}
	}
	if _, _, e := NewDirectRecovery(c, (*tx.DiskStore)(nil), nil); e == nil {
		t.Fatal("missing host accepted")
	}
}
