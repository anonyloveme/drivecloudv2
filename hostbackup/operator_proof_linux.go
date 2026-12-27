//go:build linux

package hostbackup

import (
	"bytes"
	"encoding/json"
	"os"
	"syscall"
	"time"
)

// Called only by the root supervisor while its authenticated B-only hook owns
// the exact irreversible private generation. Stable raw proof is never logged.
func retainedInputs(ledger string, expected Charge) (c Charge, r Redemption, e error) {
	nonce := expected.Nonce
	c, e = spentFrom(ledger, nonce)
	if e == nil && c != expected {
		e = ErrIssuer
	}
	if e != nil {
		return
	}
	x, e := fixedFile(ledger, "redeemed-"+nonce+".json")
	if e != nil || !decode(x, &r) || !r.Matches(c, r.Challenge) {
		e = ErrIssuer
	}
	return
}
func sinkBytes(dir string, gid int, c Charge) ([]byte, error) {
	if gid <= 0 || !issuerDir(dir) {
		return nil, ErrIssuer
	}
	i, e := os.Lstat(dir)
	if e != nil || !i.IsDir() || i.Mode().Perm() != 0750 {
		return nil, ErrIssuer
	}
	st := i.Sys().(*syscall.Stat_t)
	if st.Uid != 0 || st.Gid != uint32(gid) {
		return nil, ErrIssuer
	}
	return json.Marshal(struct {
		D, I           uint64
		G              int
		Target, Charge string
	}{uint64(st.Dev), st.Ino, gid, c.TargetSHA, c.SHA()})
}
func RetainNativeProof(ledger, dir string, gid int, expected Charge, t Trust, rel ReleaseReceipt, o RootObservation, raw []byte) error {
	nonce := expected.Nonce
	c, r, e := retainedInputs(ledger, expected)
	if e != nil {
		return e
	}
	if _, _, e = prepareFirstPromotion(t, rel, o, c, r, raw, time.Now()); e != nil {
		return e
	}
	sink, e := sinkBytes(dir, gid, c)
	if e != nil {
		return e
	}
	if e = publishNoReplace(ledger, "sink-"+nonce+".json", sink, 0); e != nil {
		return e
	}
	return publishNoReplace(ledger, "proof-"+nonce+".json", raw, 0)
}
func exactOrMissing(dir, n string, want []byte) (bool, error) {
	v, e := fixedFile(dir, n)
	if e == nil {
		if !bytes.Equal(v, want) {
			return false, ErrIssuer
		}
		return true, nil
	}
	_, se := os.Lstat(dir + "/" + n)
	if os.IsNotExist(se) {
		return false, nil
	}
	return false, ErrIssuer
}

// May only reapply already computed, byte-identical data, within the still-
// valid generation and proof freshness window. No Telegram/store capability.
func FinishFromRetained(ledger, dir string, gid int, expected Charge, t Trust, rel ReleaseReceipt, o RootObservation) (string, error) {
	if gid <= 0 || !issuerDir(dir) {
		return "", ErrIssuer
	}
	nonce := expected.Nonce
	c, r, e := retainedInputs(ledger, expected)
	if e != nil {
		return "", e
	}
	sink, e := sinkBytes(dir, gid, c)
	if e != nil {
		return "", e
	}
	pinned, e := fixedFile(ledger, "sink-"+nonce+".json")
	if e != nil || !bytes.Equal(pinned, sink) {
		return "", ErrIssuer
	}
	raw, e := fixedFile(ledger, "proof-"+nonce+".json")
	if e != nil {
		return "", ErrIssuer
	}
	p, a, e := prepareFirstPromotion(t, rel, o, c, r, raw, time.Now())
	if e != nil {
		return "", e
	}
	mark, _ := json.Marshal(struct{ ChargeSHA, ReportSHA, PolicySHA string }{c.SHA(), digest(raw), digest(p)})
	final, e := exactOrMissing(ledger, "finalized-"+nonce+".json", mark)
	if e != nil {
		return "", e
	}
	ac, e := exactOrMissing(dir, "acceptance.json", a)
	if e != nil {
		return "", e
	}
	pc, e := exactOrMissing(dir, "activation.json", p)
	if e != nil {
		return "", e
	}
	if !final {
		if ac || pc {
			return "", ErrIssuer
		}
		if e = PublishFirstPromotion(ledger, dir, gid, nonce, t, rel, o, raw); e != nil {
			return "", e
		}
		return digest(raw), nil
	}
	if pc && !ac {
		return "", ErrIssuer
	}
	if !ac {
		if e = publishNoReplace(dir, "acceptance.json", a, gid); e != nil {
			return "", e
		}
	}
	if !pc {
		if e = publishNoReplace(dir, "activation.json", p, gid); e != nil {
			return "", e
		}
	}
	return digest(raw), nil
}
