"""One-shot native QA for a fixed, unsigned DriveCloud Actions artifact. No publishing."""
import contextlib
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import resource
import secrets
import sqlite3
import stat
import struct
import subprocess as sp
import sys
import tarfile
import zipfile

REPO = "anonyloveme/drivecloudv2"
SOURCE = "5610d793db6ac53bdd7f7af8be4301e8fefa8e83"
TREE = "3a07c5723988c5de589eaef77d29094e6281c695"
CONTROL = "20b976a65eebb2f242a75302a2d3dde4878b01be"
BRANCH = "drivecloud-release-control"
RUN, JOB, ARTIFACT = 52807578146, 163460758892, 18286630158
OUTER = (97718796, "a2098d3e22c767b6ded0a5439d0654079e552de66bc720173b55ad2531b16cae")
RAW = (97718632, "b8025e86dd7c148e74e485a6083339ac674d9349c9a4c258695900522907c67a")
NAME = "drivecloud-v2-linux-arm64"
SCHEMA = "0f6d17d5435e95a2beae5f5cfde8e6f1504409cdf2c0d716cc98ba38341ac2d6"
WF = ".github/workflows/drivecloud-candidate-10-native-acceptance.yml"
PY = "scripts/qa/candidate-10-native-acceptance.py"
HERE = Path(__file__).resolve().parents[2]
SRC = HERE / "candidate-source"
STATE = Path(os.environ["RUNNER_TEMP"]) / "dc-native-10"
QA = os.environ["GITHUB_SHA"]
STAGE = "setup"

def check(ok):
    if not ok:
        raise ValueError("check_failed")

def sha(path):
    s = path.lstat()
    check(stat.S_ISREG(s.st_mode) and s.st_nlink == 1)
    with path.open("rb") as f:
        return s.st_size, hashlib.file_digest(f, "sha256").hexdigest()

def cmd(args, *, data=None, cwd=None, timeout=60, env=None):
    p = sp.run(args, input=data, stdout=sp.PIPE, stderr=sp.PIPE,
               cwd=cwd, timeout=timeout, env=env)
    check(p.returncode == 0 and len(p.stdout) <= 8 << 20)
    return p.stdout

def j(raw):
    return json.loads(raw)

def canonical(v):
    return json.dumps(v, ensure_ascii=True, separators=(",", ":")).encode()

def git(*args, cwd=HERE):
    return cmd(["git","-C",str(cwd),*args]).decode().strip()

def identity():
    check(re.fullmatch("[0-9a-f]{40}", QA) and os.environ["RUNNER_ENVIRONMENT"] == "github-hosted")
    check(platform.machine() == "aarch64" and platform.system() == "Linux")
    check(platform.freedesktop_os_release().get("VERSION_ID") == "24.04")
    check(git("rev-parse","HEAD") == QA and git("show","-s","--format=%P",QA) == SOURCE)
    check(set(git("diff","--name-status","--no-renames",SOURCE,QA).splitlines()) ==
          {"A\t"+WF,"A\t"+PY})
    check(git("rev-parse","HEAD",cwd=SRC) == SOURCE and git("rev-parse","HEAD^{tree}",cwd=SRC) == TREE)

def gh(path):
    return j(cmd(["gh","api","--method","GET","repos/"+REPO+"/"+path]))

def fields(o, **expected):
    check(all(o.get(k) == v for k,v in expected.items()))

def validate_artifact(a):
    fields(a,id=ARTIFACT,name="drivecloud-v2-candidate-"+SOURCE,size_in_bytes=OUTER[0],
           expired=False,digest="sha256:"+OUTER[1],expires_at="2027-01-06T23:14:46Z")
    fields(a["workflow_run"],id=RUN,head_branch=BRANCH,head_sha=CONTROL,
           repository_id=1268922709,head_repository_id=1268922709)

def extract(archive, target):
    check(sha(archive) == OUTER)
    with zipfile.ZipFile(archive) as z:
        check(len(z.infolist()) == 1)
        e = z.infolist()[0]
        check(e.orig_filename == e.filename == NAME and e.file_size == RAW[0]
              and not e.flag_bits & 1 and not e.is_dir()
              and stat.S_IFMT(e.external_attr >> 16) in (0,stat.S_IFREG))
        total = 0
        with z.open(e) as f, target.open("xb") as dst:
            while chunk := f.read(1 << 20):
                total += len(chunk)
                check(total <= RAW[0])
                dst.write(chunk)
    check(sha(target) == RAW)
    with target.open("rb") as f:
        hdr = f.read(64)
    check(hdr[:7] == b"\x7fELF\x02\x01\x01" and struct.unpack_from("<HH",hdr,16) in ((2,183),(3,183)))

