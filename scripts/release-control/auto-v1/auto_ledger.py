"""Read-only ledger validation and tightly bounded append-only public receipts.

All input Git data is untrusted. Nothing here executes ledger files. Production
callers must independently verify the exact signed envelope and pinned
workflow/QA evidence before using append_receipt(). No per-release engine edits.
"""
import base64
import hashlib
import pathlib
import re
import auto_policy as p

MAX_COMMITS = 1024
MAX_BLOB = 96 * 1024
REPO = p.REPO

def blob_sha(raw):
    return hashlib.sha1(("blob %d\0" % len(raw)).encode("ascii")+raw).hexdigest()

def ref_tip(api, branch=p.LEDGER):
    p.need(branch in (p.LEDGER, p.ENGINE, p.STABLE))
    ref=api("GET","/git/ref/"+branch.removeprefix("refs/"))
    obj=ref.get("object",{})
    p.need(ref.get("ref")==branch and obj.get("type")=="commit" and p.hex_ok(obj.get("sha"),p.SHA40))
    return obj["sha"]

def commit(api, sha):
    p.need(p.hex_ok(sha,p.SHA40))
    obj=api("GET","/git/commits/"+sha)
    p.need(obj.get("sha")==sha and p.hex_ok(obj.get("tree",{}).get("sha"),p.SHA40))
    parents=obj.get("parents")
    p.need(type(parents) is list and all(p.hex_ok(x.get("sha"),p.SHA40) for x in parents))
    return obj

def tree(api, sha):
    p.need(p.hex_ok(sha,p.SHA40))
    obj=api("GET","/git/trees/"+sha+"?recursive=1")
    p.need(obj.get("sha")==sha and obj.get("truncated") is False)
    entries=obj.get("tree")
    p.need(type(entries) is list and 1<=len(entries)<=p.LIMIT+3)
    result={};dirs=set()
    for e in entries:
        path=e.get("path"); mode=e.get("mode"); typ=e.get("type")
        p.need(isinstance(path,str) and path not in result and path not in dirs)
        p.need(p.hex_ok(e.get("sha"),p.SHA40))
        if typ=="tree":
            p.need(mode=="040000" and path in ("reservations","receipts","evidence"))
            dirs.add(path)
        else:
            p.need(typ=="blob" and mode=="100644" and p.PATH.fullmatch(path) is not None)
            p.need(type(e.get("size")) is int and 0<e["size"]<=MAX_BLOB)
            result[path]=e["sha"]
    p.tree_shape(result)
    return result

def verify_history(api, anchor, tip, predecessor, *, require_current=True):
    p.need(p.hex_ok(anchor,p.SHA40) and p.hex_ok(tip,p.SHA40))
    if require_current:p.need(ref_tip(api)==tip)
    stack=[]; cur=tip; seen=set()
    while cur!=anchor:
        p.need(len(stack)<MAX_COMMITS and cur not in seen)
        seen.add(cur)
        c=commit(api,cur)
        # No merges, root replacement, or truncation to a pseudo-anchor.
        p.need(len(c["parents"])==1)
        stack.append(c)
        cur=c["parents"][0]["sha"]
    initial=commit(api,anchor)
    old=tree(api,initial["tree"]["sha"])
    p.check_anchor(old,predecessor)
    for c in reversed(stack):
        new=tree(api,c["tree"]["sha"])
        before=p.tree_shape(old)
        additions=set(new)-set(old)
        reservation=any(x.startswith("reservations/") for x in additions)
        seq=len(before["reservations"])+(1 if reservation else 0)
        p.ledger_transition(old,new,seq,"reserve" if reservation else "receipt")
        old=new
    if require_current:p.need(ref_tip(api)==tip)
    return old

def exact_blob(api, digest):
    p.need(p.hex_ok(digest,p.SHA40))
    response=api("GET","/git/blobs/"+digest)
    p.need(response.get("sha")==digest and response.get("encoding")=="base64")
    size=response.get("size");p.need(type(size) is int and 0<size<=MAX_BLOB)
    text=response.get("content");p.need(type(text) is str and len(text)<=MAX_BLOB*2)
    raw=base64.b64decode("".join(text.splitlines()),validate=True)
    p.need(len(raw)==size and blob_sha(raw)==digest)
    return raw

def materialize(api, anchor, tip, predecessor, dest):
    # Fresh directory only, exact bounded safe blob names. Never checkout an
    # arbitrary data branch into the code workspace or import from it.
    rows=verify_history(api,anchor,tip,predecessor)
    p.need(not dest.exists())
    dest.mkdir(mode=0o700)
    for kind in ("reservations","receipts","evidence"):
        (dest/kind).mkdir(mode=0o700)
    for path,sha in rows.items():
        raw=exact_blob(api,sha)
        fd=(dest/path).open("xb")
        with fd:fd.write(raw)
    p.need(ref_tip(api)==tip)
    return rows

def append_receipt(api, anchor, tip, predecessor, sequence, env_raw, *, verified_receipt):
    # verified_receipt callback MUST execute stock trusted Go verify-publish
    # against local overlay with exactly this receipt, never caller input bool.
    rows=verify_history(api,anchor,tip,predecessor)
    parts=p.tree_shape(rows)
    p.need(len(parts["reservations"])==sequence and len(parts["receipts"])==sequence-1)
    p.need(type(env_raw) is bytes and 0<len(env_raw)<=MAX_BLOB)
    p.need(verified_receipt(env_raw) is True)
    slot="receipts/approved-%016d.json"%sequence
    p.need(slot not in rows)
    digest=blob_sha(env_raw)
    # Recheck after independent verification and before any writes.
    p.need(ref_tip(api)==tip)
    oldc=commit(api,tip)
    b=api("POST","/git/blobs",{"encoding":"base64","content":base64.b64encode(env_raw).decode("ascii")})
    p.need(b.get("sha")==digest)
    t=api("POST","/git/trees",{"base_tree":oldc["tree"]["sha"],
          "tree":[{"path":slot,"mode":"100644","type":"blob","sha":digest}]})
    t_sha=t.get("sha");p.need(p.hex_ok(t_sha,p.SHA40))
    after=tree(api,t_sha)
    p.ledger_transition(rows,after,sequence,"receipt")
    p.need(after[slot]==digest)
    c=api("POST","/git/commits",{"message":"Append verified DriveCloud signed receipt %d"%sequence,
                               "parents":[tip],"tree":t_sha})
    new=c.get("sha");p.need(p.hex_ok(new,p.SHA40))
    actual=commit(api,new)
    p.need([x["sha"] for x in actual["parents"]]==[tip] and actual["tree"]["sha"]==t_sha)
    p.need(ref_tip(api)==tip)
    # No force, no fallback credential, no retry if GitHub may have accepted it.
    api("PATCH","/git/refs/"+p.LEDGER.removeprefix("refs/"),{"sha":new,"force":False})
    p.need(ref_tip(api)==new)
    p.need(verify_history(api,anchor,new,predecessor)==after)
    p.need(exact_blob(api,digest)==env_raw)
    return new
