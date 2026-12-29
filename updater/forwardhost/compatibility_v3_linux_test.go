//go:build linux

package forwardhost

import (
	tx "telecloud/updater/transaction"
	"testing"
	"time"
)

func TestCompatibilityHistoricalTupleExact(t *testing.T) {
	old := [4]uint64{1, 2, 3, 4}
	if !compatAuthSocket(old, &old) {
		t.Fatal("exact historical tuple not recognized")
	}
	for i := range old {
		different := old
		different[i]++
		if compatAuthSocket(different, &old) {
			t.Fatal("changed historical tuple accepted")
		}
		incomplete := old
		incomplete[i] = 0
		if compatAuthSocket(incomplete, &incomplete) {
			t.Fatal("incomplete historical tuple accepted")
		}
	}
	if compatAuthSocket(old, nil) {
		t.Fatal("historical tuple accepted as actual live listener")
	}
}
func TestRenewedCompatibilityRejectsAbsentIdentity(t *testing.T) {
	old := [4]uint64{1, 2, 3, 4}
	current := [4]uint64{1, 5, 3, 6}
	if verifyRenewedCompatibility(tx.Identity{}, "", "", "", old, current, time.Now()) == nil {
		t.Fatal("unknown runtime or unsigned records accepted")
	}
}
