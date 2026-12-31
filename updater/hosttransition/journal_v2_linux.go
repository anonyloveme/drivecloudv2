//go:build linux

package hosttransition

// Stage D: passive decoding and FD-stable historical comparisons. No writer,
// service operation or constructor for runtime/release authority. A validated
// chain of observations is not evidence that all actors were excluded.
import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strings"
	up "telecloud/updater"
	"time"
)

const resultPath = newHistory + "/restore-mode-result.json"
const stageBasename = "drivecloud-update-supervisor.staged"

var phases = [9]string{"00-intent", "01-before", "02-restrict", "03-drain", "04-stop", "05-exchange", "06-archive", "07-verify", "08-post"}

type journalNode struct {
	Dev   uint64 `json:"dev"`
	Ino   uint64 `json:"ino"`
	Bytes int64  `json:"bytes"`
	SHA   string `json:"sha256"`
	Mode  uint32 `json:"mode"`
	UID   uint32 `json:"uid"`
	GID   uint32 `json:"gid"`
	Nlink uint64 `json:"nlink"`
}

func journalNodeFor(f fileRecord) journalNode {
	return journalNode{f.Dev, f.Ino, f.Bytes, f.SHA, f.Mode, f.Uid, f.Gid, 1}
}

type journalWorker struct {
	MainPID    uint64 `json:"main_pid"`
	StartTicks uint64 `json:"start_ticks"`
	Invocation string `json:"invocation_id"`
	ExeDev     uint64 `json:"exe_dev"`
	ExeIno     uint64 `json:"exe_ino"`
}

func (w journalWorker) matches(n journalNode) bool {
	return w.MainPID > 1 && w.StartTicks > 0 && nonzeroHex(w.Invocation, 16) && w.ExeDev == n.Dev && w.ExeIno == n.Ino
}

// Exact old7 normal-service lock protocol. Historical raw intent is bound by
// all nine frames; current startup does NOT require a stale check.lock to
// remain present. Actual old7 operator lease must independently hold them.
const stockFenceIntentPath = newHistory + "/check-fence-intent.json"
const stockFenceReleaseIntentPath = newHistory + "/check-fence-release-intent.json"
const stockFenceReleaseResultPath = newHistory + "/check-fence-release-result.json"

type stockFencePins struct {
	Operator     [2]uint64 `json:"operator_dir_dev_ino"`
	Transactions [2]uint64 `json:"transactions_dir_dev_ino"`
	Admission    [2]uint64 `json:"admission_dir_dev_ino"`
	Metadata     [2]uint64 `json:"metadata_dir_dev_ino"`
	Check        [2]uint64 `json:"check_lock_dev_ino"`
}

func (f stockFencePins) valid() bool {
	seen := map[[2]uint64]bool{}
	for _, p := range [5][2]uint64{f.Operator, f.Transactions, f.Admission, f.Metadata, f.Check} {
		if p[0] == 0 || p[1] == 0 || seen[p] {
			return false
		}
		seen[p] = true
	}
	return f.Check[0] == f.Metadata[0]
}

type journalFence struct {
	Pins      stockFencePins `json:"pins"`
	IntentSHA string         `json:"check_fence_intent_sha256"`
}
type stockFenceIntent struct {
	Format       int            `json:"format"`
	Purpose      string         `json:"purpose"`
	Boot         string         `json:"boot_id"`
	TxID         string         `json:"transaction_id"`
	OldSHA       string         `json:"old_host_receipt_sha256"`
	TargetSHA    string         `json:"target_artifact_sha256"`
	SourceCommit string         `json:"reviewed_stock_source_commit"`
	Pins         stockFencePins `json:"pins"`
	Unix         int64          `json:"unix"`
}

