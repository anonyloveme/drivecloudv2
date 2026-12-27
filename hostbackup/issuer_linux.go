//go:build linux

package hostbackup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

func issuerDir(dir string) bool {
	if os.Geteuid() != 0 || !secureAncestors(dir, false) {
		return false
	}
	i, e := os.Lstat(dir)
	return e == nil && i.IsDir() && i.Mode().Perm()&0007 == 0
}

// Put durably without replacing any existing file. A crash before exposure can
// leave only a private throwaway temp. An ambiguous committed nonce is spent.
func publishNoReplace(dir, name string, b []byte, gid int) error {
	if !issuerDir(dir) || filepath.Base(name) != name || len(b) == 0 || len(b) > 16384 || gid < 0 {
		return ErrIssuer
	}
	d, e := os.Open(dir)
	if e != nil {
		return ErrIssuer
	}
	defer d.Close()
	f, e := os.CreateTemp(dir, ".prepare-")
	if e != nil {
		return ErrIssuer
	}
	path := f.Name()
	defer os.Remove(path)
	defer f.Close()
	if f.Chown(0, gid) != nil || f.Chmod(0440) != nil {
		return ErrIssuer
	}
	n, e := f.Write(b)
	if e != nil || n != len(b) || f.Sync() != nil || f.Close() != nil {
		return ErrIssuer
	}
	if os.Link(path, filepath.Join(dir, name)) != nil {
		return ErrIssuer
	}
	if os.Remove(path) != nil || d.Sync() != nil {
		return ErrIssuer
	}
	return nil
}

// No replay after restart or disconnect. No removal API exists. The operator
// must not obtain a new nonce to retry an ambiguous remote send.
func ledgerOK(dir string) bool {
	i, e := os.Lstat(dir)
	return e == nil && i.IsDir() && i.Mode().Perm() == 0700 && issuerDir(dir)
}
func spentFrom(dir, nonce string) (c Charge, err error) {
	if !ledgerOK(dir) || !hexID(nonce, 16) {
		return c, ErrIssuer
	}
	b, e := fixedFile(dir, "spent-"+nonce+".json")
	if e != nil || !decode(b, &c) || c.Nonce != nonce {
		return Charge{}, ErrIssuer
	}
	return c, nil
}

// Before dispatch, reserve an immutable nonce and stage an app-readable ticket.
// Irrecoverable/ambiguous reservations are spent even if the next operation fails.
func ChargeBeforePrivateDispatch(ledger, dir string, gid int, t Trust, r ReleaseReceipt, o RootObservation, c Charge) error {
	if !ledgerOK(ledger) || gid <= 0 || !authorizedRoot(t, r, o) || o.Target.ReportSHA != "" || !c.belongs(o.Target) || !c.live(time.Now()) {
		return ErrIssuer
	}
	b, _ := json.Marshal(c)
	if e := publishNoReplace(ledger, "spent-"+c.Nonce+".json", b, 0); e != nil {
		return e
	}
	pb, _ := json.Marshal(ProbeTicket{o.Target, c})
	return publishNoReplace(dir, "probe.json", pb, gid)
}

// Called from the supervisor's authenticated private channel, not from HTTP.
// The OS peer must independently match the observed exact running app, and
// in-container runtime ID plus fresh challenge are checked before the one CAS.
func RedeemPrivateProbe(ledger, dir string, gid int, t Trust, r ReleaseReceipt, o RootObservation, actual RuntimeID, nonce, challenge string) (red Redemption, err error) {
	c, e := spentFrom(ledger, nonce)
	if e != nil || gid <= 0 || !authorizedRoot(t, r, o) || !actual.matches(o.Target) || !c.belongs(o.Target) || !c.live(time.Now()) || !hexID(challenge, 16) {
		return red, ErrIssuer
	}
	red = Redemption{1, nonce, c.SHA(), c.TargetSHA, challenge, time.Now().Unix()}
	if !red.Matches(c, challenge) {
		return Redemption{}, ErrIssuer
	}
	b, _ := json.Marshal(red)
	if publishNoReplace(ledger, "redeemed-"+nonce+".json", b, 0) != nil {
		return Redemption{}, ErrIssuer
	}
	if publishNoReplace(dir, "redemption.json", b, gid) != nil {
		return Redemption{}, ErrIssuer
	}
	return red, nil
}
func PublishFirstPromotion(ledger, dir string, appGID int, nonce string, t Trust, r ReleaseReceipt, o RootObservation, raw []byte) error {
	c, e := spentFrom(ledger, nonce)
	if e != nil || appGID <= 0 {
		return ErrIssuer
	}
	rb, e := fixedFile(ledger, "redeemed-"+nonce+".json")
	var redeemed Redemption
	if e != nil || !decode(rb, &redeemed) {
		return ErrIssuer
	}
	p, a, e := prepareFirstPromotion(t, r, o, c, redeemed, raw, time.Now())
	if e != nil {
		return e
	}
	// No second publication, even if a different output directory or after crash.
	final, _ := json.Marshal(struct{ ChargeSHA, ReportSHA, PolicySHA string }{c.SHA(), digest(raw), digest(p)})
	if e = publishNoReplace(ledger, "finalized-"+nonce+".json", final, 0); e != nil {
		return e
	}
	if e = publishNoReplace(dir, "acceptance.json", a, appGID); e != nil {
		return e
	}
	return publishNoReplace(dir, "activation.json", p, appGID)
}
