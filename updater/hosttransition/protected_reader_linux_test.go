//go:build linux

package hosttransition

import(
	"os"
	"net"
	"syscall"
	"path/filepath"
	"testing"
)
func fixtureOwner()owner{return owner{uint32(os.Geteuid()),uint32(os.Getegid())}}
func fixtureFile(t *testing.T)(root,path string){
	t.Helper();root=t.TempDir();d:=filepath.Join(root,"protected")
	if e:=os.Mkdir(d,0700);e!=nil{t.Fatal(e)}
	path=filepath.Join(d,"record.json")
	if e:=os.WriteFile(path,[]byte("exact fixture bytes"),0400);e!=nil{t.Fatal(e)}
	return root,path
}
func TestPrivateDescriptorDigestAndStableIdentity(t *testing.T){
	root,_:=fixtureFile(t)
	p,e:=openUnder(root,"protected/record.json",fixtureOwner(),0400,1024);if e!=nil{t.Fatal(e)};defer p.Close()
	b,e:=p.readSmall();if e!=nil||string(b)!="exact fixture bytes"{t.Fatal("small record",e)}
	h,e:=p.digest();if e!=nil||h!=sha(b){t.Fatal("streaming digest",e)}
	if !p.stable(){t.Fatal("unchanged fixture refused")}
}
func TestProtectedReaderRejectsUnsafePaths(t *testing.T){
	root,path:=fixtureFile(t);o:=fixtureOwner()
	if e:=os.Symlink(path,filepath.Join(root,"symlink"));e!=nil{t.Fatal(e)}
	if e:=os.Symlink(filepath.Join(root,"protected"),filepath.Join(root,"linkdir"));e!=nil{t.Fatal(e)}
	for _,rel:=range []string{"/etc/passwd","../record.json","protected/../protected/record.json","protected//record.json","protected/./record.json","symlink","linkdir/record.json","protected", "a\\b"}{
		if p,e:=openUnder(root,rel,o,0400,1024);e==nil{p.Close();t.Fatalf("unsafe path accepted: %s",rel)}
	}
	if e:=os.Link(path,filepath.Join(root,"hardlink"));e!=nil{t.Fatal(e)}
	if p,e:=openUnder(root,"protected/record.json",o,0400,1024);e==nil{p.Close();t.Fatal("hard-linked protected file accepted")}
}
func TestProtectedReaderRejectsModeOwnerSizeAndAncestor(t *testing.T){
	root,path:=fixtureFile(t);o:=fixtureOwner()
	if p,e:=openUnder(root,"protected/record.json",owner{o.uid+1,o.gid},0400,1024);e==nil{p.Close();t.Fatal("wrong owner accepted")}
	if p,e:=openUnder(root,"protected/record.json",o,0400,1);e==nil{p.Close();t.Fatal("oversize accepted")}
	if p,e:=openUnder(root,"protected/record.json",o,0500,1024);e==nil{p.Close();t.Fatal("wrong requested mode accepted")}
	if e:=os.Chmod(path,0666);e!=nil{t.Fatal(e)}
	if p,e:=openUnder(root,"protected/record.json",o,0400,1024);e==nil{p.Close();t.Fatal("group/world writable file accepted")}
	if e:=os.Chmod(path,0400);e!=nil{t.Fatal(e)}
	if e:=os.Chmod(filepath.Join(root,"protected"),0777);e!=nil{t.Fatal(e)}
	if p,e:=openUnder(root,"protected/record.json",o,0400,1024);e==nil{p.Close();t.Fatal("writable ancestor accepted")}
}
func TestDescriptorRejectsUnchangedBytesAtNewInode(t *testing.T){
	root,path:=fixtureFile(t)
	p,e:=openUnder(root,"protected/record.json",fixtureOwner(),0400,1024);if e!=nil{t.Fatal(e)};defer p.Close()
	if e=os.Rename(path,path+".old");e!=nil{t.Fatal(e)}
	if e=os.WriteFile(path,[]byte("exact fixture bytes"),0400);e!=nil{t.Fatal(e)}
	if p.stable(){t.Fatal("replaced inode accepted")}
	if _,e=p.readSmall();e==nil{t.Fatal("read accepted after inode replacement")}
	if _,e=p.digest();e==nil{t.Fatal("hash accepted after inode replacement")}
}
func TestDescriptorRejectsAncestorReplacement(t *testing.T){
	root,_:=fixtureFile(t)
	p,e:=openUnder(root,"protected/record.json",fixtureOwner(),0400,1024);if e!=nil{t.Fatal(e)};defer p.Close()
	d:=filepath.Join(root,"protected")
	if e=os.Rename(d,d+".old");e!=nil{t.Fatal(e)}
	if e=os.Symlink(d+".old",d);e!=nil{t.Fatal(e)}
	if p.stable(){t.Fatal("ancestor symlink substitution accepted")}
}
func TestFixedAllowlistHasNoCallerPath(t *testing.T){
	if _,e:=exactFixedSpec("/etc/passwd");e==nil{t.Fatal("arbitrary path accepted")}
	if _,e:=exactFixedSpec(completedReceiptPath+"/../other");e==nil{t.Fatal("path alias accepted")}
	if s,e:=exactFixedSpec(completedReceiptPath);e!=nil||s.mode!=0400||s.max!=65536{t.Fatal("fixed receipt spec")}
	// Do NOT call openFixed/openFixedObservation in isolated tests; they are
	// production fixed-path readers, not test fixtures.
}

