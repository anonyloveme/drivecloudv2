//go:build linux

package hostbackup

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNativeIssuerLedger(t *testing.T) {
	rt := os.Getenv("DC_BQA_ROOT")
	if rt == "" {
		t.Skip("requires disposable root-only namespace")
	}
	if os.Geteuid() != 0 || !strings.HasPrefix(rt, "/run/drivecloud-bqa-") || !strings.HasPrefix(os.TempDir(), rt+"/") {
		t.Fatal("refuse outside dedicated namespace")
	}
	ledger, dirA, dirB, alternate := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	tr, rel, o, c, _, proof := newReceiptFixture(t)
	c.Nonce = strings.Repeat("a", 32)
	rb, _ := json.Marshal(proof)
	if PublishFirstPromotion(ledger, dirA, 65534, c.Nonce, tr, rel, o, rb) == nil {
		t.Fatal("missing durable claim accepted")
	}
	if e := ChargeBeforePrivateDispatch(ledger, dirA, 65534, tr, rel, o, c); e != nil {
		t.Fatal(e)
	}
	if ChargeBeforePrivateDispatch(ledger, alternate, 65534, tr, rel, o, c) == nil {
		t.Fatal("nonce reservation replay")
	}
	id := proof.Run.ActualRuntime
	challenge := strings.Repeat("9", 32)
	if PublishFirstPromotion(ledger, dirA, 65534, c.Nonce, tr, rel, o, rb) == nil {
		t.Fatal("missing redemption accepted")
	}
	red, e := RedeemPrivateProbe(ledger, dirA, 65534, tr, rel, o, id, c.Nonce, challenge)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = RedeemPrivateProbe(ledger, alternate, 65534, tr, rel, o, id, c.Nonce, strings.Repeat("6", 32)); e == nil {
		t.Fatal("challenge claimed twice")
	}
	capBytes, e := fixedFile(dirA, "redemption.json")
	var stored Redemption
	if e != nil || !decode(capBytes, &stored) || stored != red {
		t.Fatal("private durable claim mismatch")
	}
	proof.Run.Charge = c
	proof.Run.Redeemed = red
	proof.Run.Started = red.At
	proof.Run.Finished = time.Now().Unix()
	raw, _ := json.Marshal(proof)
	ob := o
	ob.Target.Peer++
	cb, _ := newGrantFixture(ob.Target, time.Now())
	cb.Nonce = strings.Repeat("b", 32)
	if e = ChargeBeforePrivateDispatch(ledger, dirB, 65534, tr, rel, ob, cb); e != nil {
		t.Fatal(e)
	}
	if _, e = RedeemPrivateProbe(ledger, dirB, 65534, tr, rel, ob, id, cb.Nonce, strings.Repeat("4", 32)); e != nil {
		t.Fatal(e)
	}
	if PublishFirstPromotion(ledger, dirB, 65534, cb.Nonce, tr, rel, ob, raw) == nil {
		t.Fatal("report A accepted with actual distinct B ledger+group")
	}
	if _, e = os.Stat(dirB + "/activation.json"); !os.IsNotExist(e) {
		t.Fatal("wrong target activation produced")
	}
	if e = PublishFirstPromotion(ledger, dirA, 65534, c.Nonce, tr, rel, o, raw); e != nil {
		t.Fatal(e)
	}
	if PublishFirstPromotion(ledger, alternate, 65534, c.Nonce, tr, rel, o, raw) == nil {
		t.Fatal("published twice")
	}
	if _, e = os.Stat(alternate + "/activation.json"); !os.IsNotExist(e) {
		t.Fatal("replayed output created")
	}
	t.Log("synthetic root ledger: missing charge/receipt denied; same nonce/challenge cannot replay; real independent ledger B cannot publish A fixture report; single A finalization")
}
