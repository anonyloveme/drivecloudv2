#!/usr/bin/env python3
"""Trusted release-control code. No candidate source or artifact is executed.
On failure only a fixed error is emitted; never print tokens, headers or CDN URLs.
"""
import base64, hashlib, http.client, json, os, pathlib, re, resource, stat, subprocess, sys, tempfile, time, urllib.parse, zipfile
REPO = "anonyloveme/drivecloudv2"
ASSET = "drivecloud-v2-linux-arm64"
CONTROL = "refs/heads/drivecloud-release-control"
FEED = "refs/heads/drivecloud-v2-stable"
LIMIT = 256 << 20
class Refused(Exception): pass
def require(ok):
    if not ok: raise Refused()
def sha(b): return hashlib.sha256(b).hexdigest()
def file_sha(path, size):
    h=hashlib.sha256(); n=0
    require(path.is_file() and not path.is_symlink() and path.stat().st_size==size)
    with path.open("rb") as f:
        for chunk in iter(lambda:f.read(1024*1024),b""):
            n+=len(chunk); require(n<=size); h.update(chunk)
    require(n==size); return h.hexdigest()
def is_hex(v,n): return isinstance(v,str) and re.fullmatch("[0-9a-f]{%d}" % n, v) is not None and set(v)!={"0"}
def num(v): return type(v) is int and 0<v<=(1<<53)-1
def api(method, suffix, payload=None, absent=False, version="2022-11-28"):
    require(suffix.startswith("/") and "\n" not in suffix and "\r" not in suffix)
    token=os.environ.get("GH_TOKEN","");require(bool(token))
    h={"User-Agent":"DriveCloud-release-control","Accept":"application/vnd.github+json","X-GitHub-Api-Version":version,"Authorization":"Bearer "+token}
    body=None
    if payload is not None:
        body=json.dumps(payload,separators=(",",":")).encode();h["Content-Type"]="application/json"
    conn=http.client.HTTPSConnection("api.github.com",timeout=30)
    try:
        conn.request(method,"/repos/"+REPO+suffix,body=body,headers=h)
        resp=conn.getresponse();raw=resp.read(2<<20)
        require(len(raw)<(2<<20))
        if absent and resp.status==404: return None
        require(resp.status in (200,201,204))
        return json.loads(raw) if raw else {}
    finally: conn.close()
def raw_feed():
    conn=http.client.HTTPSConnection("raw.githubusercontent.com",timeout=20)
    try:
        conn.request("GET","/"+REPO+"/"+FEED+"/update-envelope.json",headers={"User-Agent":"DriveCloud-release-control","Cache-Control":"no-cache"})
        r=conn.getresponse();b=r.read(96*1024+1);require(len(b)<=96*1024)
        if r.status==404:return None
        require(r.status==200);return b
    finally:conn.close()
def ref(path):
    r=api("GET","/git/ref/"+path,absent=True)
    if r is None:return None
    require(r["ref"]=="refs/"+path and r["object"]["type"]=="commit" and is_hex(r["object"]["sha"],40))
    return r["object"]["sha"]
def current_control():
    require(os.environ.get("GITHUB_ACTIONS")=="true" and os.environ.get("GITHUB_REPOSITORY")==REPO and os.environ.get("GITHUB_REF")==CONTROL and os.environ.get("GITHUB_EVENT_NAME")=="workflow_dispatch")
    require(is_hex(os.environ.get("GITHUB_SHA"),40))
    require(ref("heads/drivecloud-release-control")==os.environ["GITHUB_SHA"])
def env_policy(name):
    require(name in ("drivecloud-stable-signing","drivecloud-stable-publish"))
    env=api("GET","/environments/"+name)
    require(env["name"]==name and num(env["id"]) and env.get("can_admins_bypass") is False)
    branch=env["deployment_branch_policy"]
    require(branch["protected_branches"] is False and branch["custom_branch_policies"] is True)
    rules=[x for x in env["protection_rules"] if x["type"]=="required_reviewers"]
    require(len(rules)==1 and rules[0].get("prevent_self_review") is True)
    reviewers=rules[0]["reviewers"]
    require(len(reviewers)==1 and reviewers[0]["type"]=="User" and reviewers[0]["reviewer"]["login"]=="anonyloveme" and reviewers[0]["reviewer"]["id"]==183944220)
    entries=api("GET","/environments/"+name+"/deployment-branch-policies")
    require(entries["total_count"]==1 and len(entries["branch_policies"])==1)
    rule=entries["branch_policies"][0]
    require(rule["name"]=="drivecloud-release-control" and rule.get("type")=="branch")
    return env["id"]
