"""Read-only policy primitives for a frozen, unattended DriveCloud release engine.

Prototype only. No signing key, production environment secret, GitHub writes,
shell execution, or production runtime access. Engine integration must call
all relevant guards before key exposure and every publication mutation.
"""
import hashlib
import json
import re

REPO = "anonyloveme/drivecloudv2"
ENGINE = "refs/heads/drivecloud-release-engine-v1"
LEDGER = "refs/heads/drivecloud-release-ledger-v1"
STABLE = "refs/heads/drivecloud-v2-stable"
KEY_FP = "353f8c8b3cc6f3b5a3ca004df5c3437d7f7ece2dbb84ab26ef521eace61db0b1"
SIGN_ENV = "drivecloud-stable-signing"
PUBLISH_ENV = "drivecloud-stable-publish"
PRODUCTION_ENVS = {SIGN_ENV: 32286412661, PUBLISH_ENV: 32286504910}
REQUIRED_REHEARSAL_ENV = "drivecloud-auto-rehearsal-v1"
SHA40 = re.compile(r"[0-9a-f]{40}\Z")
SHA64 = re.compile(r"[0-9a-f]{64}\Z")
VERSION = re.compile(r"2\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\Z")
PATH = re.compile(r"(reservations|receipts|evidence)/approved-([0-9]{16})\.json\Z")
LIMIT = 10000
REQUIRED_QA = (
    "exact_static_arm64",
    "legacy_inventory",
    "native_isolated_runtime",
    "synthetic_data_roundtrip",
    "compatibility_and_privilege",
    "source_diff_policy",
)

class Refused(ValueError):
    pass

def need(ok):
    if not ok:
        raise Refused("DriveCloud automatic release control refused")

def sha(raw):
    return hashlib.sha256(raw).hexdigest()

def hex_ok(value, pattern):
    return isinstance(value, str) and bool(pattern.fullmatch(value)) and set(value) != {"0"}

def positive(n):
    return type(n) is int and 0 < n < 1 << 53

def strict_json(raw):
    need(type(raw) is bytes and 0 < len(raw) <= 96 * 1024)
    def no_duplicates(rows):
        obj = {}
        for k, v in rows:
            need(k not in obj)
            obj[k] = v
        return obj
    result = json.loads(raw, object_pairs_hook=no_duplicates,
                        parse_constant=lambda _: need(False))
    need(type(result) is dict)
    need(raw == canonical(result))
    return result

def canonical(value):
    # Independent evidence format; Go manifest/proposal still use their existing
    # strict field ordering. No alternative serializer for production envelopes.
    return json.dumps(value, sort_keys=True, separators=(",", ":"),
                      ensure_ascii=True, allow_nan=False).encode("ascii")

def exact_ruleset(rule, rule_id, ref, types):
    need(positive(rule_id) and rule.get("id") == rule_id)
    need(rule.get("enforcement") == "active")
    need(rule.get("bypass_actors") == [])
    need(rule.get("conditions") == {"ref_name": {"exclude": [], "include": [ref]}})
    rules = rule.get("rules")
    need(type(rules) is list and len(rules) == len(types))
    need(all(set(r) == {"type"} for r in rules))
    need({r["type"] for r in rules} == set(types))

def exact_environment(env, branch_policy, name, env_id, *, rehearsal=False):
    need(env.get("id") == env_id and positive(env_id) and env.get("name") == name)
    if rehearsal:
        need(name == REQUIRED_REHEARSAL_ENV)
    else:
        need(PRODUCTION_ENVS.get(name) == env_id)
    need(env.get("can_admins_bypass") is False)
    # A disabled reviewer gate is legal ONLY *after* migration approval and
    # successful no-key rehearsal; environment update is not in this module.
    need(env.get("protection_rules") == [])
    need(env.get("deployment_branch_policy") ==
         {"protected_branches": False, "custom_branch_policies": True})
    need(branch_policy.get("total_count") == 1)
    entries = branch_policy.get("branch_policies")
    need(type(entries) is list and len(entries) == 1)
    need(entries[0].get("name") == ENGINE.removeprefix("refs/heads/"))
    need(entries[0].get("type") == "branch")

def immutable_setting(setting):
    # Official API 200 with enabled:true; 404/403/malformed response fails closed.
    need(type(setting) is dict and setting.get("enabled") is True)

