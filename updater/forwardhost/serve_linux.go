//go:build linux

package forwardhost

import (
	"context"
	"encoding/json"
	"golang.org/x/sys/unix"
	"net"
	"os"
	"runtime"
	"strconv"
	ba "telecloud/updater/bootstrapauth"
	hc "telecloud/updater/hostclient"
	"telecloud/updater/lifecycle"
	"telecloud/updater/startup"
	"time"
)

const fdName = "drivecloud-forward-enrollment-v1"

func acceptedListener() (*net.UnixListener, error) {
	// Only our separately installed stock socket may call this mode. Never
	// accept a session-bearing request on the normal updater's socket.
	if os.Geteuid() != 0 || os.Getegid() != 0 || runtime.GOARCH != "arm64" || os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" || os.Getenv("LISTEN_FDNAMES") != fdName {
		return nil, refusal
	}
	const fd = 3
	addr, e := unix.Getsockname(fd)
	u, ok := addr.(*unix.SockaddrUnix)
	if e != nil || !ok || u.Name != ba.Socket {
		return nil, refusal
	}
	for opt, want := range map[int]int{unix.SO_TYPE: unix.SOCK_STREAM, unix.SO_DOMAIN: unix.AF_UNIX, unix.SO_ACCEPTCONN: 1} {
		v, e := unix.GetsockoptInt(fd, unix.SOL_SOCKET, opt)
		if e != nil || v != want {
			return nil, refusal
		}
	}
	unix.CloseOnExec(fd)
	f := os.NewFile(fd, fdName)
	defer f.Close()
	for _, k := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
		if os.Unsetenv(k) != nil {
			return nil, refusal
		}
	}
	l, e := net.FileListener(f)
	if e != nil {
		return nil, refusal
	}
	s, ok := l.(*net.UnixListener)
	if !ok {
		l.Close()
		return nil, refusal
	}
	s.SetUnlinkOnClose(false)
	return s, nil
}

func Serve(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil {
		return refusal
	}
	l, e := acceptedListener()
	if e != nil {
		return e
	}
	defer l.Close()
	c, p, e := load(time.Now())
	if e != nil {
		return e
	}
	if c.Format >= 2 {
		r, _, e := renewedCap(c)
		if e != nil || !listenerMatchesRenewal(l, r.AuthNew) {
			return refusal
		}
	}
	d, e := hc.NewDocker()
	if e != nil {
		return refusal
	}
	var validated protectedTopologyCache
	if c.Format >= 3 {
		validated, e = checkCurrentServe(ctx, d, c, p)
		if e != nil {
			return refusal
		}
	} else if checkCurrent(ctx, d, c, p) != nil {
		return refusal
	}
	// Preserve the genuine stock peer verifier, adding a fresh, restricted
	// topology recheck per guarded peer request only in the successor service.
	verify := ba.RuntimeVerifier(d, c.Runtime)
	if c.Format >= 3 {
		stock := verify
		verify = func(peerCtx context.Context, peer ba.Peer, requestPlan ba.Plan) error {
			if requestPlan != p || checkProtectedTopologyPeer(peerCtx, d, c, p, validated) != nil {
				return refusal
			}
			return stock(peerCtx, peer, requestPlan)
		}
	}
	var server *ba.Server
	if c.Format == 4 {
		server, e = ba.OpenFreshSuccessor(p, ba.LedgerDir(p), verify)
	} else {
		server, e = ba.Open(p, ba.LedgerDir(p), verify)
	}
	if e != nil {
		return refusal
	}
	bound, cancel := context.WithDeadline(ctx, time.Unix(p.ExpiresUnix, 0))
	defer cancel()
	return server.Serve(bound, l)
}

// Prove verifies the protected forward plan against the genuine root-only
// enrollment receipt, the signed release, exact current host/runtime evidence,
// and normal lifecycle gate. An arbitrary browser status page cannot satisfy it.
func Prove(ctx context.Context, q startup.ForwardPlan, receiptSHA string) error {
	// Only a durable stock claim created while the nonce was genuinely fresh
	// permits continuing the exact same transaction. Never treat an expired
	// assertion as authority to start another bootstrap or to rebase the target.
	qb, err := json.Marshal(q)
	if err != nil {
		return refusal
	}
	claim, err := startup.ReadForwardClaim(sha(qb), receiptSHA)
	if err != nil || claim.Prior != q.Prior || claim.Target != q.Target {
		return refusal
	}
	at := time.Unix(claim.ObservedUnix, 0)
	c, p, e := load(at)
	if e != nil || !same(q, c, p) || !validSHA(receiptSHA) {
		return refusal
	}
	r, e := ba.ReadHistoricalReceipt(p, ba.LedgerDir(p))
	if e != nil || r.Plan != p || r.ObservedUnix > claim.ObservedUnix || r.ObservedUnix < c.IssuedUnix {
		return refusal
	}
	b, e := exact(ba.LedgerDir(p)+"/receipt.json", receiptSHA, 16384)
	if e != nil || upCanonicalReceipt(b, r) != nil {
		return refusal
	}
	d, e := hc.NewDocker()
	if e != nil || checkCurrentAt(ctx, d, c, p, at) != nil {
		return refusal
	}
	// Check genuine receipt pins against the persistent normal authorization profile
	// and exact forward current runtime; profile facts must not come from web input.
	var profile lifecycle.Profile
	if err := readCanonical(etc+"/host-profile.json", &profile, 65536); err != nil || profile.ActorSHA != r.ActorSHA || profile.CredentialSHA != r.CredentialSHA {
		return refusal
	}
	var g lifecycle.GenesisRuntime
	if readCanonical(startup.ForwardRuntimeFile, &g, 65536) != nil {
		return refusal
	}
	tb, e := exact(operator+"/forward-2.0.2-transition.json", q.TransitionSHA, 1<<20)
	if e != nil {
		return refusal
	}
	var t transitionProof
	if json.Unmarshal(tb, &t) != nil || g.Format != 2 || g.Identity != q.Target || g.PriorVolume != t.PriorRuntime || g.Prior != t.PriorRuntime.Run || g.Runtime != t.TargetRuntime || g.BoundarySHA != t.BoundarySHA || g.Admission.Target != q.Target.ArtifactSHA256 || g.Admission.LoginSHA != t.LoginSHA || g.Admission.AttestationSHA != t.AttestationSHA {
		return refusal
	}
	if c.Format >= 2 {
		_, cap, e := renewedCap(c)
		if e != nil || g.Enrollment == nil || *g.Enrollment != cap {
			return refusal
		}
	}
	return lifecycle.ProveBootstrap(ctx, q.Target)
}