def verify_child(run,runid,workflow,head):
    require(run["id"]==runid and run["event"]=="workflow_dispatch" and run["head_sha"]==head and run["head_branch"]=="drivecloud-release-control" and run["run_attempt"]==1 and run["repository"]["full_name"]==REPO and run["head_repository"]["full_name"]==REPO and run["path"] in (".github/workflows/"+workflow,".github/workflows/"+workflow+"@refs/heads/drivecloud-release-control"))
    for field in ("actor","triggering_actor"):
        a=run[field];require(a["login"]=="github-actions[bot]" and a["type"]=="Bot" and num(a["id"]) and a["id"]!=183944220)
    require(run["actor"]["id"]==run["triggering_actor"]["id"])
def approval_guard(r,stage):
    require(stage in ("sign","publish"))
    current_control()
    workflow="drivecloud-v2-"+stage+".yml"
    require(os.environ.get("GITHUB_WORKFLOW_REF")==REPO+"/.github/workflows/"+workflow+"@"+CONTROL and os.environ.get("GITHUB_RUN_ATTEMPT")=="1" and os.environ.get("GITHUB_ACTOR")=="github-actions[bot]" and os.environ.get("GITHUB_TRIGGERING_ACTOR")=="github-actions[bot]")
    rid=os.environ.get("GITHUB_RUN_ID","");require(rid.isdecimal() and num(int(rid)))
    run=api("GET","/actions/runs/"+rid)
    verify_child(run,int(rid),workflow,os.environ["GITHUB_SHA"])
    require(os.environ.get("GITHUB_ACTOR_ID")==str(run["actor"]["id"]))
    env_name="drivecloud-stable-signing" if stage=="sign" else "drivecloud-stable-publish"
    eid=env_policy(env_name)
    approvals=api("GET","/actions/runs/"+rid+"/approvals")
    # This run has exactly one protected environment and one required owner
    # review. Missing, ambiguous, rejected, bypassed or stale is a hard stop.
    require(isinstance(approvals,list) and len(approvals)==1)
    a=approvals[0];who=a["user"];environments=a["environments"]
    comment=("APPROVE " if stage=="sign" else "IMMUTABLE_ENABLED ")+r["proposal_sha256"]
    require(a["state"]=="approved" and a.get("comment")==comment and who["login"]=="anonyloveme" and who["id"]==183944220 and who["type"]=="User" and len(environments)==1 and environments[0]["id"]==eid and environments[0]["name"]==env_name)
    return {"run_id":int(rid),"environment":env_name,"environment_id":eid,"reviewer":"anonyloveme","proposal_sha256":r["proposal_sha256"],"artifact_sha256":r["artifact_sha256"]}
def dispatch(r,stage,expected_artifact):
    require(stage in ("sign","publish") and r["artifact_sha256"]==expected_artifact)
    current_control();require(os.environ.get("GITHUB_RUN_ATTEMPT")=="1" and os.environ.get("GITHUB_WORKFLOW_REF")==REPO+"/.github/workflows/drivecloud-v2-dispatch.yml@"+CONTROL)
    env_policy("drivecloud-stable-signing");env_policy("drivecloud-stable-publish")
    if stage=="sign":
        require(ref("tags/"+r["release_id"]) is None and find_release(r) is None)
    feed_tip(r["previous_envelope_sha256"],also_allow=r["envelope_sha256"] if stage=="publish" else None)
    workflow="drivecloud-v2-"+stage+".yml"
    response=api("POST","/actions/workflows/"+workflow+"/dispatches",{"ref":"drivecloud-release-control","inputs":{"approved_proposal_sha256":r["proposal_sha256"],"previous_envelope_sha256":r["previous_envelope_sha256"],"expected_artifact_sha256":expected_artifact}},version="2026-03-10")
    # A 204/ambiguous response might already have dispatched; no auto-retry.
    require(num(response.get("workflow_run_id")));rid=response["workflow_run_id"]
    for _ in range(10):
        child=api("GET","/actions/runs/"+str(rid),absent=True)
        if child is not None:break
        time.sleep(1)
    require(child is not None)
    verify_child(child,rid,workflow,os.environ["GITHUB_SHA"])
    print(json.dumps({"workflow_run_id":rid,"actor":"github-actions[bot]","stage":stage,"proposal_sha256":r["proposal_sha256"],"artifact_sha256":expected_artifact},separators=(",",":")))