def verify_engine_context(api, env, engine_sha, engine_rule_id, workflow_file):
    # Call from fresh trusted runner; api is authenticated GitHub GET only.
    need(hex_ok(engine_sha, SHA40))
    need(env.get("GITHUB_REPOSITORY") == REPO and env.get("GITHUB_ACTIONS") == "true")
    need(env.get("GITHUB_REF") == ENGINE and env.get("GITHUB_SHA") == engine_sha)
    need(env.get("GITHUB_WORKFLOW_SHA") == engine_sha)
    need(env.get("GITHUB_WORKFLOW_REF") == REPO + "/.github/workflows/" + workflow_file + "@" + ENGINE)
    need(env.get("GITHUB_EVENT_NAME") == "workflow_dispatch" and env.get("GITHUB_RUN_ATTEMPT") == "1")
    ref = api("/git/ref/heads/" + ENGINE.removeprefix("refs/heads/"))
    need(ref.get("ref") == ENGINE and ref.get("object", {}).get("type") == "commit"
         and ref.get("object", {}).get("sha") == engine_sha)
    exact_ruleset(api("/rulesets/" + str(engine_rule_id)), engine_rule_id, ENGINE,
                  {"update", "deletion", "non_fast_forward"})
    # Existing independent guards must remain active (never loosen them).
    exact_ruleset(api("/rulesets/30619818"), 30619818,
                  "refs/heads/drivecloud-release-control",
                  {"update", "deletion", "non_fast_forward"})
    exact_ruleset(api("/rulesets/30686750"), 30686750, "refs/heads/master",
                  {"deletion", "non_fast_forward"})
    exact_ruleset(api("/rulesets/30686802"), 30686802, STABLE,
                  {"deletion", "non_fast_forward"})
    exact_ruleset(api("/rulesets/30686916"), 30686916, "refs/tags/drivecloud-v2-*",
                  {"deletion", "update"})

def verify_run(run, run_id, workflow_id, workflow_file, engine_sha):
    need(positive(run_id) and positive(workflow_id))
    need(run.get("id") == run_id and run.get("workflow_id") == workflow_id)
    need(run.get("event") == "workflow_dispatch" and run.get("run_attempt") == 1)
    need(run.get("status") == "completed" and run.get("conclusion") == "success")
    need(run.get("head_sha") == engine_sha and run.get("head_branch") == ENGINE.removeprefix("refs/heads/"))
    need(run.get("repository", {}).get("full_name") == REPO)
    need(run.get("head_repository", {}).get("full_name") == REPO)
    expected_path = ".github/workflows/" + workflow_file
    need(run.get("path") in (expected_path, expected_path + "@" + ENGINE))

def verified_evidence(raw, *, candidate, engine_sha, qa_run, qa_workflow_id,
                      compatibility_floor, attestation_check):
    """Verify a canonical receipt only after a trusted QA job completed.
    attestation_check must independently verify Sigstore claim for exact receipt
    digest, repo, signer workflow, engine source digest/ref, hosted runner.
    It must not look at any caller-supplied 'verified' flag.
    """
    evidence = strict_json(raw)
    expected = {
        "format": 1, "repository": REPO, "engine_sha": engine_sha,
        "candidate_run_id": candidate["candidate_run_id"],
        "candidate_artifact_id": candidate["candidate_artifact_id"],
        "runtime_commit": candidate["commit"],
        "artifact_sha256": candidate["artifact_sha256"],
        "manifest_sha256": candidate["manifest_sha256"],
        "version": candidate["version"], "sequence": candidate["sequence"],
        "compatibility_floor_tested": compatibility_floor,
        "artifact_bytes": candidate["artifact_bytes"],
        "legacy_inventory_sha256": candidate["legacy_inventory_sha256"],
        "qa_run_id": qa_run["id"], "previous_envelope_sha256": candidate["previous_envelope_sha256"],
        "checks": {name: "PASS" for name in REQUIRED_QA},
    }
    need(evidence == expected)
    for k in ("engine_sha", "runtime_commit"):
        need(hex_ok(evidence[k], SHA40))
    for k in ("artifact_sha256", "manifest_sha256", "legacy_inventory_sha256", "previous_envelope_sha256"):
        need(hex_ok(evidence[k], SHA64))
    for k in ("candidate_run_id", "candidate_artifact_id", "qa_run_id", "artifact_bytes", "sequence", "compatibility_floor_tested"):
        need(positive(evidence[k]))
    need(evidence["artifact_bytes"] <= 256 << 20 and VERSION.fullmatch(evidence["version"]) is not None)
    need(evidence["compatibility_floor_tested"] <= evidence["sequence"])
    need(candidate["candidate_control_commit"] == engine_sha)
    need(evidence["candidate_run_id"] != evidence["qa_run_id"])
    need(sha(raw) == candidate["review_receipt_sha256"])
    verify_run(qa_run, evidence["qa_run_id"], qa_workflow_id,
               "drivecloud-auto-qa-v1.yml", engine_sha)
    need(attestation_check(raw, engine_sha, "drivecloud-auto-qa-v1.yml") is True)
    return evidence

