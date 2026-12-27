//go:build linux

package hostbackup

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNativeRetainedNoResend(t *testing.T) {
	rt := os.Getenv("DC_BQA_ROOT")
	if rt == "" {
		t.Skip("root temporary explicit fixture")
	}
	if os.Geteuid() != 0 || !strings.HasPrefix(rt, "/run/drivecloud-bqa-") || !strings.HasPrefix(os.TempDir(), rt+"/") {
		t.Fatal("not isolated")
	}
	l, d := t.TempDir(), t.TempDir()
	if os.Chown(d, 0, 65534) != nil || os.Chmod(d, 0750) != nil {
		t.Fatal("fixture dir")
	}
	tr, rr, o, c, _, v := newReceiptFixture(t)
	if e := ChargeBeforePrivateDispatch(l, d, 65534, tr, rr, o, c); e != nil {
		t.Fatal(e)
	}
	id := v.Run.ActualRuntime
	red, e := RedeemPrivateProbe(l, d, 65534, tr, rr, o, id, c.Nonce, strings.Repeat("e", 32))
	if e != nil {
		t.Fatal(e)
	}
	v.Run.Redeemed = red
	v.Run.Started = red.At
	v.Run.Finished = time.Now().Unix()
	raw, _ := json.Marshal(v)
	if _, e = FinishFromRetained(l, d, 65534, c, tr, rr, o); e == nil {
		t.Fatal("no raw proof")
	}
	if e = RetainNativeProof(l, d, 65534, c, tr, rr, o, raw); e != nil {
		t.Fatal(e)
	}
	for _, drift := range []func(*Charge){func(z *Charge) { z.ReviewSHA = strings.Repeat("8", 64) }, func(z *Charge) { z.MaxDocs++ }, func(z *Charge) { z.Expires++ }} {
		bad := c
		drift(&bad)
		if _, e = FinishFromRetained(l, d, 65534, bad, tr, rr, o); e == nil {
			t.Fatal("accepted a changed authority for retained charge")
		}
		if e = RetainNativeProof(l, d, 65534, bad, tr, rr, o, raw); e == nil {
			t.Fatal("accepted a changed authority when retaining")
		}
	}
	h, e := FinishFromRetained(l, d, 65534, c, tr, rr, o)
	if e != nil || h != digest(raw) {
		t.Fatal("first accept", e)
	}
	other := t.TempDir()
	os.Chown(other, 0, 65534)
	os.Chmod(other, 0750)
	if _, e = FinishFromRetained(l, other, 65534, c, tr, rr, o); e == nil {
		t.Fatal("alternate directory recovery")
	}
	os.Remove(d + "/activation.json")
	h, e = FinishFromRetained(l, d, 65534, c, tr, rr, o)
	if e != nil || h != digest(raw) {
		t.Fatal("restore missing exact activation", e)
	}
	if e = os.WriteFile(d+"/activation.json", []byte("{}"), 0440); e != nil {
		t.Fatal(e)
	}
	if _, e = FinishFromRetained(l, d, 65534, c, tr, rr, o); e == nil {
		t.Fatal("overwrote conflicting bytes")
	}
	t.Log("exact retained proof resumes only same target, no remote methods called")
}
