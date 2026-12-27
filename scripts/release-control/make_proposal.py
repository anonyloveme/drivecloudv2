#!/usr/bin/env python3
"""Prepare public canonical reservation; no key, network, write except new file."""
import base64,hashlib,json,os,pathlib,re,sys
def need(ok):
    if not ok:raise ValueError("invalid")
def main():
    need(len(sys.argv)==10)
    manifest,run,artifact_id,control,legacy,review,prev,out,confirm=sys.argv[1:]
    need(confirm=="reserve-reviewed-candidate")
    need(run.isdecimal() and artifact_id.isdecimal() and 0<int(run)<(1<<53) and 0<int(artifact_id)<(1<<53))
    need(re.fullmatch("[0-9a-f]{40}",control))
    for v in (legacy,review):need(re.fullmatch("[0-9a-f]{64}",v) and set(v)!={"0"})
    need(prev=="genesis" or re.fullmatch("[0-9a-f]{64}",prev))
    p=pathlib.Path(manifest);need(p.is_file() and not p.is_symlink() and 0<p.stat().st_size<=48*1024)
    b=p.read_bytes();m=json.loads(b)
    need(m["repository"]=="anonyloveme/drivecloudv2" and m["product"]=="drivecloud-v2" and m["channel"]=="stable")
    n=m["sequence"];need(type(n) is int and 1<=n<(1<<53))
    need((n==1)==(prev=="genesis") and pathlib.Path(out).name=="approved-%016d.json"%n)
    proposal=dict(format=1,candidate_run_id=int(run),candidate_artifact_id=int(artifact_id),candidate_control_commit=control,legacy_inventory_sha256=legacy,review_receipt_sha256=review,prior_envelope_sha256="" if prev=="genesis" else prev,manifest_b64=base64.b64encode(b).decode())
    raw=json.dumps(proposal,separators=(",",":"),ensure_ascii=False).encode()
    fd=os.open(out,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
    with os.fdopen(fd,"wb") as f:f.write(raw);f.flush();os.fsync(f.fileno())
    print("reservation_sha256="+hashlib.sha256(raw).hexdigest())
    print("manifest_sha256="+hashlib.sha256(b).hexdigest())
if __name__=="__main__":
    try:main()
    except Exception:
        print("Reservation refused. Review exact inputs and never overwrite a reserved sequence.",file=sys.stderr);sys.exit(1)
