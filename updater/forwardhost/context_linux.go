//go:build linux

// Package forwardhost validates the fixed, root-protected forward-enrollment
// context. It never reads application credentials, opens a public route, or
// starts or stops a container.
package forwardhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	up "telecloud/updater"
	ba "telecloud/updater/bootstrapauth"
	hc "telecloud/updater/hostclient"
	tx "telecloud/updater/transaction"
)

const (
	etc         = "/etc/drivecloud-updater"
	operator    = "/var/lib/drivecloud-bootstrap-operator"
	privatePlan = etc + "/forward-enrollment-context.json"
	planPin     = etc + "/forward-enrollment-context.sha256"

	origin = "http://localhost:18191"
)

var refusal = errors.New("forward enrollment refused")
var hex64 = regexp.MustCompile("^[a-f0-9]{64}$")

func validSHA(s string) bool { return hex64.MatchString(s) && s != strings.Repeat("0", 64) }
func sha(b []byte) string    { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

type EnrollmentContext struct {
	Format                                                                                   int
	Purpose, BootID, PrivateOrigin                                                           string
	IssuedUnix, ExpiresUnix, PriorPromotionUnix                                              int64
	PriorOperatorPlanSHA, PriorPromotionSHA, PriorParitySHA, PriorBoundarySHA, TransitionSHA string
	ProfileTemplateSHA                                                                       string
	PolicySHA, PriorEnvelopeSHA, TargetEnvelopeSHA                                           string
	Prior                                                                                    tx.Identity
	Runtime                                                                                  hc.RuntimeBinding
	HostCompatibilityV3SHA                                                                   string `json:"HostCompatibilityV3SHA,omitempty"`
	SocketRenewalSHA                                                                         string `json:"SocketRenewalSHA,omitempty"`
	TransitionPlanSHA                                                                        string `json:"TransitionPlanSHA,omitempty"`
	HostCompatibilityV4SHA                                                                   string `json:"HostCompatibilityV4SHA,omitempty"`
	SocketRenewalV2SHA                                                                       string `json:"SocketRenewalV2SHA,omitempty"`
	PriorContextSHA                                                                          string `json:"PriorContextSHA,omitempty"`
	PriorForwardPlanSHA                                                                      string `json:"PriorForwardPlanSHA,omitempty"`
	HostCompatibilityV5SHA                                                                   string `json:"HostCompatibilityV5SHA,omitempty"`
	ExpiredAttemptSHA                                                                        string `json:"ExpiredAttemptSHA,omitempty"`
	PriorContextV2SHA                                                                        string `json:"PriorContextV2SHA,omitempty"`
	PriorForwardPlanV2SHA                                                                    string `json:"PriorForwardPlanV2SHA,omitempty"`
	PriorTopologySHA                                                                         string `json:"PriorTopologySHA,omitempty"`
}

func protected(path string, limit int64) ([]byte, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || limit < 1 {
		return nil, refusal
	}
	for p := filepath.Dir(path); ; p = filepath.Dir(p) {
		var s unix.Stat_t
		if unix.Lstat(p, &s) != nil || s.Mode&unix.S_IFMT != unix.S_IFDIR || s.Uid != 0 || s.Mode&0022 != 0 {
			return nil, refusal
		}
		if p == "/" {
			break
		}
	}
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if e != nil {
		return nil, refusal
	}
	f := os.NewFile(uintptr(fd), "protected")
	defer f.Close()
	var a, b unix.Stat_t
	if unix.Fstat(fd, &a) != nil || a.Mode&0177777 != unix.S_IFREG|0400 || a.Uid != 0 || a.Gid != 0 || a.Nlink != 1 || a.Size < 1 || a.Size > limit {
		return nil, refusal
	}
	raw, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(raw)) != a.Size || unix.Lstat(path, &b) != nil || a.Dev != b.Dev || a.Ino != b.Ino || a.Ctim != b.Ctim {
		return nil, refusal
	}
	return raw, nil
}
func exact(path, want string, limit int64) ([]byte, error) {
	if !validSHA(want) {
		return nil, refusal
	}
	b, e := protected(path, limit)
	if e != nil || sha(b) != want {
		return nil, refusal
	}
	return b, nil
}
func verifyIdentity(raw []byte, p up.Policy, floor up.Floor, want tx.Identity, at time.Time) error {
	v, e := up.VerifyEnvelope(raw, p, floor, at)
	if e != nil || !v.Compatible(p) {
		return refusal
	}
	m, a := v.Manifest(), v.Artifact()
	got := tx.Identity{Sequence: m.Sequence, Version: m.Version, Commit: m.Commit, Schema: m.ToSchema, ManifestSHA256: v.Hash(), ArtifactSHA256: a.SHA256, ArtifactBytes: a.Bytes}
	if got != want || !got.Valid() || m.FromSchema != m.ToSchema || !m.BackwardCompatible || m.MigrationSHA != "" || len(m.Artifacts) != 1 || a.Arch != "arm64" || a.OS != "linux" {
		return refusal
	}
	return nil
}
func load(now time.Time) (EnrollmentContext, ba.Plan, error) {
	var c EnrollmentContext
	var no ba.Plan
	activePlan, activePin, successor := activeContextPaths()
	pin, e := protected(activePin, 65)
	if e != nil {
		return c, no, e
	}
	ps := strings.TrimSuffix(string(pin), "\n")
	if !validSHA(ps) {
		return c, no, refusal
	}
	raw, e := exact(activePlan, ps, 65536)
	if e != nil || up.CanonicalDecode(raw, &c) != nil || !validContextFormat(c) || successor != (c.Format >= 3) || (activePlan == privatePlanV3) != (c.Format == 4) || c.PrivateOrigin != origin || c.IssuedUnix <= 0 || c.IssuedUnix > now.Unix() || c.ExpiresUnix <= now.Unix() || c.ExpiresUnix-c.IssuedUnix > 300 || c.PriorPromotionUnix <= 0 || c.PriorPromotionUnix > c.IssuedUnix {
		return c, no, refusal
	}
	boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil || strings.TrimSpace(string(boot)) != c.BootID {
		return c, no, refusal
	}
	old, cur := c.Prior, c.Runtime.Identity
	if !old.Valid() || old.Sequence != 1 || old.Version != "2.0.0" || !cur.Valid() || cur.Sequence != 2 || cur.Version != "2.0.2" || cur.Schema != old.Schema || old.Commit == cur.Commit || old.ArtifactSHA256 == cur.ArtifactSHA256 || !c.Runtime.Run.Valid() || c.Runtime.Run.ArtifactSHA != cur.ArtifactSHA256 || c.Runtime.Run.Bytes != cur.ArtifactBytes || c.Runtime.Run.CID != c.Runtime.Seen.CID {
		return c, no, refusal
	}
	for path, digest := range map[string]string{
		"/etc/drivecloud-bootstrap-operator/plan.json": c.PriorOperatorPlanSHA, operator + "/A-staged-parity.json": c.PriorParitySHA, operator + "/irreversible.json": c.PriorBoundarySHA,
	} {
		if _, e = exact(path, digest, 4<<20); e != nil {
			return c, no, e
		}
	}
	raw, e = exact(operator+"/promotion.json", c.PriorPromotionSHA, 4<<20)
	if e != nil {
		return c, no, e
	}
	var promotion struct {
		Phase, BootID, OperatorPlanSHA, ParityReceiptSHA, BoundarySHA string
		TimeUnix                                                      int64
		Runtime                                                       hc.RuntimeBinding
	}
	if json.Unmarshal(raw, &promotion) != nil || promotion.Phase != "promoted" || promotion.Runtime.Identity != old || promotion.TimeUnix != c.PriorPromotionUnix || promotion.OperatorPlanSHA != c.PriorOperatorPlanSHA || promotion.ParityReceiptSHA != c.PriorParitySHA || promotion.BoundarySHA != c.PriorBoundarySHA || promotion.Runtime.Run.CID == c.Runtime.Run.CID || promotion.Runtime.DB == c.Runtime.DB {
		return c, no, refusal
	}
	// The second runtime must be on the verified successor snapshot, and must not
	// replace the promoted source files or share its live SQLite database.
	if transition(c, promotion.Runtime) != nil {
		return c, no, refusal
	}
	policyRaw, e := exact(etc+"/policy.json", c.PolicySHA, 16384)
	if e != nil {
		return c, no, e
	}
	p, e := up.DecodePolicy(policyRaw)
	if e != nil || p.Validate() != nil || p.InstalledVersion != old.Version || p.InstalledSequence != 1 || p.InstalledCommit != old.Commit || p.InstalledSchema != old.Schema || p.InstalledManifestSHA != old.ManifestSHA256 {
		return c, no, refusal
	}
	floor := up.Floor{Sequence: 1, Hash: old.ManifestSHA256, Version: old.Version}
	for _, x := range []struct {
		path, pin string
		id        tx.Identity
		at        time.Time
	}{
		{etc + "/bootstrap-a-envelope.json", c.PriorEnvelopeSHA, old, time.Unix(c.PriorPromotionUnix, 0)},
		{etc + "/bootstrap-forward-envelope.json", c.TargetEnvelopeSHA, cur, now},
	} {
		b, e := exact(x.path, x.pin, up.MaxEnvelopeBytes)
		if e != nil || verifyIdentity(b, p, floor, x.id, x.at) != nil {
			return c, no, refusal
		}
	}
	planCheck, pinCheck, successorCheck := activeContextPaths()
	if planCheck != activePlan || pinCheck != activePin || successorCheck != successor {
		return c, no, refusal
	}
	return c, ba.Plan{BootID: c.BootID, PlanSHA: ps, RuntimeSHA: ba.RuntimeSHA(c.Runtime), ReleaseSHA: cur.ArtifactSHA256, CID: c.Runtime.Run.CID, Version: cur.Version, ExpiresUnix: c.ExpiresUnix}, nil
}