func checkFenceIntent(raw []byte, f journalFrame) (stockFenceIntent, error) {
	var i stockFenceIntent
	g := f.Generation
	if len(raw) == 0 || len(raw) > 32768 || sha(raw) != g.Fence.IntentSHA || up.CanonicalDecode(raw, &i) != nil ||
		i.Format != 2 || i.Purpose != "stock7_check_rate_tx_fence_intent_v2" || i.SourceCommit != oldCommit || i.Boot != g.Boot ||
		i.TxID != g.TxID || i.OldSHA != g.OldReceipt || i.TargetSHA != g.TargetArtifact || i.Pins != g.Fence.Pins || !i.Pins.valid() || i.Unix <= 0 || i.Unix > f.Before.Unix {
		return stockFenceIntent{}, errRefused
	}
	return i, nil
}

type journalContinuity struct {
	Boot             string       `json:"boot_id"`
	Listener         [4]uint64    `json:"listener"`
	ManagerStart     uint64       `json:"pid1_start_ticks"`
	SocketInvocation string       `json:"socket_invocation_id"`
	MountNS          uint64       `json:"pid1_mount_ns_ino"`
	NetworkNS        uint64       `json:"pid1_net_ns_ino"`
	AppCID           string       `json:"app_cid"`
	AppPID           uint64       `json:"app_pid"`
	AppStart         uint64       `json:"app_start_ticks"`
	AppData          [2]uint64    `json:"app_data_dev_ino"`
	AppDB            [2]uint64    `json:"app_db_dev_ino"`
	AppSocket        [2]uint64    `json:"app_bound_socket_dev_ino"`
	AppSocketMount   uint64       `json:"app_socket_readonly_mount_id"`
	HostProfile      string       `json:"forward_host_profile_sha256"`
	Genesis          string       `json:"forward_genesis_runtime_sha256"`
	OldReceipt       string       `json:"old_host_receipt_sha256"`
	TargetArtifact   string       `json:"target_artifact_sha256"`
	TxID             string       `json:"transaction_id"`
	Fence            journalFence `json:"stock7_update_fence"`
}

func (g journalContinuity) valid(r completionReceipt) bool {
	// Zero is an actual valid PID1 clock tick; canonical decoding still
	// requires the explicit field and currentManagerMatches rechecks it.
	// The boot/namespace/socket/other actor generation gates stay strict.
	return g.Boot == r.BootID && g.Listener == r.LiveNormal.Tuple && nonzeroHex(g.SocketInvocation, 16) &&
		g.MountNS > 0 && g.NetworkNS > 0 && nonzeroHex(g.AppCID, 32) && g.AppPID > 1 && g.AppStart > 0 &&
		g.AppData[0] > 0 && g.AppData[1] > 0 && g.AppDB[0] == g.AppData[0] && g.AppDB[1] > 0 && g.AppDB != g.AppData &&
		g.AppSocket == [2]uint64{g.Listener[0], g.Listener[1]} && g.AppSocketMount > 0 &&
		g.HostProfile == r.HostProfileSHA && g.Genesis == r.GenesisRuntimeSHA && g.OldReceipt == r.OldReceiptSHA &&
		g.TargetArtifact == r.Current.ArtifactSHA && nonzeroHex(g.TxID, 16) && g.Fence.Pins.valid() && nonzeroHex(g.Fence.IntentSHA, 32)
}

type journalState struct {
	SocketMode  uint32         `json:"socket_mode"`
	SocketUID   uint32         `json:"socket_uid"`
	SocketGID   uint32         `json:"socket_gid"`
	SocketNlink uint64         `json:"socket_nlink"`
	Supervisor  journalWorker  `json:"normal_service"`
	Live        journalNode    `json:"live_supervisor"`
	Staged      journalNode    `json:"private_staged_supervisor"`
	Archive     journalNode    `json:"archived_supervisor"`
	UnitMembers [3]journalNode `json:"installed_unit_members"`
}
type journalScan struct {
	BoottimeNS        uint64       `json:"clock_boottime_ns"`
	Unix              int64        `json:"unix"`
	ManagerJobCount   uint32       `json:"manager_jobs_for_service"`
	Queue             uint32       `json:"socket_receive_queue"`
	ActiveConnections uint32       `json:"active_control_connections"`
	UpdateWrites      uint32       `json:"inflight_update_writes"`
	UpdateJob         string       `json:"active_update_job"`
	State             journalState `json:"state"`
}
type journalFrame struct {
	Format     int               `json:"format"`
	Phase      string            `json:"phase"`
	Previous   string            `json:"previous_sha256"`
	Generation journalContinuity `json:"generation"`
	Before     journalScan       `json:"before"`
	After      journalScan       `json:"after"`
	// systemd job ID for the one StopUnit call; zero for every other phase.
	StopJob uint32 `json:"stop_unit_job_id"`
}

