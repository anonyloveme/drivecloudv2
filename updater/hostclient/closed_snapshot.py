"""Full offline V2 clone/backup primitive, Linux only. NO command-line entry point.
Only a trusted host adapter calls this after verified stop and all-writer drain.
No network, Docker, secrets, global service paths or production defaults here.
Caller opens source/job directories and pins their identities independently.
"""
import hashlib,json,os,sqlite3,stat,struct,urllib.parse

class Blocked(Exception): pass
def require(ok,why):
    if not ok: raise Blocked(why)
DIR=os.O_RDONLY|os.O_DIRECTORY|os.O_NOFOLLOW|os.O_CLOEXEC
READ=os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK|os.O_CLOEXEC
def digest():return hashlib.sha256()
def enc(x):return json.dumps(x,ensure_ascii=True,separators=(",",":"),allow_nan=False).encode()
def put(h,b):h.update(len(b).to_bytes(8,"big"));h.update(b)
def meta(s):return(s.st_dev,s.st_ino,s.st_mode,s.st_uid,s.st_gid,s.st_nlink,s.st_size,s.st_mtime_ns,s.st_ctime_ns)
def mt(fd):
    with open("/proc/self/fdinfo/%d"%fd,"rb") as fp:
        rows=[int(l.split(b":",1)[1]) for l in fp if l.startswith(b"mnt_id:")]
    require(len(rows)==1,"mount identity unavailable");return rows[0]
def same_obj(fd,df,n):
    return meta(os.fstat(fd))==meta(os.stat(n,dir_fd=df,follow_symlinks=False))
def check(s,owners,isd):
    require((s.st_uid,s.st_gid) in owners,"unexpected state ownership")
    require(not s.st_mode&(stat.S_ISUID|stat.S_ISGID|stat.S_ISVTX|0o002),"unsafe state permissions")
    require(stat.S_ISDIR(s.st_mode) if isd else(stat.S_ISREG(s.st_mode) and s.st_nlink==1),"special file or hard link")
def open_entry(df,name,isd,owners,mount):
    s=os.stat(name,dir_fd=df,follow_symlinks=False);check(s,owners,isd)
    fd=os.open(name,DIR if isd else READ,dir_fd=df)
    try:
        require(meta(s)==meta(os.fstat(fd)) and mt(fd)==mount,"state or mount changed")
        require(not os.listxattr(fd),"unsupported xattr, manual review")
        return fd
    except BaseException:os.close(fd);raise
def copy_metadata(dst,src,mirror):
    if mirror:
        if os.fstat(dst).st_uid!=src.st_uid or os.fstat(dst).st_gid!=src.st_gid:os.fchown(dst,src.st_uid,src.st_gid)
        os.fchmod(dst,stat.S_IMODE(src.st_mode));os.utime(dst,ns=(src.st_atime_ns,src.st_mtime_ns))
    os.fsync(dst)
