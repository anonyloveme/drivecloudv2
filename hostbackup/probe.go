package hostbackup

import (
	"crypto/sha256"
	"time"
)

// ProbeBinding is rooted in a read-only operator ticket; it cannot be forged
// by passing a policy/boolean from HTTP. Observation captures live kernel state.
type ProbeBinding struct {
	ticket  ProbeTicket
	db, exe string
	sum     [32]byte
	read    func() ([]byte, error)
	w       witness
}

func newProbeBinding(db string, r func() ([]byte, error), w witness) (*ProbeBinding, error) {
	pb, e := r()
	if e != nil {
		return nil, ErrDenied
	}
	var t ProbeTicket
	if !decode(pb, &t) || t.Target.ReportSHA != "" || !t.Charge.belongs(t.Target) || !t.Charge.live(time.Now()) {
		return nil, ErrDenied
	}
	exe, e := w.executable()
	if e != nil || exe != t.Target.ArtifactSHA {
		return nil, ErrDenied
	}
	b := &ProbeBinding{t, db, exe, sha256.Sum256(pb), r, w}
	if _, ok := b.Check(true); !ok {
		return nil, ErrDenied
	}
	return b, nil
}
func (b *ProbeBinding) Ticket() ProbeTicket { return b.ticket }
func (b *ProbeBinding) Check(newJob bool) (RuntimeID, bool) {
	if b == nil || !b.ticket.Charge.live(time.Now()) {
		return RuntimeID{}, false
	}
	pb, e := b.read()
	if e != nil || sha256.Sum256(pb) != b.sum {
		return RuntimeID{}, false
	}
	o, e := b.w.observe(b.db, b.ticket.Target.StagePath)
	if e != nil || !physMatches(b.ticket.Target, o, newJob) {
		return RuntimeID{}, false
	}
	return RuntimeID{b.exe, o.boot, o.ns, o.ticks}, true
}