func phaseDigests(r completionReceipt) [9]string {
	return [9]string{r.IntentSHA, r.BeforeProofSHA, r.RestrictionSHA, r.DrainSHA, r.StopSHA, r.ExchangeSHA, r.ArchiveProofSHA, r.VerificationSHA, r.PostProofSHA}
}
func asc(a, b journalScan) bool {
	return a.Unix > 0 && a.Unix <= b.Unix && a.BoottimeNS > 0 && a.BoottimeNS < b.BoottimeNS
}
func holdNoJob(s journalScan) bool {
	return s.UpdateJob == "" && s.UpdateWrites == 0 && s.ManagerJobCount == 0
}
func drained(s journalScan) bool { return holdNoJob(s) && s.Queue == 0 && s.ActiveConnections == 0 }
func journalBase(r completionReceipt, w journalWorker) journalState {
	s := journalState{SocketMode: 0660, SocketGID: 65532, SocketNlink: 1, Supervisor: w, Live: journalNodeFor(r.OldInstalled[0]), Staged: journalNodeFor(r.Installed[0])}
	for i := range s.UnitMembers {
		s.UnitMembers[i] = journalNodeFor(r.OldInstalled[i+1])
	}
	return s
}
func decodeFrame(raw []byte, digest string, k int) (journalFrame, error) {
	var f journalFrame
	if k < 0 || k >= len(phases) || len(raw) == 0 || len(raw) > 32768 || sha(raw) != digest || up.CanonicalDecode(raw, &f) != nil || f.Format != 2 || f.Phase != phases[k] {
		return journalFrame{}, errRefused
	}
	return f, nil
}

// Accept exactly one orderly no-reactivation/no-manager-reload history. Any
// unexpected start, boot/manager/socket/app generation change or unknown
// intermediate result is outside this format. Do not "repair" such input.
func checkJournalFrames(r completionReceipt, raw [9][]byte) (journalFrame, error) {
	return checkJournalPrefix(r, raw, 9)
}
func checkJournalPrefix(r completionReceipt, raw [9][]byte, count int) (journalFrame, error) {
	if count < 1 || count > 9 {
		return journalFrame{}, errRefused
	}
	var last, first journalFrame
	hashes := phaseDigests(r)
	for k, b := range raw[:count] {
		f, e := decodeFrame(b, hashes[k], k)
		if e != nil || !f.Generation.valid(r) || !asc(f.Before, f.After) || !holdNoJob(f.Before) || !holdNoJob(f.After) || f.Before.Unix < r.ObservedOldUnix || f.After.Unix > r.CommittedUnix {
			return journalFrame{}, errRefused
		}
		if k == 0 {
			if f.Previous != "" || !f.Before.State.Supervisor.matches(journalNodeFor(r.OldInstalled[0])) {
				return journalFrame{}, errRefused
			}
			first = f
		} else if f.Previous != hashes[k-1] || f.Generation != first.Generation || f.Before.State != last.After.State || !asc(last.After, f.Before) {
			return journalFrame{}, errRefused
		}
		w := first.Before.State.Supervisor
		s := journalBase(r, w)
		if k > 2 {
			s.SocketMode = 0600
		}
		if k > 4 {
			s.Supervisor = journalWorker{}
		}
		if k > 5 {
			s.Live, s.Staged = s.Staged, s.Live
		}
		if k > 6 {
			s.Archive, s.Staged = s.Staged, journalNode{}
		}
		if f.Before.State != s {
			return journalFrame{}, errRefused
		}
		switch k {
		case 2:
			s.SocketMode = 0600
		case 4:
			s.Supervisor = journalWorker{}
		case 5:
			s.Live, s.Staged = s.Staged, s.Live
		case 6:
			s.Archive, s.Staged = s.Staged, journalNode{}
		}
		if f.After.State != s || ((k == 4) != (f.StopJob > 0)) ||
			(k >= 3 && !drained(f.After)) || (k >= 4 && !drained(f.Before)) {
			return journalFrame{}, errRefused
		}
		last = f
	}
	return last, nil
}

