package hosttransition

// Pure canonical schema and cross-record checks ONLY. This file never opens
// a live path. Every successful parse remains untrusted inspection; Stage B
// must actually authenticate protected descriptors, V3 forward anchor, old
// receipt, journal, listener/boot, running executable and root policy.
import (
	"strings"
	"time"

	up "telecloud/updater"
	tx "telecloud/updater/transaction"
)

const (
	oldReceiptPath="/etc/drivecloud-bootstrap-operator/forward-2.0.2-host-compatibility-v5.json"
	completedReceiptPath="/etc/drivecloud-bootstrap-operator/forward-2.0.2-first-b-host-transition-v2.json"
	newSignedRoot="/var/lib/drivecloud-bootstrap-operator/forward-2.0.10-host-signed-input"
	oldSignedRoot="/var/lib/drivecloud-bootstrap-operator/forward-2.0.7-host-signed-input"
	old6ArchivePath="/var/lib/drivecloud-bootstrap-operator/forward-2.0.7-host-history/drivecloud-update-supervisor.original-inode"
	newHistory="/var/lib/drivecloud-bootstrap-operator/forward-2.0.10-host-history"
	archivePath=newHistory+"/drivecloud-update-supervisor.original-inode"
	restoreIntentPath=newHistory+"/restore-mode-intent.json"
	completionPhase="signed_direct_host7_to_host10_committed_not_activated_v2"
	restorePhase="signed_direct_host10_restore_mode_intent_v2"
)
var memberPaths=[4]string{"/usr/libexec/drivecloud-update-supervisor","/etc/systemd/system/drivecloud-bootstrap-auth.socket","/etc/systemd/system/drivecloud-bootstrap-auth.service","/etc/systemd/system/drivecloud-update.service"}
var memberModes=[4]uint32{0500,0644,0644,0644}

type releaseRecord struct{
	ArtifactBytes int64 `json:"artifact_bytes"`
	ArtifactSHA string `json:"artifact_sha256"`
	Commit string `json:"commit"`
	EnvelopeSHA string `json:"envelope_sha256"`
	ManifestSHA string `json:"manifest_sha256"`
	Members [4]Member `json:"members"`
	Sequence uint64 `json:"sequence"`
	Version string `json:"version"`
}
func (r releaseRecord) identity() tx.Identity {
	return tx.Identity{Sequence:r.Sequence,Version:r.Version,Commit:r.Commit,Schema:1,
		ManifestSHA256:r.ManifestSHA,ArtifactSHA256:r.ArtifactSHA,ArtifactBytes:r.ArtifactBytes}
}
func (r releaseRecord) valid() bool {return r.identity().Valid()&&nonzeroHex(r.EnvelopeSHA,32)&&validMembers(r.Members)}

type fileRecord struct {
	Bytes int64 `json:"bytes"`
	Dev uint64 `json:"dev"`
	Gid uint32 `json:"gid"`
	Ino uint64 `json:"ino"`
	Mode uint32 `json:"mode"`
	Path string `json:"path"`
	SHA string `json:"sha256"`
	Uid uint32 `json:"uid"`
}
func fileShape(r fileRecord,m Member,path string,mode uint32) bool {
	return r.Path==path&&r.Mode==mode&&r.Bytes==m.Bytes&&r.SHA==m.SHA&&r.Uid==0&&r.Gid==0&&r.Dev!=0&&r.Ino!=0&&nonzeroHex(r.SHA,32)
}
func filesShape(r [4]fileRecord,m [4]Member) bool {
	for i,f:=range r{if !fileShape(f,m[i],memberPaths[i],memberModes[i]){return false}}
	// Distinct protected file inodes. No hard-link/path proof is supplied here.
	for i:=0;i<4;i++{for j:=i+1;j<4;j++{if r[i].Dev==r[j].Dev&&r[i].Ino==r[j].Ino{return false}}}
	return true
}
func completeTuple(x [4]uint64) bool {for _,v:=range x{if v==0{return false}};return true}
func validHashes(x ...string) bool {for _,v:=range x{if !nonzeroHex(v,32){return false}};return true}
func distinctHashes(x ...string) bool {
	if !validHashes(x...){return false};seen:=map[string]bool{}
	for _,v:=range x{if seen[v]{return false};seen[v]=true};return true
}
func bootUUID(s string) bool {
	if len(s)!=36||s[8]!='-'||s[13]!='-'||s[18]!='-'||s[23]!='-'{return false}
	return nonzeroHex(strings.ReplaceAll(s,"-",""),16)
}

