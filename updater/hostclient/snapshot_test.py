"""Synthetic offline tests only. Top-level invoked only on unique private QA area."""
import os,sys,tempfile,pathlib,sqlite3,unittest,importlib.util,shutil
path=pathlib.Path(__file__).resolve().with_name("closed_snapshot.py");spec=importlib.util.spec_from_file_location("closed_snapshot",path)
x=importlib.util.module_from_spec(spec);spec.loader.exec_module(x)
class Snapshot(unittest.TestCase):
 def setUp(self):
    self.tmp=tempfile.TemporaryDirectory();self.base=pathlib.Path(self.tmp.name);self.source=self.base/"source";self.job=self.base/"job";self.source.mkdir(0o700);self.job.mkdir(0o700)
    (self.source/"master.key").write_bytes(b"synthetic test value only")
    (self.source/"thumbs").mkdir();(self.source/"thumbs/img").write_bytes(bytes(range(64)));(self.source/"worker-ledger").mkdir();(self.source/"worker-ledger/.lock").write_bytes(b"")
    db=sqlite3.connect(self.source/"database.db");db.execute("CREATE TABLE files(id INTEGER PRIMARY KEY, item BLOB)");db.execute("INSERT INTO files VALUES(1,x'010203')");db.commit();db.close()
    self.src=os.open(self.source,x.DIR);self.j=os.open(self.job,x.DIR);self.owners={(os.geteuid(),os.getegid())}
 def tearDown(self):os.close(self.src);os.close(self.j);self.tmp.cleanup()
 def runclone(self,proof=lambda:True):return x.backup_and_clone(self.src,self.j,self.owners,stopped_proof=proof,free_reserve=0)
 def test_full_copy(self):
    old=x.walk(self.src,None,self.owners);r=self.runclone();self.assertEqual(r["archive"],old);self.assertEqual(r["database"]["records"],1)
    (self.job/"candidate/thumbs/img").write_bytes(b"new")
    self.assertEqual((self.job/"backup/thumbs/img").read_bytes(),bytes(range(64)));self.assertEqual(x.walk(self.src,None,self.owners),old)
 def test_wal_recovered_only_on_scratch(self):
    live=self.base/"wal-fixture";live.mkdir();q=sqlite3.connect(live/"database.db");q.execute("PRAGMA journal_mode=WAL");q.execute("PRAGMA wal_autocheckpoint=0");q.execute("CREATE TABLE samples(v TEXT)");q.execute("INSERT INTO samples VALUES('committed WAL')");q.commit()
    # Construct an offline/crash snapshot without an active writer. No actual
    # user database is used. The analyzed original must retain its WAL unchanged.
    for n in ("database.db","database.db-wal"):shutil.copyfile(live/n,self.source/n)
    q.close();wal=(self.source/"database.db-wal").read_bytes();r=self.runclone();self.assertEqual(r["database"]["records"],1);self.assertEqual(wal,(self.source/"database.db-wal").read_bytes());self.assertEqual(wal,(self.job/"backup/database.db-wal").read_bytes())
 def test_symlink(self):
    (self.source/"unexpected").symlink_to(self.base);self.assertRaises(x.Blocked,self.runclone);self.assertEqual([],os.listdir(self.j))
 def test_hardlink(self):
    os.link(self.source/"master.key",self.source/"alias");self.assertRaises(x.Blocked,self.runclone)
 def test_no_quiescence(self):self.assertRaises(x.Blocked,self.runclone,lambda:False)
 def test_changed_source_keeps_closed(self):
    n=0
    def proof():
        nonlocal n;n+=1
        if n==3:(self.source/"thumbs/img").write_bytes(b"changed outside")
        return True
    self.assertRaises(x.Blocked,self.runclone,proof);self.assertTrue((self.job/"backup/database.db").is_file())
 def test_corrupt_original(self):
    (self.source/"database.db").write_bytes(b"broken synthetic db");self.assertRaises(sqlite3.DatabaseError,self.runclone)
 def test_existing_output(self):
    (self.job/"already-present").write_text("keep");self.assertRaises(x.Blocked,self.runclone);self.assertEqual((self.job/"already-present").read_text(),"keep")
if __name__=="__main__":unittest.main(verbosity=2)
