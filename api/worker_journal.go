package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"telecloud/database"
	"telecloud/remoteworker"
)

func (r *workerJobRegistry) unavailable() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.blocked || r.recovering || r.draining
}
func (r *workerJobRegistry) needsReview() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.blocked || r.recovering
}
func (r *workerJobRegistry) block() { r.mu.Lock(); r.blocked = true; r.mu.Unlock() }
func (r *workerJobRegistry) persist(j *workerJob, phase string) error {
	j.record.Phase = phase
	if r.journal != nil {
		if e := r.journal.Save(j.record); e != nil {
			r.block()
			return e
		}
	}
	return nil
}
func (r *workerJobRegistry) review(j *workerJob) {
	_ = r.persist(j, "review")
	r.block()
}

// The nonce is durably recorded before the first POST. On lost response,
// lookup the same owner/nonce; never re-admit with a different nonce/request.
func (h *Handler) submitWorker(ctx context.Context, j *workerJob, req remoteworker.Request) (remoteworker.State, error) {
	if j.ctx.Err() != nil || j.owner.check(database.RODB) != nil {
		return remoteworker.State{}, errWorkerAuth
	}
	req.AdmissionID = j.record.Admission
	if e := h.workerJobs.persist(j, "submitting"); e != nil {
		return remoteworker.State{}, e
	}
	submitCtx, cancelSubmit := context.WithCancel(ctx)
	defer cancelSubmit()
	stop := context.AfterFunc(j.ctx, cancelSubmit)
	defer stop()
	s, e := h.worker.Submit(submitCtx, j.owner.scope, req)
	if errors.Is(e, remoteworker.ErrDenied) {
		h.workerJobs.complete(j, "failed")
		return remoteworker.State{}, e
	}
	if e != nil || remoteworker.ValidateState(s, "", req.Kind) != nil {
		// Even an interrupted HTTP exchange may have launched a job.
		lookupCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		s, e = h.worker.LookupAdmission(lookupCtx, j.owner.scope, req.AdmissionID, req.Kind)
	}
	if e != nil || remoteworker.ValidateState(s, "", req.Kind) != nil {
		h.workerJobs.review(j)
		return remoteworker.State{}, remoteworker.ErrUnknown
	}
	j.record.Worker = s.ID
	if e = h.workerJobs.persist(j, "submitted"); e != nil {
		_, _ = stopWorker(h.worker, j.owner.scope, s)
		h.workerJobs.review(j)
		return remoteworker.State{}, remoteworker.ErrUnknown
	}
	return s, nil
}
func (r *workerJobRegistry) manifest(j *workerJob, aa []remoteworker.Artifact) error {
	j.record.Receipts = nil
	for _, a := range aa {
		if a.Bytes <= 0 {
			return errors.New("worker_empty_artifact_unsupported")
		}
		pathHash := sha256.Sum256([]byte(a.Path))
		j.record.Receipts = append(j.record.Receipts, remoteworker.Receipt{PathHash: hex.EncodeToString(pathHash[:]), SHA256: a.SHA256, Bytes: a.Bytes})
	}
	return r.persist(j, "fetch_complete")
}
func (r *workerJobRegistry) beginArtifact(j *workerJob, index int) error {
	if index < 0 || index >= len(j.record.Receipts) || j.record.Pending != 0 || j.record.Committed() != index {
		return remoteworker.ErrInvalid
	}
	j.record.Pending = index + 1
	return r.persist(j, "importing")
}
func (r *workerJobRegistry) commitArtifact(j *workerJob, index int, fileID int64) error {
	if fileID <= 0 || j.record.Pending != index+1 || index < 0 || index >= len(j.record.Receipts) {
		return remoteworker.ErrInvalid
	}
	j.record.Receipts[index].FileID = fileID
	j.record.Pending = 0
	return r.persist(j, "importing")
}
func (r *workerJobRegistry) complete(j *workerJob, phase string) {
	// A crash between Telegram commit and persisted receipt leaves Pending in
	// the previous journal: never retry it. Explicit reconciliation required.
	if phase == "done" && j.record.Kind != remoteworker.MediaInfo && (len(j.record.Receipts) == 0 || j.record.Committed() != len(j.record.Receipts) || j.record.Pending != 0) {
		phase = "review"
	}
	if phase == "cancelled" || phase == "failed" {
		if j.record.Pending != 0 || j.record.Committed() > 0 {
			phase = "review"
		}
	}
	if phase == "review" {
		r.review(j)
		return
	}
	if e := r.persist(j, phase); e != nil {
		r.block()
	}
}
func (r *workerJobRegistry) recover(w workerGateway, old []remoteworker.JournalRecord) {
	blocked := false
	for _, rec := range old {
		if rec.Phase == "reserved" {
			rec.Phase = "cancelled"
			if e := r.journal.Save(rec); e != nil {
				blocked = true
			}
			continue
		}
		// Never send or replay bytes on recovery. Partial or uncertain import
		// retains the export for operator review and blocks new admissions.
		// Even all recorded commits are not proof after a DB restore/rollback.
		if rec.Phase == "review" || rec.Pending != 0 || rec.Committed() > 0 {
			blocked = true
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		s, e := w.LookupAdmission(ctx, rec.Owner, rec.Admission, rec.Kind)
		if e != nil || remoteworker.ValidateState(s, rec.Worker, rec.Kind) != nil {
			cancel()
			blocked = true
			continue
		}
		rec.Worker = s.ID
		if !s.Terminal() {
			s, e = stopWorker(w, rec.Owner, s)
		}
		if e != nil || s.State == "unknown" {
			cancel()
			blocked = true
			continue
		}
		switch s.State {
		case "cancelled", "failed":
			if rec.Committed() != 0 {
				blocked = true
			} else {
				rec.Phase = s.State
				if e = r.journal.Save(rec); e != nil {
					blocked = true
				}
			}
		case "fetch_complete":
			if rec.Kind == remoteworker.MediaInfo {
				rec.Phase = "done"
			} else {
				if !s.AckQueued {
					e = w.Ack(ctx, rec.Owner, s.ID)
				}
				if e != nil {
					blocked = true
					cancel()
					continue
				}
				rec.Phase = "cancelled"
			}
			if e = r.journal.Save(rec); e != nil {
				blocked = true
			}
		default:
			blocked = true
		}
		cancel()
	}
	r.mu.Lock()
	r.blocked = r.blocked || blocked
	r.recovering = false
	r.mu.Unlock()
}
func (h *Handler) DrainIsolatedWorker(ctx context.Context) {
	// If drain wins before staged activation, no worker factory operation.
	h.workerLifecycleMu.Lock()
	r := h.workerJobs
	if r == nil {
		h.workerLifecycleMu.Unlock()
		return
	}
	r.mu.Lock()
	r.draining = true
	for _, job := range r.jobs {
		if job.terminal == "" {
			job.cancel()
		}
	}
	r.mu.Unlock()
	h.workerLifecycleMu.Unlock()
	// Do not close the journal while a worker goroutine can still finish. The
	// OS releases its lock on exit; incomplete records survive a forced exit.
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		r.mu.Lock()
		active := r.recovering
		for _, job := range r.jobs {
			if job.terminal == "" {
				active = true
				break
			}
		}
		r.mu.Unlock()
		if !active {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (r *workerJobRegistry) reserveScratch(free, reserve, size uint64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if free < reserve || r.scratch > free-reserve || size > free-reserve-r.scratch {
		return false
	}
	r.scratch += size
	return true
}
func (r *workerJobRegistry) releaseScratch(size uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if size <= r.scratch {
		r.scratch -= size
	} else {
		r.blocked = true
	}
}