// Byte order and fields match stock compatibilityReceiptV2 exactly.
// A historical raw receipt may be structurally decoded; this alone does NOT
// establish that it existed at Unix or that the host really installed it.
type oldReceipt struct {
	AuthServiceStarted bool `json:"auth_service_started"`
	AuthSocket [4]uint64 `json:"auth_socket"`
	Current releaseRecord `json:"current"`
	Format int `json:"format"`
	Installed [4]fileRecord `json:"installed"`
	ManagerReload bool `json:"manager_reload"`
	NormalServiceStarted bool `json:"normal_service_started"`
	NormalSocket [4]uint64 `json:"normal_socket"`
	Phase string `json:"phase"`
	PrecedingCompatibilitySHA string `json:"preceding_compatibility_sha256"`
	Previous releaseRecord `json:"previous"`
	PriorActivationSHA string `json:"prior_activation_receipt_sha256"`
	PriorStageSHA string `json:"prior_stage_receipt_sha256"`
	PriorSupervisor fileRecord `json:"prior_supervisor"`
	Unix int64 `json:"unix"`
}
func decodeOld(raw []byte) (oldReceipt,error) {
	var r oldReceipt
	if len(raw)<1||len(raw)>65536||up.CanonicalDecode(raw,&r)!=nil||
		r.Format!=1||r.Phase!="signed_host_compatibility_v5_installed_not_activated"||
		r.ManagerReload||r.AuthServiceStarted||r.NormalServiceStarted||r.Unix<1||r.Unix>=old7Expiry||
		!completeTuple(r.AuthSocket)||!completeTuple(r.NormalSocket)||!validHashes(r.PrecedingCompatibilitySHA,r.PriorActivationSHA,r.PriorStageSHA)||
		!r.Previous.valid()||!r.Current.valid()||r.Previous.identity()!=host6()||r.Previous.EnvelopeSHA!=old6EnvelopeSHA||
		r.Current.identity()!=host7()||r.Current.EnvelopeSHA!=oldEnvelopeSHA||r.Current.Members[0].SHA!=old7SupervisorSHA||!filesShape(r.Installed,r.Current.Members)||
		!sameUnits(r.Previous.Members,r.Current.Members)||!fileShape(r.PriorSupervisor,r.Previous.Members[0],old6ArchivePath,0500)||
		(r.PriorSupervisor.Dev==r.Installed[0].Dev&&r.PriorSupervisor.Ino==r.Installed[0].Ino){
		return oldReceipt{},errRefused
	}
	return r,nil
}

// Live listener includes exact observed tuple and mode BEFORE restriction.
// No syscall/path stat or claim of actual listener continuity in Stage A.
type listenerRecord struct {
	Tuple [4]uint64 `json:"tuple"`
	ModeBefore uint32 `json:"mode_before"`
	ModeRestricted uint32 `json:"mode_restricted"`
}