def walk(source,dest,owners,*,mirror=False,max_entries=1000000,max_bytes=1<<40):
    """Hash ordered paths/ownership/mode/mtime and every byte; optionally copy.
    Reject mount crossings, special nodes, linked files, unsupported xattrs,
    metadata changes, insufficient disk, short writes and unsafe permissions.
    Existing targets never overwritten. Archive and working clone are separate.
    """
    mount=mt(source);tree=digest();parts={k:digest() for k in ("key","asset","worker","config")};entries=bytes_n=0;seen_key=False;seen_db=False
    def item(fd,out,rel,depth):
        nonlocal entries,bytes_n,seen_key,seen_db
        require(depth<=100,"directory nesting");start=os.fstat(fd);check(start,owners,True)
        require(mt(fd)==mount and not os.listxattr(fd),"unsupported root metadata")
        head=["d",rel,stat.S_IMODE(start.st_mode),start.st_uid,start.st_gid,start.st_mtime_ns];put(tree,enc(head))
        for n in sorted(os.listdir(fd),key=os.fsencode):
            entries+=1;require(entries<=max_entries,"entry bound");sub=rel+"/"+n if rel else n
            s=os.stat(n,dir_fd=fd,follow_symlinks=False);isd=stat.S_ISDIR(s.st_mode);child=open_entry(fd,n,isd,owners,mount);o=None
            try:
                s=os.fstat(child)
                if isd:
                    if out is not None:
                        os.mkdir(n,0o700,dir_fd=out);o=os.open(n,DIR,dir_fd=out)
                    item(child,o,sub,depth+1)
                else:
                    bytes_n+=s.st_size;require(bytes_n<=max_bytes,"byte bound")
                    if out is not None:o=os.open(n,os.O_WRONLY|os.O_CREAT|os.O_EXCL|os.O_NOFOLLOW|os.O_CLOEXEC,0o600,dir_fd=out)
                    h=digest();bcount=0
                    while True:
                        b=os.read(child,1024*1024)
                        if not b:break
                        bcount+=len(b);require(bcount<=s.st_size,"file grew");h.update(b)
                        if o is not None:
                            remaining=memoryview(b)
                            while remaining:
                                wrote=os.write(o,remaining);require(wrote>0,"short write");remaining=remaining[wrote:]
                    require(bcount==s.st_size,"file length changed")
                    record=enc(["f",sub,stat.S_IMODE(s.st_mode),s.st_uid,s.st_gid,s.st_mtime_ns,s.st_size,h.hexdigest()]);put(tree,record)
                    part=("key" if n in ("master.key",".master.key") and "/" not in sub else "worker" if sub.startswith("worker-ledger/") else "asset" if sub.startswith("thumbs/") else "config")
                    if part=="key":seen_key=True
                    if sub=="database.db":seen_db=True
                    put(parts[part],record)
                require(meta(s)==meta(os.fstat(child)) and same_obj(child,fd,n),"state changed during read")
                if o is not None:copy_metadata(o,s,mirror)
            finally:
                if o is not None:os.close(o)
                os.close(child)
        require(meta(start)==meta(os.fstat(fd)),"directory changed during read")
    item(source,dest,"",0)
    if dest is not None:copy_metadata(dest,os.fstat(source),mirror)
    require(seen_db and seen_key,"required database/key not observed")
    return {"tree":tree.hexdigest(),"entries":entries,"bytes":bytes_n,**{k:v.hexdigest() for k,v in parts.items()}}
def sql_id(root):
    """Independently read a stopped copy. Never emit rows, key bytes or filenames.
    Reject sidecars here unless the immutable captured copy has been normalized
    using sqlite backup; never use immutable=1 against a nonempty WAL.
    """
    for n in ("database.db-wal","database.db-journal"):
        try:s=os.stat(n,dir_fd=root,follow_symlinks=False)
        except FileNotFoundError:continue
        require(stat.S_ISREG(s.st_mode) and s.st_size==0,"nonempty WAL/journal requires separate SQLite backup normalization")
    uri="file:"+urllib.parse.quote("/proc/self/fd/%d/database.db"%root,safe="/")+"?mode=ro&immutable=1"
    db=sqlite3.connect(uri,uri=True,timeout=5)
    try:
        db.execute("PRAGMA trusted_schema=OFF");db.execute("PRAGMA query_only=ON")
        require(db.execute("PRAGMA integrity_check(1)").fetchall()==[("ok",)],"database integrity")
        # Historical FK exceptions must be explicitly approved by a separate
        # migration-policy adapter, not silently discarded or repaired here.
        require(db.execute("PRAGMA foreign_key_check").fetchone() is None,"foreign key check requires review")
        schema=digest();rows=digest();sessions=digest();count=0
        for row in db.execute("SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name,tbl_name"):
            put(schema,enc(row))
        names=[x[0] for x in db.execute("SELECT name FROM sqlite_schema WHERE type='table' ORDER BY name")]
        require(0<len(names)<=512,"table count bound")
        def quoted(s):return '"'+s.replace('"','""')+'"'
        for name in names:
            info=db.execute("PRAGMA table_xinfo("+quoted(name)+")").fetchall()
            require(0<len(info)<=512 and all(x[6]==0 for x in info),"unsupported table columns")
            cols=[quoted(x[1]) for x in info];before=0;th=digest()
            # Stable, total, SQLite-native sort. Include typeof() to disambiguate
            # integer vs real at equal numeric values; BINARY for text.
            order=",".join(c+" COLLATE BINARY,typeof("+c+")" for c in cols)
            query="SELECT "+",".join(cols)+" FROM "+quoted(name)+" ORDER BY "+order
            for row in db.execute(query):
                before+=1
                for val in row:
                    if val is None:b=b"n"
                    elif isinstance(val,bytes):b=b"b"+val
                    elif isinstance(val,int):b=b"i"+str(val).encode()
                    elif isinstance(val,float):b=b"f"+struct.pack(">d",val)
                    else:b=b"s"+val.encode("utf-8","strict")
                    put(th,b)
            record=enc([name,before,th.hexdigest()]);put(rows,record);count+=before
            if "session" in name.lower() or "telegram" in name.lower():put(sessions,record)
        return {"schema":schema.hexdigest(),"rows":rows.hexdigest(),"sessions":sessions.hexdigest(),"tables":len(names),"records":count}
    finally:db.close()
