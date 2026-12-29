//go:build linux

package startup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	up "telecloud/updater"
	auth "telecloud/updater/bootstrapauth"
	tx "telecloud/updater/transaction"
	"time"
)

const (
	ForwardPlanFile     = "/etc/drivecloud-updater/bootstrap-forward-plan.json"
	ForwardPlanFileV2   = "/etc/drivecloud-updater/bootstrap-forward-plan-v2.json"
	ForwardPlanFileV3   = "/etc/drivecloud-updater/bootstrap-forward-plan-v3.json"
	ForwardEnvelopeFile = "/etc/drivecloud-updater/bootstrap-forward-envelope.json"
	ForwardClaim        = "/etc/drivecloud-updater/bootstrap-forward-claim.json"
	ForwardReceipt      = "/etc/drivecloud-updater/bootstrap-forward-receipt.json"
	ForwardRuntimeFile  = "/etc/drivecloud-updater/bootstrap-forward-runtime.json"
	ForwardOpenIntent   = "/etc/drivecloud-updater/bootstrap-forward-open-intent.json"
	ForwardOpenReceipt  = "/etc/drivecloud-updater/bootstrap-forward-open-receipt.json"
	opDir               = "/var/lib/drivecloud-bootstrap-operator"
	opConfig            = "/etc/drivecloud-bootstrap-operator"
)

// No fallback to prior context after any successor artifact exists, even malformed.
func UseForwardPlanV3() bool {
	for _, p := range []string{ForwardPlanFileV3, "/etc/drivecloud-updater/forward-enrollment-context-v3.json", "/etc/drivecloud-updater/forward-enrollment-context-v3.sha256", "/etc/drivecloud-bootstrap-operator/forward-2.0.2-host-compatibility-v5.json", "/etc/drivecloud-bootstrap-operator/forward-2.0.2-expired-attempt-v3.json"} {
		if _, e := os.Lstat(p); !os.IsNotExist(e) {
			return true
		}
	}
	return false
}
func UseForwardPlanV2() bool {
	if UseForwardPlanV3() {
		return true
	}
	for _, p := range []string{ForwardPlanFileV2, "/etc/drivecloud-updater/forward-enrollment-context-v2.json", "/etc/drivecloud-updater/forward-enrollment-context-v2.sha256", "/etc/drivecloud-bootstrap-operator/forward-2.0.2-host-compatibility-v4.json", "/etc/drivecloud-bootstrap-operator/forward-2.0.2-auth-socket-terminal-v2.json", "/etc/drivecloud-bootstrap-operator/forward-2.0.2-auth-socket-renewal-v2.json"} {
		if _, e := os.Lstat(p); !os.IsNotExist(e) {
			return true
		}
	}
	return false
}
func ActiveForwardPlanFile() string {
	if UseForwardPlanV3() {
		return ForwardPlanFileV3
	}
	if UseForwardPlanV2() {
		return ForwardPlanFileV2
	}
	return ForwardPlanFile
}
func forwardAbsent() bool {
	if UseForwardPlanV2() {
		return false
	}
	for _, f := range []string{ForwardPlanFile, ForwardPlanFileV2, ForwardPlanFileV3, ForwardEnvelopeFile, ForwardClaim, ForwardReceipt, ForwardRuntimeFile, ForwardOpenIntent, ForwardOpenReceipt} {
		if !notExist(f) {
			return false
		}
	}
	return true
}
func legacyAbsent() bool {
	for _, f := range []string{BootstrapClaim, BootstrapReceipt, "/etc/drivecloud-updater/bootstrap-a-runtime.json", "/etc/drivecloud-updater/bootstrap-a-open-intent.json", "/etc/drivecloud-updater/bootstrap-a-open-receipt.json"} {
		if !notExist(f) {
			return false
		}
	}
	return true
}
func forwardLayout() stateLayout {
	d := fixedLayout()
	d.claim = ForwardClaim
	d.receipt = ForwardReceipt
	return d
}
func pinnedRoot(path, want string, n int64) ([]byte, error) {
	if !hash64(want) {
		return nil, errStartup
	}
	b, e := rootRead(path, n, 0400)
	if e != nil || digest(b) != want {
		return nil, errStartup
	}
	return b, nil
}

