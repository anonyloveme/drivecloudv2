package hostclient

import (
	"context"
	"telecloud/updater/gateway"
	tx "telecloud/updater/transaction"
)

// A failed acknowledgement does not confer permission to re-run a mutation.
type recoveryRoute int

const (
	routeUncertain recoveryRoute = iota
	routeOldOpen
	routeClosedOld
	routeRestoredOld
	routeNewOpen
	routeClosedNew
)

func routeObservation(p RoutePin, next string, v gateway.ControlResponse) recoveryRoute {
	if !p.valid() || !canonHex(next, 64) || next == p.Old || v.Protocol != 1 || !v.OK || v.Error != "" || v.Boot != p.Boot || v.Status.Active < 0 || v.Status.Realtime < 0 || v.Status.Realtime > v.Status.Active {
		return routeUncertain
	}
	s := v.Status
	switch {
	case s.Open && s.Epoch == p.OpenEpoch && s.ReleaseSHA == p.Old:
		return routeOldOpen
	case !s.Open && s.Epoch == p.OpenEpoch+1 && s.ReleaseSHA == p.Old:
		return routeClosedOld
	case s.Open && s.Epoch == p.OpenEpoch+2 && s.ReleaseSHA == p.Old:
		return routeRestoredOld
	case s.Open && s.Epoch == p.OpenEpoch+2 && s.ReleaseSHA == next:
		return routeNewOpen
	case !s.Open && s.Epoch == p.OpenEpoch+3 && s.ReleaseSHA == next:
		return routeClosedNew
	default:
		return routeUncertain
	}
}

func recoveryJournal(s tx.State, job string, old, next tx.Identity, irreversible bool) bool {
	if s.Format != 1 || s.Revision == 0 || !old.Valid() || !next.Valid() || next.Sequence <= old.Sequence || old.Schema != next.Schema || s.Installed != old || s.Highest != next || s.Job == nil || s.Job.ID != job || s.Job.Old != old || s.Job.Next != next || s.Job.Irreversible != irreversible || !canonHex(job, 32) {
		return false
	}
	if irreversible {
		return canonHex(s.Job.SnapshotSHA256, 64) && (s.Job.Phase == tx.OpenPending || s.Job.Phase == tx.ActivatePending || s.Job.Phase == tx.ManualForward)
	}
	return s.Job.Phase == tx.RollbackPending
}
func recoveryFrom(p tx.Phase) bool {
	return p == tx.MaintPending || p == tx.Draining || p == tx.StopPending || p == tx.SnapshotPending || p == tx.TrialPending
}

// Quarantine is deliberately routing-only, never opens the old release and
// never changes candidates, files, or worker admission. Lost fence ACK may be
// reconciled by a subsequent status+drain of exactly the same job+epoch.
func (r Router) QuarantineNext(ctx context.Context, p RoutePin, next string, authorized CandidateCheckPortable) error {
	if authorized == nil || authorized(ctx) != nil {
		return errRoute
	}
	v, e := r.status(ctx)
	if e != nil {
		return errRoute
	}
	phase := routeObservation(p, next, v)
	if phase == routeClosedOld {
		if r.ProveClosed(ctx, p) != nil {
			return errRoute
		}
		return authorized(ctx)
	}
	if phase == routeNewOpen {
		if authorized(ctx) != nil {
			return errRoute
		}
		v, e = r.q(ctx, gateway.ControlRequest{Protocol: 1, Command: "fence", Boot: p.Boot, Transaction: p.Job, Epoch: p.OpenEpoch + 2, ReleaseSHA: next})
		if e != nil || routeObservation(p, next, v) != routeClosedNew {
			return errRoute
		}
	} else if phase != routeClosedNew {
		return errRoute
	}
	if authorized(ctx) != nil {
		return errRoute
	}
	v, e = r.q(ctx, gateway.ControlRequest{Protocol: 1, Command: "drain", Boot: p.Boot, Transaction: p.Job, Epoch: p.OpenEpoch + 3, ReleaseSHA: next})
	if e != nil || routeObservation(p, next, v) != routeClosedNew || v.Status.Active != 0 || v.Status.Realtime != 0 {
		return errRoute
	}
	return authorized(ctx)
}

type CandidateCheckPortable func(context.Context) error

type recoverySteps struct {
	prove, trial, old, worker, writers, private, open, public CandidateCheckPortable
}

// All mutating steps are single-shot: each phase repeats the actual authority
// proof before dispatch and fails immediately on uncertainty.
func (s recoverySteps) run(ctx context.Context) error {
	if ctx == nil || s.prove == nil {
		return errRoute
	}
	for _, step := range []CandidateCheckPortable{s.trial, s.old, s.worker, s.writers, s.private, s.open, s.public} {
		if ctx.Err() != nil || step == nil || s.prove(ctx) != nil || step(ctx) != nil {
			return errRoute
		}
	}
	return s.prove(ctx)
}

// An old live PID cannot be reopened after a potentially delivered stop.
func recoveryMayReopenRunning(from tx.Phase, stopAttempted bool) bool {
	return !stopAttempted && (from == tx.MaintPending || from == tx.Draining || from == tx.StopPending)
}