// Reread canonical restore intent (A) before viewing result. New daemon may
// autoactivate immediately after chmod and before a final report is durable.
type restoreResultV2 struct {
	Format        int               `json:"format"`
	Phase         string            `json:"phase"`
	IntentSHA     string            `json:"restore_intent_sha256"`
	CompletionSHA string            `json:"completion_sha256"`
	Generation    journalContinuity `json:"generation"`
	Before        journalScan       `json:"before"`
	After         journalScan       `json:"after"`
}

func checkRestoreResult(r completionReceipt, raw, intentRaw, completionRaw []byte, last journalFrame) error {
	ri, e := decodeRestore(intentRaw, r, sha(completionRaw))
	if e != nil {
		return e
	}
	var z restoreResultV2
	if len(raw) == 0 || len(raw) > 32768 || up.CanonicalDecode(raw, &z) != nil || z.Format != 2 || z.Phase != "restore-mode-result" || z.CompletionSHA != sha(completionRaw) || z.IntentSHA != sha(intentRaw) || z.Generation != last.Generation ||
		!asc(last.After, z.Before) || !asc(z.Before, z.After) || z.Before.Unix < ri.Unix || z.After.Unix > time.Now().Unix() || z.Before.State != last.After.State || !drained(z.Before) {
		return errRefused
	}
	s := z.Before.State
	s.SocketMode = 0660
	if z.After.State.Supervisor != (journalWorker{}) {
		if !z.After.State.Supervisor.matches(journalNodeFor(r.Installed[0])) {
			return errRefused
		}
		s.Supervisor = z.After.State.Supervisor
	}
	if z.After.State != s {
		return errRefused
	}
	return nil
}

// Fixed read-only accessor. A held root-owned 0400 regular inode, protected
// no-symlink parents and exact cursor rechecks; never scan arbitrary names.
func journalRead(o *protectedObservation, path string) ([]byte, error) {
	if o == nil {
		return nil, errRefused
	}
	fixed := path == resultPath || path == stockFenceIntentPath || path == stockFenceReleaseIntentPath || path == stockFenceReleaseResultPath
	for _, p := range phases {
		if path == newHistory+"/"+p+".json" {
			fixed = true
		}
	}
	if !fixed {
		return nil, errRefused
	}
	for _, p := range o.files {
		if p.path == path {
			return nil, errRefused
		}
	}
	p, e := openUnder("/", strings.TrimPrefix(path, "/"), owner{0, 0}, 0400, 32768)
	if e != nil {
		return nil, e
	}
	o.files = append(o.files, p)
	h := p.parents[len(p.parents)-1].pin
	if h.mode&07777 != 0700 {
		return nil, errRefused
	}
	return p.readSmall()
}
func readJournalFrames(o *protectedObservation) (journalFrame, error) {
	if o == nil || !o.stable() {
		return journalFrame{}, errRefused
	}
	var raw [9][]byte
	for i, p := range phases {
		b, e := journalRead(o, newHistory+"/"+p+".json")
		if e != nil {
			return journalFrame{}, e
		}
		raw[i] = b
	}
	first, e := decodeFrame(raw[0], o.completion.IntentSHA, 0)
	if e != nil {
		return journalFrame{}, e
	}
	fence, e := journalRead(o, stockFenceIntentPath)
	if e != nil {
		return journalFrame{}, e
	}
	if _, e = checkFenceIntent(fence, first); e != nil {
		return journalFrame{}, e
	}
	v, e := checkJournalFrames(o.completion, raw)
	if e != nil || !o.stable() {
		return journalFrame{}, errRefused
	}
	return v, nil
}
func validateProtectedJournals(o *protectedObservation) error { _, e := readJournalFrames(o); return e }