def select(path):
    r=json.loads(path.read_bytes())
    for k in ("proposal_sha256","manifest_sha256","artifact_sha256","legacy_inventory_sha256","review_receipt_sha256"):require(is_hex(r[k],64))
    require(r["previous_envelope_sha256"]=="genesis" or is_hex(r["previous_envelope_sha256"],64))
    require(is_hex(r["commit"],40) and is_hex(r["candidate_control_commit"],40) and num(r["candidate_run_id"]) and num(r["candidate_artifact_id"]) and num(r["sequence"]))
    require(type(r["artifact_bytes"]) is int and 64<=r["artifact_bytes"]<=LIMIT)
    require(re.fullmatch(r"2\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})",r["version"]) is not None)
    require(r["release_id"]=="drivecloud-v2-%d-%s"%(r["sequence"],r["version"]))
    return r
def feed_tip(expected, *, also_allow=None):
    """Before signing require authoritative immutable Contents read plus public
    feed bytes. Never trust raw.githubusercontent CDN alone. No reset or overwrite."""
    tip=ref("heads/drivecloud-v2-stable")
    pub=raw_feed()
    if tip is None:
        require(expected=="genesis" and pub is None); return None,None
    require(expected!="genesis" or also_allow is not None)
    c=api("GET","/git/commits/"+tip);tree=api("GET","/git/trees/"+c["tree"]["sha"])
    require(not tree.get("truncated") and len(tree["tree"])==1 and tree["tree"][0]["path"]=="update-envelope.json" and tree["tree"][0]["mode"]=="100644" and tree["tree"][0]["type"]=="blob")
    f=api("GET","/contents/update-envelope.json?ref="+tip)
    require(f["encoding"]=="base64" and f["type"]=="file" and f["size"]<=96*1024)
    raw=base64.b64decode("".join(f["content"].splitlines()),validate=True)
    require(len(raw)==f["size"] and pub==raw)
    require(sha(raw)==expected or (also_allow is not None and sha(raw)==also_allow))
    return tip,sha(raw)
def bounded_child():
    resource.setrlimit(resource.RLIMIT_FSIZE,(LIMIT+(1<<20),LIMIT+(1<<20)))
def checked_run(args, *, output=None, max_time=240):
    # No shell interpolation, no command output from GitHub, no CDN URL echo.
    return subprocess.run(args,stdin=subprocess.DEVNULL,stdout=output if output is not None else subprocess.DEVNULL,stderr=subprocess.DEVNULL,check=True,timeout=max_time,preexec_fn=bounded_child)
def ancestor(base,head):
    require(is_hex(base,40) and is_hex(head,40))
    result=api("GET","/compare/"+base+"..."+head+"?per_page=1")
    require(result["status"] in ("ahead","identical") and result["base_commit"]["sha"]==base and result["merge_base_commit"]["sha"]==base)