// Canonical new proposed v2 schema. Fixed path is not opened here. Separate
// phase hashes are required so no caller substitutes a one-flag "safe" proof.
// New schema intentionally NOT compatible with the stock v1 host8 receipt.
type completionReceipt struct {
	Format int `json:"format"`
	Phase string `json:"phase"`
	Base tx.Identity `json:"base"`
	Previous releaseRecord `json:"previous"`
	Current releaseRecord `json:"current"`
	TransitionNote string `json:"transition_note"`
	PrivilegesSHA string `json:"privileges_sha256"`
	BackupABISHA string `json:"backup_abi_sha256"`
	OldReceiptSHA string `json:"old_receipt_sha256"`
	PriorStageSHA string `json:"prior_stage_receipt_sha256"`
	PriorActivationSHA string `json:"prior_activation_receipt_sha256"`
	ForwardRecordSHA string `json:"forward_record_sha256"`
	ForwardOpenSHA string `json:"forward_open_sha256"`
	HostProfileSHA string `json:"host_profile_sha256"`
	GenesisRuntimeSHA string `json:"genesis_runtime_sha256"`
	HistoricalAuthSocket [4]uint64 `json:"historical_auth_socket"`
	HistoricalNormalSocket [4]uint64 `json:"historical_normal_socket"`
	LiveNormal listenerRecord `json:"live_normal"`
	BootID string `json:"boot_id"`
	OldInstalled [4]fileRecord `json:"old_installed"`
	Installed [4]fileRecord `json:"installed"`
	Archive fileRecord `json:"archive"`
	IntentSHA string `json:"intent_sha256"`
	BeforeProofSHA string `json:"before_proof_sha256"`
	RestrictionSHA string `json:"restriction_sha256"`
	DrainSHA string `json:"drain_sha256"`
	StopSHA string `json:"stop_sha256"`
	ExchangeSHA string `json:"exchange_sha256"`
	ArchiveProofSHA string `json:"archive_proof_sha256"`
	VerificationSHA string `json:"verification_sha256"`
	PostProofSHA string `json:"post_proof_sha256"`
	ObservedOldUnix int64 `json:"observed_old_unix"`
	CommittedUnix int64 `json:"committed_unix"`
}

func decodeCompletion(raw []byte) (completionReceipt,error) {
	var r completionReceipt
	if len(raw)<1||len(raw)>65536||up.CanonicalDecode(raw,&r)!=nil||
		r.Format!=2||r.Phase!=completionPhase||r.Base!=base2()||
		!r.Previous.valid()||r.Previous.identity()!=host7()||r.Previous.EnvelopeSHA!=oldEnvelopeSHA||
		!r.Current.valid()||r.Current.Sequence!=10||r.Current.Version!="2.0.10"||r.Previous.Members[0].SHA!=old7SupervisorSHA||!newSupervisorDigestOK(r.Current.Members[0].SHA)||
		r.Current.Commit==base2().Commit||r.Current.Commit==host6().Commit||r.Current.Commit==host7().Commit||r.Current.Commit==public8Commit||r.Current.Commit==public9Commit||
		r.Current.ArtifactSHA==base2().ArtifactSHA256||r.Current.ArtifactSHA==host6().ArtifactSHA256||r.Current.ArtifactSHA==host7().ArtifactSHA256||r.Current.ArtifactSHA==public8ArtifactSHA||r.Current.ArtifactSHA==public9ArtifactSHA||
		r.TransitionNote!=transitionNote(r.Current.Members[0].SHA)||r.PrivilegesSHA!=approvedPrivilegesSHA||r.BackupABISHA!=approvedBackupABISHA||
		!distinctHashes(r.OldReceiptSHA,r.PriorStageSHA,r.PriorActivationSHA,r.ForwardRecordSHA,r.ForwardOpenSHA,r.HostProfileSHA,r.GenesisRuntimeSHA)||
		!distinctHashes(r.IntentSHA,r.BeforeProofSHA,r.RestrictionSHA,r.DrainSHA,r.StopSHA,r.ExchangeSHA,r.ArchiveProofSHA,r.VerificationSHA,r.PostProofSHA)||
		!completeTuple(r.HistoricalAuthSocket)||!completeTuple(r.HistoricalNormalSocket)||
		r.LiveNormal.Tuple!=r.HistoricalNormalSocket||r.LiveNormal.ModeBefore!=0660||r.LiveNormal.ModeRestricted!=0600||
		!bootUUID(r.BootID)||r.ObservedOldUnix<1||r.ObservedOldUnix>=old7Expiry||r.CommittedUnix<r.ObservedOldUnix||
		!sameUnits(r.Previous.Members,r.Current.Members)||!filesShape(r.OldInstalled,r.Previous.Members)||!filesShape(r.Installed,r.Current.Members){
		return completionReceipt{},errRefused
	}
	archive:=r.OldInstalled[0];archive.Path=archivePath
	if archive!=r.Archive||r.Installed[0].Dev!=archive.Dev||r.Installed[0].Ino==archive.Ino{return completionReceipt{},errRefused}
	for i:=1;i<4;i++{if r.Installed[i]!=r.OldInstalled[i]{return completionReceipt{},errRefused}}
	return r,nil
}
type restoreIntent struct {
	Format int `json:"format"`
	Phase string `json:"phase"`
	CompletionSHA string `json:"completion_sha256"`
	BootID string `json:"boot_id"`
	Listener [4]uint64 `json:"listener"`
	FromMode uint32 `json:"from_mode"`
	ToMode uint32 `json:"to_mode"`
	Unix int64 `json:"unix"`
}
func decodeRestore(raw []byte,r completionReceipt,completionSHA string) (restoreIntent,error) {
	var v restoreIntent
	if len(raw)<1||len(raw)>65536||up.CanonicalDecode(raw,&v)!=nil||
		v.Format!=2||v.Phase!=restorePhase||!nonzeroHex(completionSHA,32)||v.CompletionSHA!=completionSHA||
		v.BootID!=r.BootID||v.Listener!=r.LiveNormal.Tuple||v.FromMode!=0600||v.ToMode!=0660||
		v.Unix<r.CommittedUnix{return restoreIntent{},errRefused}
	return v,nil
}