// A's exact durable promotion, parity and irreversible boundary must remain
// present. Read only named non-secret receipts; the approved forward plan
// carries full hashes of existing bytes. Partial field decoding below never
// substitutes for these full content pins.
func verifyPrior(q ForwardPlan) error {
	var p struct {
		Format   int
		Identity tx.Identity
	}
	r, e := pinnedRoot(opConfig+"/plan.json", q.PriorOperatorPlanSHA, 1048576)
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
		b, e := pinnedRoot(opDir+"/"+f, h, 1048576)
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

// ReadForwardPlan accepts only the fixed versioned root plan; no caller path.
func ReadForwardPlan(planSHA string) (ForwardPlan, error) {
	var q ForwardPlan
	active := ActiveForwardPlanFile()
	b, e := pinnedRoot(active, planSHA, 32768)
	if e != nil || up.CanonicalDecode(b, &q) != nil || !forwardPlanValid(q) || !legacyAbsent() || verifyPrior(q) != nil || ActiveForwardPlanFile() != active {
		return ForwardPlan{}, errStartup
	}
	return q, nil
}
func loadForward(p up.Policy, prior []byte, planSHA, receiptSHA string, now time.Time) (ForwardPlan, []byte, ForwardRecord, error) {
	var bad ForwardRecord
	q, e := ReadForwardPlan(planSHA)
	if e != nil {
		return q, nil, bad, e
	}
	b, e := pinnedRoot(ForwardEnvelopeFile, q.TargetEnvelopeSHA, up.MaxEnvelopeBytes)
	if e != nil {
		return q, nil, bad, e
	}
	if _, e = forwardProof(q, receiptSHA, false, now); e != nil {
		return q, nil, bad, e
	}
	r, e := forwardRecordFor(p, prior, b, q, planSHA, receiptSHA, now)
	if e != nil {
		return q, nil, bad, e
	}
	profile, e := rootRead("/etc/drivecloud-updater/host-profile.json", 65536, 0400)
	if e != nil {
		return q, nil, bad, e
	}
	genesis, e := rootRead(ForwardRuntimeFile, 65536, 0400)
	if e != nil {
		return q, nil, bad, e
	}
	r.HostProfileSHA = digest(profile)
	r.GenesisRuntimeSHA = digest(genesis)
	return q, b, r, nil
}
func forwardProof(q ForwardPlan, want string, fresh bool, now time.Time) (auth.Receipt, error) {
	var r auth.Receipt
	dir := "/var/lib/drivecloud-bootstrap-auth/" + q.EnrollmentPlanSHA
	b, e := pinnedRoot(dir+"/receipt.json", want, 32768)
	if e != nil || up.CanonicalDecode(b, &r) != nil || r.Plan.PlanSHA != q.EnrollmentPlanSHA || r.Plan.RuntimeSHA != q.TargetRuntimeSHA || r.Plan.ReleaseSHA != q.Target.ArtifactSHA256 || r.Plan.Version != q.Target.Version || r.ObservedUnix > now.Unix() || r.ObservedUnix <= q.PriorPromotionUnix {
		return auth.Receipt{}, errStartup
	}
	var checked auth.Receipt
	if fresh {
		checked, e = auth.LoadReceipt(r.Plan, dir)
	} else {
		checked, e = auth.ReadHistoricalReceipt(r.Plan, dir)
	}
	if e != nil || checked != r || auth.ReceiptSHA(checked) != want {
		return auth.Receipt{}, errStartup
	}
	return r, nil
}
func freshForwardProof(q ForwardPlan, want string) error {
	_, e := forwardProof(q, want, true, time.Now())
	return e
}

func continuationForwardProof(q ForwardPlan, want string, observedUnix int64) error {
	r, e := forwardProof(q, want, false, time.Unix(observedUnix, 0))
	if e != nil {
		return e
	}
	boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil || strings.TrimSpace(string(boot)) != r.Plan.BootID {
		return errStartup
	}
	return nil
}

// ReadForwardClaim verifies the exact immutable already-consumed transaction as historical proof only. It grants neither a fresh claim nor route admission.
func ReadForwardClaim(planSHA, receiptSHA string) (ForwardRecord, error) {
	p, prior, e := pins()
	if e != nil {
		return ForwardRecord{}, errStartup
	}
	return readForwardClaim(p, prior, planSHA, receiptSHA)
}
func readForwardClaim(p up.Policy, prior []byte, planSHA, receiptSHA string) (ForwardRecord, error) {
	var r ForwardRecord
	b, e := rootRead(ForwardClaim, 32768, 0400)
	if e != nil || up.CanonicalDecode(b, &r) != nil || r.PlanSHA != planSHA || r.EnrollmentReceiptSHA != receiptSHA || r.ObservedUnix <= 0 || r.ObservedUnix > time.Now().Unix() {
		return ForwardRecord{}, errStartup
	}
	_, _, want, e := loadForward(p, prior, planSHA, receiptSHA, time.Unix(r.ObservedUnix, 0))
	if e != nil || want != r {
		return ForwardRecord{}, errStartup
	}
	return r, nil
}

type ForwardProver func(context.Context, ForwardPlan, string) error

// BootstrapForward never initializes an old genesis, resumes an interrupted
// claim, changes routes, restarts services or changes the application. The
// stock first-party verifier proves current target/runtime, transition,
// independently signed deployment, fresh enrollment and untouched data.
func BootstrapForward(ctx context.Context, planSHA, receiptSHA string, prove ForwardProver) error {
	if ctx == nil || ctx.Err() != nil || prove == nil || os.Geteuid() != 0 || runtime.GOARCH != "arm64" ||
		os.Getenv("LISTEN_PID") != "" || os.Getenv("LISTEN_FDS") != "" || os.Getenv("LISTEN_FDNAMES") != "" {
		return errStartup
	}
	p, prior, e := pins()
	if e != nil {
		return errStartup
	}
	d := forwardLayout()
	if d.directories(true) != nil || !notExist(d.claim) || !notExist(d.receipt) ||
		!notExist(ForwardOpenIntent) || !notExist(ForwardOpenReceipt) || !legacyAbsent() ||
		!localFilesystem(filepath.Dir(d.claim)) || !localFilesystem(filepath.Dir(d.receipt)) {
		return errStartup
	}
	q, target, rec, e := loadForward(p, prior, planSHA, receiptSHA, time.Now())
	if e != nil || freshForwardProof(q, receiptSHA) != nil || ctx.Err() != nil {
		return errStartup
	}
	raw, e := json.Marshal(rec)
	if e != nil || freshForwardProof(q, receiptSHA) != nil || writeNew(d.claim, raw, 0400) != nil || d.directories(true) != nil {
		return errStartup
	}
	// From here there is one durable immutable claim: expiry of the consumed
	// challenge is not a new transaction. Never replay a partial claim.
	if snap, e := readForwardClaim(p, prior, planSHA, receiptSHA); e != nil || snap != rec || continuationForwardProof(q, receiptSHA, rec.ObservedUnix) != nil || prove(ctx, q, receiptSHA) != nil || ctx.Err() != nil {
		return errStartup
	}
	st, e := tx.OpenDiskStore(d.transactions)
	if e != nil {
		return errStartup
	}
	defer st.Close()
	if st.Initialize(q.Target) != nil {
		return errStartup
	}
	current := currentPolicy(p, q.Target)
	l := up.Ledger{Format: 1, PolicyID: p.ID(), HighestSequence: q.Target.Sequence, HighestVersion: q.Target.Version, ManifestSHA: q.Target.ManifestSHA256, ObservedUnix: rec.ObservedUnix, Envelope: target}
	ledger, e := json.Marshal(l)
	if e != nil || writeNew(filepath.Join(d.metadata, "ledger.json"), ledger, 0600) != nil ||
		writeNew(filepath.Join(d.admission, "admission-rate.json"), []byte(`{"window":0,"count":0}`), 0600) != nil {
		return errStartup
	}
	s, e := st.Load()
	if e != nil || s.Revision != 1 || s.Job != nil || s.Installed != q.Target || s.Highest != q.Target {
		return errStartup
	}
	checked, e := up.LoadLedger(current, time.Now())
	if e != nil || !floorOK(s, checked, q.Target) || !bytes.Equal(checked.Envelope, target) || continuationForwardProof(q, receiptSHA, rec.ObservedUnix) != nil || prove(ctx, q, receiptSHA) != nil || ctx.Err() != nil {
		return errStartup
	}
	if snap, e := readForwardClaim(p, prior, planSHA, receiptSHA); e != nil || snap != rec || continuationForwardProof(q, receiptSHA, rec.ObservedUnix) != nil {
		return errStartup
	}
	return writeNew(d.receipt, raw, 0400)
}
func completedForward(p up.Policy, prior []byte) (ForwardRecord, error) {
	var rec ForwardRecord
	if !legacyAbsent() {
		return rec, errStartup
	}
	c, e := rootRead(ForwardClaim, 32768, 0400)
	if e != nil {
		return rec, errStartup
	}
	r, e := rootRead(ForwardReceipt, 32768, 0400)
	if e != nil || !bytes.Equal(c, r) || up.CanonicalDecode(c, &rec) != nil || rec.ObservedUnix <= 0 || rec.ObservedUnix > time.Now().Unix() {
		return ForwardRecord{}, errStartup
	}
	_, _, want, e := loadForward(p, prior, rec.PlanSHA, rec.EnrollmentReceiptSHA, time.Unix(rec.ObservedUnix, 0))
	if e != nil || want != rec {
		return ForwardRecord{}, errStartup
	}
	return rec, nil
}

// ForwardCapabilityAnchor authenticates the actual completed/open forward bootstrap without changing its immutable actor profile or transaction state.
func ForwardCapabilityAnchor(expectedHostSHA string, observedUnix int64) (ForwardRecord, string, string, error) {
	var bad ForwardRecord
	pol, prior, e := pins()
	if e != nil {
		return bad, "", "", e
	}
	rec, e := completedForward(pol, prior)
	if e != nil {
		return bad, "", "", e
	}
	// The genuine first-party enrollment bound the exact signed7 context.
	// Anchor the preceding host receipt to that context, not a caller-selected archive.
	q, e := ReadForwardPlan(rec.PlanSHA)
	if e != nil || ActiveForwardPlanFile() != ForwardPlanFileV3 || !hash64(expectedHostSHA) {
		return bad, "", "", errStartup
	}
	ctx, e := pinnedRoot("/etc/drivecloud-updater/forward-enrollment-context-v3.json", q.EnrollmentPlanSHA, 65536)
	if e != nil {
		return bad, "", "", e
	}
	pin, e := rootRead("/etc/drivecloud-updater/forward-enrollment-context-v3.sha256", 65, 0400)
	if e != nil || string(pin) != q.EnrollmentPlanSHA+"\n" {
		return bad, "", "", errStartup
	}
	var old struct {
		Format                 int
		HostCompatibilityV5SHA string
		Runtime                struct{ Identity tx.Identity }
	}
	if json.Unmarshal(ctx, &old) != nil || old.Format != 4 || old.HostCompatibilityV5SHA != expectedHostSHA || old.Runtime.Identity != rec.Target {
		return bad, "", "", errStartup
	}
	raw, e := rootRead(ForwardReceipt, 32768, 0400)
	if e != nil {
		return bad, "", "", e
	}
	var checked ForwardRecord
	if up.CanonicalDecode(raw, &checked) != nil || checked != rec {
		return bad, "", "", errStartup
	}
	op, e := rootRead(ForwardOpenIntent, 32768, 0400)
	if e != nil {
		return bad, "", "", e
	}
	opened, e := rootRead(ForwardOpenReceipt, 32768, 0400)
	var z openIntent
	if e != nil || !bytes.Equal(op, opened) || up.CanonicalDecode(opened, &z) != nil || z.Format != 1 || z.Identity != rec.Target || len(z.Job) != 32 || z.Issued < rec.ObservedUnix || z.Issued > observedUnix || observedUnix > time.Now().Unix() {
		return bad, "", "", errStartup
	}
	jid, e := hex.DecodeString(z.Job)
	if e != nil || len(jid) != 16 || hex.EncodeToString(jid) != z.Job || z.Job == strings.Repeat("0", 32) {
		return bad, "", "", errStartup
	}
	return rec, digest(raw), digest(opened), nil
}
func openForward(p up.Policy, prior []byte) (store *tx.DiskStore, st tx.State, err error) {
	d := forwardLayout()
	if d.directories(false) != nil {
		return nil, st, errStartup
	}
	rec, e := completedForward(p, prior)
	if e != nil {
		return nil, st, e
	}
	raw, e := rootRead(filepath.Join(d.transactions, "state-00000000000000000001.json"), 16384, 0400)
	if e != nil || !firstRowOK(raw, rec.Target) {
		return nil, st, errStartup
	}
	store, e = tx.OpenDiskStore(d.transactions)
	if e != nil {
		return nil, st, errStartup
	}
	defer func() {
		if err != nil {
			store.Close()
			store = nil
		}
	}()
	st, e = store.Load()
	if e != nil {
		return store, st, errStartup
	}
	l, e := up.LoadLedger(currentPolicy(p, st.Installed), time.Now())
	if e != nil || !floorOK(st, l, rec.Target) {
		return store, st, errStartup
	}
	if _, e = rootRead(filepath.Join(d.admission, "admission-rate.json"), 128, 0600); e != nil {
		return store, st, errStartup
	}
	return store, st, nil
}

// AdmitForward remains separate. Stock gateway admission is called only after
// genuine completed forward genesis and its exact same consumed proof. The
// already authorized claim is continued only in the same live boot/runtime.
func AdmitForward(ctx context.Context, planSHA, receiptSHA string, prove ForwardProver, admit func(context.Context, *tx.DiskStore, tx.Identity, string) error) error {
	if ctx == nil || ctx.Err() != nil || prove == nil || admit == nil {
		return errStartup
	}
	p, prior, e := pins()
	if e != nil {
		return errStartup
	}
	r, e := completedForward(p, prior)
	if e != nil || r.PlanSHA != planSHA || r.EnrollmentReceiptSHA != receiptSHA {
		return errStartup
	}
	q, _, snap, e := loadForward(p, prior, planSHA, receiptSHA, time.Unix(r.ObservedUnix, 0))
	if e != nil || snap != r || continuationForwardProof(q, receiptSHA, r.ObservedUnix) != nil {
		return errStartup
	}
	s, _, e := openForward(p, prior)
	if e != nil {
		return errStartup
	}
	defer s.Close()
	unlock, e := s.Lock()
	if e != nil {
		return errStartup
	}
	defer unlock()
	st, e := s.Load()
	if e != nil || st.Revision != 1 || st.Job != nil || st.Installed != q.Target || st.Highest != q.Target ||
		!notExist(ForwardOpenIntent) || !notExist(ForwardOpenReceipt) || continuationForwardProof(q, receiptSHA, r.ObservedUnix) != nil || prove(ctx, q, receiptSHA) != nil || ctx.Err() != nil {
		return errStartup
	}
	var n [16]byte
	if _, e = rand.Read(n[:]); e != nil {
		return errStartup
	}
	i := openIntent{1, hex.EncodeToString(n[:]), q.Target, time.Now().Unix()}
	v, e := json.Marshal(i)
	if snap, e := readForwardClaim(p, prior, planSHA, receiptSHA); e != nil || snap != r || continuationForwardProof(q, receiptSHA, r.ObservedUnix) != nil {
		return errStartup
	}
	if e != nil || writeNew(ForwardOpenIntent, v, 0400) != nil || admit(ctx, s, q.Target, i.Job) != nil {
		return errStartup
	}
	return writeNew(ForwardOpenReceipt, v, 0400)
}
