//go:build linux
package transaction
import("testing";"os")
func TestHistoricalCompleteBindsExactFirstAndLaterTransition(t *testing.T){
 dir:=t.TempDir();if e:=os.Chmod(dir,0700);e!=nil{t.Fatal(e)};s,e:=openStore(dir,uint32(os.Geteuid()));if e!=nil{t.Fatal(e)};defer s.Close()
 if e=s.Initialize(id(1));e!=nil{t.Fatal(e)};unlock,e:=s.Lock();if e!=nil{t.Fatal(e)};defer unlock()
 eng,m,_,a:=setup(t);first:=accepted(t,eng,a);if m.settled(t).Installed!=id(2){t.Fatal("first synthetic upgrade did not finish")};a.next=id(3);last:=accepted(t,eng,a);if m.settled(t).Installed!=id(3){t.Fatal("second synthetic upgrade did not finish")}
 for _,q:=range m.history{if e=s.Save(q);e!=nil{t.Fatal(e)};j:=q.Job;got:=s.WasCompleted(j.ID,j.Old,j.Next);if (got==nil)!=(j.Phase==Complete){t.Fatal("premature/missing complete")}}
 if s.WasCompleted(first,id(1),id(2))!=nil||s.WasCompleted(last,id(2),id(3))!=nil||s.WasCompleted(first,id(2),id(3))==nil||s.WasCompleted(last,id(1),id(2))==nil{t.Fatal("ambiguous historical proof")}
}