def download():
    identity()
    STATE.mkdir(mode=0o700)
    r=gh(f"actions/runs/{RUN}")
    fields(r,id=RUN,run_number=10,run_attempt=1,path=".github/workflows/drivecloud-v2-candidate.yml",
           event="workflow_dispatch",status="completed",conclusion="success",head_branch=BRANCH,head_sha=CONTROL)
    for k in ("repository","head_repository"):
        fields(r[k],full_name=REPO,id=1268922709)
    fields(gh(f"actions/jobs/{JOB}"),id=JOB,name="candidate",run_id=RUN,run_attempt=1,
           head_sha=CONTROL,status="completed",conclusion="success")
    items=gh(f"actions/runs/{RUN}/artifacts")
    check(items["total_count"]==len(items["artifacts"])==1)
    validate_artifact(items["artifacts"][0])
    validate_artifact(gh(f"actions/artifacts/{ARTIFACT}"))
    cmp=gh(f"compare/{SOURCE}...{QA}")
    fields(cmp,status="ahead",ahead_by=1,behind_by=0,total_commits=1)
    check(cmp["merge_base_commit"]["sha"]==SOURCE and cmp["commits"][0]["sha"]==QA)
    archive=STATE/"original.zip"
    with archive.open("xb") as f:
        p=sp.run(["gh","api","--method","GET",f"repos/{REPO}/actions/artifacts/{ARTIFACT}/zip"],
                 stdout=f,stderr=sp.DEVNULL,timeout=240,
                 preexec_fn=lambda:resource.setrlimit(resource.RLIMIT_FSIZE,(OUTER[0],OUTER[0])))
    check(p.returncode==0)
    extract(archive,STATE/NAME)

# Private QA controller, separate scratch image; network-none/Unix-only for probe.
# UI GETs use only loopback in the disposable app's network namespace. No host nsenter.
CLIENT = r'''
package main
import ("bufio";"bytes";"context";"crypto/sha256";"database/sql";"encoding/hex";"encoding/json";"fmt";"io";"net";"net/http";"os";"regexp";"strings";"time";"telecloud/migration"; _ "modernc.org/sqlite")
func must(b bool){if !b{panic("fixture check")}}
func main(){
 defer func(){if recover()!=nil{os.Exit(2)}}()
 switch os.Args[1] {
 case "fixture":
  db,e:=sql.Open("sqlite",os.Args[2]);must(e==nil);db.SetMaxOpenConns(1)
  c,cancel:=context.WithTimeout(context.Background(),45*time.Second);defer cancel()
  must(migration.ApplySQLite(c,db)==nil);must(db.Close()==nil)
 case "probe":
  must(os.Getuid()==0 && os.Getgid()==0);n,e:=io.ReadAll(io.LimitReader(os.Stdin,1026));must(e==nil&&len(n)<=1025)
  var c net.Conn
  for i:=0;i<80;i++{c,e=net.DialTimeout("unix","/app/control/trial.sock",time.Second);if e==nil{break};time.Sleep(250*time.Millisecond)}
  must(e==nil);defer c.Close();must(c.SetDeadline(time.Now().Add(35*time.Second))==nil);_,e=c.Write(n);must(e==nil)
  out,e:=bufio.NewReaderSize(c,4096).ReadSlice('\n');must(e==nil&&len(out)<=4096);os.Stdout.Write(out)
 case "clean":
  _,e:=os.Lstat("/app/control/trial.sock");must(os.IsNotExist(e))
 case "http":
  ifs,e:=net.Interfaces();must(e==nil&&len(ifs)==1&&ifs[0].Flags&net.FlagLoopback!=0)
  b,e:=io.ReadAll(io.LimitReader(os.Stdin,64));t:=string(b);must(e==nil&&regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$").MatchString(t))
  client:=&http.Client{Timeout:5*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
  base:="http://127.0.0.1:8091"
  var res *http.Response
  for i:=0;i<100;i++{res,e=client.Get(base+"/api/system/status");if e==nil{res.Body.Close();if res.StatusCode==200{break}};time.Sleep(250*time.Millisecond)}
  must(e==nil&&res!=nil&&res.StatusCode==200)
  names:=[]string{"/static/css/tailwind.css?v=2.0.8","/static/css/style.min.css?v=2.0.8","/static/js/common.min.js?v=2.0.8","/static/js/script.min.js?v=2.0.8","/static/favicon.ico"}
  results:=map[string]interface{}{}
  for i,p:=range append([]string{"/reset-admin?token="+t,"/reset-admin","/v2/login"},names...){
    res,e=client.Get(base+p);must(e==nil);raw,e:=io.ReadAll(io.LimitReader(res.Body,(8<<20)+1));res.Body.Close();must(e==nil&&len(raw)<=(8<<20))
    mime:=strings.ToLower(strings.Split(res.Header.Get("Content-Type"),";")[0]);key:=p
    switch i{
    case 0:key="reset";must(res.StatusCode==200&&mime=="text/html"&&bytes.Contains(raw,[]byte("<title>Drive - Reset Admin Password</title>")));for _,n:=range names{must(bytes.Contains(raw,[]byte(n)))}
    case 1:key="no_token";must(res.StatusCode==403)
    case 2:key="login";must(res.StatusCode==200&&mime=="text/html")
    default:must(res.StatusCode==200&&len(raw)>1);switch{case i<=4:must(mime=="text/css");case i<=6:must(mime=="text/javascript"||mime=="application/javascript");default:must(strings.HasPrefix(mime,"image/"))}
    }
    sum:=sha256.Sum256(raw);results[key]=map[string]interface{}{"status":res.StatusCode,"mime":mime,"bytes":len(raw),"sha256":hex.EncodeToString(sum[:])}
  }
  out,e:=json.Marshal(results);must(e==nil);fmt.Println(string(out))
 default:os.Exit(2)
 }
}
'''


