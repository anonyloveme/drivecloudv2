//go:build linux

package hostclient

import (
	"context"
	"errors"
	"strings"
	tx "telecloud/updater/transaction"
	"testing"
)

func TestStopLostAcknowledgementNeverReopensOldOrRedispatches(t *testing.T) {
	o := Observed{strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64), "12345/234567/bootid"}
	j := map[string]Observed{}
	sent := 0
	save := func(x Observed) error {
		if _, ok := j["intent"]; ok {
			return ErrRuntime
		}
		j["intent"] = x
		return nil
	}
	ready := func(context.Context) bool { return true }
	send := func(proof func() bool) error {
		if j["intent"] != o || !proof() {
			t.Fatal("dispatched before durable exact intent")
		}
		sent++
		return errors.New("ack lost")
	}
	if e := stopExactOnce(context.Background(), o, ready, save, send); e == nil || sent != 1 {
		t.Fatal("expected ambiguous stop")
	}
	if e := stopExactOnce(context.Background(), o, ready, save, send); e == nil || sent != 1 {
		t.Fatal("stop redispatched")
	}
	if recoveryMayReopenRunning(tx.StopPending, true) {
		t.Fatal("opened live old process after lost SIGTERM ack")
	}
	if !recoveryMayReopenRunning(tx.StopPending, false) {
		t.Fatal("no dispatch allowed running exact old")
	}
	if recoveryMayReopenRunning(tx.SnapshotPending, false) {
		t.Fatal("missing intent allowed inconsistent snapshot recovery")
	}
	for _, err := range []error{ErrRuntime, errors.New("bad inode")} {
		if stopExactOnce(context.Background(), o, ready, func(Observed) error { return err }, send) == nil || sent != 1 {
			t.Fatal("unverified receipt allowed signal")
		}
	}
}
func TestStopGateChangesAfterIntentBeforeSignal(t *testing.T) {
	n := 0
	seen := false
	o := Observed{strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64), "12345/234567/bootid"}
	e := stopExactOnce(context.Background(), o, func(context.Context) bool { n++; return n == 1 }, func(Observed) error { seen = true; return nil }, func(func() bool) error { t.Fatal("signal after fence lost"); return nil })
	if e == nil || !seen {
		t.Fatal("failed to retain prior intent")
	}
}
