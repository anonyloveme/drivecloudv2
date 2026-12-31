//go:build linux

package forwardanchor

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	up "telecloud/updater"
	tx "telecloud/updater/transaction"
	"time"
)

const (
	PolicyFile          = "/etc/drivecloud-updater/policy.json"
	GenesisEnvelope     = "/etc/drivecloud-updater/bootstrap-a-envelope.json"
	BootstrapClaim      = "/etc/drivecloud-updater/bootstrap-a-claim.json"
	BootstrapReceipt    = "/etc/drivecloud-updater/bootstrap-a-receipt.json"
	MetadataDir         = "/var/lib/drivecloud-updater/metadata"
	ForwardPlanFileV3   = "/etc/drivecloud-updater/bootstrap-forward-plan-v3.json"
	ForwardEnvelopeFile = "/etc/drivecloud-updater/bootstrap-forward-envelope.json"
	ForwardClaim        = "/etc/drivecloud-updater/bootstrap-forward-claim.json"
	ForwardReceipt      = "/etc/drivecloud-updater/bootstrap-forward-receipt.json"
	ForwardRuntimeFile  = "/etc/drivecloud-updater/bootstrap-forward-runtime.json"
	ForwardOpenIntent   = "/etc/drivecloud-updater/bootstrap-forward-open-intent.json"
	ForwardOpenReceipt  = "/etc/drivecloud-updater/bootstrap-forward-open-receipt.json"
	opDir               = "/var/lib/drivecloud-bootstrap-operator"
	opConfig            = "/etc/drivecloud-bootstrap-operator"
	oldHostPath         = opConfig + "/forward-2.0.2-host-compatibility-v5.json"
	contextPath         = "/etc/drivecloud-updater/forward-enrollment-context-v3.json"
	contextPinPath      = "/etc/drivecloud-updater/forward-enrollment-context-v3.sha256"
	knownPublicKey      = "aHvINtWA2LapgmopuE6aluNy4YIlo6b7kZTrblq4iA4="
)

type snapshot struct {
	root           string
	owner          owner
	now            time.Time
	files          map[string]*protectedFile
	missing        map[string]bool
	ledgers        []*ledger
	historicalBoot string
}

