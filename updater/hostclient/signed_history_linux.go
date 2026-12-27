//go:build linux

package hostclient

import (
	"path/filepath"
	tx "telecloud/updater/transaction"
)

type SignedArchive struct {
	Format    int
	Job       string
	Old, Next tx.Identity
	Observed  int64
	Envelope  []byte
}

func (a SignedArchive) valid() bool {
	return a.Format == 1 && canonHex(a.Job, 32) && a.Old.Valid() && a.Next.Valid() && a.Next.Sequence > a.Old.Sequence && a.Observed > 0 && len(a.Envelope) > 16 && len(a.Envelope) <= 32768
}
func StoreSignedArchive(a SignedArchive) error {
	d, e := jobDir(a.Job)
	if e != nil || !a.valid() {
		return ErrRuntime
	}
	return writeOnce(d, "signed-release.json", a)
}
func (h *HostDriver) CompletedHistory(st *tx.DiskStore, id tx.Identity) (RuntimeIntent, CandidatePin, Observed, PromotionReceipt, SignedArchive, error) {
	var x RuntimeIntent
	var p CandidatePin
	var o Observed
	var r PromotionReceipt
	var a SignedArchive
	b, e := PriorRuntime(id)
	if e != nil || st == nil {
		return x, p, o, r, a, ErrRuntime
	}
	job := filepath.Base(filepath.Dir(filepath.Dir(b.Data.Path)))
	if !canonHex(job, 32) || b.Data.Path != filepath.Join(jobRoot, job, "snapshot", "candidate") {
		return x, p, o, r, a, ErrRuntime
	}
	x, e = h.intent(job, id, true)
	if e != nil || st.WasCompleted(job, x.Old.Identity, id) != nil {
		return x, p, o, r, a, ErrRuntime
	}
	d, e := jobDir(job)
	if e != nil || readOnce(d, "signed-release.json", &a) != nil || !a.valid() || a.Job != job || a.Old != x.Old.Identity || a.Next != id {
		return x, p, o, r, a, ErrRuntime
	}
	p, e = LoadCandidatePin(job, id.ArtifactSHA256, true)
	if e != nil {
		return x, p, o, r, a, e
	}
	r, e = LoadPromotion(x)
	o = b.Seen
	if e != nil || r.Job != job || r.CID != p.CID || p.CID != o.CID || r.Process != o.Process || r.Artifact != id.ArtifactSHA256 || o.ArtifactSHA != id.ArtifactSHA256 {
		return x, p, o, r, a, ErrRuntime
	}
	return x, p, o, r, a, nil
}