def d(*args, data=None, timeout=70):
    return cmd(["docker","--host","unix:///var/run/docker.sock",*map(str,args)],data=data,timeout=timeout)

def image(file, exe, app):
    tar=STATE/("test-app.tar" if app else "client.tar")
    with tarfile.open(tar,"x:") as a:
        for name,mode,gid in [("app",0o755,0),("app/data",0o770,65532),("app/control",0o770,65532),("tmp",0o1777,0)]:
            e=tarfile.TarInfo(name);e.type=tarfile.DIRTYPE;e.gid=gid;e.mode=mode;a.addfile(e)
        e=tarfile.TarInfo(exe);e.size=file.stat().st_size;e.mode=0o555
        with file.open("rb") as f:a.addfile(e,f)
    out=d("import","--platform","linux/arm64",tar).decode().strip()
    check(re.fullmatch("sha256:[0-9a-f]{64}",out))
    info=j(d("image","inspect",out))[0];fields(info,Id=out,Os="linux",Architecture="arm64")
    return out

def fixture():
    check(cmd(["go","env","GOVERSION"]).strip()==b"go1.26.2")
    dbdir=STATE/"baseline";dbdir.mkdir();dbdir.chmod(0o755);db=dbdir/"database.db"
    go=STATE/"client.go";go.write_text(CLIENT);client=STATE/"qa-client"
    env=dict(os.environ,CGO_ENABLED="0",GOOS="linux",GOARCH="arm64",GOTOOLCHAIN="local")
    # Verify pinned module content; candidate source is never rebuilt.
    cmd(["go","mod","download"],cwd=SRC,env=env,timeout=210)
    env["GOPROXY"]="off"
    cmd(["go","mod","verify"],cwd=SRC,env=env,timeout=100)
    cmd(["go","build","-mod=readonly","-trimpath","-buildvcs=false","-o",str(client),str(go)],cwd=SRC,env=env,timeout=300)
    check(not git("status","--porcelain",cwd=SRC))
    cmd([str(client),"fixture",str(db)])
    check(set(dbdir.iterdir())=={db})
    with contextlib.closing(sqlite3.connect(db.as_uri()+"?mode=ro&immutable=1",uri=True)) as c:
        check(c.execute("pragma integrity_check").fetchall()==[("ok",)])
        check(c.execute("select version,name,checksum from drive_schema_migrations").fetchall()==
              [(1,"drivecloud-v2-additive-baseline",SCHEMA)])
        for t in ("files","settings","sessions","tg_sessions","child_accounts","file_parts","upload_tasks"):
            check(c.execute("select count(*) from "+t).fetchone()==(0,))
    db.chmod(0o444)
    return client,db