func checkCurrent(ctx context.Context, d *hc.Docker, c EnrollmentContext, plan ba.Plan) error {
	return checkCurrentAt(ctx, d, c, plan, time.Now())
}
func checkCurrentAt(ctx context.Context, d *hc.Docker, c EnrollmentContext, plan ba.Plan, at time.Time) error {
	if ctx == nil || ctx.Err() != nil || d == nil {
		return refusal
	}
	a, p, e := load(at)
	if e != nil || a != c || plan != p {
		return refusal
	}
	rt, e := d.BindLiveDB(ctx, c.Runtime.Identity, c.Runtime.Run, c.Runtime.Data, c.Runtime.DB)
	if e != nil || rt != c.Runtime {
		return refusal
	}
	if d.ProveSingleRuntime(ctx, hc.RuntimeIntent{Old: rt}, rt.Seen) != nil {
		return refusal
	}
	if c.Format >= 2 {
		r, cap, e := renewedCap(c)
		if e != nil || r.RuntimeSHA != ba.RuntimeSHA(rt) {
			return refusal
		}
		raw, e := exact(etc+"/policy.json", c.PolicySHA, 16384)
		if e != nil {
			return refusal
		}
		pol, e := up.DecodePolicy(raw)
		if e != nil || d.ProveForwardGenesisUpdater(ctx, rt, pol.UIOrigin, cap) != nil {
			return refusal
		}
	}
	return nil
}

// SameContext is used by the signed forward operator before deriving profile
// pins from a real one-use receipt; never turn a browser JSON into a receipt.
func SameContext(expectedSHA string) (EnrollmentContext, ba.Plan, error) {
	c, p, e := load(time.Now())
	if e != nil || p.PlanSHA != expectedSHA {
		return EnrollmentContext{}, ba.Plan{}, refusal
	}
	return c, p, nil
}