def tree_shape(tree):
    # tree maps a regular non-executable blob path (relative to the dedicated
    # data-only branch root) to Git blob SHA. A network client must reject
    # truncated trees, symlinks, executable modes and unknown git object types.
    need(type(tree) is dict and 1 <= len(tree) <= LIMIT)
    bucket = {k: [] for k in ("reservations", "receipts", "evidence")}
    for path, digest in tree.items():
        match = PATH.fullmatch(path)
        need(match is not None and hex_ok(digest, SHA40))
        n = int(match[2])
        need(positive(n))
        bucket[match[1]].append(n)
    for kind in bucket:
        bucket[kind].sort()
    return bucket

def check_anchor(tree, predecessor_sequence):
    # Old historical receipts carry prior human approvals; new automated
    # evidence starts only after exact migration anchor. No retroactive claims.
    need(positive(predecessor_sequence) and predecessor_sequence <= LIMIT // 3)
    parts = tree_shape(tree)
    need(parts["reservations"] == list(range(1, predecessor_sequence + 1)))
    need(parts["receipts"] == parts["reservations"] and parts["evidence"] == [])

def ledger_transition(old, new, sequence, phase):
    # A complete first-parent walk from pinned migration anchor invokes this
    # for EVERY commit; reject merges and changes/removals of any prior blob.
    need(positive(sequence) and phase in ("reserve", "receipt"))
    before, after = tree_shape(old), tree_shape(new)
    need(all(new.get(path) == digest for path, digest in old.items()))
    added = set(new) - set(old)
    fmt = "approved-%016d.json" % sequence
    if phase == "reserve":
        need(before["reservations"] == before["receipts"])
        need(len(before["receipts"]) + 1 == sequence)
        need(added == {"reservations/" + fmt, "evidence/" + fmt})
    else:
        need(len(before["reservations"]) == sequence and len(before["receipts"]) == sequence - 1)
        need(added == {"receipts/" + fmt})
    need(after["reservations"] == list(range(1, len(after["reservations"]) + 1)))
    need(after["receipts"] == list(range(1, len(after["receipts"]) + 1)))

def check_next(candidate, previous, previous_raw):
    need(hex_ok(candidate["previous_envelope_sha256"], SHA64))
    need(sha(previous_raw) == candidate["previous_envelope_sha256"])
    need(positive(previous["sequence"]) and candidate["sequence"] == previous["sequence"] + 1)
    need(VERSION.fullmatch(candidate["version"]) is not None and VERSION.fullmatch(previous["version"]) is not None)
    need(tuple(map(int, candidate["version"].split("."))) > tuple(map(int, previous["version"].split("."))))
    # Existing trusted Go inspector additionally verifies all signatures, fixed
    # product/repo/channel, raw ELF, manifest lifetime and unchanged schema.
    need(candidate["release_id"] == "drivecloud-v2-%d-%s" % (candidate["sequence"], candidate["version"]))
    need(hex_ok(candidate["commit"], SHA40) and hex_ok(candidate["artifact_sha256"], SHA64))

def check_immutable_previous_release(previous_release, previous_tag_sha, manifest, envelope_digest):
    need(previous_release.get("immutable") is True and previous_release.get("draft") is False)
    need(previous_release.get("prerelease") is False and previous_release.get("tag_name") == manifest["release_id"])
    need(previous_tag_sha == manifest["commit"])
    assets = previous_release.get("assets")
    need(type(assets) is list and len(assets) == 2)
    by_name = {a["name"]: a for a in assets}
    need(set(by_name) == {"drivecloud-v2-linux-arm64", "update-envelope.json"})
    need(by_name["update-envelope.json"]["digest"] == "sha256:" + envelope_digest)
    need(by_name["drivecloud-v2-linux-arm64"]["digest"] == "sha256:" + manifest["artifacts"][0]["sha256"])
    need(all(a["state"] == "uploaded" for a in assets))

def authorize_stable_advance(*, fixed_tip, current_tip, expected_previous_digest,
                             current_digest, immutable_public_readback, new_digest):
    need(hex_ok(fixed_tip, SHA40) and current_tip == fixed_tip)
    need(hex_ok(expected_previous_digest, SHA64) and current_digest == expected_previous_digest)
    need(immutable_public_readback is True)
    need(hex_ok(new_digest, SHA64) and new_digest != current_digest)
    # The caller must create a commit whose single parent is fixed_tip and
    # PATCH the ref with force:false. A concurrent advance fails non-fast-forward.
    return True