// Report-only path. Missing/unreadable final record cannot produce success.
func validateRestoreJournalReport(o *protectedObservation) error {
	f, e := readJournalFrames(o)
	if e != nil {
		return e
	}
	raw, e := journalRead(o, resultPath)
	if e != nil {
		return e
	}
	if checkRestoreResult(o.completion, raw, o.restoreRaw, o.completionRaw, f) != nil || !o.stable() {
		return errRefused
	}
	intent, e := journalRead(o, stockFenceReleaseIntentPath)
	if e != nil {
		return e
	}
	released, e := journalRead(o, stockFenceReleaseResultPath)
	if e != nil {
		return e
	}
	return validateFenceReleaseReport(o, f, raw, intent, released)
}

// B's mandatory independent comparator: populate from original authenticated
// V3 genesis/primary app's actual read-only stock observer. This is the INSTALL
// generation, not a requirement that a later authentic app9 still be app2.
type genesisAppWitness struct {
	cid                             string
	pid, startTicks, appSocketMount uint64
	data, db                        [2]uint64
}

func validateJournalGenesis(f journalFrame, actual genesisAppWitness) error {
	g := f.Generation
	if actual.cid == "" || g.AppCID != actual.cid || g.AppPID != actual.pid || g.AppStart != actual.startTicks ||
		g.AppData != actual.data || g.AppDB != actual.db || g.AppSocketMount != actual.appSocketMount {
		return errRefused
	}
	return nil
}

// Bind the first actual install observation to already authenticated signed9
// validity and the canonical V3 opening. Later frame timestamps are strictly
// ordered by checkJournalFrames; no historical hash or arbitrary caller
// clock can make an earlier event genuine. Uses the held fixed descriptor.
func validateInitialJournalWindow(o *protectedObservation, p PairInspection, actualOpenIssued int64) error {
	if o == nil || !o.stable() || actualOpenIssued <= 0 {
		return errRefused
	}
	c := p.Candidate()
	issued, expires := c.Validity()
	if issued <= 0 || expires <= issued || c.Identity() != o.completion.Current.identity() || c.EnvelopeSHA() != o.completion.Current.EnvelopeSHA ||
		o.completion.CommittedUnix < issued || o.completion.CommittedUnix >= expires || o.completion.CommittedUnix < actualOpenIssued {
		return errRefused
	}
	var raw []byte
	n := 0
	for _, f := range o.files {
		if f.path != newHistory+"/"+phases[0]+".json" {
			continue
		}
		q, e := f.readSmall()
		if e != nil {
			return e
		}
		raw = q
		n++
	}
	if n != 1 {
		return errRefused
	}
	v, e := decodeFrame(raw, o.completion.IntentSHA, 0)
	if e != nil || v.Before.Unix < issued || v.Before.Unix < actualOpenIssued || v.After.Unix > o.completion.CommittedUnix || !o.stable() {
		return errRefused
	}
	var fenceRaw []byte
	n = 0
	for _, f := range o.files {
		if f.path == stockFenceIntentPath {
			q, e := f.readSmall()
			if e != nil {
				return e
			}
			fenceRaw = q
			n++
		}
	}
	fi, e := checkFenceIntent(fenceRaw, v)
	if n != 1 || e != nil || fi.Unix < issued || fi.Unix < actualOpenIssued || !o.stable() {
		return errRefused
	}
	return nil
}

