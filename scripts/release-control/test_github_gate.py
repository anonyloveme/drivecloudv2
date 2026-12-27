import hashlib,json,os,pathlib,stat,tempfile,unittest,zipfile
from unittest.mock import patch
import github_gate as gate

class GateTests(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root=pathlib.Path(self.temp.name)
        self.payload=b"x"*128
        self.r={"artifact_bytes":len(self.payload),"artifact_sha256":gate.sha(self.payload)}
    def archive(self,rows):
        p=self.root/"file.zip"
        if p.exists():p.unlink()
        with zipfile.ZipFile(p,"w") as f:
            for name,content,mode in rows:
                i=zipfile.ZipInfo(name);i.create_system=3;i.external_attr=mode<<16;f.writestr(i,content)
        return p
    def test_extract_one_exact(self):
        p=self.archive([(gate.ASSET,self.payload,stat.S_IFREG|0o600)])
        out=self.root/"asset"
        gate.extract_exact(p,out,self.r)
        self.assertEqual(out.read_bytes(),self.payload)
        with self.assertRaises(Exception):gate.extract_exact(p,out,self.r)
    def test_archive_refusals(self):
        rows=[
          [("../"+gate.ASSET,self.payload,stat.S_IFREG)],
          [(gate.ASSET,self.payload,stat.S_IFLNK)],
          [(gate.ASSET,self.payload,stat.S_IFREG),("extra",b"x",stat.S_IFREG)],
          [(gate.ASSET,self.payload+b"!",stat.S_IFREG)],
          [(gate.ASSET,b"y"*128,stat.S_IFREG)],
        ]
        for i,row in enumerate(rows):
            with self.subTest(i=i):
                with self.assertRaises(Exception):gate.extract_exact(self.archive(row),self.root/str(i),self.r)
    def test_candidate_runtime_and_control_are_distinct(self):
        control="3"*40; commit="4"*40; master="5"*40; current="6"*40
        r=dict(self.r,candidate_run_id=42,candidate_artifact_id=43,candidate_control_commit=control,commit=commit)
        run={"id":42,"event":"workflow_dispatch","status":"completed","conclusion":"success","head_sha":control,"head_branch":"drivecloud-release-control","repository":{"full_name":gate.REPO},"head_repository":{"full_name":gate.REPO},"path":".github/workflows/drivecloud-v2-candidate.yml"}
        artifact={"id":43,"name":"drivecloud-v2-candidate-"+commit,"expired":False,"size_in_bytes":128,"workflow_run":{"id":42,"head_sha":control}}
        fixture=self.archive([(gate.ASSET,self.payload,stat.S_IFREG)])
        def copy_archive(args,output):
            self.assertTrue(args[-1].endswith("/43/zip"));output.write(fixture.read_bytes())
        with patch.dict(os.environ,{"GITHUB_SHA":current}),patch.object(gate,"api",side_effect=[run,artifact]),patch.object(gate,"ref",return_value=master),patch.object(gate,"ancestor") as a,patch.object(gate,"checked_run",side_effect=copy_archive):
            gate.materialize(r,self.root/"correct")
            self.assertEqual(self.root.joinpath("correct",gate.ASSET).read_bytes(),self.payload)
            self.assertEqual(a.call_args_list[0].args,(control,current))
            self.assertEqual(a.call_args_list[1].args,(commit,master))
        wrong=dict(run,head_sha=commit)
        with patch.object(gate,"api",return_value=wrong),patch.object(gate,"checked_run") as dl:
            with self.assertRaises(Exception):gate.materialize(r,self.root/"incorrect")
            dl.assert_not_called()
    def test_feed_exact_and_no_genesis_reset(self):
        env=b'{"synthetic_receipt":true}'
        expected=gate.sha(env);tip="1"*40
        obj={"tree":{"sha":"2"*40}}
        tree={"tree":[{"path":"update-envelope.json","mode":"100644","type":"blob"}],"truncated":False}
        import base64
        content={"encoding":"base64","type":"file","size":len(env),"content":base64.b64encode(env).decode()}
        with patch.object(gate,"ref",return_value=None),patch.object(gate,"raw_feed",return_value=None):
            self.assertEqual(gate.feed_tip("genesis"),(None,None))
            with self.assertRaises(Exception):gate.feed_tip(expected)
        with patch.object(gate,"ref",return_value=tip),patch.object(gate,"raw_feed",return_value=env),patch.object(gate,"api",side_effect=[obj,tree,content]):
            self.assertEqual(gate.feed_tip(expected),(tip,expected))
        with patch.object(gate,"ref",return_value=tip),patch.object(gate,"raw_feed",return_value=env+b"!"),patch.object(gate,"api",side_effect=[obj,tree,content]):
            with self.assertRaises(Exception):gate.feed_tip(expected)
        with patch.object(gate,"ref",return_value=tip),patch.object(gate,"raw_feed",return_value=env):
            with self.assertRaises(Exception):gate.feed_tip("genesis")
    def child(self,head):
        bot={"id":41898282,"login":"github-actions[bot]","type":"Bot"}
        return {"id":7,"event":"workflow_dispatch","head_sha":head,"head_branch":"drivecloud-release-control","run_attempt":1,"repository":{"full_name":gate.REPO},"head_repository":{"full_name":gate.REPO},"path":".github/workflows/drivecloud-v2-sign.yml","actor":bot,"triggering_actor":bot}
    def owner_environment(self):
        return {"id":9,"name":"drivecloud-stable-signing","can_admins_bypass":False,"deployment_branch_policy":{"protected_branches":False,"custom_branch_policies":True},"protection_rules":[{"type":"required_reviewers","prevent_self_review":True,"reviewers":[{"type":"User","reviewer":{"login":"anonyloveme","id":183944220}}]}]}
    def test_actual_approval_gate_mocked(self):
        head="4"*40;r=dict(self.r,proposal_sha256="8"*64)
        env=self.owner_environment();policies={"total_count":1,"branch_policies":[{"name":"drivecloud-release-control","type":"branch"}]}
        history=[{"state":"approved","comment":"APPROVE "+r["proposal_sha256"],"user":{"login":"anonyloveme","id":183944220,"type":"User"},"environments":[{"id":9,"name":"drivecloud-stable-signing"}]}]
        e={"GITHUB_WORKFLOW_REF":gate.REPO+"/.github/workflows/drivecloud-v2-sign.yml@"+gate.CONTROL,"GITHUB_RUN_ATTEMPT":"1","GITHUB_ACTOR":"github-actions[bot]","GITHUB_TRIGGERING_ACTOR":"github-actions[bot]","GITHUB_RUN_ID":"7","GITHUB_SHA":head,"GITHUB_ACTOR_ID":"41898282"}
        with patch.dict(os.environ,e),patch.object(gate,"current_control"),patch.object(gate,"api",side_effect=[self.child(head),env,policies,history]):
            self.assertEqual(gate.approval_guard(r,"sign")["reviewer"],"anonyloveme")
        invalid=[[],[dict(history[0],state="rejected")],[dict(history[0],comment="wrong")],[dict(history[0],user={"login":"other","id":1,"type":"User"})],[history[0],history[0]]]
        for h in invalid:
            with patch.dict(os.environ,e),patch.object(gate,"current_control"),patch.object(gate,"api",side_effect=[self.child(head),env,policies,h]):
                with self.assertRaises(Exception):gate.approval_guard(r,"sign")
        env["protection_rules"][0]["prevent_self_review"]=False
        with patch.dict(os.environ,e),patch.object(gate,"current_control"),patch.object(gate,"api",side_effect=[self.child(head),env]):
            with self.assertRaises(Exception):gate.approval_guard(r,"sign")
    def test_native_dispatch_exact_mock(self):
        head="4"*40;r=dict(self.r,release_id="drivecloud-v2-1-2.0.0",proposal_sha256="8"*64,previous_envelope_sha256="genesis",envelope_sha256="")
        e={"GITHUB_WORKFLOW_REF":gate.REPO+"/.github/workflows/drivecloud-v2-dispatch.yml@"+gate.CONTROL,"GITHUB_RUN_ATTEMPT":"1","GITHUB_SHA":head}
        with patch.dict(os.environ,e),patch.object(gate,"current_control"),patch.object(gate,"env_policy"),patch.object(gate,"ref",return_value=None),patch.object(gate,"find_release",return_value=None),patch.object(gate,"feed_tip"),patch.object(gate,"api",side_effect=[{"workflow_run_id":7},self.child(head)]) as a:
            gate.dispatch(r,"sign",r["artifact_sha256"])
            self.assertEqual(a.call_args_list[0].args,("POST","/actions/workflows/drivecloud-v2-sign.yml/dispatches",{"ref":"drivecloud-release-control","inputs":{"approved_proposal_sha256":r["proposal_sha256"],"previous_envelope_sha256":"genesis","expected_artifact_sha256":r["artifact_sha256"]}}))
            self.assertEqual(a.call_args_list[0].kwargs,{"version":"2026-03-10"})
        with patch.dict(os.environ,e),patch.object(gate,"api") as a:
            with self.assertRaises(Exception):gate.dispatch(r,"other",r["artifact_sha256"])
            with self.assertRaises(Exception):gate.dispatch(r,"sign","0"*64)
            a.assert_not_called()
        wrong=self.child(head);wrong["triggering_actor"]={"login":"anonyloveme","id":183944220,"type":"User"}
        with patch.dict(os.environ,e),patch.object(gate,"current_control"),patch.object(gate,"env_policy"),patch.object(gate,"ref",return_value=None),patch.object(gate,"find_release",return_value=None),patch.object(gate,"feed_tip"),patch.object(gate,"api",side_effect=[{"workflow_run_id":7},wrong]) as a:
            with self.assertRaises(Exception):gate.dispatch(r,"sign",r["artifact_sha256"])
            self.assertEqual(a.call_count,2) # one dispatch only, never re-dispatch
    def test_immutable_feed_last_and_failure(self):
        r=dict(self.r,release_id="drivecloud-v2-2-2.0.1",commit="2"*40,previous_envelope_sha256="a"*64,envelope_sha256=gate.sha(b"test"))
        asset=self.root/"asset";asset.write_bytes(self.payload)
        envelope=self.root/"receipt";envelope.write_bytes(b"test")
        events=[];old="1"*40;new="7"*40
        def fake_api(method,path,payload=None,absent=False):
            events.append((method,path))
            if path=="/git/blobs":return {"sha":"3"*40}
            if path=="/git/trees":return {"sha":"4"*40}
            if path=="/git/commits":return {"sha":new}
            if method=="PATCH":
                self.assertEqual(payload,{"sha":new,"force":False});return {}
            raise AssertionError((method,path))
        def fake_public(*a):events.append(("PUBLIC_READBACK","ok"))
        with patch.object(gate,"current_control"),patch.object(gate,"approval_guard"),patch.object(gate,"feed_tip",side_effect=[(old,r["previous_envelope_sha256"]),(old,r["previous_envelope_sha256"]),(old,r["previous_envelope_sha256"]),(new,r["envelope_sha256"])]),patch.object(gate,"release_ready",return_value=r["commit"]),patch.object(gate,"ref",return_value=r["commit"]),patch.object(gate,"find_release",return_value={"draft":False}),patch.object(gate,"release_metadata",return_value={"immutable":True}),patch.object(gate,"public_readback",side_effect=fake_public),patch.object(gate,"api",side_effect=fake_api):
            gate.publish(r,asset,envelope)
        self.assertLess(events.index(("PUBLIC_READBACK","ok")),events.index(("POST","/git/blobs")))
        self.assertEqual(events[-1],("PATCH","/git/refs/heads/drivecloud-v2-stable"))
        with patch.object(gate,"current_control"),patch.object(gate,"approval_guard"),patch.object(gate,"feed_tip",return_value=(old,r["previous_envelope_sha256"])),patch.object(gate,"release_ready",return_value=r["commit"]),patch.object(gate,"ref",return_value=r["commit"]),patch.object(gate,"find_release",return_value={"draft":False}),patch.object(gate,"release_metadata",return_value={"immutable":True}),patch.object(gate,"public_readback",side_effect=gate.Refused),patch.object(gate,"api") as a:
            with self.assertRaises(Exception):gate.publish(r,asset,envelope)
            a.assert_not_called()
        with patch.object(gate,"current_control"),patch.object(gate,"approval_guard"),patch.object(gate,"feed_tip",return_value=(old,r["previous_envelope_sha256"])),patch.object(gate,"release_ready",return_value=r["commit"]),patch.object(gate,"ref",return_value=r["commit"]),patch.object(gate,"find_release",return_value={"draft":False}),patch.object(gate,"release_metadata",return_value={"immutable":False}),patch.object(gate,"public_readback") as read,patch.object(gate,"api") as api:
            with self.assertRaises(Exception):gate.publish(r,asset,envelope)
            read.assert_not_called();api.assert_not_called()

if __name__=="__main__":unittest.main()
