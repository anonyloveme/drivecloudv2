package admission

import (
	"context"
	b "telecloud/updatebridge"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
	"time"
)

func (s *Service) verifierConfigured() bool {
	return s.verifyApplyRoute != nil && tx.CanonicalRouteOrigin(s.routeOrigin)
}

func (s *Service) routeRequired(ctx context.Context, old, next tx.Identity) (bool, error) {
	if ctx == nil || ctx.Err() != nil || s.requireApplyRoute == nil || !old.Valid() || !next.Valid() {
		return true, tx.ErrApproval
	}
	need, err := s.requireApplyRoute(ctx, old, next)
	if err != nil || ctx.Err() != nil {
		return true, tx.ErrApproval
	}
	return need, nil
}

func (s *Service) routeFresh(r tx.RouteEvidence, at int64) bool {
	return s.verifierConfigured() && r.Origin == s.routeOrigin && r.ValidAt(at)
}

// The configured verifier atomically consumes the root-issued exact-request
// handle and validates the independent enrolled TLS ingress/route generation,
// same-origin POST and sessionSHA, bound to the selected old and next release.
// It sees no raw password/session. Never synthesize this proof from headers.
func (s *Service) routeFor(ctx context.Context, ingress, session string, old, next tx.Identity) (tx.RouteEvidence, bool, error) {
	var no tx.RouteEvidence
	need, err := s.routeRequired(ctx, old, next)
	if err != nil {
		return no, true, err
	}
	if ingress == "" {
		if need {
			return no, need, tx.ErrApproval
		}
		return no, false, nil
	}
	if !b.ValidIngressTicket(ingress) || !s.verifierConfigured() {
		return no, need, tx.ErrApproval
	}
	r, err := s.verifyApplyRoute(ctx, ingress, sum([]byte(session)), old, next)
	if err != nil || ctx.Err() != nil || !s.routeFresh(r, time.Now().Unix()) {
		return no, need, tx.ErrApproval
	}
	return r, need, nil
}

// ApplyReceiptFor executes while the transaction engine's exclusive durable
// lock is held, after Resolve and before the accepted state or any effect.
// Optional missing-route cases require an affirmative never-qualified policy.
func (s *Service) ApplyReceiptFor(ctx context.Context, c tx.Credentials, j tx.Job) (*tx.ApplyReceipt, error) {
	if s.requireHost(ctx, ht.GateStillEligible) != nil {
		return nil, tx.ErrState
	}
	s.mu.Lock()
	g := s.active
	s.mu.Unlock()
	if g.receipted || g.old != j.Old || g.next != j.Next ||
		!same(g.ticketSHA, sum([]byte(c.Approval))) ||
		!same(g.sessionSHA, sum([]byte(c.SessionProof))) ||
		j.Phase != tx.Accepted || j.UpdatedUnix <= 0 || g.expiry <= time.Now().Unix() {
		return nil, tx.ErrApproval
	}
	need, err := s.routeRequired(ctx, j.Old, j.Next)
	need = need || g.required
	if err != nil {
		return nil, err
	}
	var receipt *tx.ApplyReceipt
	if g.route != (tx.RouteEvidence{}) {
		if !s.routeFresh(g.route, time.Now().Unix()) {
			return nil, tx.ErrApproval
		}
		receipt, err = tx.NewApplyReceipt(j, g.actor, g.credential, g.route)
		if err != nil {
			return nil, err
		}
	} else if need {
		return nil, tx.ErrApproval
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != g || ctx.Err() != nil {
		return nil, tx.ErrApproval
	}
	s.active.required = need
	s.active.receipted = true
	return receipt, nil
}
