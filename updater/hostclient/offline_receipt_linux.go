//go:build linux
package hostclient
import("os";"path/filepath")
type offlineLogin struct {Job,CID,Spec,Artifact,Login string}
func BindOfflineLogin(x RuntimeIntent,p CandidatePin,login string)error{
 if p.Plan.Private||!canonHex(login,64)||p.Plan.Job!=x.Job||p.Plan.ArtifactSHA!=x.Next.ArtifactSHA256{return ErrRuntime};dir,e:=jobDir(x.Job);if e!=nil{return ErrRuntime};v:=offlineLogin{x.Job,p.CID,p.Plan.SpecSHA,p.Plan.ArtifactSHA,login};z:="offline-login.json";if _,e:=os.Lstat(filepath.Join(dir,z));os.IsNotExist(e){if writeOnce(dir,z,v)!=nil{return ErrRuntime}};var t offlineLogin;if readOnce(dir,z,&t)!=nil||t!=v{return ErrRuntime};return nil
}
func OfflineLogin(x RuntimeIntent)(string,error){d,e:=jobDir(x.Job);if e!=nil{return "",e};p,e:=LoadCandidatePin(x.Job,x.Next.ArtifactSHA256,false);if e!=nil{return "",e};var v offlineLogin;if readOnce(d,"offline-login.json",&v)!=nil||v!=(offlineLogin{x.Job,p.CID,p.Plan.SpecSHA,x.Next.ArtifactSHA256,v.Login})||!canonHex(v.Login,64){return "",ErrRuntime};return v.Login,nil}