def materialize(r,d):
    require(not d.exists());d.mkdir(mode=0o700)
    run=api("GET","/actions/runs/"+str(r["candidate_run_id"]))
    # The legacy protected dispatch path remains strict and unchanged for all
    # pre-existing releases. The optional new push path is fail-closed until
    # its reviewed pin/template is installed on the protected control ref.
    if run["event"] == "workflow_dispatch":
        require(run["id"]==r["candidate_run_id"] and run["event"]=="workflow_dispatch" and run["status"]=="completed" and run["conclusion"]=="success" and run["head_sha"]==r["candidate_control_commit"] and run["head_branch"]=="drivecloud-release-control" and run["repository"]["full_name"]==REPO and run["head_repository"]["full_name"]==REPO and run["path"] in (".github/workflows/drivecloud-v2-candidate.yml",".github/workflows/drivecloud-v2-candidate.yml@refs/heads/drivecloud-release-control"))
        artifact_head = r["candidate_control_commit"]
    else:
        require(run["id"]==r["candidate_run_id"] and run["status"]=="completed" and run["conclusion"]=="success" and run["repository"]["full_name"]==REPO and run["head_repository"]["full_name"]==REPO)
        from auto_candidate_gate import verify_auto_candidate
        artifact_head = verify_auto_candidate(run,r,api=api,require=require,is_hex=is_hex)
    ancestor(r["candidate_control_commit"],os.environ["GITHUB_SHA"])
    master=ref("heads/master");require(master is not None)
    ancestor(r["commit"],master)
    art=api("GET","/actions/artifacts/"+str(r["candidate_artifact_id"]))
    require(art["id"]==r["candidate_artifact_id"] and art["name"]=="drivecloud-v2-candidate-"+r["commit"] and art["expired"] is False and 64<=art["size_in_bytes"]<=LIMIT+(1<<20))
    require(art["workflow_run"]["id"]==run["id"] and art["workflow_run"]["head_sha"]==artifact_head)
    archive=d/"candidate.zip"
    with archive.open("xb") as f:
        checked_run(["gh","api","--method","GET","repos/"+REPO+"/actions/artifacts/"+str(art["id"])+"/zip"],output=f)
    require(archive.stat().st_size<=LIMIT+(1<<20))
    extract_exact(archive,d/ASSET,r)
    archive.unlink()
def extract_exact(archive,dest,r):
    # Never extract arbitrary archive entries. Reject duplicate names, symlinks,
    # compression bomb/oversize, directories, paths, and extra members.
    with zipfile.ZipFile(archive) as z:
        members=z.infolist();require(len(members)==1)
        m=members[0];mode=(m.external_attr>>16)&0xffff
        require(m.filename==ASSET and m.orig_filename==ASSET and not m.is_dir() and not m.flag_bits&1 and stat.S_IFMT(mode) in (0,stat.S_IFREG) and m.file_size==r["artifact_bytes"] and 64<=m.file_size<=LIMIT)
        total=0;h=hashlib.sha256()
        with z.open(m,"r") as origin,dest.open("xb") as f:
            while True:
                b=origin.read(1024*1024)
                if not b:break
                total+=len(b);require(total<=m.file_size);h.update(b);f.write(b)
        require(total==m.file_size and h.hexdigest()==r["artifact_sha256"])
    os.chmod(dest,0o400)
def release_ready(r):
    # GitHub requires Administration:read for immutable-releases setting;
    # do not expand the built-in job token. Owner separately verifies setting
    # and attests in the exact approved review. Published immutable:true and
    # asset/tag readback below are still mandatory; no feed on mutable release.
    tag=ref("tags/"+r["release_id"])
    require(tag is None or tag==r["commit"])
    return tag
def find_release(r):
    found=api("GET","/releases/tags/"+r["release_id"],absent=True)
    if found is not None:return found
    # Some API surfaces only return published releases by tag. Look for an
    # existing authorized draft via bounded authenticated list (never update it).
    for page in range(1,21):
        rows=api("GET","/releases?per_page=100&page="+str(page))
        require(isinstance(rows,list))
        matches=[x for x in rows if x.get("tag_name")==r["release_id"]]
        require(len(matches)<=1)
        if matches:return matches[0]
        if len(rows)<100:return None
    raise Refused()
def release_metadata(r,draft):
    release=find_release(r)
    if release is None:return None
    require(release["tag_name"]==r["release_id"] and release["draft"] is draft and release["prerelease"] is False and len(release["assets"])==2)
    a={x["name"]:x for x in release["assets"]}
    require(set(a)=={ASSET,"update-envelope.json"} and a[ASSET]["size"]==r["artifact_bytes"] and all(x["state"]=="uploaded" for x in a.values()))
    return release
