package hosttransition

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func sourceFile(i int,m Member,ino uint64) fileRecord {
	return fileRecord{Bytes:m.Bytes,Dev:2049,Gid:0,Ino:ino,Mode:memberModes[i],Path:memberPaths[i],SHA:m.SHA,Uid:0}
}
func syntheticReceiptShape(t *testing.T) (oldReceipt,completionReceipt) {
	// Synthetic STRUCTURAL fixtures only. Do NOT create/represent actual
	// signed7 installation evidence, native inode proof, current signed10 or
	// a real authority. Test always rejects empty or unsupported anchor.
	t.Helper()
	_,units:=fixturePack(t)
	prev6,prev7,next9:=units,units,units
	prev6[0].SHA=hexFixture("1");prev7[0].SHA=old7SupervisorSHA;next9[0].SHA=hexFixture("3")
	makeRecord:=func(m [4]Member,seq uint64,version,commit,env,manifest,artifact string,size int64)releaseRecord{
		return releaseRecord{ArtifactBytes:size,ArtifactSHA:artifact,Commit:commit,EnvelopeSHA:env,ManifestSHA:manifest,Members:m,Sequence:seq,Version:version}
	}
	six:=host6();seven:=host7()
	prev:=makeRecord(prev6,6,"2.0.6",six.Commit,old6EnvelopeSHA,six.ManifestSHA256,six.ArtifactSHA256,six.ArtifactBytes)
	old:=makeRecord(prev7,7,"2.0.7",seven.Commit,oldEnvelopeSHA,seven.ManifestSHA256,seven.ArtifactSHA256,seven.ArtifactBytes)
	next:=makeRecord(next9,10,"2.0.10",strings.Repeat("d",40),hexFixture("4"),hexFixture("5"),hexFixture("6"),128)
	var a,b [4]fileRecord
	for i:=0;i<4;i++{a[i]=sourceFile(i,prev7[i],uint64(i+11));b[i]=a[i]}
	b[0]=sourceFile(0,next9[0],29)
	oldArchive:=sourceFile(0,prev6[0],10);oldArchive.Path=old6ArchivePath
	r:=oldReceipt{Format:1,Phase:"signed_host_compatibility_v5_installed_not_activated",Previous:prev,Current:old,Installed:a,
		PriorSupervisor:oldArchive,Unix:1798558682,AuthSocket:[4]uint64{1,2,3,4},NormalSocket:[4]uint64{5,6,7,8},
		PrecedingCompatibilitySHA:sha([]byte("synthetic older receipt")),PriorActivationSHA:sha([]byte("synthetic activation")),PriorStageSHA:sha([]byte("synthetic stage"))}
	ar:=a[0];ar.Path=archivePath
	oldRaw,e:=json.Marshal(r);if e!=nil{t.Fatal(e)}
	q:=completionReceipt{Format:2,Phase:completionPhase,Base:base2(),Previous:old,Current:next,
		TransitionNote:transitionNote(next9[0].SHA),PrivilegesSHA:approvedPrivilegesSHA,BackupABISHA:approvedBackupABISHA,
		OldReceiptSHA:sha(oldRaw),PriorStageSHA:r.PriorStageSHA,PriorActivationSHA:r.PriorActivationSHA,
		ForwardRecordSHA:sha([]byte("synthetic forward record")),ForwardOpenSHA:sha([]byte("synthetic forward open")),
		HostProfileSHA:sha([]byte("synthetic profile")),GenesisRuntimeSHA:sha([]byte("synthetic runtime")),
		HistoricalAuthSocket:r.AuthSocket,HistoricalNormalSocket:r.NormalSocket,LiveNormal:listenerRecord{r.NormalSocket,0660,0600},
		BootID:"01234567-89ab-cdef-0123-456789abcdef",OldInstalled:a,Installed:b,Archive:ar,
		IntentSHA:sha([]byte("synthetic intent")),BeforeProofSHA:sha([]byte("synthetic before")),RestrictionSHA:sha([]byte("synthetic mode")),
		DrainSHA:sha([]byte("synthetic drain")),StopSHA:sha([]byte("synthetic stop")),ExchangeSHA:sha([]byte("synthetic exchange")),
		ArchiveProofSHA:sha([]byte("synthetic archive")),VerificationSHA:sha([]byte("synthetic verify")),PostProofSHA:sha([]byte("synthetic after")),
		ObservedOldUnix:r.Unix,CommittedUnix:1798681155}
	return r,q
}
func TestCanonicalReceiptShapeIsNotHistoricalProof(t *testing.T){
	r,q:=syntheticReceiptShape(t)
	oldRaw,e:=json.Marshal(r);if e!=nil{t.Fatal(e)}
	newRaw,e:=json.Marshal(q);if e!=nil{t.Fatal(e)}
	if got,e:=decodeOld(oldRaw);e!=nil||got!=r{t.Fatal("synthetic old shape")}
	if got,e:=decodeCompletion(newRaw);e!=nil||got!=q{t.Fatal("synthetic new shape")}
	intent:=restoreIntent{Format:2,Phase:restorePhase,CompletionSHA:sha(newRaw),BootID:q.BootID,Listener:q.LiveNormal.Tuple,FromMode:0600,ToMode:0660,Unix:q.CommittedUnix}
	raw,e:=json.Marshal(intent);if e!=nil{t.Fatal(e)}
	if got,e:=decodeRestore(raw,q,sha(newRaw));e!=nil||got!=intent{t.Fatal("synthetic restore intent shape")}
	// Even internally consistent synthetic JSON is never an authenticated
	// historical host proof. No constructor exists in Stage A; no fake anchor.
	if _,e=inspectCommittedCandidate(committedEvidence{oldReceiptRaw:oldRaw,completionRaw:newRaw,restoreIntentRaw:raw,completionSHA:sha(newRaw),restoreIntentSHA:sha(raw)},nil,nil,time.Now());e==nil{t.Fatal("synthetic receipt authorized")}
	if _,e=inspectCommittedCandidate(committedEvidence{},nil,nil,time.Now());e==nil{t.Fatal("zero evidence authorized")}
	intent.ToMode=0666;raw,_=json.Marshal(intent);if _,e=decodeRestore(raw,q,sha(newRaw));e==nil{t.Fatal("wrong mode accepted")}
}
func TestRejectedCompletionStructure(t *testing.T){
	_,q:=syntheticReceiptShape(t)
	for i,change:=range []func(*completionReceipt){
		func(x *completionReceipt){x.Current.Sequence=8},func(x *completionReceipt){x.Current.Version="2.0.8"},
		func(x *completionReceipt){x.Current.Commit=public8Commit},func(x *completionReceipt){x.Current.ArtifactSHA=public8ArtifactSHA},
		func(x *completionReceipt){x.Current.Commit=public9Commit},func(x *completionReceipt){x.Current.ArtifactSHA=public9ArtifactSHA},
		func(x *completionReceipt){x.LiveNormal.Tuple[0]++},func(x *completionReceipt){x.LiveNormal.ModeRestricted=0666},
		func(x *completionReceipt){x.Archive.Ino++},func(x *completionReceipt){x.Installed[0].Dev++},
		func(x *completionReceipt){x.Installed[1].Ino++},func(x *completionReceipt){x.ExchangeSHA=x.ArchiveProofSHA},
		func(x *completionReceipt){x.BootID="00000000-0000-0000-0000-000000000000"},
		func(x *completionReceipt){x.ObservedOldUnix=old7Expiry},func(x *completionReceipt){x.CommittedUnix=x.ObservedOldUnix-1},
		func(x *completionReceipt){x.OldReceiptSHA=""},func(x *completionReceipt){x.TransitionNote="other"},
		func(x *completionReceipt){x.PrivilegesSHA=hexFixture("a")},func(x *completionReceipt){x.BackupABISHA=hexFixture("b")},
		func(x *completionReceipt){x.Current.Members[0].SHA=stock8SupervisorSHA;x.Installed[0].SHA=stock8SupervisorSHA;x.TransitionNote=transitionNote(stock8SupervisorSHA)},
		func(x *completionReceipt){x.Current.Members[0].SHA=old7SupervisorSHA;x.Installed[0].SHA=old7SupervisorSHA;x.TransitionNote=transitionNote(old7SupervisorSHA)},
	}{v:=q;change(&v);raw,_:=json.Marshal(v);if _,e:=decodeCompletion(raw);e==nil{t.Fatalf("bad shape %d accepted",i)}}
	raw,_:=json.Marshal(q);if _,e:=decodeCompletion(append(raw,'\n'));e==nil{t.Fatal("trailing byte accepted")}
}

func TestHistoricalShapeRejectsUntrustedProfile(t *testing.T) {
	// Synthetic structure only; deliberately wrong protected profile and
	// ABI predicates must fail, never claim actual anchor authenticity.
	r,q:=syntheticReceiptShape(t)
	raw,_:=json.Marshal(r)
	a:=historicalAnchor{base:base2(),oldReceiptSHA:sha(raw),forwardRecordSHA:q.ForwardRecordSHA,forwardOpenSHA:q.ForwardOpenSHA,
		profileSHA:q.HostProfileSHA,genesisSHA:q.GenesisRuntimeSHA,anchorObservedUnix:r.Unix+1,
		privilegesSHA:hexFixture("a"),backupABISHA:approvedBackupABISHA}
	if a.matchesOld(raw,r,time.Unix(r.Unix+2,0)){t.Fatal("wrong prior privileges shape accepted")}
	a.privilegesSHA=approvedPrivilegesSHA;a.backupABISHA=hexFixture("b")
	if a.matchesOld(raw,r,time.Unix(r.Unix+2,0)){t.Fatal("wrong prior backup ABI shape accepted")}
}
