package transaction

import (
	"context"
	"regexp"
	"strings"
)

// RouteEvidence is returned ONLY by the root-owned, enrolled, one-shot ingress
// verifier. It does not itself prove TLS. ProofSHA commits to the actual trusted
// HTTPS ingress, exact route/connector generation, request and consumed ticket.
// It must never contain a browser token, password, or their persistent digest.
type RouteEvidence struct {
	Kind        string
	Origin      string
	ProofSHA    string
	IssuedUnix  int64
	ExpiresUnix int64
}

var routeHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?([.][a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// The actual host must additionally equal the independently enrolled origin.
// No paths, ports, userinfo, query, escapes, IP literals or uppercase aliases.
func CanonicalRouteOrigin(s string) bool {
	host, ok := strings.CutPrefix(s, "https://")
	if !ok || len(host) > 253 || !routeHost.MatchString(host) {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) > 63 {
			return false
		}
	}
	for _, r := range host {
		if r >= 'a' && r <= 'z' {
			return true
		}
	}
	return false
}

func (r RouteEvidence) ValidAt(at int64) bool {
	return (r.Kind == "enrolled_connector_https_v1" || r.Kind == "direct_tls_https_v1") &&
		CanonicalRouteOrigin(r.Origin) && hashOK(r.ProofSHA) &&
		r.IssuedUnix > 0 && r.ExpiresUnix > r.IssuedUnix &&
		r.ExpiresUnix-r.IssuedUnix <= 120 && at >= r.IssuedUnix && at < r.ExpiresUnix
}

// ApplyReceipt is non-secret, job-bound historical evidence of an authenticated
// Apply. It is not a Telegram send grant and does not replace fresh runtime,
// route, writer, admin or qualified backup binding checks. ReceiptSHA is the
// typed canonical JSON digest with ReceiptSHA empty. The trusted append-only
// journal authenticates its origin and MUST forbid changing it on transitions.
type ApplyReceipt struct {
	Format                  int
	Job                     string
	Old, Next               Identity
	ActorSHA, CredentialSHA string
	Route                   RouteEvidence
	IssuedUnix              int64
	ReceiptSHA              string
}

func (r ApplyReceipt) calculatedSHA() string {
	r.ReceiptSHA = ""
	return digest(r)
}

func (r ApplyReceipt) ValidFor(j Job) bool {
	return r.Format == 1 && r.Job == j.ID && hex32.MatchString(r.Job) &&
		r.Old == j.Old && r.Next == j.Next && newer(r.Next, r.Old) &&
		hashOK(r.ActorSHA) && hashOK(r.CredentialSHA) &&
		r.IssuedUnix > 0 && r.IssuedUnix <= j.UpdatedUnix &&
		(j.Phase != Accepted || r.IssuedUnix == j.UpdatedUnix) &&
		r.Route.ValidAt(r.IssuedUnix) && hashOK(r.ReceiptSHA) &&
		r.ReceiptSHA == r.calculatedSHA()
}

// NewApplyReceipt is called only after independent admin session, password,
// signed release, and the optional verified-route capability have been checked.
func NewApplyReceipt(j Job, actor, credential string, route RouteEvidence) (*ApplyReceipt, error) {
	r := ApplyReceipt{Format: 1, Job: j.ID, Old: j.Old, Next: j.Next,
		ActorSHA: actor, CredentialSHA: credential, Route: route, IssuedUnix: j.UpdatedUnix}
	r.ReceiptSHA = r.calculatedSHA()
	if j.Phase != Accepted || !r.ValidFor(j) {
		return nil, ErrApproval
	}
	return &r, nil
}

func sameApplyReceipt(a, b *ApplyReceipt) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// The real admission service implements this supplemental authority. After
// Resolve, before Save or launching any effect, the engine attaches the receipt
// to the newly generated job ID. Nil is allowed only when the trusted service
// has positively established that authenticated-route qualification isn't needed.
// Legacy synthetic authorities need not implement this interface.
type ApplyReceiptAuthority interface {
	ApplyReceiptFor(context.Context, Credentials, Job) (*ApplyReceipt, error)
}