def public_download(r,name,size,hash_,path):
    # Fixed initial URL, TLS, no credentials and at most one exact GitHub asset
    # host redirect. Never print a signed CDN query or accept another origin.
    host="github.com"
    route="/"+REPO+"/releases/download/"+r["release_id"]+"/"+name
    for attempt in range(2):
        conn=http.client.HTTPSConnection(host,timeout=45)
        try:
            conn.request("GET",route,headers={"User-Agent":"DriveCloud-release-control","Accept":"application/octet-stream"})
            response=conn.getresponse()
            if response.status in (301,302,303,307,308):
                require(attempt==0)
                loc=response.getheader("Location");require(bool(loc))
                u=urllib.parse.urlsplit(loc)
                require(u.scheme=="https" and u.hostname=="release-assets.githubusercontent.com" and u.port in (None,443) and u.username is None and u.password is None and not u.fragment and re.fullmatch(r"/github-production-release-asset(?:-[0-9a-f]{6})?/1268922709/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}",u.path) is not None)
                host=u.hostname;route=u.path+("?" + u.query if u.query else "")
                continue
            require(response.status==200)
            length=response.getheader("Content-Length")
            require(length is None or (length.isdecimal() and int(length)==size))
            n=0;h=hashlib.sha256()
            with path.open("xb") as f:
                while True:
                    buf=response.read(min(1024*1024,size-n+1))
                    if not buf:break
                    n+=len(buf);require(n<=size);h.update(buf);f.write(buf)
            require(n==size and h.hexdigest()==hash_);return
        finally:conn.close()
    raise Refused()
def public_readback(r,envelope,d):
    read=d/"public-readback";read.mkdir(mode=0o700)
    for name,size,hash_ in [(ASSET,r["artifact_bytes"],r["artifact_sha256"]),("update-envelope.json",len(envelope),r["envelope_sha256"])]:
        public_download(r,name,size,hash_,read/name)
def publish(r,asset,envelope_path):
    approval_guard(r,"publish")
    envelope=envelope_path.read_bytes()
    require(len(envelope)<=96*1024 and sha(envelope)==r["envelope_sha256"] and file_sha(asset,r["artifact_bytes"])==r["artifact_sha256"])
    old,old_sha=feed_tip(r["previous_envelope_sha256"],also_allow=r["envelope_sha256"])
    tag=release_ready(r)
    if tag is None:
        require(old_sha!=r["envelope_sha256"])
        api("POST","/git/refs",{"ref":"refs/tags/"+r["release_id"],"sha":r["commit"]})
    require(ref("tags/"+r["release_id"])==r["commit"])
    # Only create a fresh draft. An interrupted existing draft needs human
    # review; don't edit, delete, overwrite, or re-upload anything automatically.
    present=find_release(r)
    with tempfile.TemporaryDirectory(prefix="drivecloud-publish-") as tmp:
        d=pathlib.Path(tmp);p=d/"update-envelope.json";p.write_bytes(envelope)
        if present is None:
            checked_run(["gh","release","create",r["release_id"],str(asset),str(p),"--repo",REPO,"--draft","--verify-tag","--title",r["release_id"],"--notes","Signed DriveCloud V2 stable release; see update-envelope.json."])
            draft=release_metadata(r,True);require(draft is not None)
            dl=d/"draft-readback";dl.mkdir(mode=0o700)
            checked_run(["gh","release","download",r["release_id"],"--repo",REPO,"--pattern",ASSET,"--pattern","update-envelope.json","--dir",str(dl)])
            require(file_sha(dl/ASSET,r["artifact_bytes"])==r["artifact_sha256"] and file_sha(dl/"update-envelope.json",len(envelope))==r["envelope_sha256"])
            approval_guard(r,"publish");require(release_ready(r)==r["commit"])
            feed_tip(r["previous_envelope_sha256"])
            checked_run(["gh","release","edit",r["release_id"],"--repo",REPO,"--draft=false","--latest=false"])
        else:
            require(present["draft"] is False) # Existing draft: stop.
        rel=release_metadata(r,False)
        if rel is not None and rel.get("immutable") is not True:
            print("PARTIAL PUBLIC RELEASE "+r["release_id"]+": not immutable; stable feed unchanged. STOP; no automated overwrite, delete, or re-sign.",file=sys.stderr)
            raise Refused()
        require(rel is not None and rel.get("immutable") is True and ref("tags/"+r["release_id"])==r["commit"])
        public_readback(r,envelope,d)
    # Feed last: the exact immutable public Release assets already read back
    # and the protected control ref still current. No force, no ref replacement,
    # no bypass. Retry only identical release/envelope if already visible.
    approval_guard(r,"publish");tip,seen=feed_tip(r["previous_envelope_sha256"],also_allow=r["envelope_sha256"])
    if seen==r["envelope_sha256"]:
        print(json.dumps({"release_id":r["release_id"],"feed_tip":tip,"envelope_sha256":seen,"idempotent":True}));return
    require(tip==old and seen==old_sha)
    blob=api("POST","/git/blobs",{"content":base64.b64encode(envelope).decode(),"encoding":"base64"})["sha"]
    require(is_hex(blob,40))
    tree=api("POST","/git/trees",{"tree":[{"path":"update-envelope.json","mode":"100644","type":"blob","sha":blob}]})["sha"]
    require(is_hex(tree,40))
    commit=api("POST","/git/commits",{"message":"Advance verified DriveCloud V2 stable feed: "+r["release_id"],"tree":tree,"parents":[] if tip is None else [tip]})["sha"]
    require(is_hex(commit,40))
    approval_guard(r,"publish");latest,latest_sha=feed_tip(r["previous_envelope_sha256"])
    require(latest==old and latest_sha==old_sha)
    # API can be denied by protected-ref rules. Do NOT loosen rules or retry
    # with a broad token; owner can inspect this exact commit and approve a
    # protected PR/out-of-band feed update. A branch cannot be recreated.
    print(json.dumps({"prepared_feed_commit":commit,"previous_feed_tip":tip,"envelope_sha256":r["envelope_sha256"]}),flush=True)
    if tip is None:api("POST","/git/refs",{"ref":FEED,"sha":commit})
    else:api("PATCH","/git/refs/heads/drivecloud-v2-stable",{"sha":commit,"force":False})
    new_tip,new_sha=feed_tip(r["envelope_sha256"]);require(new_tip==commit and new_sha==r["envelope_sha256"])
    print(json.dumps({"release_id":r["release_id"],"feed_tip":new_tip,"envelope_sha256":new_sha}))