def check_probe(q,raw,fs):
    o=j(raw)
    check(canonical(o)+b"\n"==raw)
    check(list(o)==["Protocol","Ready","Job","ArtifactSHA","SnapshotSHA","Nonce","Commit",
                    "SchemaDigest","LoginSHA","DataDev","DataIno"])
    fields(o,**q,Commit=SOURCE,SchemaDigest=SCHEMA,DataDev=fs.st_dev,DataIno=fs.st_ino)
    check(o["Ready"] is True and type(o["Protocol"]) is int and re.fullmatch("[0-9a-f]{64}",o["LoginSHA"])
          and o["LoginSHA"]!="0"*64)
    return o

class Lab:
    def __init__(self):
        self.key="dcqa10-"+secrets.token_hex(12)
        self.cids=[];self.volumes=[];self.images=[]
    def volume(self,kind):
        name=self.key+"-"+kind
        check(not d("volume","ls","--filter","name="+name,"-q").strip())
        check(d("volume","create","--driver","local","--label","qa="+self.key,name).decode().strip()==name)
        self.volumes.append(name)
        return name
    def create(self,img,exe,argv,*,mounts=(),network="none",user="65532:65532",extra=(),stdin=False):
        args=["create","--pull","never","--platform","linux/arm64","--workdir","/app",
              "--network",network,"--read-only","--cap-drop","ALL","--security-opt","no-new-privileges",
              "--label","qa="+self.key,"--pids-limit","128","--memory","1g","--cpus","2","--user",user,
              "--log-driver","json-file","--log-opt","max-size=2m","--log-opt","max-file=1"]
        if stdin: args+=["-i"]
        for typ,src,dst,rw in mounts:
            args+=["--mount",f"type={typ},source={src},target={dst}"+("" if rw else ",readonly")]
        cid=d(*args,*extra,img,exe,*argv).decode().strip()
        check(re.fullmatch("[0-9a-f]{64}",cid))
        self.cids.append(cid)
        info=j(d("inspect",cid))[0];h=info["HostConfig"];cfg=info["Config"]
        fields(info,Id=cid,Image=img,Path=exe,Args=argv)
        fields(h,NetworkMode=network,ReadonlyRootfs=True,Privileged=False,Memory=1<<30,
               NanoCpus=2_000_000_000,PidsLimit=128,CapDrop=["ALL"])
        check(not h["CapAdd"] and not h["PortBindings"] and not h["Devices"] and
              h["SecurityOpt"] in (["no-new-privileges"],["no-new-privileges:true"]))
        fields(cfg,User=user,WorkingDir="/app")
        check(cfg["Labels"]["qa"]==self.key and sorted((m["Type"],m["Source"] if m["Type"]=="bind" else m["Name"],m["Destination"],m["RW"]) for m in info["Mounts"] if m["Type"]!="tmpfs")==sorted(mounts))
        return cid
    def start(self,cid):
        d("start",cid)
    def done(self,cid):
        check(d("wait",cid,timeout=75).strip()==b"0")
    def stop(self,cid):
        # No forced stop/retry: wait for the application's SIGTERM handler.
        d("kill","--signal","TERM",cid);self.done(cid)
    def logs(self,cid):
        p=sp.run(["docker","--host","unix:///var/run/docker.sock","logs","--tail","200",cid],
                 stdout=sp.PIPE,stderr=sp.STDOUT,timeout=10)
        check(p.returncode==0 and len(p.stdout)<=2<<20);return p.stdout
    def client(self,img,mode,data=b"",**kw):
        cid=self.create(img,"/qa-client",[mode],stdin=True,**kw)
        d("start","--attach","--interactive",cid,data=data,timeout=90)
        self.done(cid)
        return self.logs(cid)
    def clean(self):
        # Everything is on an ephemeral hosted runner; only exact owned objects.
        for cid in reversed(self.cids):
            info=j(d("inspect",cid))[0]
            check(info["Id"]==cid and info["Config"]["Labels"]["qa"]==self.key)
            if info["State"]["Running"]:
                d("kill","--signal","TERM",cid);d("wait",cid,timeout=45)
            d("rm",cid)
        for name in self.volumes:
            info=j(d("volume","inspect",name))[0];check(info["Labels"]["qa"]==self.key)
            d("volume","rm",name)
        for iid in self.images:d("image","rm",iid)

