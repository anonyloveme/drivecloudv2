# Appended only to the trusted, embedded closed_snapshot.py by the host binary.
# No application module or code from the copied source directory is imported.
def _run_snapshot():
    import sys
    def recheck():
        nonlocal counter
        counter+=1
        if counter>7: return False
        token=("SEAL %d"%counter).encode()
        sys.stdout.buffer.write(token+b"\n");sys.stdout.buffer.flush()
        return sys.stdin.buffer.readline(32)==token+b" OK\n"
    counter=0
    source,output=3,4
    require(os.geteuid()==0 and os.getegid()==0,"root host only")
    owners={(0,0),(65532,65532),(0,65532)}
    identity=backup_and_clone(source,output,owners,stopped_proof=recheck)
    require(counter==5 and recheck(),"final independent stopped proof")
    sys.stdout.buffer.write(b"RESULT "+enc(identity)+b"\n");sys.stdout.buffer.flush()
try:_run_snapshot()
except Exception:
    import sys
    sys.exit(2)