def main():
    require(len(sys.argv)>=3)
    mode=sys.argv[1];r=select(pathlib.Path(sys.argv[2]));current_control()
    actual=os.environ.get("GITHUB_WORKFLOW_REF")
    dispatch_ref=REPO+"/.github/workflows/drivecloud-v2-dispatch.yml@"+CONTROL
    sign_ref=REPO+"/.github/workflows/drivecloud-v2-sign.yml@"+CONTROL
    publish_ref=REPO+"/.github/workflows/drivecloud-v2-publish.yml@"+CONTROL
    if mode in ("fetch-sign","fetch-publish") and len(sys.argv)==4:
        require(actual in (dispatch_ref,sign_ref if mode=="fetch-sign" else publish_ref))
        allowed=r["envelope_sha256"] if mode=="fetch-publish" else None
        if mode=="fetch-sign":require(ref("tags/"+r["release_id"]) is None and find_release(r) is None)
        feed_tip(r["previous_envelope_sha256"],also_allow=allowed)
        materialize(r,pathlib.Path(sys.argv[3]))
    elif mode=="check-sign" and len(sys.argv)==3:
        require(actual==sign_ref)
        proof=approval_guard(r,"sign")
        require(ref("tags/"+r["release_id"]) is None and find_release(r) is None)
        feed_tip(r["previous_envelope_sha256"])
        print(json.dumps(proof,separators=(",",":")))
    elif mode=="dispatch" and len(sys.argv)==5:
        require(actual==dispatch_ref)
        dispatch(r,sys.argv[3],sys.argv[4])
    elif mode=="publish" and len(sys.argv)==5:
        require(actual==publish_ref and is_hex(r["envelope_sha256"],64))
        publish(r,pathlib.Path(sys.argv[3]),pathlib.Path(sys.argv[4]))
    else:raise Refused()
if __name__=="__main__":
    try:main()
    except Exception:
        print("DriveCloud release network gate refused; inspect exact protected control/ref/receipt state before retry.",file=sys.stderr)
        sys.exit(1)