def consistent_sql_id(source, scratch, owners, label):
    """Preserve original/WAL/hot journal bytes. Recover only a private analysis
    copy, then use SQLite's online backup API for a consistent standalone DB.
    No connection is ever opened on the original, archive, or candidate.
    """
    os.mkdir(label,0o700,dir_fd=scratch);area=os.open(label,DIR,dir_fd=scratch)
    try:
        for suffix in ("","-wal","-journal"):
            n="database.db"+suffix
            try:f=open_entry(source,n,False,owners,mt(source))
            except FileNotFoundError:
                require(bool(suffix),"missing database");continue
            out=None
            try:
                st=os.fstat(f);require(st.st_size<=16<<30,"database analysis bound")
                target="input.sqlite"+suffix
                out=os.open(target,os.O_CREAT|os.O_EXCL|os.O_WRONLY|os.O_NOFOLLOW,0o600,dir_fd=area)
                total=0
                while True:
                    b=os.read(f,1024*1024)
                    if not b:break
                    total+=len(b);require(total<=st.st_size,"database input changed")
                    mv=memoryview(b)
                    while mv:
                        m=os.write(out,mv);require(m>0,"short write");mv=mv[m:]
                os.fsync(out);require(total==st.st_size and meta(os.fstat(f))==meta(st) and same_obj(f,source,n),"inconsistent database copy")
            finally:
                if out is not None:os.close(out)
                os.close(f)
        prefix="/proc/self/fd/%d/"%area
        a=sqlite3.connect(prefix+"input.sqlite",timeout=2);b=None
        try:
            a.execute("PRAGMA trusted_schema=OFF");b=sqlite3.connect(prefix+"database.db",timeout=2)
            a.backup(b);b.commit()
            require(b.execute("PRAGMA journal_mode=DELETE").fetchone()[0].lower()=="delete","cannot seal standalone database")
        finally:
            if b is not None:b.close()
            a.close()
        os.fsync(area);return sql_id(area)
    finally:os.close(area)

def backup_and_clone(source,job,owners,*,stopped_proof,free_reserve=2<<30):
    """Caller provides independent exact runtime/all-writer stopped predicate.
    Source is never modified; clone and retained backup are newly allocated.
    Partial copies are held (never automatically reused or cleaned).
    """
    require(callable(stopped_proof) and stopped_proof() is True,"source not sealed")
    require(os.fstat(job).st_uid==os.geteuid() and stat.S_IMODE(os.fstat(job).st_mode)==0o700,"untrusted job directory")
    require(not os.listdir(job),"transaction directory not fresh")
    base=walk(source,None,owners);v=os.fstatvfs(job);dbsize=sum(os.stat(n,dir_fd=source,follow_symlinks=False).st_size for n in os.listdir(source) if n in ("database.db","database.db-wal","database.db-journal"));need=3*base["bytes"]+12*dbsize+3*base["entries"]*v.f_frsize+free_reserve
    require(v.f_bavail*v.f_frsize>=need and (v.f_favail==0 or v.f_favail>=3*base['entries']+20),"snapshot capacity")
    sql=consistent_sql_id(source,job,owners,"audit-source");require(stopped_proof() is True,"source stop proof stale")
    for n in ("backup","candidate","trial"):
        os.mkdir(n,0o700,dir_fd=job);d=os.open(n,DIR,dir_fd=job)
        try:
            require(walk(source,d,owners,mirror=True)==base and walk(d,None,owners)==base,"clone parity")
            require(consistent_sql_id(d,job,owners,"audit-"+n)==sql,"clone SQLite parity")
        finally:os.close(d)
        os.fsync(job);require(stopped_proof() is True,"source resumed; manual hold")
    require(walk(source,None,owners)==base and consistent_sql_id(source,job,owners,"audit-final")==sql,"final source changed")
    return {"archive":base,"database":sql}
