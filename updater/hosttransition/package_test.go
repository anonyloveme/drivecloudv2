package hosttransition
import (
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"

	up "telecloud/updater"
)
func fixturePack(t *testing.T) ([]byte,[4]Member){
	t.Helper()
	// Synthetic pack member strings are for parser tests, not executable ELFs.
	commit:=strings.Repeat("d",40);m:=packManifest{Format:1,Version:"2.0.10",Commit:commit}
	var blobs [][]byte;var members [4]Member
	for i,n:=range memberNames{
		b:=[]byte("synthetic "+n);blobs=append(blobs,b)
		m.Files=append(m.Files,packMember{Name:n,Bytes:int64(len(b)),SHA:sha(b)})
		members[i]=Member{int64(len(b)),n,sha(b)}
	}
	r,e:=json.Marshal(m);if e!=nil{t.Fatal(e)}
	b:=append([]byte(packMagic),0,0,0,0);binary.LittleEndian.PutUint32(b[8:12],uint32(len(r)));b=append(b,r...)
	for _,x:=range blobs{b=append(b,x...)}
	return b,members
}
func TestPureHostpackStructure(t *testing.T){
	b,m:=fixturePack(t);commit:=strings.Repeat("d",40)
	got,_,e:=decodePack(b,"2.0.10",commit);if e!=nil||got!=m{t.Fatal("synthetic member framing")}
	for i,x:=range [][]byte{
		append(append([]byte(nil),b...),0),b[:len(b)-1],b[:11],append([]byte("BADMAGIC"),b[8:]...),
	}{
		if _,_,e:=decodePack(x,"2.0.10",commit);e==nil{t.Fatalf("malformed pack %d accepted",i)}
	}
	corrupt:=append([]byte(nil),b...);corrupt[len(corrupt)-1]^=1
	if _,_,e=decodePack(corrupt,"2.0.10",commit);e==nil{t.Fatal("digest tamper accepted")}
	if _,_,e=decodePack(b,"2.0.8",commit);e==nil{t.Fatal("wrong historical version")}
	if _,_,e=decodePack(b,"2.0.10",strings.Repeat("e",40));e==nil{t.Fatal("wrong commit")}
	// Synthetic pack is never accepted as an actual signed Go ELF.
	a:=up.Artifact{OS:"linux",Arch:"arm64",Name:"drivecloud-v2-linux-arm64",Bytes:int64(len(b)),SHA256:sha(b)}
	if _,e=inspectSignedHostPack(b,a,"2.0.10",commit);e==nil{t.Fatal("non-ELF accepted")}
}
func TestCanonicalMemberManifestAndUnits(t *testing.T){
	b,m:=fixturePack(t);n:=int(binary.LittleEndian.Uint32(b[8:12]));raw:=b[12:12+n];rem:=b[12+n:]
	dup:=append([]byte("{\"format\":1,"),raw[1:]...)
	x:=append([]byte(packMagic),0,0,0,0);binary.LittleEndian.PutUint32(x[8:],uint32(len(dup)));x=append(x,dup...);x=append(x,rem...)
	if _,_,e:=decodePack(x,"2.0.10",strings.Repeat("d",40));e==nil{t.Fatal("duplicate field accepted")}
	newer:=m;newer[0].SHA=hexFixture("e")
	if !sameUnits(m,newer)||sameUnits(m,m){t.Fatal("supervisor-only distinction")}
	newer[1].SHA=hexFixture("a");if sameUnits(m,newer){t.Fatal("changed unit accepted")}
}

func TestPreinstallPairsRejectKnownOldMembersAndChangedUnits(t *testing.T){
	// Synthetic MEMBER shapes only. Real current/preinstall inspection obtains
	// base2 and prior7 members from exact public signed ELF packages, not caller
	// hashes; this unit test only exercises pairwise relation.
	_,base:=fixturePack(t)
	old:=base;old[0].SHA=old7SupervisorSHA
	candidate:=old;candidate[0].SHA=hexFixture("a")
	if !preinstallMembersMatch(base,old,candidate){t.Fatal("exact unchanged synthetic units relation")}
	for _,h:=range []string{base[0].SHA,old7SupervisorSHA,stock8SupervisorSHA,hexFixture("0")}{
		x:=candidate;x[0].SHA=h
		if preinstallMembersMatch(base,old,x){t.Fatal("reused or zero supervisor accepted")}
	}
	wrong:=candidate;wrong[1].SHA=hexFixture("b")
	if preinstallMembersMatch(base,old,wrong){t.Fatal("changed signed7 unit digest accepted")}
	wrong=candidate;wrong[2].Bytes++
	if preinstallMembersMatch(base,old,wrong){t.Fatal("changed signed7 unit size accepted")}
	fakeOld:=old;fakeOld[0].SHA=hexFixture("c")
	if preinstallMembersMatch(base,fakeOld,candidate){t.Fatal("wrong predecessor supervisor accepted")}
}

func TestBase2MemberParsingOnlyNotCandidate(t *testing.T){
	b,m:=fixturePack(t);n:=int(binary.LittleEndian.Uint32(b[8:12]))
	var pm packManifest;if e:=json.Unmarshal(b[12:12+n],&pm);e!=nil{t.Fatal(e)}
	pm.Version="2.0.2"
	xraw,e:=json.Marshal(pm);if e!=nil{t.Fatal(e)}
	x:=append([]byte(packMagic),0,0,0,0);binary.LittleEndian.PutUint32(x[8:12],uint32(len(xraw)));x=append(x,xraw...);x=append(x,b[12+n:]...)
	got,_,e:=decodePack(x,"2.0.2",strings.Repeat("d",40));if e!=nil||got!=m{t.Fatal("signed2 parser shape not recognized")}
	manifest,a:=syntheticNew();manifest.Sequence=2;manifest.Version="2.0.2";manifest.ReleaseID="drivecloud-v2-2-2.0.2"
	if _,_,e=shape9(manifest,a,hexFixture("e"));e==nil{t.Fatal("base2 shape incorrectly eligible as target")}
}