type stockFenceRelease struct {
	Format           int       `json:"format"`
	Purpose          string    `json:"purpose"`
	IntentSHA        string    `json:"check_fence_intent_sha256"`
	CompletionSHA    string    `json:"completion_sha256"`
	RestoreSHA       string    `json:"restore_intent_sha256"`
	RestoreResultSHA string    `json:"restore_result_sha256"`
	ReleaseIntentSHA string    `json:"check_release_intent_sha256"`
	LinkCount        uint64    `json:"observed_check_inode_nlink"`
	Check            [2]uint64 `json:"check_lock_dev_ino"`
	Unix             int64     `json:"unix"`
}

// Historical completion evidence, not proof a new admin session can update.
func validateFenceReleaseReport(o *protectedObservation, f journalFrame, restoreResult, intent, result []byte) error {
	if o == nil || !o.stable() || len(intent) == 0 || len(intent) > 32768 || len(result) == 0 || len(result) > 32768 {
		return errRefused
	}
	var i, z stockFenceRelease
	var rr restoreResultV2
	if up.CanonicalDecode(intent, &i) != nil || up.CanonicalDecode(result, &z) != nil || up.CanonicalDecode(restoreResult, &rr) != nil {
		return errRefused
	}
	g := f.Generation
	want := stockFenceRelease{2, "stock7_check_release_intent_v2", g.Fence.IntentSHA, sha(o.completionRaw), sha(o.restoreRaw), sha(restoreResult), "", 1, g.Fence.Pins.Check, i.Unix}
	if i != want || i.Unix < rr.After.Unix || i.Unix <= 0 || z.Unix < i.Unix || z.Unix > time.Now().Unix() {
		return errRefused
	}
	want.Purpose = "stock7_check_release_result_v2"
	want.ReleaseIntentSHA = sha(intent)
	want.LinkCount = 0
	want.Unix = z.Unix
	if z != want {
		return errRefused
	}
	// Original check inode must not still occupy the fixed name. If a new
	// legitimate stock Check acquired it after release, only distinctly owned
	// root0600 empty unique-link inode is allowed; never remove/read it.
	const meta = "/var/lib/drivecloud-updater/metadata"
	m, err := pathStamp(meta)
	if err != nil || m.mode != unix.S_IFDIR|0700 || m.uid != 0 || m.gid != 0 || [2]uint64{m.dev, m.ino} != g.Fence.Pins.Metadata {
		return errRefused
	}
	for p := filepath.Dir(meta); ; p = filepath.Dir(p) {
		s, e := pathStamp(p)
		if e != nil || !secureDirectory(s, owner{0, 0}) {
			return errRefused
		}
		if p == "/" {
			break
		}
	}
	cur, e := pathStamp(meta + "/check.lock")
	if e == nil {
		if [2]uint64{cur.dev, cur.ino} == g.Fence.Pins.Check || cur.dev != g.Fence.Pins.Metadata[0] || cur.mode != unix.S_IFREG|0600 || cur.uid != 0 || cur.gid != 0 || cur.nlink != 1 || cur.size != 0 {
			return errRefused
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return errRefused
	}
	m2, e := pathStamp(meta)
	if e != nil || m2.dev != m.dev || m2.ino != m.ino || m2.uid != m.uid || m2.gid != m.gid || m2.mode != m.mode || !o.stable() {
		return errRefused
	}
	return nil
}

// Final updater success is NOT recovered from local marker history. Requires
// an actual authenticated primary-admin Check on the user's website with
// correctly reported installed/candidate/can_apply and public health, outside
// this source package. Until an authentic separate adapter exists HOLD here.
// Startup must NOT call this report gate; autoactivation may precede report.
func validateRestoreReport(o *protectedObservation) error {
	if e := validateRestoreJournalReport(o); e != nil {
		return e
	}
	return ErrIntegrationHold
}
