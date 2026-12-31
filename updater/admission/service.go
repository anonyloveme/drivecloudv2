package admission

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"io"
	"sync"
	b "telecloud/updatebridge"
	up "telecloud/updater"
	"telecloud/updater/authevidence"
	ht "telecloud/updater/hosttransition"
	tx "telecloud/updater/transaction"
	"time"
)

var errDenied = errors.New("admin_denied")

type Binding struct {
	ActorSHA      string `json:"actor_sha256"`
	CredentialSHA string `json:"credential_sha256"`
	Expires       int64  `json:"expires_unix"`
	Verifier      []byte `json:"verifier,omitempty"`
}
type observe func(context.Context, tx.Identity, string, bool) (Binding, error)
type rate interface{ Consume(time.Time) error }
type Config struct {
	PolicyFile string
	ReadyFor   func(context.Context, tx.Identity, tx.Identity) error
	// Required root policy: true for already-qualified automatic backup carry.
	// Nil, uncertainty or errors fail closed, BEFORE an update can be accepted.
	RequireApplyRoute func(context.Context, tx.Identity, tx.Identity) (bool, error)
	// Optional independent one-shot trusted HTTPS ingress verifier. No session
	// token/password is sent; sessionSHA is an ephemeral binding, never saved.
	// Never implement using Origin/Cf-Visitor/X-Forwarded-Proto alone, nor a
	// public anonymous TLS probe. Keep nil until real connector trust is enrolled.
	RouteOrigin      string
	VerifyApplyRoute func(ctx context.Context, ticket, sessionSHA string, old, next tx.Identity) (tx.RouteEvidence, error)
	// These are independently enrolled administrator fingerprints/credential, NOT read from app IPC.
	ActorSHA      string
	CredentialSHA string
	Current       func(context.Context) (tx.Identity, error)
	// AuthData returns the authoritative actual directory containing the current SQLite database,
	// never a stale snapshot; must verify the root-owned mount and runtime/journal.
	AuthData func(context.Context, tx.Identity) (string, string, error)
	// AuthEvidence is mandatory for the jailed reader: exact actual runtime mount,
	// DB+sidecar identities and directory generation, before AND after the read.
	AuthEvidence func(context.Context, tx.Identity) (authevidence.Source, error)
	StoppedAuth  func(context.Context, tx.Identity) (bool, error)
	RateDir      string
}
type grant struct {
	ticketSHA, sessionSHA string
	old, next             tx.Identity
	actor, credential     string
	expiry                int64
	route                 tx.RouteEvidence
	required              bool // sticky once this grant requires verified ingress
	receipted             bool
}
type Service struct {
	// Only the separately typed NewDirect constructor marks recovery mode.
	// Legacy constructors remain stock, not a fallback from a failed direct proof.
	direct            bool
	host              *ht.HostAuthority
	Engine            *tx.Engine
	readyFor          func(context.Context, tx.Identity, tx.Identity) error
	requireApplyRoute func(context.Context, tx.Identity, tx.Identity) (bool, error)
	routeOrigin       string
	verifyApplyRoute  func(context.Context, string, string, tx.Identity, tx.Identity) (tx.RouteEvidence, error)
	current           func(context.Context) (tx.Identity, error)
	observe           observe
	catalog           catalog
	rate              rate
	actor, credential string
	mu                sync.Mutex
	grant, active     grant
	nextScan          time.Time
}

func (s *Service) requireHost(ctx context.Context, point ht.GatePoint) error {
	if s == nil {
		return tx.ErrState
	}
	if !s.direct {
		return nil
	}
	if s.host == nil || s.host.RequireHost(ctx, point) != nil {
		return tx.ErrState
	}
	return nil
}