func (s *snapshot) close() {
	for _, l := range s.ledgers {
		l.Close()
	}
	for _, p := range s.files {
		_ = p.Close()
	}
}
func (s *snapshot) stable() bool {
	for _, p := range s.files {
		if !p.stable() {
			return false
		}
	}
	for p := range s.missing {
		if _, e := os.Lstat(filepath.Join(s.root, strings.TrimPrefix(p, "/"))); !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	for _, l := range s.ledgers {
		if !l.same() || !l.absent("receipt.json.pending") || !l.absent("challenge.json.pending") {
			return false
		}
	}
	return true
}

// All caller paths are private fixed stock names, except the authenticated
// lowercase plan digest ledger path. The production entry has no caller input.
func (s *snapshot) rootRead(path string, n int64, mode os.FileMode) ([]byte, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || n < 1 || n > 1<<20 {
		return nil, errStartup
	}
	p := s.files[path]
	if p == nil {
		q, e := openUnder(s.root, strings.TrimPrefix(path, "/"), s.owner, uint32(mode), n)
		if e != nil {
			return nil, errStartup
		}
		s.files[path] = q
		p = q
	}
	if !regularPin(p.pin, s.owner, uint32(mode), n) {
		return nil, errStartup
	}
	return p.readSmall()
}
func (s *snapshot) notExist(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	if _, e := os.Lstat(filepath.Join(s.root, strings.TrimPrefix(path, "/"))); !errors.Is(e, os.ErrNotExist) {
		return false
	}
	s.missing[path] = true
	return true
}
func localFilesystem(path string) bool {
	var fs unix.Statfs_t
	if unix.Statfs(path, &fs) != nil {
		return false
	}
	switch fs.Type {
	case unix.EXT4_SUPER_MAGIC, unix.XFS_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC:
		return true
	default:
		return false
	}
}
func (s *snapshot) legacyAbsent() bool {
	for _, f := range []string{BootstrapClaim, BootstrapReceipt, "/etc/drivecloud-updater/bootstrap-a-runtime.json", "/etc/drivecloud-updater/bootstrap-a-open-intent.json", "/etc/drivecloud-updater/bootstrap-a-open-receipt.json"} {
		if !s.notExist(f) {
			return false
		}
	}
	return true
}
func (s *snapshot) pinnedRoot(path, want string, n int64) ([]byte, error) {
	if !hash64(want) {
		return nil, errStartup
	}
	b, e := s.rootRead(path, n, 0400)
	if e != nil || digest(b) != want {
		return nil, errStartup
	}
	return b, nil
}
func (s *snapshot) verifyPrior(q ForwardPlan) error {
	var p struct {
		Format   int
		Identity tx.Identity
	}
	r, e := s.pinnedRoot(opConfig+"/plan.json", q.PriorOperatorPlanSHA, 1048576)
	if e != nil || json.Unmarshal(r, &p) != nil || p.Format != 3 || p.Identity != q.Prior {
		return errStartup
	}
	type priorProof struct {
		Format                                                                           int
		Phase, BootID, OperatorPlanSHA, PlanSHA, StageSHA, ParityReceiptSHA, BoundarySHA string
		TimeUnix                                                                         int64
		Runtime                                                                          json.RawMessage
	}
	read := func(f, h string) (v priorProof, e error) {
		b, e := s.pinnedRoot(opDir+"/"+f, h, 1048576)
		if e != nil {
			return v, e
		}
		e = json.Unmarshal(b, &v)
		return
	}
	prom, e := read("promotion.json", q.PriorPromotionSHA)
	if e != nil || prom.Format != 2 || prom.Phase != "promoted" || prom.OperatorPlanSHA != q.PriorOperatorPlanSHA ||
		prom.ParityReceiptSHA != q.PriorParitySHA || prom.BoundarySHA != q.PriorBoundarySHA || prom.TimeUnix != q.PriorPromotionUnix ||
		!hash64(prom.PlanSHA) || !hash64(prom.StageSHA) || prom.BootID == "" {
		return errStartup
	}
	b, e := read("irreversible.json", q.PriorBoundarySHA)
	if e != nil || b.Format != 2 || b.Phase != "possible_external_writes_before_stageguard_promote" ||
		b.OperatorPlanSHA != q.PriorOperatorPlanSHA || b.ParityReceiptSHA != q.PriorParitySHA || b.PlanSHA != prom.PlanSHA ||
		b.StageSHA != prom.StageSHA || b.BootID != prom.BootID || b.TimeUnix <= 0 || b.TimeUnix > prom.TimeUnix || !bytes.Equal(b.Runtime, prom.Runtime) {
		return errStartup
	}
	z, e := read("A-staged-parity.json", q.PriorParitySHA)
	if e != nil || z.Format != 1 || z.Phase != "guarded_A_full_durable_parity" || z.PlanSHA != q.PriorOperatorPlanSHA ||
		z.StageSHA != prom.StageSHA || z.BootID != prom.BootID || z.TimeUnix <= 0 || z.TimeUnix > b.TimeUnix ||
		b.TimeUnix-z.TimeUnix > 60 || !bytes.Equal(z.Runtime, prom.Runtime) {
		return errStartup
	}
	var rt struct{ Identity tx.Identity }
	if json.Unmarshal(prom.Runtime, &rt) != nil || rt.Identity != q.Prior {
		return errStartup
	}
	return nil
}
func (s *snapshot) ReadForwardPlan(planSHA string) (ForwardPlan, error) {
	var q ForwardPlan
	active := ForwardPlanFileV3
	b, e := s.pinnedRoot(active, planSHA, 32768)
	if e != nil || up.CanonicalDecode(b, &q) != nil || !forwardPlanValid(q) || !s.legacyAbsent() || s.verifyPrior(q) != nil {
		return ForwardPlan{}, errStartup
	}
	return q, nil
}
func (s *snapshot) loadForward(p up.Policy, prior []byte, planSHA, receiptSHA string, now time.Time) (ForwardPlan, []byte, ForwardRecord, error) {
	var bad ForwardRecord
	q, e := s.ReadForwardPlan(planSHA)
	if e != nil {
		return q, nil, bad, e
	}
	b, e := s.pinnedRoot(ForwardEnvelopeFile, q.TargetEnvelopeSHA, up.MaxEnvelopeBytes)
	if e != nil {
		return q, nil, bad, e
	}
	if _, e = s.forwardProof(q, receiptSHA, now); e != nil {
		return q, nil, bad, e
	}
	r, e := forwardRecordFor(p, prior, b, q, planSHA, receiptSHA, now)
	if e != nil {
		return q, nil, bad, e
	}
	profile, e := s.rootRead("/etc/drivecloud-updater/host-profile.json", 65536, 0400)
	if e != nil {
		return q, nil, bad, e
	}
	genesis, e := s.rootRead(ForwardRuntimeFile, 65536, 0400)
	if e != nil {
		return q, nil, bad, e
	}
	r.HostProfileSHA = digest(profile)
	r.GenesisRuntimeSHA = digest(genesis)
	return q, b, r, nil
}
func (s *snapshot) forwardProof(q ForwardPlan, want string, now time.Time) (Receipt, error) {
	var r Receipt
	dir := "/var/lib/drivecloud-bootstrap-auth/" + q.EnrollmentPlanSHA
	b, e := s.pinnedRoot(dir+"/receipt.json", want, 32768)
	if e != nil || up.CanonicalDecode(b, &r) != nil || r.Plan.PlanSHA != q.EnrollmentPlanSHA || r.Plan.RuntimeSHA != q.TargetRuntimeSHA || r.Plan.ReleaseSHA != q.Target.ArtifactSHA256 || r.Plan.Version != q.Target.Version || r.ObservedUnix > now.Unix() || r.ObservedUnix <= q.PriorPromotionUnix {
		return Receipt{}, errStartup
	}
	defer clear(b)
	checked, e := s.readHistoricalReceipt(r.Plan, dir)
	if e != nil || checked != r || ReceiptSHA(checked) != want {
		return Receipt{}, errStartup
	}
	s.historicalBoot = checked.Plan.BootID
	return r, nil
}
func (s *snapshot) completedForward(p up.Policy, prior []byte) (ForwardRecord, error) {
	var rec ForwardRecord
	if !s.legacyAbsent() {
		return rec, errStartup
	}
	c, e := s.rootRead(ForwardClaim, 32768, 0400)
	if e != nil {
		return rec, errStartup
	}
	r, e := s.rootRead(ForwardReceipt, 32768, 0400)
	if e != nil || !bytes.Equal(c, r) || up.CanonicalDecode(c, &rec) != nil || rec.ObservedUnix <= 0 || rec.ObservedUnix > s.now.Unix() {
		return ForwardRecord{}, errStartup
	}
	_, _, want, e := s.loadForward(p, prior, rec.PlanSHA, rec.EnrollmentReceiptSHA, time.Unix(rec.ObservedUnix, 0))
	if e != nil || want != rec {
		return ForwardRecord{}, errStartup
	}
	return rec, nil
}

// Inspection is evidence only, not authorization. No constructor from caller
// bytes, no serialized grant and no permission/IsValid API.
type Inspection struct {
	record                         ForwardRecord
	oldHostSHA, recordSHA, openSHA string
	openIssued                     int64
	observedAt                     int64
	historicalBoot                 string
}

func (i Inspection) Record() ForwardRecord    { return i.record }
func (i Inspection) OldHostSHA() string       { return i.oldHostSHA }
func (i Inspection) RecordSHA() string        { return i.recordSHA }
func (i Inspection) OpenSHA() string          { return i.openSHA }
func (i Inspection) OpenIssuedUnix() int64    { return i.openIssued }
func (i Inspection) ReadbackUnix() int64      { return i.observedAt }
func (i Inspection) EnrollmentBootID() string { return i.historicalBoot }

// ReadV3 performs the stricter recovery-specific protected root read of the
// exact stock completed V3 bootstrap. It cannot read another path, receive an
// expected time/hash from an untrusted caller or grant operation. No runtime
// wiring in this draft. New host verification must independently bind the
// actual protected old host receipt structure, signed artifacts, own executable,
// current generation and trustworthy new receipt chronology to this inspection.
func ReadV3() (Inspection, error) {
	if os.Geteuid() != 0 || os.Getegid() != 0 || runtime.GOARCH != "arm64" || !localFilesystem(filepath.Dir(PolicyFile)) {
		return Inspection{}, errStartup
	}
	s := &snapshot{root: "/", owner: owner{0, 0}, now: time.Now(), files: map[string]*protectedFile{}, missing: map[string]bool{}}
	defer s.close()
	pRaw, e := s.rootRead(PolicyFile, 16384, 0400)
	if e != nil {
		return Inspection{}, errStartup
	}
	p, e := up.DecodePolicy(pRaw)
	if e != nil || p.StateDir != MetadataDir || p.PublicKey != knownPublicKey {
		return Inspection{}, errStartup
	}
	prior, e := s.rootRead(GenesisEnvelope, up.MaxEnvelopeBytes, 0400)
	if e != nil {
		return Inspection{}, errStartup
	}
	rec, e := s.completedForward(p, prior)
	if e != nil || !actualBase2(rec) {
		return Inspection{}, errStartup
	}
	return s.finalInspection(rec)
}
func actualBase2(rec ForwardRecord) bool {
	return rec.Target == (tx.Identity{Sequence: 2, Version: "2.0.2", Commit: "4232205aae5bf3aaf20cf17d32fc00cfcc848fa1", Schema: 1, ManifestSHA256: "8210b8ec47134d32e7becf1e223673cb05b9330ff5fcb56164783dab5e997902", ArtifactSHA256: "b4f235a82d08f0f2219f8849623e6f8c861f644f304e0ceee403abd86f0901d8", ArtifactBytes: 96801128}) && rec.TargetEnvelopeSHA == "a8d6295143615807a0652f08a2045ba665376db7c41f887e323978901d912f6d"
}
func (s *snapshot) finalInspection(rec ForwardRecord) (Inspection, error) {
	var bad Inspection
	// Recovery only exact V3; the original stock v1/v2 selection remains unchanged.
	q, e := s.ReadForwardPlan(rec.PlanSHA)
	if e != nil {
		return bad, errStartup
	}
	oldRaw, e := s.rootRead(oldHostPath, 65536, 0400)
	if e != nil {
		return bad, errStartup
	}
	expectedHostSHA := digest(oldRaw)
	ctx, e := s.pinnedRoot(contextPath, q.EnrollmentPlanSHA, 65536)
	if e != nil {
		return bad, errStartup
	}
	pin, e := s.rootRead(contextPinPath, 65, 0400)
	if e != nil || string(pin) != q.EnrollmentPlanSHA+"\n" {
		return bad, errStartup
	}
	if contextMatches(ctx, expectedHostSHA, rec.Target) != nil || !contextBootMatches(ctx, s.historicalBoot) {
		return bad, errStartup
	}
	raw, e := s.rootRead(ForwardReceipt, 32768, 0400)
	if e != nil {
		return bad, errStartup
	}
	var checked ForwardRecord
	if up.CanonicalDecode(raw, &checked) != nil || checked != rec {
		return bad, errStartup
	}
	op, e := s.rootRead(ForwardOpenIntent, 32768, 0400)
	if e != nil {
		return bad, errStartup
	}
	opened, e := s.rootRead(ForwardOpenReceipt, 32768, 0400)
	if e != nil {
		return bad, errStartup
	}
	z, e := openMatches(op, opened, rec, s.now)
	if e != nil || !s.stable() {
		return bad, errStartup
	}
	return Inspection{rec, expectedHostSHA, digest(raw), digest(opened), z.Issued, s.now.Unix(), s.historicalBoot}, nil
}

// Context was already full-byte pinned to immutable historical plan. Bind its
// actual enrollment boot to the same validated historical ledger proof.
func contextBootMatches(ctx []byte, boot string) bool {
	var old struct{ BootID string }
	return bootRE.MatchString(boot) && json.Unmarshal(ctx, &old) == nil && old.BootID == boot
}
func contextMatches(ctx []byte, expectedHostSHA string, target tx.Identity) error {
	// Stock partial decoding only *after* exact protected full-byte context pin.
	var old struct {
		Format                 int
		HostCompatibilityV5SHA string
		Runtime                struct{ Identity tx.Identity }
	}
	if !hash64(expectedHostSHA) || json.Unmarshal(ctx, &old) != nil || old.Format != 4 ||
		old.HostCompatibilityV5SHA != expectedHostSHA || old.Runtime.Identity != target {
		return errStartup
	}
	return nil
}
func openMatches(op, opened []byte, rec ForwardRecord, now time.Time) (openIntent, error) {
	var z openIntent
	if !bytes.Equal(op, opened) || up.CanonicalDecode(opened, &z) != nil ||
		z.Format != 1 || z.Identity != rec.Target || len(z.Job) != 32 ||
		z.Issued < rec.ObservedUnix || z.Issued > now.Unix() {
		return openIntent{}, errStartup
	}
	jid, e := hex.DecodeString(z.Job)
	if e != nil || len(jid) != 16 || hex.EncodeToString(jid) != z.Job || z.Job == strings.Repeat("0", 32) {
		return openIntent{}, errStartup
	}
	return z, nil
}
