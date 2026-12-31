"""Control-ref-only verifier for the automatic unsigned candidate path.

This module only reads a GitHub run, an immutable master commit's blobs, and
the protected local allowlist. It never executes candidate code. Caller SHA
is the product source commit; candidate_control_commit is the pinned callee
commit. The existing native acceptance, manifest, approval and asset gates
are still required. No candidate can authorize itself.
"""
import base64, hashlib, json, pathlib, re

REPO = "anonyloveme/drivecloudv2"
CALLER = ".github/workflows/drivecloud-v2-auto-candidate.yml"
CALLEE = ".github/workflows/drivecloud-v2-auto-build.yml"
MARKER = "release-request.json"
HERE = pathlib.Path(__file__).resolve().parent

def verify_auto_candidate(run, r, *, api, require, is_hex, control_dir=HERE):
    # Compare with a protected, independently reviewed *literal* SHA. Do not
    # accept a pin chosen by candidate code, run metadata, master, or a URL.
    pin = (control_dir / "auto_candidate_pin").read_text(encoding="ascii")
    require(re.fullmatch(r"[0-9a-f]{40}\n", pin) is not None)
    pin = pin[:-1]
    require(is_hex(pin, 40) and pin == r["candidate_control_commit"])

    require(run["event"] == "push" and run["run_attempt"] == 1)
    require(run["head_branch"] == "master" and run["head_sha"] == r["commit"])
    require(run["head_commit"]["id"] == r["commit"])
    require(run["path"] in (CALLER, CALLER + "@master", CALLER + "@refs/heads/master"))
    references = run["referenced_workflows"]
    require(type(references) is list and len(references) == 1)
    ref = references[0]
    require(ref["path"] == REPO + "/" + CALLEE + "@" + pin and ref["sha"] == pin)
    require(ref.get("ref") in (None, pin))

    # The same exact reviewed caller must have been committed at this source.
    # No extra jobs, alternate callee, additional token/secret, or modified
    # trigger logic. The protected template binds the independently set pin.
    template = (control_dir / "auto_candidate_caller.yml.in").read_bytes()
    require(template.count(b"REVIEWED_CONTROL_COMMIT") == 1)
    expected = template.replace(b"REVIEWED_CONTROL_COMMIT", pin.encode("ascii"))
    require(read_regular_blob(api, require, is_hex, r["commit"], CALLER, 4096) == expected)

    raw = read_regular_blob(api, require, is_hex, r["commit"], MARKER, 512)
    def distinct_pairs(rows):
        obj = {}
        for k, v in rows:
            require(k not in obj)
            obj[k] = v
        return obj
    obj = json.loads(raw.decode("ascii"), object_pairs_hook=distinct_pairs)
    require(type(obj) is dict and set(obj) == {"version", "legacy_inventory_sha256"})
    require(obj["version"] == r["version"] and obj["legacy_inventory_sha256"] == r["legacy_inventory_sha256"])
    require(re.fullmatch(r"2\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})", obj["version"]) is not None)
    require(tuple(map(int, obj["version"].split("."))) > (2, 0, 8))
    require(is_hex(obj["legacy_inventory_sha256"], 64))
    return r["commit"] # exact artifact workflow_run.head_sha below

def read_regular_blob(api, require, is_hex, commit, path, limit):
    # Traverse exact non-truncated Git trees to prohibit symlink/submodule
    # content resolution by the higher-level Contents endpoint.
    require(is_hex(commit, 40) and path in (CALLER, MARKER))
    obj = api("GET", "/git/commits/" + commit)
    require(obj["sha"] == commit)
    oid = obj["tree"]["sha"]
    parts = path.split("/")
    for i, part in enumerate(parts):
        require(is_hex(oid, 40))
        tree = api("GET", "/git/trees/" + oid)
        require(tree["sha"] == oid and tree["truncated"] is False)
        entries = [row for row in tree["tree"] if row["path"] == part]
        require(len(entries) == 1)
        item = entries[0]
        last = i == len(parts)-1
        require((item["type"], item["mode"]) == (("blob","100644") if last else ("tree","040000")))
        oid = item["sha"]
    require(is_hex(oid, 40))
    blob = api("GET", "/git/blobs/" + oid)
    require(blob["sha"] == oid and blob["encoding"] == "base64")
    require(type(blob["size"]) is int and 0 < blob["size"] <= limit)
    raw = base64.b64decode("".join(blob["content"].splitlines()), validate=True)
    require(len(raw) == blob["size"] and hashlib.sha1(b"blob "+str(len(raw)).encode()+b"\0"+raw).hexdigest() == oid)
    return raw
