//go:build linux

package hosttransition

import(
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)
func TestSyntheticReceiptRelationshipOnly(t *testing.T){
	// Existing Stage A structural fixtures. No actual host evidence.
	old,rec:=syntheticReceiptShape(t)
	oldRaw,_:=json.Marshal(old);compRaw,_:=json.Marshal(rec)
	intent:=restoreIntent{Format:2,Phase:restorePhase,CompletionSHA:sha(compRaw),BootID:rec.BootID,Listener:rec.LiveNormal.Tuple,FromMode:0600,ToMode:0660,Unix:rec.CommittedUnix}
	intentRaw,_:=json.Marshal(intent);now:=time.Unix(rec.CommittedUnix+1,0)
	if _,_,_,e:=matchObservationRecords(oldRaw,compRaw,intentRaw,now);e!=nil{t.Fatal("synthetic relationship refused",e)}
	if _,_,_,e:=matchObservationRecords(oldRaw,compRaw,intentRaw,time.Unix(rec.CommittedUnix-1,0));e==nil{t.Fatal("future completion accepted")}
	changed:=rec;changed.OldReceiptSHA=sha([]byte("synthetic other receipt"));bad,_:=json.Marshal(changed)
	intent.CompletionSHA=sha(bad);br,_:=json.Marshal(intent)
	if _,_,_,e:=matchObservationRecords(oldRaw,bad,br,now);e==nil{t.Fatal("wrong old receipt digest accepted")}
	// A coherent relationship is still not authority: the unintegrated gate
	// must refuse even after the pure comparison above succeeds.
	if (directGate{}).require(GateDaemon)!=ErrIntegrationHold{t.Fatal("shape-only evidence granted startup")}
}
func TestListenerRowsExactUnique(t *testing.T){
	const socket="/run/drivecloud-updater/control.sock"
	row:="00000000: 00000002 00000000 00010000 0001 01 "+strconv.FormatUint(123,10)+" "+socket
	accepted:="00000000: 00000002 00000000 00000000 0001 03 456 "+socket
	if !listenerRowsMatch([]byte(row+"\n"+accepted+"\n"),socket,123){t.Fatal("unique listener plus accepted connection refused")}
	if listenerRowsMatch([]byte(row+"\n"+row),socket,123){t.Fatal("duplicate listener accepted")}
	if listenerRowsMatch([]byte(row),socket,124){t.Fatal("wrong kernel inode accepted")}
	if listenerRowsMatch([]byte(accepted),socket,123){t.Fatal("accepted connection substituted as listener")}
}

func TestBoundedDirectoryFailsClosedOnExcess(t *testing.T){
	d:=t.TempDir()
	for i:=0;i<5;i++{if e:=os.WriteFile(filepath.Join(d,strconv.Itoa(i)),[]byte("fixture"),0600);e!=nil{t.Fatal(e)}}
	seen:=0
	if boundedDirectory(d,4,2,func(_ os.DirEntry)bool{seen++;return true})||seen>4{t.Fatal("excess directory entries treated as success")}
	seen=0
	if !boundedDirectory(d,5,2,func(_ os.DirEntry)bool{seen++;return true})||seen!=5{t.Fatal("exact bounded directory rejected")}
	if boundedDirectory(d,5,0,func(_ os.DirEntry)bool{return true}){t.Fatal("zero batch accepted")}
	if boundedDirectory(d,5,fdReadBatch+1,func(_ os.DirEntry)bool{return true}){t.Fatal("oversized batch accepted")}
	if boundedDirectory(d,5,2,func(_ os.DirEntry)bool{return false}){t.Fatal("failed visitor accepted")}
}
