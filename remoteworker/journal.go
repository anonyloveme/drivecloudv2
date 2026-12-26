package remoteworker

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Receipt struct {
	PathHash string `json:"path_hash"`
	SHA256   string `json:"sha256"`
	Bytes    int64  `json:"bytes"`
	FileID   int64  `json:"file_id,omitempty"`
}
type JournalRecord struct {
	Admission string    `json:"admission_id"`
	Owner     string    `json:"owner_scope"`
	Task      string    `json:"task_id"`
	Kind      Kind      `json:"kind"`
	Worker    string    `json:"worker_id,omitempty"`
	Phase     string    `json:"phase"`
	Pending   int       `json:"pending_index,omitempty"`
	Receipts  []Receipt `json:"receipts,omitempty"`
	Updated   int64     `json:"updated_unix"`
}

var appTaskPattern = regexp.MustCompile("^rw_[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

func (r JournalRecord) Resolved() bool {
	return r.Phase == "done" || r.Phase == "cancelled" || r.Phase == "failed"
}
func (r JournalRecord) Committed() int {
	n := 0
	for _, a := range r.Receipts {
		if a.FileID > 0 {
			n++
		}
	}
	return n
}
func (r JournalRecord) Valid() bool {
	if !ValidID(r.Admission) || !ownerPattern.MatchString(r.Owner) || !appTaskPattern.MatchString(r.Task) || !validKind(r.Kind) || r.Worker != "" && !ValidID(r.Worker) || r.Updated < 1 || len(r.Receipts) > MaxFiles || r.Pending < 0 || r.Pending > len(r.Receipts) {
		return false
	}
	switch r.Phase {
	case "reserved", "submitting", "submitted", "fetch_complete", "importing", "review", "done", "cancelled", "failed", "ack_pending":
	default:
		return false
	}
	seen := map[string]bool{}
	var total int64
	missing := false
	for _, a := range r.Receipts {
		if a.Bytes <= 0 || a.Bytes > MaxBytes-total || !digestPattern.MatchString(a.PathHash) || !digestPattern.MatchString(a.SHA256) || a.FileID < 0 || seen[a.PathHash] || missing && a.FileID > 0 {
			return false
		}
		seen[a.PathHash] = true
		total += a.Bytes
		if a.FileID == 0 {
			missing = true
		}
	}
	if r.Pending != 0 && (r.Pending != r.Committed()+1 || r.Receipts[r.Pending-1].FileID != 0) {
		return false
	}
	if r.Resolved() && r.Pending != 0 {
		return false
	}
	if r.Phase == "done" && r.Kind != MediaInfo && (len(r.Receipts) == 0 || r.Committed() != len(r.Receipts)) {
		return false
	}
	if r.Kind == MediaInfo && len(r.Receipts) != 0 {
		return false
	}
	return true
}

type Journal struct {
	mu    sync.Mutex
	root  *os.Root
	lock  *os.File
	count int
}

const journalLimit = 4 << 20
const maxJournalEntries = 4096

func OpenJournal(dir string) (*Journal, []JournalRecord, error) {
	if !absoluteNoSymlink(dir) {
		return nil, nil, ErrUnavailable
	}
	st, e := os.Lstat(dir)
	if e != nil || !ledgerDirectory(st) {
		return nil, nil, ErrUnavailable
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, nil, ErrUnavailable
	}
	verify, e := root.Stat(".")
	if e != nil || !os.SameFile(verify, st) || !ledgerDirectory(verify) {
		root.Close()
		return nil, nil, ErrUnavailable
	}
	if prev, e := root.Lstat(".lock"); e == nil && !ledgerFile(prev) {
		root.Close()
		return nil, nil, ErrUnavailable
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		root.Close()
		return nil, nil, ErrUnavailable
	}
	lock, e := openJournalLock(root)
	if e != nil {
		root.Close()
		return nil, nil, ErrUnavailable
	}
	fi, e := lock.Stat()
	if e != nil || !ledgerFile(fi) || lockJournal(lock) != nil {
		lock.Close()
		root.Close()
		return nil, nil, ErrUnavailable
	}
	j := &Journal{root: root, lock: lock}
	records, e := j.load()
	if e != nil {
		j.Close()
		return nil, nil, e
	}
	return j, records, nil
}
func (j *Journal) Close() {
	if j != nil {
		j.lock.Close()
		j.root.Close()
	}
}
func (j *Journal) load() ([]JournalRecord, error) {
	dir, e := j.root.Open(".")
	if e != nil {
		return nil, ErrUnavailable
	}
	defer dir.Close()
	entries, e := dir.ReadDir(maxJournalEntries + 2)
	if e != nil && e != io.EOF || len(entries) > maxJournalEntries+1 {
		return nil, ErrUnavailable
	}
	var unresolved []JournalRecord
	for _, entry := range entries {
		name := entry.Name()
		if name == ".lock" {
			continue
		}
		if !strings.HasSuffix(name, ".json") || !ValidID(strings.TrimSuffix(name, ".json")) {
			return nil, ErrUnavailable
		}
		st, e := j.root.Lstat(name)
		if e != nil || !ledgerFile(st) || st.Size() < 1 || st.Size() > journalLimit {
			return nil, ErrUnavailable
		}
		f, e := openJournalRecord(j.root, name)
		if e != nil {
			return nil, ErrUnavailable
		}
		got, e := f.Stat()
		if e != nil || !os.SameFile(st, got) || !ledgerFile(got) {
			f.Close()
			return nil, ErrUnavailable
		}
		b, e := io.ReadAll(io.LimitReader(f, journalLimit+1))
		f.Close()
		if e != nil || len(b) > journalLimit {
			return nil, ErrUnavailable
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		var record JournalRecord
		if dec.Decode(&record) != nil || dec.Decode(new(any)) != io.EOF || !record.Valid() || record.Admission+".json" != name {
			return nil, ErrUnavailable
		}
		if !record.Resolved() {
			unresolved = append(unresolved, record)
		}
		// Only the app's own confirmed terminal receipts older than 30 days are
		// removed. No worker data, user source files, or ambiguous receipts touched.
		if record.Resolved() && record.Updated < time.Now().Add(-30*24*time.Hour).Unix() {
			if e = j.root.Remove(name); e != nil {
				return nil, ErrUnavailable
			}
		} else {
			j.count++
		}
	}
	return unresolved, nil
}
func (j *Journal) Save(r JournalRecord) error {
	if j == nil {
		return ErrUnavailable
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	r.Updated = time.Now().Unix()
	if !r.Valid() {
		return ErrInvalid
	}
	payload, e := json.Marshal(r)
	if e != nil || len(payload) > journalLimit {
		return ErrInvalid
	}
	name := r.Admission + ".json"
	tmp := ".pending-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	old, e := j.root.Lstat(name)
	if e == nil && !ledgerFile(old) {
		return ErrUnavailable
	}
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return ErrUnavailable
	}
	newRecord := errors.Is(e, os.ErrNotExist)
	if newRecord && j.count >= maxJournalEntries {
		return ErrUnavailable
	}
	out, e := j.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return ErrUnavailable
	}
	defer j.root.Remove(tmp)
	fi, e := out.Stat()
	if e != nil || !ledgerFile(fi) {
		out.Close()
		return ErrUnavailable
	}
	n, e := out.Write(payload)
	if e == nil && n != len(payload) {
		e = io.ErrShortWrite
	}
	if e == nil {
		e = out.Sync()
	}
	closeE := out.Close()
	if e == nil {
		e = closeE
	}
	if e != nil {
		return ErrUnavailable
	}
	if e = j.root.Rename(tmp, name); e != nil {
		return ErrUnavailable
	}
	if newRecord {
		j.count++
	}
	if e = syncJournalDir(j.root); e != nil {
		return ErrUnavailable
	}
	return nil
}
func JournalFromEnv() (*Journal, []JournalRecord, error) {
	dir := os.Getenv("DRIVE_WORKER_LEDGER_ROOT")
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, nil, ErrUnavailable
	}
	return OpenJournal(dir)
}
