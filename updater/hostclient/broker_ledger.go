package hostclient

// Strictly read-only. Run under a proven worker fence; fs.FS is not a mutex.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"regexp"
	"strings"
)

var ErrWorkerLedger = errors.New("worker_idle_not_proven")
var brID = regexp.MustCompile("^[0-9a-f]{32}$")
var brDigest = regexp.MustCompile("^[0-9a-f]{64}$")
var brOwner = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

type workerIndex struct {
	Owner     string `json:"owner_scope"`
	Admission string `json:"admission_id"`
	Job       string `json:"job_id"`
}
type workerDelivery struct {
	Status string `json:"status"`
}
type workerReceipt struct {
	Owner     string `json:"owner_scope"`
	Admission string `json:"admission_id"`
	Digest    string `json:"request_sha256"`
	Created   int64  `json:"created_unix"`
	Updated   int64  `json:"updated_unix"`
	State     struct {
		ID, Kind, State string
		Percent         int
		Result          *workerDelivery
		Ack             bool `json:"ack_queued"`
	} `json:"state"`
}

func workerEntries(fsys fs.FS, p string, n int) ([]fs.DirEntry, error) {
	f, e := fsys.Open(p)
	if e != nil {
		return nil, ErrWorkerLedger
	}
	defer f.Close()
	d, ok := f.(fs.ReadDirFile)
	if !ok {
		return nil, ErrWorkerLedger
	}
	var entries []fs.DirEntry
	for len(entries) <= n {
		a, e := d.ReadDir(n + 1 - len(entries))
		entries = append(entries, a...)
		if len(entries) > n {
			return nil, ErrWorkerLedger
		}
		if e == io.EOF {
			return entries, nil
		}
		if e != nil || len(a) == 0 {
			return nil, ErrWorkerLedger
		}
	}
	return nil, ErrWorkerLedger
}
func workerJSON(fsys fs.FS, p string, budget int64, v any) error {
	f, e := fsys.Open(p)
	if e != nil {
		return ErrWorkerLedger
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Size() < 2 || s.Size() > budget {
		return ErrWorkerLedger
	}
	// Bounded streaming, no request targets/cookies or other private fields are
	// retained or returned to callers.
	b, e := io.ReadAll(io.LimitReader(f, budget+1))
	if e != nil || int64(len(b)) != s.Size() || !workerUnambiguous(b) {
		return ErrWorkerLedger
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrWorkerLedger
	}
	return nil
}

// ProveWorkerLedgerIdle proves persisted receipt/index bijection, terminal job
// directories, no pending input and no unacknowledged output. Works with v5
// ledgers without rewriting or reconciling them. The caller MUST also assert
// no external worker containers/networks and no scratch/export leftovers.
func ProveWorkerLedgerIdle(ctx context.Context, spool fs.FS) error {
	if ctx == nil || spool == nil {
		return ErrWorkerLedger
	}
	es, e := workerEntries(spool, ".", 4112)
	if e != nil {
		return e
	}
	dirs := map[string]bool{}
	haveR, haveA := false, false
	for _, v := range es {
		n := v.Name()
		switch n {
		case "receipts", "admissions", "inputs":
			if !v.IsDir() {
				return ErrWorkerLedger
			}
			if n == "inputs" {
				a, e := workerEntries(spool, n, 0)
				if e != nil || len(a) != 0 {
					return ErrWorkerLedger
				}
			}
			if n == "receipts" {
				haveR = true
			}
			if n == "admissions" {
				haveA = true
			}
		case "gate.json", "broker.lock", "token":
			if !v.Type().IsRegular() {
				return ErrWorkerLedger
			}
		default:
			if !brID.MatchString(n) || !v.IsDir() {
				return ErrWorkerLedger
			}
			dirs[n] = true
		}
	}
	if !haveR || !haveA {
		return ErrWorkerLedger
	}
	rs, e := workerEntries(spool, "receipts", 4096)
	if e != nil {
		return e
	}
	idx := map[string]workerIndex{}
	for _, v := range rs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n := v.Name()
		id := strings.TrimSuffix(n, ".json")
		var r workerReceipt
		if !brID.MatchString(id) || n != id+".json" || !v.Type().IsRegular() || workerJSON(spool, "receipts/"+n, 2<<20, &r) != nil || r.State.ID != id || !brOwner.MatchString(r.Owner) || !brID.MatchString(r.Admission) || !brDigest.MatchString(r.Digest) || r.Created <= 0 || r.Updated < r.Created || r.State.Percent < 0 || r.State.Percent > 100 || r.State.Result == nil {
			return ErrWorkerLedger
		}
		if r.State.Kind != "media_info" && r.State.Kind != "media_download" && r.State.Kind != "torrent" {
			return ErrWorkerLedger
		}
		switch r.State.State {
		case "failed", "cancelled":
			if r.State.Result.Status != r.State.State || r.State.Ack {
				return ErrWorkerLedger
			}
		case "fetch_complete":
			if r.State.Result.Status != "complete" || r.State.Percent != 100 || r.State.Kind != "media_info" && !r.State.Ack {
				return ErrWorkerLedger
			}
		default:
			return ErrWorkerLedger
		}
		sum := sha256.Sum256([]byte(r.Owner + "\x00" + r.Admission))
		key := hex.EncodeToString(sum[:]) + ".json"
		if _, ok := idx[key]; ok {
			return ErrWorkerLedger
		}
		idx[key] = workerIndex{r.Owner, r.Admission, id}
		if dirs[id] {
			entries, e := workerEntries(spool, id, 16)
			if e != nil {
				return e
			}
			done := false
			haveAck := false
			for _, item := range entries {
				switch item.Name() {
				case "request.json", "result.json", "ack.json", "export.json", "cancel.request", "progress.json":
				default:
					return ErrWorkerLedger
				}
				if !item.Type().IsRegular() {
					return ErrWorkerLedger
				}
				if item.Name() == "ack.json" {
					haveAck = true
				}
				if item.Name() == "result.json" {
					done = true
				}
			}
			if haveAck != r.State.Ack {
				return ErrWorkerLedger
			}
			if haveAck {
				var ack struct {
					ID    string `json:"job_id"`
					Owner string `json:"owner_scope"`
				}
				if workerJSON(spool, id+"/ack.json", 4096, &ack) != nil || ack.ID != id || ack.Owner != r.Owner {
					return ErrWorkerLedger
				}
			}
			var result workerDelivery
			if !done || workerJSON(spool, id+"/result.json", 2<<20, &result) != nil || result.Status != r.State.Result.Status {
				return ErrWorkerLedger
			}
			delete(dirs, id)
		} else if r.State.State == "fetch_complete" {
			return ErrWorkerLedger
		}
	}
	if len(dirs) != 0 {
		return ErrWorkerLedger
	}
	as, e := workerEntries(spool, "admissions", 4096)
	if e != nil || len(as) != len(idx) {
		return ErrWorkerLedger
	}
	for _, v := range as {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var a workerIndex
		want, ok := idx[v.Name()]
		if !ok || !v.Type().IsRegular() || workerJSON(spool, "admissions/"+v.Name(), 4096, &a) != nil || a != want {
			return ErrWorkerLedger
		}
		delete(idx, v.Name())
	}
	if len(idx) != 0 {
		return ErrWorkerLedger
	}
	return ctx.Err()
}