func sum(v []byte) string { h := sha256.Sum256(v); return hex.EncodeToString(h[:]) }
func same(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
func project(i tx.Identity) b.Identity { return b.Identity{Version: i.Version, Sequence: i.Sequence} }
func ts(s *b.Selection) tx.Selection {
	if s == nil {
		return tx.Selection{}
	}
	return tx.Selection{ReleaseID: s.ReleaseID, ManifestSHA256: s.ManifestSHA256, ArtifactSHA256: s.ArtifactSHA256}
}
func (s *Service) check(ctx context.Context, old tx.Identity, session string) (Binding, error) {
	if len(session) < 32 || len(session) > 128 || ctx.Err() != nil {
		return Binding{}, errDenied
	}
	return s.binding(ctx, old, session, false)
}
func (s *Service) binding(ctx context.Context, old tx.Identity, session string, reauth bool) (Binding, error) {
	x, e := s.observe(ctx, old, session, reauth)
	if e != nil || !same(x.ActorSHA, s.actor) || !same(x.CredentialSHA, s.credential) || x.Expires <= time.Now().Unix() || ctx.Err() != nil {
		return Binding{}, errDenied
	}
	if reauth {
		cost, err := bcrypt.Cost(x.Verifier)
		if err != nil || len(x.Verifier) != 60 || cost < bcrypt.DefaultCost || cost > 14 || !same(x.CredentialSHA, sum(x.Verifier)) {
			clear(x.Verifier)
			return Binding{}, errDenied
		}
	} else if len(x.Verifier) > 0 {
		clear(x.Verifier)
		return Binding{}, errDenied
	}
	return x, nil
}
func (s *Service) assertCurrent(ctx context.Context, old tx.Identity) error {
	observed, e := s.current(ctx)
	if e != nil || !old.Valid() || observed != old {
		return tx.ErrState
	}
	return nil
}
func (s *Service) FetchSelected(ctx context.Context, old, next tx.Identity, w io.Writer) error {
	if s.requireHost(ctx, ht.GateFetchSelected) != nil {
		return tx.ErrState
	}
	return s.catalog.FetchSelected(ctx, old, next, w)
}
func (s *Service) Resolve(ctx context.Context, c tx.Credentials, sel tx.Selection, old tx.Identity) (tx.Identity, error) {
	if s.requireHost(ctx, ht.GateResolve) != nil {
		return tx.Identity{}, tx.ErrState
	}
	s.mu.Lock()
	g := s.grant
	s.grant = grant{}
	s.mu.Unlock()
	if !old.Valid() || g.old != old || !same(g.ticketSHA, sum([]byte(c.Approval))) || !same(g.sessionSHA, sum([]byte(c.SessionProof))) || g.next.Selection() != sel || g.expiry <= time.Now().Unix() || s.assertCurrent(ctx, old) != nil {
		return tx.Identity{}, tx.ErrApproval
	}
	x, e := s.check(ctx, old, c.SessionProof)
	if e != nil || x.ActorSHA != g.actor || x.CredentialSHA != g.credential {
		return tx.Identity{}, tx.ErrApproval
	}
	r, e := s.catalog.Latest(ctx, old, true)
	if e != nil || r == nil || r.DisplayOnly || r.Identity != g.next || s.readyFor == nil || s.readyFor(ctx, old, g.next) != nil {
		return tx.Identity{}, tx.ErrRelease
	}
	required, e := s.routeRequired(ctx, old, g.next)
	g.required = g.required || required
	if e != nil || (g.required && !s.routeFresh(g.route, time.Now().Unix())) ||
		(g.route != (tx.RouteEvidence{}) && !s.routeFresh(g.route, time.Now().Unix())) {
		return tx.Identity{}, tx.ErrApproval
	}
	g.expiry = min(g.expiry, x.Expires, r.Expires)
	if ctx.Err() != nil || g.expiry <= time.Now().Unix() {
		return tx.Identity{}, tx.ErrApproval
	}
	s.mu.Lock()
	s.active = g
	s.mu.Unlock()
	return g.next, nil
}
func (s *Service) StillEligible(ctx context.Context, next tx.Identity, session string) error {
	if s.requireHost(ctx, ht.GateStillEligible) != nil {
		return tx.ErrState
	}
	s.mu.Lock()
	g := s.active
	s.mu.Unlock()
	if !g.receipted || g.next != next || !same(g.sessionSHA, sum([]byte(session))) || g.expiry <= time.Now().Unix() {
		return tx.ErrApproval
	}
	required, e := s.routeRequired(ctx, g.old, next)
	// Receipt records a fresh-at-admission TLS Apply, not continuing browser
	// connectivity. The admin/session and release below are freshly rechecked.
	if e != nil || ((g.required || required) && g.route == (tx.RouteEvidence{})) {
		return tx.ErrApproval
	}
	x, e := s.check(ctx, g.old, session)
	if e != nil || x.ActorSHA != g.actor || x.CredentialSHA != g.credential {
		return tx.ErrApproval
	}
	r, e := s.catalog.Latest(ctx, g.old, true)
	if e != nil || r == nil || r.DisplayOnly || r.Identity != next || r.Expires <= time.Now().Unix() || ctx.Err() != nil {
		return tx.ErrRelease
	}
	return nil
}
func (s *Service) issue(ctx context.Context, st tx.State, session string, pass []byte, sel tx.Selection, ingress string) (string, error) {
	if s.requireHost(ctx, ht.GateIssueApproval) != nil {
		return "", tx.ErrState
	}
	if !st.AllowsNew() || s.assertCurrent(ctx, st.Installed) != nil {
		return "", tx.ErrBusy
	}
	if len(pass) < 1 || len(pass) > 72 {
		return "", errDenied
	}
	if e := s.rate.Consume(time.Now()); e != nil {
		return "", e
	}
	x, e := s.binding(ctx, st.Installed, session, true)
	defer clear(x.Verifier)
	if e != nil || bcrypt.CompareHashAndPassword(x.Verifier, pass) != nil {
		return "", errDenied
	}
	r, e := s.catalog.Latest(ctx, st.Installed, false)
	if e != nil || r == nil || r.DisplayOnly || r.Identity.Selection() != sel || s.readyFor == nil || s.readyFor(ctx, st.Installed, r.Identity) != nil {
		return "", tx.ErrRelease
	}
	route, required, e := s.routeFor(ctx, ingress, session, st.Installed, r.Identity)
	if e != nil {
		return "", tx.ErrRelease
	}
	raw := make([]byte, 32)
	if _, e = rand.Read(raw); e != nil {
		return "", tx.ErrState
	}
	ticket := hex.EncodeToString(raw)
	clear(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.grant.ticketSHA != "" && s.grant.expiry > time.Now().Unix() {
		return "", tx.ErrBusy
	}
	exp := min(time.Now().Add(30*time.Minute).Unix(), r.Expires, x.Expires)
	if exp <= time.Now().Unix() || ctx.Err() != nil {
		return "", errDenied
	}
	s.grant = grant{ticketSHA: sum([]byte(ticket)), sessionSHA: sum([]byte(session)), old: st.Installed, next: r.Identity, actor: x.ActorSHA, credential: x.CredentialSHA, expiry: exp, route: route, required: required}
	return ticket, nil
}
func fail(e string) b.Response { return b.Response{Protocol: b.Version, Error: e} }
func (s *Service) view(ctx context.Context, st tx.State, refresh bool) (*b.View, error) {
	if s.requireHost(ctx, ht.GateCheckLedger) != nil {
		return nil, tx.ErrState
	}
	v := &b.View{Installed: project(st.Installed)}
	if j := st.Job; j != nil {
		v.Transaction = &b.Progress{ID: j.ID, Phase: string(j.Phase), Target: project(j.Next)}
	}
	if !st.AllowsNew() {
		if refresh {
			return nil, tx.ErrBusy
		}
		return v, nil
	}
	if s.assertCurrent(ctx, st.Installed) != nil {
		return nil, tx.ErrState
	}
	r, e := s.catalog.Latest(ctx, st.Installed, refresh)
	if e != nil {
		return nil, e
	}
	if r != nil {
		c := r.Identity
		sel := c.Selection()
		v.Candidate = &b.Candidate{Identity: project(c), Selection: b.Selection{ReleaseID: sel.ReleaseID, ManifestSHA256: sel.ManifestSHA256, ArtifactSHA256: sel.ArtifactSHA256}, Notes: r.Notes}
		if r.DisplayOnly {
			return v, nil
		}
		required, e := s.routeRequired(ctx, st.Installed, c)
		v.CanApply = e == nil && (!required || s.verifierConfigured()) && s.readyFor != nil && s.readyFor(ctx, st.Installed, c) == nil
	}
	return v, nil
}
func (s *Service) Handle(ctx context.Context, r b.Request) b.Response {
	if s.requireHost(ctx, ht.GateAdmissionHandle) != nil {
		clear(r.Password)
		return fail("update_service_unavailable")
	}
	if s == nil || s.Engine == nil || r.Protocol != b.Version {
		return fail("update_not_provisioned")
	}
	st, e := s.Engine.Status()
	if e != nil {
		return fail("update_service_unavailable")
	}
	if _, e = s.check(ctx, st.Installed, r.Session); e != nil {
		return fail("update_admin_session_required")
	}
	if r.Command == "status" || r.Command == "check" {
		if r.Command == "check" {
			s.mu.Lock()
			now := time.Now()
			if now.Before(s.nextScan) {
				s.mu.Unlock()
				return fail("update_rate_limited")
			}
			s.nextScan = now.Add(8 * time.Second)
			s.mu.Unlock()
		}
		v, e := s.view(ctx, st, r.Command == "check")
		if e != nil {
			if errors.Is(e, tx.ErrBusy) || errors.Is(e, up.ErrBusy) {
				return fail("update_busy")
			}
			return fail("update_service_unavailable")
		}
		// The UI response must still belong to the same live data version and admin.
		if st2, e := s.Engine.Status(); e != nil || st2.Revision != st.Revision {
			return fail("update_service_unavailable")
		}
		if _, e = s.check(ctx, st.Installed, r.Session); e != nil {
			return fail("update_admin_session_required")
		}
		if s.requireHost(ctx, ht.GateAdmissionHandle) != nil {
			return fail("update_service_unavailable")
		}
		return b.Response{Protocol: b.Version, View: v}
	}
	if r.Command != "apply" || r.Selection == nil || !r.Selection.Valid() {
		return fail("update_release_rejected")
	}
	sel := ts(r.Selection)
	ticket, e := s.issue(ctx, st, r.Session, r.Password, sel, r.IngressTicket)
	clear(r.Password)
	if e != nil {
		switch {
		case errors.Is(e, errDenied):
			return fail("update_reauth_denied")
		case errors.Is(e, errRate):
			return fail("update_rate_limited")
		case errors.Is(e, tx.ErrBusy):
			return fail("update_busy")
		case errors.Is(e, tx.ErrRelease):
			return fail("update_candidate_changed")
		default:
			return fail("update_service_unavailable")
		}
	}
	if s.requireHost(ctx, ht.GateEngineStart) != nil {
		s.mu.Lock()
		if same(s.grant.ticketSHA, sum([]byte(ticket))) {
			s.grant = grant{}
		}
		s.mu.Unlock()
		return fail("update_service_unavailable")
	}
	id, e := s.Engine.Start(ctx, tx.Credentials{SessionProof: r.Session, Approval: ticket}, sel)
	s.mu.Lock()
	if same(s.grant.ticketSHA, sum([]byte(ticket))) {
		s.grant = grant{}
	}
	s.mu.Unlock()
	if e != nil {
		if errors.Is(e, tx.ErrBusy) {
			return fail("update_busy")
		}
		if errors.Is(e, tx.ErrApproval) || errors.Is(e, tx.ErrRelease) {
			return fail("update_release_rejected")
		}
		return fail("update_service_unavailable")
	}
	st, e = s.Engine.Status()
	if e != nil || st.Job == nil || st.Job.ID != id {
		return fail("update_service_unavailable")
	}
	v := &b.View{Installed: project(st.Installed), Transaction: &b.Progress{ID: id, Phase: string(st.Job.Phase), Target: project(st.Job.Next)}}
	return b.Response{Protocol: b.Version, View: v}
}

var errRate = errors.New("update_rate_limited")