def runtime():
    global STAGE
    identity()
    check("GH_TOKEN" not in os.environ and "GITHUB_TOKEN" not in os.environ and "DOCKER_HOST" not in os.environ)
    check(sha(STATE/"original.zip")==OUTER and sha(STATE/NAME)==RAW)
    arch=d("info","--format","{{.OSType}}/{{.Architecture}}").decode().strip()
    check(arch in ("linux/aarch64","linux/arm64"))
    STAGE="synthetic_fixture"
    client,db=fixture();snap=sha(db);lab=Lab()
    try:
        STAGE="image"
        product=image(STATE/NAME,"app/drivecloud",True);lab.images.append(product)
        qa=image(client,"qa-client",False);lab.images.append(qa)
        STAGE="version"
        v=lab.create(product,"/app/drivecloud",["-version"]);lab.start(v);lab.done(v)
        date=dt.datetime.fromtimestamp(int(git("show","-s","--format=%ct",SOURCE,cwd=SRC)),dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        expected=f"Drive 2.0.8 (commit: {SOURCE}, date: {date})"
        check(lab.logs(v).decode().rstrip().endswith(expected))
        STAGE="offline_probe"
        control=lab.volume("control")
        m=("volume",control,"/app/control",True)
        c=lab.create(product,"/app/drivecloud",["--updater-offline-preflight"],
            mounts=[("bind",str(db.parent),"/app/data",False),m]);lab.start(c)
        state=j(d("inspect",c))[0]["State"];check(state["Running"] and state["Pid"]>0)
        q=dict(Protocol=1,Job=secrets.token_hex(16),ArtifactSHA=RAW[1],SnapshotSHA=snap[1],Nonce=secrets.token_hex(32))
        opts=dict(user="0:0",mounts=[("volume",control,"/app/control",False)],extra=["--group-add","65532"])
        raw=lab.client(qa,"probe",canonical(q)+b"\n",**opts)
        probe=check_probe(q,raw,db.parent.stat())
        lab.stop(c);lab.client(qa,"clean",**opts)
        check(sha(db)==snap and set(db.parent.iterdir())=={db})
        STAGE="synthetic_reset_ui"
        data=lab.volume("ui")
        opts=dict(mounts=[("volume",data,"/app/data",True)],extra=["--tmpfs","/tmp:rw,nosuid,nodev,noexec,size=32m,mode=1777"])
        for value in ["DATABASE_DRIVER=sqlite","DATABASE_PATH=/app/data/database.db",
                      "THUMBS_DIR=/app/data/thumbs","COOKIES_DIR=/app/data/cookies","TEMP_DIR=/tmp/chunks",
                      "LISTEN_ADDR=127.0.0.1","PORT=8091","FFMPEG_PATH=disabled","YTDLP_PATH=disabled","TORRENT_PATH=disabled"]:
            opts["extra"]+=["--env",value]
        reset=lab.create(product,"/app/drivecloud",["-resetpass"],**opts);lab.start(reset);lab.done(reset)
        # Use only the new fixture's official CLI result, not any database, browser, or account secret.
        tokens=re.findall(rb"/reset-admin\?token=([0-9a-f-]{36})(?=\s|$)",lab.logs(reset))
        check(len(tokens)==1)
        srv=lab.create(product,"/app/drivecloud",["-preserve-migration-cleanup"],**opts);lab.start(srv)
        state=j(d("inspect",srv))[0]["State"];check(state["Running"] and state["Pid"]>0)
        ui=j(lab.client(qa,"http",tokens[0],network="container:"+srv))
        check(ui["login"]["sha256"]==probe["LoginSHA"])
        lab.stop(srv)
        check(sha(STATE/"original.zip")==OUTER and sha(STATE/NAME)==RAW)
    finally:
        lab.clean()
    result=dict(format=1,result="PASS_NATIVE_UNSIGNED_CANDIDATE_ONLY",source=SOURCE,tree=TREE,control=CONTROL,
        candidate_run=RUN,candidate_job=JOB,artifact=ARTIFACT,archive=OUTER,payload=RAW,
        qa_head=QA,qa_run=os.environ["GITHUB_RUN_ID"],qa_attempt=1,docker=arch,version=expected,
        fixture=snap,probe=probe,ui=ui,cleanup=True,apply=False,published=False,real_data=False)
    with (STATE/"receipt.json").open("xb") as f:f.write(canonical(result)+b"\n")

if __name__=="__main__":
    try:
        os.umask(0o077)
        check(len(sys.argv)==2 and sys.argv[1] in ("download","runtime"))
        STAGE=sys.argv[1]
        (download if STAGE=="download" else runtime)()
    except Exception:
        print("HOLD:",STAGE,file=sys.stderr)
        sys.exit(1)

