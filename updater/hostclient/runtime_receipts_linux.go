//go:build linux

package hostclient

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	tx "telecloud/updater/transaction"
)

// Job-specific immutable receipts: names are intentionally not external input.
func (h *HostDriver) ProveClosedOriginal(c context.Context, x RuntimeIntent, broker bool) error {
	if !h.ready() || !x.Old.basic(x.Old.Identity) || h.closed(c, x) != nil || h.Docker.Seal(c, x.Old.Run) != nil || h.VerifyNoAliases(c, x.Old) != nil {
		return ErrRuntime
	}
	if broker {
		return h.Broker.ProveFrozen(c, x.writer())
	}
	return nil
}
func (h *HostDriver) OldAuth(ctx context.Context, job string, i tx.Identity) (string, string, error) {
	x, e := h.intent(job, i, false)
	if e != nil {
		return "", "", e
	}
	return h.Docker.ResolveAuthData(ctx, i, x.Old, func(c context.Context) error { return h.sealed(c, x) })
}
func InitCandidateControls(x RuntimeIntent) error {
	dir, e := jobDir(x.Job)
	if e != nil || os.Geteuid() != 0 || !x.Next.Valid() || x.Artifact.Transaction != x.Job || x.Artifact.SHA256 != x.Next.ArtifactSHA256 {
		return ErrRuntime
	}
	for _, n := range []string{"trial-control", "private-control"} {
		p := filepath.Join(dir, n)
		if os.Mkdir(p, 0700) != nil || os.Chown(p, 0, 65532) != nil || os.Chmod(p, 0770) != nil || syncDir(dir) != nil {
			return ErrRuntime
		}
		if n == "private-control" {
			type pair struct {
				Job      string `json:"job_id"`
				Artifact string `json:"artifact_sha256"`
			}
			state := struct {
				Protocol int    `json:"protocol"`
				Current  pair   `json:"current"`
				Consumed []pair `json:"consumed"`
			}{1, pair{x.Job, x.Next.ArtifactSHA256}, []pair{}}
			b, _ := json.Marshal(state)
			f, e := os.OpenFile(filepath.Join(p, "writers-state.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
			if e != nil {
				return ErrRuntime
			}
			e = f.Chown(0, 65532)
			if e == nil {
				e = f.Chmod(0660)
			}
			if e == nil {
				var n int
				n, e = f.Write(b)
				if n != len(b) {
					e = ErrRuntime
				}
			}
			if e == nil {
				e = f.Sync()
			}
			ce := f.Close()
			if e != nil || ce != nil || syncDir(p) != nil {
				return ErrRuntime
			}
		}
	}
	return nil
}
func CandidateDataPin(x RuntimeIntent, private bool) (DirPin, error) {
	d, e := jobDir(x.Job)
	if e != nil {
		return DirPin{}, e
	}
	name := "trial"
	if private {
		name = "candidate"
	}
	p := filepath.Join(d, "snapshot", name)
	s, e := os.Lstat(p)
	if e != nil || !s.IsDir() {
		return DirPin{}, ErrRuntime
	}
	st := s.Sys().(*syscall.Stat_t)
	z := DirPin{p, uint64(st.Dev), st.Ino}
	f, e := z.pin(false)
	if e != nil {
		return DirPin{}, e
	}
	f.Close()
	return z, nil
}

// Always re-read the privately recorded observation: deriving it solely from
// a process that happens to have the same container ID misses restarts.
func CandidateIdentity(ctx context.Context, d *Docker, x RuntimeIntent, private bool) (CandidatePin, Observed, error) {
	p, e := LoadCandidatePin(x.Job, x.Next.ArtifactSHA256, private)
	bad := func() (CandidatePin, Observed, error) { return CandidatePin{}, Observed{}, ErrRuntime }
	if e != nil {
		return bad()
	}
	root, e := jobDir(x.Job)
	if e != nil {
		return bad()
	}
	var o Observed
	if readOnce(root, candidateStage(p.Plan)+"-observed.json", &o) != nil {
		return bad()
	}
	live, e := d.ObserveCandidate(ctx, p)
	if e != nil || o != live {
		return bad()
	}
	return p, o, nil
}
func PrivateOptions(p CandidatePin) (OptionsPin, error) {
	if !p.Plan.Private || !p.Plan.valid() || !hexID.MatchString(p.CID) {
		return OptionsPin{}, ErrRuntime
	}
	o := p.Plan.asOptions(p.CID)
	if !o.Valid() {
		return OptionsPin{}, ErrRuntime
	}
	return o, nil
}

type PromotionReceipt struct{ Job, Artifact, CID, Process, Challenge, Boundary string }

func promotionOK(x RuntimeIntent, v PromotionReceipt) bool {
	return v.Job == x.Job && v.Artifact == x.Next.ArtifactSHA256 && canonHex(v.CID, 64) && len(v.Process) > 8 && canonHex(v.Challenge, 64) && canonHex(v.Boundary, 64)
}
func SavePromotion(x RuntimeIntent, v PromotionReceipt) error {
	p, e := jobDir(x.Job)
	if e != nil || !promotionOK(x, v) {
		return ErrRuntime
	}
	return writeOnce(p, "private-promotion-intent.json", v)
}
func LoadPromotion(x RuntimeIntent) (PromotionReceipt, error) {
	p, e := jobDir(x.Job)
	var v PromotionReceipt
	if e != nil || readOnce(p, "private-promotion-intent.json", &v) != nil || !promotionOK(x, v) {
		return PromotionReceipt{}, ErrRuntime
	}
	return v, nil
}
func SavePromotedRuntime(x RuntimeIntent, b RuntimeBinding) error {
	d, e := jobDir(x.Job)
	if e != nil || !b.basic(x.Next) || b.Data.Path != filepath.Join(d, "snapshot", "candidate") {
		return ErrRuntime
	}
	return writeOnce(d, "promoted-runtime.json", b)
}
func LoadPromotedRuntime(job string, i tx.Identity) (RuntimeBinding, error) {
	d, e := jobDir(job)
	var b RuntimeBinding
	if e != nil || readOnce(d, "promoted-runtime.json", &b) != nil || !b.basic(i) || b.Data.Path != filepath.Join(d, "snapshot", "candidate") {
		return RuntimeBinding{}, ErrRuntime
	}
	return b, nil
}
func CandidateRuntime(c context.Context, d *Docker, x RuntimeIntent, p CandidatePin, o Observed) (RuntimeBinding, error) {
	z, e := CandidateDataPin(x, true)
	if e != nil || z.Dev != p.Plan.DataDevice || z.Ino != p.Plan.DataInode {
		return RuntimeBinding{}, ErrRuntime
	}
	ids, e := idsFrom(z.Path)
	if e != nil {
		return RuntimeBinding{}, ErrRuntime
	}
	op, e := PrivateOptions(p)
	if e != nil {
		return RuntimeBinding{}, ErrRuntime
	}
	rt, e := d.BindLiveDB(c, x.Next, op, z, ids[0])
	if e != nil || rt.Seen != o {
		return RuntimeBinding{}, ErrRuntime
	}
	return rt, nil
}
