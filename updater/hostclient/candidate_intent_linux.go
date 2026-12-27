//go:build linux

package hostclient

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

func candidateStage(p CandidatePlan) string {
	if p.Private {
		return "private"
	}
	return "trial"
}
func saveCandidateProof(p CandidatePlan, name string, obj any) error {
	root, e := jobDir(p.Job)
	if e != nil || root != p.root() {
		return ErrRuntime
	}
	return writeOnce(root, candidateStage(p)+"-"+name+".json", obj)
}

// CreateStartFenced allows a single mutation attempt per transaction/mode. A
// lost create/start acknowledgement leaves intent/CID records for recovery;
// this method will not relaunch or delete an ambiguously created candidate.
func (d *Docker) CreateStartFenced(ctx context.Context, p CandidatePlan, verify CandidateCheck) (CandidatePin, Observed, error) {
	if p.Private {
		return CandidatePin{}, Observed{}, ErrRuntime
	}
	return d.createStartChecked(ctx, p, verify, verify)
}

// The no-other-app proof is checked as the last operation before Docker /start, not
// reused after dispatch where the new process is expected. The global host update
// lease and root-only operator discipline still exclude concurrent host operators.
func (d *Docker) CreateStartExclusive(ctx context.Context, x RuntimeIntent, p CandidatePlan, verify CandidateCheck) (CandidatePin, Observed, error) {
	if d == nil || !p.Private || p.Job != x.Job || p.ArtifactSHA != x.Next.ArtifactSHA256 || x.Old.Identity == x.Next || !x.Old.basic(x.Old.Identity) || verify == nil {
		return CandidatePin{}, Observed{}, ErrRuntime
	}
	pre := func(c context.Context) error {
		if verify(c) != nil {
			return ErrRuntime
		}
		return d.proveNoAppBeforeRestart(c, x)
	}
	return d.createStartChecked(ctx, p, verify, pre)
}
func (d *Docker) createStartChecked(ctx context.Context, p CandidatePlan, verify, prior CandidateCheck) (CandidatePin, Observed, error) {
	none := CandidatePin{}
	if checkCandidateBoundary(ctx, p, verify) != nil || saveCandidateProof(p, "create-intent", p) != nil {
		return none, Observed{}, ErrRuntime
	}
	pin, e := d.CreateCandidate(ctx, p, verify, func(ctx context.Context, pin CandidatePin) error { return saveCandidateProof(p, "candidate", pin) })
	if e != nil {
		return pin, Observed{}, e
	}
	if saveCandidateProof(p, "start-intent", pin) != nil || d.StartCandidate(ctx, pin, prior) != nil {
		return pin, Observed{}, ErrRuntime
	}
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil || verify(ctx) != nil {
			return pin, Observed{}, ErrRuntime
		}
		o, e := d.ObserveCandidate(ctx, pin)
		if e == nil {
			if saveCandidateProof(p, "observed", o) != nil {
				return pin, Observed{}, ErrRuntime
			}
			return pin, o, nil
		}
		select {
		case <-ctx.Done():
			return pin, Observed{}, ErrRuntime
		case <-timer.C:
			return pin, Observed{}, ErrRuntime
		case <-ticker.C:
		}
	}
}
func LoadCandidatePin(job, artifact string, private bool) (CandidatePin, error) {
	var p CandidatePin
	root, e := jobDir(job)
	if e != nil || !hexID.MatchString(artifact) {
		return p, ErrRuntime
	}
	stage := "trial"
	if private {
		stage = "private"
	}
	if readOnce(root, stage+"-candidate.json", &p) != nil || !p.Plan.valid() || p.Plan.root() != root || p.Plan.Job != job || p.Plan.ArtifactSHA != artifact || p.Plan.Private != private || !hexID.MatchString(p.CID) {
		return CandidatePin{}, ErrRuntime
	}
	var intent CandidatePlan
	if readOnce(root, stage+"-create-intent.json", &intent) != nil || intent != p.Plan {
		return CandidatePin{}, ErrRuntime
	}
	return p, nil
}

// FinishAcceptedTrial is called only AFTER independent offline probes and
// before any private activation. Refuse a late or ambiguous private intent.
func (d *Docker) FinishAcceptedTrial(ctx context.Context, x RuntimeIntent, proof CandidateCheck) error {
	p, e := LoadCandidatePin(x.Job, x.Next.ArtifactSHA256, false)
	if e != nil || proof == nil || proof(ctx) != nil {
		return ErrRuntime
	}
	root := p.Plan.root()
	_, e = os.Lstat(filepath.Join(root, "private-create-intent.json"))
	if !os.IsNotExist(e) {
		return ErrRuntime
	}
	var old Observed
	if readOnce(root, "trial-observed.json", &old) != nil || old.CID != p.CID || old.SpecSHA != p.Plan.SpecSHA || old.ArtifactSHA != p.Plan.ArtifactSHA {
		return ErrRuntime
	}
	if saveCandidateProof(p.Plan, "stop-intent", old) != nil || d.StopCandidate(ctx, p, old, proof) != nil || d.SealCandidate(ctx, p) != nil {
		return ErrRuntime
	}
	return saveCandidateProof(p.Plan, "stopped", p)
}

// StartSealedOriginal restarts only an exact old cleanly exited service. MUST
// receive evidence from the journal that admission has NEVER been attempted,
// all candidate processes are inactive, original/DB identities are intact, and
// both application + public intake remain closed. Ambiguous starts are never
// replayed; caller performs private verification before reopening the route.
func (d *Docker) StartSealedOriginal(ctx context.Context, x RuntimeIntent, preAdmission CandidateCheck) error {
	if ctx == nil || !x.Old.basic(x.Old.Identity) || !x.Next.Valid() || x.Old.Identity == x.Next || preAdmission == nil || preAdmission(ctx) != nil {
		return ErrRuntime
	}
	root, e := jobDir(x.Job)
	if e != nil {
		return ErrRuntime
	}
	_, e = os.Lstat(filepath.Join(root, "private-create-intent.json"))
	if !os.IsNotExist(e) {
		return ErrRuntime
	}
	if d.Seal(ctx, x.Old.Run) != nil {
		return ErrRuntime
	}
	f, e := x.Old.Data.pin(false)
	if e != nil {
		return ErrRuntime
	}
	defer f.Close()
	ids, e := idsFrom(x.Old.Data.Path)
	if e != nil || ids[0] != x.Old.DB {
		return ErrRuntime
	}
	if writeOnce(root, "old-restore-start-intent.json", x.Old) != nil || preAdmission(ctx) != nil || d.Seal(ctx, x.Old.Run) != nil {
		return ErrRuntime
	}
	_, e = d.req(ctx, "POST", "/v1.41/containers/"+x.Old.Run.CID+"/start", 204, 0, nil)
	return e
}