func checkWrongFileTypeBeforeDataOpen(t *testing.T,root,path string){
	t.Helper()
	fd,e:=syscall.Open(path,linuxOPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC,0)
	if e!=nil{t.Fatal(e)}
	pin,e:=fdStamp(fd);if e!=nil{syscall.Close(fd);t.Fatal(e)}
	data,e:=dataFromRegularPathPin(fd,pin)
	_ = syscall.Close(fd)
	if e==nil{syscall.Close(data);t.Fatalf("wrong file type was data-opened: %s",path)}
	if p,e:=openUnder(root,filepath.Base(path),fixtureOwner(),0400,1024);e==nil{p.Close();t.Fatalf("wrong safe path type accepted: %s",path)}
}
func TestPathPinRejectsFIFOAndDirectoryBeforeDataOpen(t *testing.T){
	root:=t.TempDir()
	fifo:=filepath.Join(root,"fifo")
	if e:=syscall.Mkfifo(fifo,0400);e!=nil{t.Fatal(e)}
	dir:=filepath.Join(root,"dir");if e:=os.Mkdir(dir,0700);e!=nil{t.Fatal(e)}
	checkWrongFileTypeBeforeDataOpen(t,root,fifo)
	checkWrongFileTypeBeforeDataOpen(t,root,dir)
}
func TestPathPinRejectsSocketBeforeDataOpen(t *testing.T){
	// Test-only explicit skip for the known Cloud sandbox AF_UNIX creation
	// refusal; never retry that denied fixture or count a skip as a test pass.
	// Genuine isolated native CI without this flag must run the real fixture.
	if os.Getenv("DRIVECLOUD_TEST_SOURCE_NO_UNIX_SOCKET")=="1"{t.Skip("executor refused local Unix socket creation; native socket fixture not run")}
	root:=t.TempDir()
	socket:=filepath.Join(root,"s")
	// Relative bind avoids platform Unix socket path limit in long private tmp root.
	t.Chdir(root)
	listener,e:=net.ListenUnix("unix",&net.UnixAddr{Name:"s",Net:"unix"});if e!=nil{t.Fatal(e)};defer listener.Close()
	checkWrongFileTypeBeforeDataOpen(t,root,socket)
}
func TestRegularPinRejectsSyntheticSocketMode(t *testing.T){
	// Pure structural test; not a real socket or descriptor fixture.
	o:=fixtureOwner()
	s:=stamp{dev:1,ino:1,mode:syscall.S_IFSOCK|0400,uid:o.uid,gid:o.gid,nlink:1,size:1}
	if regularPin(s,o,0400,10){t.Fatal("socket mode accepted as regular")}
}
func TestProcFDReopensSamePinnedRegularInode(t *testing.T){
	_,path:=fixtureFile(t)
	fd,e:=syscall.Open(path,linuxOPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC,0);if e!=nil{t.Fatal(e)};defer syscall.Close(fd)
	a,e:=fdStamp(fd);if e!=nil{t.Fatal(e)}
	d,e:=dataFromRegularPathPin(fd,a);if e!=nil{t.Fatal(e)};defer syscall.Close(d)
	b,e:=fdStamp(d);if e!=nil||a!=b{t.Fatal("data fd differs from O_PATH inode")}
	bad:=a;bad.ino++
	if d,e:=dataFromRegularPathPin(fd,bad);e==nil{syscall.Close(d);t.Fatal("mismatched path descriptor accepted")}
}