// PRIVATE evidence contract. No constructor or protected host reader exists
// in Stage A. Future Stage B must derive every field from actual root-protected
// V3 ForwardCapabilityAnchor and stable descriptor read, not caller input or
// synthetic fixture. Zero/mismatch fail. These fields alone are not authority.
type historicalAnchor struct {
	base tx.Identity
	oldReceiptSHA,forwardRecordSHA,forwardOpenSHA,profileSHA,genesisSHA string
	// Must come from separately authenticated protected prior review/actual
	// profile/backup ABI proof, never from new envelope or completion receipt.
	privilegesSHA,backupABISHA string
	anchorObservedUnix int64
}
func (a historicalAnchor) matchesOld(raw []byte,r oldReceipt,now time.Time) bool {
	return a.base==base2()&&a.privilegesSHA==approvedPrivilegesSHA&&a.backupABISHA==approvedBackupABISHA&&distinctHashes(a.oldReceiptSHA,a.forwardRecordSHA,a.forwardOpenSHA,a.profileSHA,a.genesisSHA)&&
		sha(raw)==a.oldReceiptSHA&&r.Unix<=a.anchorObservedUnix&&a.anchorObservedUnix<=now.Unix()&&a.anchorObservedUnix>0&&a.anchorObservedUnix<old7Expiry
}

// checkHistoricalOld proves signature/package identity at the *actual* historical
// observation supplied by the future protected reader. No exported arbitrary-time
// check can produce an eligibility result. Stage A offers no producer of anchor.
func checkHistoricalOld(anchor historicalAnchor,oldRaw,env,artifact []byte,now time.Time) (oldReceipt,error) {
	r,e:=decodeOld(oldRaw)
	if e!=nil||!anchor.matchesOld(oldRaw,r,now){return oldReceipt{},errRefused}
	v,e:=checkOldEnvelopeAt(env,time.Unix(r.Unix,0))
	if e!=nil{return oldReceipt{},errRefused}
	m,e:=inspectSignedHostPack(artifact,v.Artifact(),"2.0.7",oldCommit)
	if e!=nil||m[0].SHA!=old7SupervisorSHA||m!=r.Current.Members{return oldReceipt{},errRefused}
	return r,nil
}

