package hostclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func brokerFixture(state, kind string, ack bool) fstest.MapFS {
	id := strings.Repeat("a", 32)
	aid := strings.Repeat("b", 32)
	s := sha256.Sum256([]byte("admin\x00" + aid))
	idx := hex.EncodeToString(s[:])
	status := state
	if state == "fetch_complete" {
		status = "complete"
	}
	f := fstest.MapFS{"receipts": {Mode: fs.ModeDir | 0700}, "admissions": {Mode: fs.ModeDir | 0700}, "inputs": {Mode: fs.ModeDir | 0700}, "gate.json": {Data: []byte("ignored")}, "token": {Data: nil, Mode: 0}, "broker.lock": {Data: nil}}
	f["receipts/"+id+".json"] = &fstest.MapFile{Data: []byte(fmt.Sprintf(`{"owner_scope":"admin","admission_id":"%s","request_sha256":"%s","created_unix":1,"updated_unix":2,"state":{"id":"%s","kind":"%s","state":"%s","percent":100,"ack_queued":%t,"result":{"status":"%s"}}}`, aid, strings.Repeat("e", 64), id, kind, state, ack, status))}
	f["admissions/"+idx+".json"] = &fstest.MapFile{Data: []byte(fmt.Sprintf(`{"owner_scope":"admin","admission_id":"%s","job_id":"%s"}`, aid, id))}
	f[id+"/result.json"] = &fstest.MapFile{Data: []byte(fmt.Sprintf(`{"status":"%s"}`, status))}
	if ack {
		f[id+"/ack.json"] = &fstest.MapFile{Data: []byte(fmt.Sprintf(`{"job_id":"%s","owner_scope":"admin"}`, id))}
	}
	return f
}
func TestWorkerTerminalLedger(t *testing.T) {
	for _, x := range []struct {
		s, k  string
		a, ok bool
	}{
		{"fetch_complete", "media_info", false, true}, {"fetch_complete", "media_download", true, true}, {"fetch_complete", "torrent", true, true}, {"fetch_complete", "torrent", false, false}, {"failed", "media_download", false, true}, {"cancelled", "media_download", false, true}, {"unknown", "torrent", false, false}, {"running", "torrent", false, false}, {"queued", "torrent", false, false}, {"cancel_requested", "torrent", false, false}, {"cancelled", "torrent", true, false}, {"failed", "unexpected", false, false}} {
		t.Run(x.s+x.k+fmt.Sprint(x.a), func(t *testing.T) {
			if (ProveWorkerLedgerIdle(context.Background(), brokerFixture(x.s, x.k, x.a)) == nil) != x.ok {
				t.Fatal("idle decision wrong")
			}
		})
	}
}
func TestWorkerUncertainOrOrphan(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, kind := range []string{"pending", "input", "orphan-job", "orphan-admission", "missing-index", "wrong-owner", "missing-result", "bad-result", "symlink", "surprise", "over-limit", "context"} {
		t.Run(kind, func(t *testing.T) {
			f := brokerFixture("fetch_complete", "torrent", true)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch kind {
			case "pending":
				f["receipts/.pending-a"] = &fstest.MapFile{}
			case "input":
				f["inputs/not-reaped"] = &fstest.MapFile{}
			case "orphan-job":
				f[strings.Repeat("f", 32)+"/request.json"] = &fstest.MapFile{}
			case "orphan-admission":
				f["admissions/orphan.json"] = &fstest.MapFile{}
			case "missing-index", "wrong-owner":
				for k := range f {
					if strings.HasPrefix(k, "admissions/") {
						if kind == "missing-index" {
							delete(f, k)
						} else {
							f[k].Data = []byte(`{"owner_scope":"other"}`)
						}
						break
					}
				}
			case "missing-result":
				delete(f, id+"/result.json")
			case "bad-result":
				f[id+"/result.json"].Data = []byte(`{"status":"unknown"}`)
			case "symlink":
				f[id+"/result.json"].Mode = fs.ModeSymlink
			case "surprise":
				f["other"] = &fstest.MapFile{}
			case "over-limit":
				for n := 0; n < 4097; n++ {
					f[fmt.Sprintf("receipts/%032x.json", n)] = &fstest.MapFile{}
				}
			case "context":
				cancel()
			}
			if ProveWorkerLedgerIdle(ctx, f) == nil {
				t.Fatal("unsafe ledger accepted")
			}
		})
	}
}
