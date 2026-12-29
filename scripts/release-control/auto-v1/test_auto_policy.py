import copy
import hashlib
import unittest
import auto_policy as p

class TestPolicy(unittest.TestCase):
    def setup_data(self):
        engine = "1" * 40
        candidate = {
            "candidate_run_id": 41, "candidate_artifact_id": 42,
            "candidate_control_commit": engine, "commit": "2" * 40,
            "artifact_sha256": "3" * 64, "artifact_bytes": 500,
            "manifest_sha256": "6"*64, "version":"2.0.8", "sequence":8,
            "legacy_inventory_sha256": "4" * 64,
            "previous_envelope_sha256": "5" * 64,
        }
        run = {
            "id": 43, "workflow_id": 44, "event": "workflow_dispatch",
            "run_attempt": 1, "status": "completed", "conclusion": "success",
            "head_sha": engine, "head_branch": p.ENGINE.removeprefix("refs/heads/"),
            "repository": {"full_name": p.REPO}, "head_repository": {"full_name": p.REPO},
            "path": ".github/workflows/drivecloud-auto-qa-v1.yml"
        }
        evidence = {
            "format": 1, "repository": p.REPO, "engine_sha": engine,
            "candidate_run_id": 41, "candidate_artifact_id": 42,
            "runtime_commit": candidate["commit"], "artifact_sha256": candidate["artifact_sha256"],
            "artifact_bytes": candidate["artifact_bytes"],
            "manifest_sha256": candidate["manifest_sha256"],
            "version":candidate["version"], "sequence":candidate["sequence"], "compatibility_floor_tested":2,
            "legacy_inventory_sha256": candidate["legacy_inventory_sha256"],
            "qa_run_id": 43, "previous_envelope_sha256": candidate["previous_envelope_sha256"],
            "checks": {k: "PASS" for k in p.REQUIRED_QA},
        }
        raw = p.canonical(evidence)
        candidate["review_receipt_sha256"] = p.sha(raw)
        return engine, candidate, run, evidence, raw
    def verify(self, mut=None, attest=True):
        engine,candidate,run,evidence,raw = self.setup_data()
        if mut:
            mut(engine,candidate,run,evidence)
            raw = p.canonical(evidence)
            candidate["review_receipt_sha256"] = p.sha(raw)
        return p.verified_evidence(raw,candidate=candidate,engine_sha=engine,qa_run=run,
                                   qa_workflow_id=44,compatibility_floor=2,attestation_check=lambda *_: attest)
    def test_good(self):
        self.verify()
    def test_attestation_absent(self):
        with self.assertRaises(p.Refused): self.verify(attest=False)
    def test_third_party_or_wrong_commit_fail(self):
        for mut in (
            lambda e,c,r,x: x.update(runtime_commit="9"*40),
            lambda e,c,r,x: x.update(artifact_sha256="9"*64),
            lambda e,c,r,x: x.update(manifest_sha256="9"*64),
            lambda e,c,r,x: x.update(compatibility_floor_tested=7),
            lambda e,c,r,x: x.update(version="2.0.99"),
            lambda e,c,r,x: x.update(candidate_artifact_id=99),
            lambda e,c,r,x: r.update(head_branch="master"),
            lambda e,c,r,x: r.update(head_sha="9"*40),
            lambda e,c,r,x: r.update(run_attempt=2),
            lambda e,c,r,x: r.update(conclusion="failure"),
            lambda e,c,r,x: r.update(workflow_id=99),
            lambda e,c,r,x: r.update(repository={"full_name":"third-party/other"}),
            lambda e,c,r,x: x["checks"].update(native_isolated_runtime="SKIPPED"),
            lambda e,c,r,x: x.update(previous_envelope_sha256="9"*64),
        ):
            with self.subTest(mut=mut), self.assertRaises(p.Refused): self.verify(mut)
    def test_ruleset_no_bypass_and_exact(self):
        rule={"id":101,"enforcement":"active","bypass_actors":[],
              "conditions":{"ref_name":{"exclude":[],"include":[p.ENGINE]}},
              "rules":[{"type":x} for x in ("update","deletion","non_fast_forward")]}
        p.exact_ruleset(rule,101,p.ENGINE,{"update","deletion","non_fast_forward"})
        for key,val in [("enforcement","disabled"),("bypass_actors",[{"actor_id":5}]),
                        ("rules",[{"type":"deletion"},{"type":"non_fast_forward"}])]:
            changed=copy.deepcopy(rule); changed[key]=val
            with self.assertRaises(p.Refused): p.exact_ruleset(changed,101,p.ENGINE,{"update","deletion","non_fast_forward"})
    def test_environment_rejects_other_refs_or_bypass(self):
        env={"id":32286412661,"name":p.SIGN_ENV,"can_admins_bypass":False,"protection_rules":[],
             "deployment_branch_policy":{"protected_branches":False,"custom_branch_policies":True}}
        policy={"total_count":1,"branch_policies":[{"name":p.ENGINE.removeprefix("refs/heads/"),"type":"branch"}]}
        p.exact_environment(env,policy,p.SIGN_ENV,32286412661)
        for mutate in (
          lambda e,b:e.update(can_admins_bypass=True),
          lambda e,b:b["branch_policies"][0].update(name="*"),
          lambda e,b:b["branch_policies"][0].update(type="tag"),
          lambda e,b:e.update(id=7)):
            e,b=copy.deepcopy(env),copy.deepcopy(policy); mutate(e,b)
            with self.assertRaises(p.Refused):p.exact_environment(e,b,p.SIGN_ENV,32286412661)
    def test_immutable_setting(self):
        p.immutable_setting({"enabled":True,"enforced_by_owner":False})
        for bad in ({},{"enabled":False},{"enabled":"true"},None):
            with self.assertRaises(p.Refused):p.immutable_setting(bad)
    def test_ledger_append_only(self):
        old={"reservations/approved-0000000000000001.json":"a"*40,
             "receipts/approved-0000000000000001.json":"b"*40}
        p.check_anchor(old,1)
        reserved={**old,"reservations/approved-0000000000000002.json":"c"*40,
                  "evidence/approved-0000000000000002.json":"d"*40}
        p.ledger_transition(old,reserved,2,"reserve")
        signed={**reserved,"receipts/approved-0000000000000002.json":"e"*40}
        p.ledger_transition(reserved,signed,2,"receipt")
        for bad in (
          {**reserved,"reservations/approved-0000000000000001.json":"f"*40},
          {**reserved,"evil.py":"f"*40},
          {**reserved,"receipts/approved-0000000000000002.json":"f"*40}):
            with self.assertRaises(p.Refused):p.ledger_transition(old,bad,2,"reserve")
        with self.assertRaises(p.Refused):p.ledger_transition(old,reserved,3,"reserve")
    def test_replay_sequence_floor(self):
        prev={"sequence":7,"version":"2.0.7"}
        c={"sequence":8,"version":"2.0.8","commit":"1"*40,"artifact_sha256":"2"*64,
           "previous_envelope_sha256":p.sha(b"old"),"release_id":"drivecloud-v2-8-2.0.8"}
        p.check_next(c,prev,b"old")
        for bad in ({**c,"sequence":7},{**c,"previous_envelope_sha256":"f"*64},
                    {**c,"version":"2.0.7"},{**c,"release_id":"wrong"}):
            with self.assertRaises(p.Refused):p.check_next(bad,prev,b"old")
    def test_cas(self):
        a=dict(fixed_tip="1"*40,current_tip="1"*40,
               expected_previous_digest="2"*64,current_digest="2"*64,
               immutable_public_readback=True,new_digest="3"*64)
        self.assertTrue(p.authorize_stable_advance(**a))
        for bad in ({"current_tip":"4"*40},{"current_digest":"5"*64},
                    {"immutable_public_readback":False},{"new_digest":"2"*64}):
            with self.assertRaises(p.Refused):p.authorize_stable_advance(**(a|bad))
    def test_strict_duplicate(self):
        with self.assertRaises(p.Refused):p.strict_json(b'{"a":1,"a":1}')

if __name__ == "__main__":
    unittest.main()
