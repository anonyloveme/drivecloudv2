"""No production signing, publication, data, or persistent credential access.
Read-only GitHub API probe from hosted runner plus exact attestation verification.
Secrets must only exist in protected environments; never print API errors.
"""
import http.client
import json
import os
import pathlib
import subprocess
import sys
import tempfile
import base64
import auto_ledger as ledger
import auto_policy as p

def api_get(path, token, *, outside_repo=False):
    p.need(path.startswith("/") and "\r" not in path and "\n" not in path)
    p.need(type(token) is str and bool(token))
    fixed = path if outside_repo else "/repos/" + p.REPO + path
    conn = http.client.HTTPSConnection("api.github.com",timeout=25)
    try:
        conn.request("GET",fixed,headers={"Authorization":"Bearer "+token,
                     "Accept":"application/vnd.github+json",
                     "X-GitHub-Api-Version":"2026-03-10",
                     "User-Agent":"DriveCloud-auto-rehearsal-v1"})
        resp=conn.getresponse(); body=resp.read((2<<20)+1)
        p.need(resp.status==200 and len(body)<=2<<20)
        return json.loads(body)
    finally:
        conn.close()

def prior_manual_env(api, name, ident):
    env=api("/environments/"+name)
    p.need(env["id"]==ident and env["name"]==name and env.get("can_admins_bypass") is False)
    p.need(env["deployment_branch_policy"]=={"protected_branches":False,"custom_branch_policies":True})
    reviews=[r for r in env["protection_rules"] if r["type"]=="required_reviewers"]
    p.need(len(reviews)==1 and reviews[0]["prevent_self_review"] is True)
    reviewers=reviews[0]["reviewers"]
    p.need(len(reviewers)==1 and reviewers[0]["type"]=="User" and
           reviewers[0]["reviewer"]["id"]==183944220 and
           reviewers[0]["reviewer"]["login"]=="anonyloveme")
    b=api("/environments/"+name+"/deployment-branch-policies")
    p.need(b["total_count"]==1 and len(b["branch_policies"])==1)
    p.need(b["branch_policies"][0]["name"]=="drivecloud-release-control" and
           b["branch_policies"][0]["type"]=="branch")

def preflight():
    e=os.environ
    github=e.get("GH_TOKEN","")
    p.need(bool(github))
    a=lambda path:api_get(path,github)
    git_api=lambda method,path:api_get(path,github) if method=="GET" else p.need(False)
    p.verify_engine_context(a,e,e["ENGINE_SHA"],int(e["ENGINE_RULE_ID"]),
                            "drivecloud-auto-rehearsal-v1.yml")
    name=p.REQUIRED_REHEARSAL_ENV
    p.exact_environment(a("/environments/"+name),a("/environments/"+name+"/deployment-branch-policies"),
                        name,int(e["REHEARSAL_ENV_ID"]),rehearsal=True)
    for old,ident in p.PRODUCTION_ENVS.items():
        prior_manual_env(a,old,ident)
    # Check actual designated ledger branch/rules/anchor and every committed
    # blob in its data-only tree, not merely synthetic fixtures. The rehearsal
    # is always on a fully signed migration anchor; no pending sequence.
    rule_id=int(e["LEDGER_RULE_ID"])
    p.exact_ruleset(a("/rulesets/"+str(rule_id)),rule_id,p.LEDGER,{"deletion","non_fast_forward"})
    anchor=e["LEDGER_ANCHOR"]
    seq=int(e["ANCHOR_SEQUENCE"])
    p.need(ledger.ref_tip(git_api)==anchor)
    with tempfile.TemporaryDirectory(prefix="dc-auto-ledger-check-") as td:
        data=pathlib.Path(td)/"ledger"
        ledger.materialize(git_api,anchor,anchor,seq,data)
        slot="approved-%016d.json"%seq
        proposal_path=data/"reservations"/slot
        receipt_path=data/"receipts"/slot
        reservation=proposal_path.read_bytes()
        proposal=json.loads(reservation)
        receipt=receipt_path.read_bytes()
        expected_previous=proposal["prior_envelope_sha256"] or "genesis"
        public_b64=e["PUBLIC_B64"]
        p.need(p.sha(base64.b64decode(public_b64,validate=True))==p.KEY_FP==e["PUBLIC_FP"])
        # Existing audited Go validator verifies each old reservation/receipt,
        # contiguous previous signed envelopes, key, schema and exact bytes.
        # It does not run a candidate or read the production signing seed.
        helper=pathlib.Path(e["TRUSTED_GO_HELPER"])
        p.need(helper.is_file() and not helper.is_symlink())
        cp=subprocess.run([str(helper),"inspect-publish",str(data),p.sha(reservation),
                          expected_previous,public_b64,e["PUBLIC_FP"]],
                          stdin=subprocess.DEVNULL,stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL,timeout=30,check=True)
        selection=json.loads(cp.stdout)
        p.need(selection["sequence"]==seq and selection["envelope_sha256"]==p.sha(receipt))
        p.need(p.sha(receipt)==e["PREVIOUS_ENVELOPE_SHA"])
        envelope=json.loads(receipt)
        manifest=json.loads(base64.b64decode(envelope["manifest_b64"],validate=True))
        rel=a("/releases/tags/"+manifest["release_id"])
        tag=a("/git/ref/tags/"+manifest["release_id"])
        p.need(tag["ref"]=="refs/tags/"+manifest["release_id"] and tag["object"]["type"]=="commit")
        p.check_immutable_previous_release(rel,tag["object"]["sha"],manifest,p.sha(receipt))
        # Reuse audited read-only public/API feed + exact public previous
        # signed envelope readback. No updater application or publisher call.
        sys.path.insert(0,str(pathlib.Path(__file__).resolve().parent.parent))
        import github_gate
        _,seen=github_gate.feed_tip(p.sha(receipt))
        p.need(seen==p.sha(receipt))
        public=pathlib.Path(td)/"previous-envelope.json"
        github_gate.public_download(selection,"update-envelope.json",len(receipt),p.sha(receipt),public)
        p.need(public.read_bytes()==receipt)
    p.need(ledger.ref_tip(git_api)==anchor)
    print("PASS: actual frozen engine, unchanged manual gates, ledger history, signed immutable predecessor and public feed")