// PRIVATE preinstall comparison. Unlike public pair inspection this path
// requires the future authenticated protected historical host7 receipt anchor.
// The actual current time is not caller-supplied. Still no HostAuthority,
// no current real policy/boot/socket/guard or mutation grant in Stage A.
func inspectPreinstallPair(anchor historicalAnchor,oldRaw,baseEnvelope,baseArtifact,oldEnvelope,oldArtifact,newEnvelope,newArtifact []byte) (PairInspection,error) {
	var bad PairInspection
	now:=time.Now()
	old,e:=checkHistoricalOld(anchor,oldRaw,oldEnvelope,oldArtifact,now);if e!=nil{return bad,errRefused}
	base,e:=inspectPublicBase2(baseEnvelope,baseArtifact);if e!=nil{return bad,errRefused}
	i,e:=inspectNewAt(newEnvelope,newArtifact,now)
	if e!=nil||!preinstallMembersMatch(base,old.Current.Members,i.members){return bad,errRefused}
	return PairInspection{i,base[0].SHA,old.Current.Members},nil
}

// PRIVATE completed evidence input for future protected reader. All raw bytes
// must be read via pinned root descriptors, exact names, secure metadata. No
// Stage A constructor, no actual boot/inode or root policy assertion here.
type committedEvidence struct {
	anchor historicalAnchor
	oldReceiptRaw,priorEnvelope,priorArtifact []byte
	publicBaseEnvelope,publicBaseArtifact []byte
	completionRaw,restoreIntentRaw []byte
	completionSHA,restoreIntentSHA string
}

// inspectCommittedCandidate verifies only the historical signatures and
// canonical bound records. It is PRIVATE and returns a PairInspection, never
// HostAuthority. It intentionally verifies new9 at genuine recorded completion
// time only after protected-evidence checks. It cannot authorize a fresh
// install/provision/Apply after expiry. The later adapter must actually prove
// the append-only journal/activation exclusion, actual boot and same listener
// restored to 0660, running executable, trusted root policy and transaction.
func inspectCommittedCandidate(e committedEvidence,env,artifact []byte,now time.Time) (PairInspection,error) {
	var bad PairInspection
	if !validHashes(e.completionSHA,e.restoreIntentSHA)||sha(e.completionRaw)!=e.completionSHA||
		sha(e.restoreIntentRaw)!=e.restoreIntentSHA{return bad,errRefused}
	old,err:=checkHistoricalOld(e.anchor,e.oldReceiptRaw,e.priorEnvelope,e.priorArtifact,now)
	if err!=nil{return bad,errRefused}
	r,err:=decodeCompletion(e.completionRaw)
	if err!=nil||r.OldReceiptSHA!=e.anchor.oldReceiptSHA||r.ForwardRecordSHA!=e.anchor.forwardRecordSHA||
		r.ForwardOpenSHA!=e.anchor.forwardOpenSHA||r.HostProfileSHA!=e.anchor.profileSHA||r.GenesisRuntimeSHA!=e.anchor.genesisSHA||
		r.PrivilegesSHA!=e.anchor.privilegesSHA||r.BackupABISHA!=e.anchor.backupABISHA||
		r.PriorStageSHA!=old.PriorStageSHA||r.PriorActivationSHA!=old.PriorActivationSHA||
		r.HistoricalAuthSocket!=old.AuthSocket||r.HistoricalNormalSocket!=old.NormalSocket||
		r.Previous!=old.Current||r.OldInstalled!=old.Installed||r.ObservedOldUnix!=old.Unix||
		r.CommittedUnix<e.anchor.anchorObservedUnix||r.CommittedUnix>now.Unix(){return bad,errRefused}
	intent,err:=decodeRestore(e.restoreIntentRaw,r,e.completionSHA)
	if err!=nil||intent.Unix>now.Unix(){return bad,errRefused}
	base,err:=inspectPublicBase2(e.publicBaseEnvelope,e.publicBaseArtifact)
	if err!=nil{return bad,errRefused}
	i,err:=inspectNewAt(env,artifact,time.Unix(r.CommittedUnix,0))
	if err!=nil||!preinstallMembersMatch(base,old.Current.Members,i.members)||i.id!=r.Current.identity()||i.envelopeSHA!=r.Current.EnvelopeSHA||i.members!=r.Current.Members||
		i.claim.Note!=r.TransitionNote||i.claim.PrivilegesSHA!=r.PrivilegesSHA||i.claim.BackupABISHA!=r.BackupABISHA{return bad,errRefused}
	return PairInspection{i,base[0].SHA,old.Current.Members},nil
}
