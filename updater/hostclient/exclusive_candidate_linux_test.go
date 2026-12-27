//go:build linux
package hostclient
import("context";"testing")
func TestPrivateCandidateCannotUseNonexclusiveEntry(t *testing.T){
 var d *Docker
 called:=false; check:=func(context.Context)error{called=true;return nil}
 if _,_,e:=d.CreateStartFenced(context.Background(),CandidatePlan{Private:true},check);e==nil||called{t.Fatal("private accepted by trial entry")}
 if _,_,e:=d.CreateStartExclusive(context.Background(),RuntimeIntent{},CandidatePlan{Private:true},check);e==nil||called{t.Fatal("missing anchored old accepted")}
 if _,_,e:=d.CreateStartExclusive(context.Background(),RuntimeIntent{},CandidatePlan{},check);e==nil||called{t.Fatal("trial accepted by private entry")}
}
