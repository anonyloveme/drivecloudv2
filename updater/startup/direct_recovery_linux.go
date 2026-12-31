//go:build linux

package startup

import (
	"context"
	ad "telecloud/updater/admission"
	hc "telecloud/updater/hostclient"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
)

// DirectFactory has a concrete verified host precondition; no untyped callback
// grants host proof. Existing Factory/Run remain the legacy supported mode;
// a direct-recovery executable must call ONLY this typed path and never fall
// back to legacy after a failed proof.
type DirectFactory func(context.Context, *tx.DiskStore, *ht.HostAuthority) (ad.Config, *hc.HostDriver, error)

func RunDirectRecovery(ctx context.Context, host *ht.HostAuthority, factory DirectFactory) error {
	if ctx == nil || ctx.Err() != nil || factory == nil || host == nil ||
		host.RequireHost(ctx, ht.GateRunBeforeOpen) != nil {
		return errStartup
	}
	socket, e := activatedSocket()
	if e != nil {
		return e
	}
	defer socket.Close()
	if !host.ActivatedListenerMatches(ctx, int(socket.Fd())) ||
		host.RequireHost(ctx, ht.GateRunBeforeOpen) != nil {
		return errStartup
	}
	// Exact first row and committed host proof were separately checked before
	// any store/factory. Stock Open still validates original V3 signed genesis,
	// entire original state hash chain and anti-rollback ledger compatibility.
	_, store, st, e := Open()
	if e != nil {
		return errStartup
	}
	defer store.Close()
	if host.RequireHost(ctx, ht.GateFactory) != nil {
		return errStartup
	}
	cfg, h, e := factory(ctx, store, host)
	if e != nil || h == nil || cfg.PolicyFile != PolicyFile || cfg.RateDir != AdmissionDir ||
		cfg.Current == nil || cfg.AuthData == nil || cfg.AuthEvidence == nil {
		return errStartup
	}
	// Same stock live app runtime gate; host receipt alone never asserts active
	// container, admin session, job readiness or writable data authority.
	if st.AllowsNew() {
		i, e := cfg.Current(ctx)
		if e != nil || i != st.Installed {
			return errStartup
		}
	}
	if host.RequireHost(ctx, ht.GateFactory) != nil {
		return errStartup
	}
	s, e := ad.NewDirect(ctx, host, cfg, store, h)
	if e != nil {
		return errStartup
	}
	h.Fetch = s.FetchSelected
	return s.ServeActivated(ctx, socket)
}