def admin_context():
    # Call preflight BEFORE the scoped App token is minted via workflow, and
    # repeat it immediately before the read-only setting check.
    preflight()
    e=os.environ
    github=e.get("GH_TOKEN","")
    admin=e.get("POLICY_READ_TOKEN","")
    p.need(admin and github and admin!=github)
    inventory=api_get("/installation/repositories",admin,outside_repo=True)
    p.need(inventory["total_count"]==1 and len(inventory["repositories"])==1 and
           inventory["repositories"][0]["full_name"]==p.REPO and
           inventory["repositories"][0]["id"]==1268922709)
    p.immutable_setting(api_get("/immutable-releases",admin))
    print("PASS: App token selected repo only and actual immutable setting")

def official_attestation(path, *, engine_sha, workflow, expect=True, source_ref=p.ENGINE):
    p.need(path.is_file() and not path.is_symlink())
    p.need(p.hex_ok(engine_sha,p.SHA40))
    args=["gh","attestation","verify",str(path),"--repo",p.REPO,
          "--signer-workflow",p.REPO+"/.github/workflows/"+workflow,
          "--signer-digest",engine_sha,"--source-digest",engine_sha,
          "--source-ref",source_ref,"--deny-self-hosted-runners"]
    result=subprocess.run(args,stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,
                          stderr=subprocess.DEVNULL,timeout=90,check=False)
    p.need((result.returncode==0) == expect)

def create_fixture(path):
    # This object cannot be parsed as a production acceptance receipt.
    # It proves GitHub can attest exact input bytes from this frozen ref.
    raw=p.canonical({"kind":"synthetic-no-product-release","engine_sha":os.environ["GITHUB_SHA"],
                     "run_id":int(os.environ["GITHUB_RUN_ID"]),"version":1})
    with path.open("xb") as f:f.write(raw)

def attest_rehearsal(path):
    e=os.environ
    raw=path.read_bytes()
    f=p.strict_json(raw)
    p.need(f=={"kind":"synthetic-no-product-release","engine_sha":e["ENGINE_SHA"],
              "run_id":int(e["GITHUB_RUN_ID"]),"version":1})
    wf="drivecloud-auto-rehearsal-v1.yml"
    expected=e["ENGINE_SHA"]
    official_attestation(path,engine_sha=expected,workflow=wf)
    # A successful official attestation check on the fixture MUST already have
    # succeeded before these negatives; network outage alone is not evidence.
    changed=path.with_name("changed.json")
    with changed.open("xb") as out:out.write(raw+b"\n")
    official_attestation(changed,engine_sha=expected,workflow=wf,expect=False)
    official_attestation(path,engine_sha=expected,workflow="drivecloud-auto-qa-v1.yml",expect=False)
    other=("1" if expected[0]!="1" else "2")*40
    official_attestation(path,engine_sha=other,workflow=wf,expect=False)
    official_attestation(path,engine_sha=expected,workflow=wf,expect=False,source_ref="refs/heads/master")
    official_attestation(path,engine_sha=expected,workflow=wf)
    print("PASS: real GitHub provenance, exact bytes; refused tampered bytes / workflow / engine SHA / ref")

if __name__=="__main__":
    try:
        if sys.argv[1:]==["preflight"]:preflight()
        elif sys.argv[1:]==["admin-context"]:admin_context()
        elif len(sys.argv)==3 and sys.argv[1]=="create":create_fixture(pathlib.Path(sys.argv[2]))
        elif len(sys.argv)==3 and sys.argv[1]=="attestation":attest_rehearsal(pathlib.Path(sys.argv[2]))
        else:p.need(False)
    except Exception:
        print("DriveCloud automatic release rehearsal refused",file=sys.stderr)
        raise SystemExit(1)
