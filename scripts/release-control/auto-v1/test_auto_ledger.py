import base64
import unittest
import auto_ledger as l
import auto_policy as p

class FakeGit:
    def __init__(self):
        self.a,self.b,self.c="a"*40,"b"*40,"c"*40
        self.ta,self.tb,self.tc="1"*40,"2"*40,"3"*40
        self.reservation1="reservations/approved-0000000000000001.json"
        self.receipt1="receipts/approved-0000000000000001.json"
        self.reservation2="reservations/approved-0000000000000002.json"
        self.evidence2="evidence/approved-0000000000000002.json"
        self.receipt2="receipts/approved-0000000000000002.json"
        self.blobs={}
        self.rows1={self.reservation1:self.bh(b"reservation 1"),self.receipt1:self.bh(b"receipt 1")}
        self.rows2={**self.rows1,self.reservation2:self.bh(b"reservation 2"),self.evidence2:self.bh(b"evidence 2")}
        self.rows3={**self.rows2,self.receipt2:self.bh(b"receipt 2")}
        self.commits={self.a:self.obj_commit(self.a,self.ta,[]),
                      self.b:self.obj_commit(self.b,self.tb,[self.a]),
                      self.c:self.obj_commit(self.c,self.tc,[self.b])}
        self.trees={self.ta:self.obj_tree(self.ta,self.rows1),
                    self.tb:self.obj_tree(self.tb,self.rows2),
                    self.tc:self.obj_tree(self.tc,self.rows3)}
        self.tip=self.c
        self.writes=0
    def bh(self,raw):
        d=l.blob_sha(raw);self.blobs[d]=raw;return d
    def obj_commit(self,sha,t,parents):
        return {"sha":sha,"tree":{"sha":t},"parents":[{"sha":x} for x in parents]}
    def obj_tree(self,sha,rows):
        return {"sha":sha,"truncated":False,"tree":[
            {"path":path,"mode":"100644","type":"blob","sha":d,"size":len(self.blobs[d])}
            for path,d in rows.items()]}
    def api(self,method,path,payload=None):
        if method=="GET":
            if path.startswith("/git/ref/"):return {"ref":p.LEDGER,"object":{"type":"commit","sha":self.tip}}
            if path.startswith("/git/commits/"):return self.commits[path.split("/")[-1]]
            if path.startswith("/git/trees/"):return self.trees[path.split("/")[-1].split("?")[0]]
            if path.startswith("/git/blobs/"):
                d=path.split("/")[-1];raw=self.blobs[d]
                return {"sha":d,"encoding":"base64","content":base64.b64encode(raw).decode(),"size":len(raw)}
        self.writes+=1
        if method=="POST" and path=="/git/blobs":
            return {"sha":self.bh(base64.b64decode(payload["content"]))}
        if method=="POST" and path=="/git/trees":
            rows={e["path"]:e["sha"] for e in self.trees[payload["base_tree"]]["tree"]}
            for row in payload["tree"]:rows[row["path"]]=row["sha"]
            t="f"*40;self.trees[t]=self.obj_tree(t,rows);return {"sha":t}
        if method=="POST" and path=="/git/commits":
            c="e"*40;self.commits[c]=self.obj_commit(c,payload["tree"],payload["parents"]);return {"sha":c}
        if method=="PATCH" and path=="/git/refs/"+p.LEDGER.removeprefix("refs/"):
            assert payload["force"] is False
            self.tip=payload["sha"];return {}
        raise AssertionError((method,path))

class LedgerTest(unittest.TestCase):
    def test_history_valid_and_blobs(self):
        f=FakeGit()
        self.assertEqual(l.verify_history(f.api,f.a,f.c,1),f.rows3)
        self.assertEqual(l.exact_blob(f.api,f.rows3[f.receipt2]),b"receipt 2")
    def test_modified_historical_leaf_refused(self):
        f=FakeGit();rows={**f.rows2,f.reservation1:f.bh(b"tamper")}
        f.trees[f.tb]=f.obj_tree(f.tb,rows)
        with self.assertRaises(p.Refused):l.verify_history(f.api,f.a,f.c,1)
        self.assertEqual(f.writes,0)
    def test_merges_stale_tip_refused(self):
        f=FakeGit();f.commits[f.c]["parents"].append({"sha":f.a})
        with self.assertRaises(p.Refused):l.verify_history(f.api,f.a,f.c,1)
        with self.assertRaises(p.Refused):l.verify_history(f.api,f.a,f.b,1)
    def test_truncated_symlink_refused(self):
        for flag in ("truncated","symlink"):
            f=FakeGit()
            if flag=="truncated":f.trees[f.tb]["truncated"]=True
            else:f.trees[f.tb]["tree"][0]["mode"]="120000"
            with self.assertRaises(p.Refused):l.verify_history(f.api,f.a,f.c,1)
    def test_receipt_guard_and_nonforce_append(self):
        f=FakeGit();f.tip=f.b
        with self.assertRaises(p.Refused):l.append_receipt(f.api,f.a,f.b,1,2,b"signed receipt",verified_receipt=lambda _:False)
        self.assertEqual(f.writes,0)
        receipt=b"signed receipt"
        n=l.append_receipt(f.api,f.a,f.b,1,2,receipt,verified_receipt=lambda raw:raw==receipt)
        self.assertEqual(n,f.tip)
        self.assertEqual(l.verify_history(f.api,f.a,n,1)[f.receipt2],l.blob_sha(receipt))
        self.assertEqual(f.writes,4)
        with self.assertRaises(p.Refused):l.append_receipt(f.api,f.a,n,1,2,receipt,verified_receipt=lambda _:True)
        self.assertEqual(f.writes,4)

if __name__=="__main__":unittest.main()
